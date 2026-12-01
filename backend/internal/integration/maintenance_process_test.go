package integration

import (
	"bytes"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"server_nesting_optimizer/internal/repository/postgres"
	uc "server_nesting_optimizer/internal/usecase/nesting"
	"server_nesting_optimizer/pkg/apperror"
)

func TestMaintenanceProductionLifecycle(t *testing.T) {
	// The schema/identity gate must run BEFORE compiling or launching a real API.
	f := newNestingFixture(t)
	binary := filepath.Join(t.TempDir(), "api")
	build := exec.Command("go", "build", "-o", binary, "../../cmd/api")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("production build: %v %s", err, out)
	}
	var schema string
	requireProcessGet(t, f.db, &schema, "SELECT current_schema()")
	parsed, err := url.Parse(os.Getenv("NESTING_TEST_DSN"))
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	password, _ := parsed.User.Password()
	start := func(t *testing.T, port int, enabled bool) (<-chan error, func(os.Signal)) {
		t.Helper()
		var logs bytes.Buffer
		command := exec.Command(binary)
		command.Dir = t.TempDir()
		for _, entry := range os.Environ() {
			key := strings.SplitN(entry, "=", 2)[0]
			if strings.HasPrefix(key, "NESTING_") || strings.HasPrefix(key, "DB_") || strings.HasPrefix(key, "PG") || strings.HasPrefix(key, "APP_") || strings.HasPrefix(key, "HTTP_") {
				continue
			}
			command.Env = append(command.Env, entry)
		}
		command.Env = append(command.Env, "APP_ENV=test", "DB_HOST="+parsed.Hostname(), "DB_PORT="+parsed.Port(), "DB_USER="+parsed.User.Username(), "DB_NAME="+strings.TrimPrefix(parsed.Path, "/"), "DB_PASSWORD="+password, "DB_SSL_MODE=disable", "PGOPTIONS=-c search_path="+schema+",public", "PGAPPNAME=maintenance_"+schema, "HTTP_PORT="+strconv.Itoa(port), "NESTING_CLEANUP_ENABLED="+strconv.FormatBool(enabled), "NESTING_EXPIRY_INTERVAL=1h", "NESTING_CLEANUP_INTERVAL=1h", "NESTING_CLEANUP_QUERY_TIMEOUT=20s")
		command.Stdout = &logs
		command.Stderr = &logs
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		finished := make(chan struct{})
		go func() { done <- command.Wait(); close(finished) }()
		var once sync.Once
		stop := func(signal os.Signal) { once.Do(func() { _ = command.Process.Signal(signal) }) }
		t.Cleanup(func() {
			stop(syscall.SIGTERM)
			select {
			case <-finished:
			case <-time.After(3 * time.Second):
				_ = command.Process.Kill()
				<-finished
			}
			t.Logf("production API exited; log bytes=%d", logs.Len())
		})
		return done, stop
	}
	port := func() int {
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		p := l.Addr().(*net.TCPAddr).Port
		_ = l.Close()
		return p
	}
	health := func(p int) {
		client := http.Client{Timeout: 200 * time.Millisecond}
		processEventually(t, func() bool {
			r, e := client.Get("http://127.0.0.1:" + strconv.Itoa(p) + "/health")
			if e != nil {
				return false
			}
			_ = r.Body.Close()
			return r.StatusCode == 200
		})
	}
	wait := func(done <-chan error) {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal("production shutdown", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("production worker failed to stop")
		}
	}
	r := postgres.NewNestingOperationRepository(f.scoped)
	t.Run("enabled-no-client", func(t *testing.T) {
		key, _ := reserveMaintenance(t, f, r, time.Now().Add(-time.Hour), false)
		old, token := reserveMaintenance(t, f, r, time.Now().Add(time.Hour), false)
		if err := r.Finish(t.Context(), 1, old, token, uc.OperationStatus{Status: "failed", Failure: &uc.OperationFailure{Code: apperror.AppCodeInternal, Message: "safe"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec("UPDATE nesting_operations SET finished_at=clock_timestamp()-interval '31 days' WHERE operation_key=$1", old); err != nil {
			t.Fatal(err)
		}
		p := port()
		done, stop := start(t, p, true)
		health(p)
		processEventually(t, func() bool {
			var n int
			requireProcessGet(t, f.db, &n, "SELECT count(*) FROM nesting_operations WHERE (operation_key=$1 AND state='failed' AND finished_at IS NOT NULL) OR (operation_key=$2 AND result_purged_at IS NOT NULL)", key, old)
			return n == 2
		})
		stop(syscall.SIGTERM)
		wait(done)
		assertMaintenanceLinks(t, f)
	})
	t.Run("cancel-blocked-sql", func(t *testing.T) {
		key, _ := reserveMaintenance(t, f, r, time.Now().Add(-time.Hour), false)
		tx, err := f.db.BeginTxx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		if _, err = tx.Exec("LOCK TABLE nesting_runs IN ACCESS EXCLUSIVE MODE"); err != nil {
			t.Fatal(err)
		}
		p := port()
		done, stop := start(t, p, true)
		health(p)
		processEventually(t, func() bool {
			var blocked bool
			requireProcessGet(t, f.db, &blocked, "SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE application_name=$1 AND wait_event_type='Lock')", "maintenance_"+schema)
			return blocked
		})
		began := time.Now()
		stop(syscall.SIGTERM)
		wait(done)
		t.Logf("SHUTDOWN blocked_SQL_cancel=%s", time.Since(began))
		if err = tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		var running bool
		requireProcessGet(t, f.db, &running, "SELECT state='running' AND finished_at IS NULL FROM nesting_operations WHERE operation_key=$1", key)
		if !running {
			t.Fatal("cancelled statement partially committed")
		}
	})
	t.Run("disabled-sigint", func(t *testing.T) {
		p := port()
		done, stop := start(t, p, false)
		health(p)
		stop(os.Interrupt)
		wait(done)
		var n int
		requireProcessGet(t, f.db, &n, "SELECT count(*) FROM nesting_operations WHERE state='running'")
		if n != 1 {
			t.Fatal("disabled worker executed SQL")
		}
	})
	t.Run("listen-error-stops-worker", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = listener.Close() }()
		done, _ := start(t, listener.Addr().(*net.TCPAddr).Port, true)
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("HTTP startup failure must exit nonzero")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("worker leaked on HTTP startup error")
		}
	})
	var active int
	requireProcessGet(t, f.db, &active, "SELECT count(*) FROM pg_stat_activity WHERE application_name=$1", "maintenance_"+schema)
	if active != 0 {
		t.Fatal("API pool leaked", active)
	}
}
