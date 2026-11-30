package integration

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"server_nesting_optimizer/internal/repository/postgres"
	httperror "server_nesting_optimizer/internal/transport/http/errors"
	"server_nesting_optimizer/internal/transport/http/handler"
	"server_nesting_optimizer/internal/transport/http/middleware"
)

func TestMaintenanceConcurrentHTTPReplay(t *testing.T) {
	f := newNestingFixture(t)
	f.db.SetMaxOpenConns(8)
	f.db.SetMaxIdleConns(4)
	close(f.gate.release)
	key := uuid.NewString()
	if _, err := f.uc.ExecuteWithKey(t.Context(), f.input, key); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE nesting_operations SET finished_at=clock_timestamp()-interval '31 days'"); err != nil {
		t.Fatal(err)
	}
	app := fiber.New(fiber.Config{ErrorHandler: httperror.Handle})
	app.Use(func(c fiber.Ctx) error {
		owner := int64(1)
		if c.Get("X-Test-Owner") == "other" {
			owner = 2
		}
		c.Locals(middleware.UserIDLocalKey, owner)
		return c.Next()
	})
	h := handler.NewNestingHandler(f.uc)
	base := "/projects/1/surfaces/1/nesting"
	app.Post("/projects/:project_id/surfaces/:project_surface_id/nesting", h.Run)
	app.Get("/projects/:project_id/surfaces/:project_surface_id/nesting/operations/:operation_key", h.GetOperation)
	app.Delete("/projects/:project_id/surfaces/:project_surface_id/nesting/operations/:operation_key", h.Cancel)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = app.Listener(listener, fiber.ListenConfig{DisableStartupMessage: true})
	}()
	t.Cleanup(func() { _ = app.Shutdown(); <-stopped })
	transport := &http.Transport{MaxIdleConns: 128, MaxIdleConnsPerHost: 128}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	input := `{"algorithm":"baseline","patterns":[{"project_pattern_id":1,"quantity":1}],"allowed_rotations":[0],"keep_existing":false}`
	r := postgres.NewNestingOperationRepository(f.scoped)
	var wg sync.WaitGroup
	var success, gone atomic.Int32
	start := make(chan struct{})
	began := time.Now()
	wg.Go(func() {
		<-start
		if _, err := r.CompactBatch(t.Context(), 1, 720*time.Hour); err != nil {
			t.Error(err)
		}
	})
	const requests = 120
	for i := range requests {
		wg.Go(func() {
			<-start
			method, path, body := "GET", base+"/operations/"+key, ""
			other := false
			conflict := false
			switch i % 5 {
			case 0:
				method, path, body = "POST", base, input
			case 1:
				method = "DELETE"
			case 2:
				other = true
			case 3:
				method, path, body = "POST", base, strings.Replace(input, "\"quantity\":1", "\"quantity\":2", 1)
				conflict = true
			}
			req, err := http.NewRequestWithContext(t.Context(), method, "http://"+listener.Addr().String()+path, strings.NewReader(body))
			if err != nil {
				t.Error(err)
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", key)
			if other {
				req.Header.Set("X-Test-Owner", "other")
			}
			response, err := client.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = response.Body.Close() }()
			status := response.StatusCode
			if other {
				if status != 404 {
					t.Error("ownership leak", status)
				}
				return
			}
			if conflict {
				if status != 409 {
					t.Error("hash must win over purge", status)
				}
				return
			}
			if method == "DELETE" {
				if status != 404 {
					t.Error("terminal delete", status)
				}
				return
			}
			var data map[string]any
			if err = json.NewDecoder(response.Body).Decode(&data); err != nil {
				t.Error(err)
				return
			}
			switch status {
			case 200:
				success.Add(1)
				if method == "POST" {
					if _, ok := data["metrics"]; !ok {
						t.Error("partial success", data)
					}
				} else if data["status"] != "completed" || data["result"] == nil {
					t.Error("partial status", data)
				}
			case 410:
				gone.Add(1)
				e, ok := data["error"].(map[string]any)
				if !ok || e["code"] != "nesting_result_expired" {
					t.Error("expired mapping", data)
				}
			default:
				t.Error("unexpected replay status", status, fmt.Sprint(data))
			}
		})
	}
	close(start)
	wg.Wait()
	if f.gate.calls.Load() != 1 {
		t.Fatal("replay recomputed")
	}
	f.counts(t, 1, 1)
	assertMaintenanceLinks(t, f)
	t.Logf("HTTP_COMPACTION requests=%d success=%d expired=%d elapsed=%s Optimize=1", requests, success.Load(), gone.Load(), time.Since(began))
}
