package integration

import (
	"context"
	"errors"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	opt "server_nesting_optimizer/internal/nesting"
	"server_nesting_optimizer/internal/repository/postgres"
	uc "server_nesting_optimizer/internal/usecase/nesting"
	"server_nesting_optimizer/pkg/apperror"
)

func assertHistoryAgreement(t *testing.T, f nestingFixture) {
	t.Helper()
	var mismatches int
	requireProcessGet(t, f.db, &mismatches, `SELECT count(*) FROM nesting_runs r JOIN nesting_operations o USING(project_surface_id,operation_key)
 WHERE (r.status='running')<>(o.state='running') OR (r.status='completed')<>(o.state='completed')
 OR (o.state='failed' AND o.result_purged_at IS NULL AND r.status<>CASE o.response->'Failure'->>'Code' WHEN 'nesting_timeout' THEN 'timeout' WHEN 'nesting_cancelled' THEN 'cancelled' ELSE 'failed' END)
 OR (r.status<>'completed' AND (r.placed_count IS NOT NULL OR r.duration_ms IS NOT NULL OR r.utilization IS NOT NULL))`)
	if mismatches != 0 {
		t.Fatalf("history/operation mismatches=%d", mismatches)
	}
	requireProcessGet(t, f.db, &mismatches, `SELECT count(*) FROM (SELECT project_surface_id,operation_key FROM nesting_runs WHERE operation_key IS NOT NULL GROUP BY 1,2 HAVING count(*)>1) x`)
	if mismatches != 0 {
		t.Fatal("duplicate operation history")
	}
}

type historyFault struct{ panic bool }

func (f historyFault) Optimize(context.Context, opt.Problem) (opt.Result, error) {
	if f.panic {
		panic("private SQL secret")
	}
	return opt.Result{}, errors.New("private SQL secret")
}
func TestHistoryAdditionalFailures(t *testing.T) {
	for _, panics := range []bool{false, true} {
		t.Run(map[bool]string{false: "error", true: "panic"}[panics], func(t *testing.T) {
			f := newNestingFixture(t)
			run := newFixtureUseCase(t, f.scoped, historyFault{panics})
			_, e := run.Execute(t.Context(), f.input)
			expectCode(t, e, apperror.AppCodeInternal)
			var status, message string
			requireProcessGet(t, f.db, &status, "SELECT status FROM nesting_runs")
			requireProcessGet(t, f.db, &message, "SELECT error_message FROM nesting_runs")
			if status != "failed" || message != "nesting execution failed" {
				t.Fatalf("unsafe failure: %s %s", status, message)
			}
			assertHistoryAgreement(t, f)
			f.counts(t, 0, 1)
		})
	}
}
func TestHistoryConcurrentFinalizers(t *testing.T) {
	f := newNestingFixture(t)
	// Two independent connection pools, like two API instances, share only SQL.
	var schema string
	requireProcessGet(t, f.db, &schema, "SELECT current_schema()")
	// Reuse the fixture connection's explicit configuration through the test DSN.
	dsn := historyTestDSN(schema)
	second, e := sqlx.Connect("postgres", dsn)
	if e != nil {
		t.Fatal("second pool unavailable")
	}
	defer func() { _ = second.Close() }()
	repositories := []*postgres.NestingOperationRepository{postgres.NewNestingOperationRepository(f.scoped), postgres.NewNestingOperationRepository(&postgres.ScopedDB{DB: second})}
	hash, e := uc.Fingerprint(f.input)
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 30; i++ {
		key, token := uuid.New(), uuid.New()
		owned, e := repositories[0].Reserve(t.Context(), 1, key, hash[:], token, time.Now().Add(-time.Second), f.input)
		if e != nil || !owned {
			t.Fatal("reserve failed", e)
		}
		var wg sync.WaitGroup
		for j := 0; j < 8; j++ {
			wg.Add(1)
			go func(j int) {
				defer wg.Done()
				r := repositories[j%2]
				switch j % 4 {
				case 0:
					_, _, err := r.Find(t.Context(), 1, key)
					if err != nil {
						t.Error(err)
					}
				case 1:
					_, err := r.Cancel(t.Context(), 1, key)
					if err != nil {
						t.Error(err)
					}
				case 2:
					if err := r.FinalizeExpiredForSurface(t.Context(), 1, 1, 1); err != nil {
						t.Error(err)
					}
				case 3:
					_ = r.Finish(t.Context(), 1, key, token, uc.OperationStatus{Status: "failed", Failure: &uc.OperationFailure{Code: apperror.AppCodeCancelled, Message: "nesting was cancelled"}})
				}
			}(j)
		}
		wg.Wait()
		var status string
		requireProcessGet(t, f.db, &status, "SELECT status FROM nesting_runs WHERE operation_key=$1", key)
		if status != "timeout" {
			t.Fatalf("expired lease classified as %s", status)
		}
	}
	assertHistoryAgreement(t, f)
	f.counts(t, 0, 30)
}

func historyTestDSN(schema string) string {
	p, e := url.Parse(os.Getenv("NESTING_TEST_DSN"))
	if e != nil {
		panic("invalid test DSN")
	}
	q := p.Query()
	q.Set("search_path", schema+",public")
	p.RawQuery = q.Encode()
	return p.String()
}

// Delete immediately after the ownership check and before the real SQL INSERT.
// This deterministic interleaving used to leak an FK failure as HTTP 500.
type historyDeletionBeforeRegistration struct {
	uc.OperationRepository
	db *postgres.ScopedDB
}

func (r historyDeletionBeforeRegistration) Reserve(ctx context.Context, surfaceID int64, key uuid.UUID, hash []byte, token uuid.UUID, expires time.Time, inputs ...uc.RunNestingInput) (bool, error) {
	if err := r.db.WithinProject(ctx, 1, 1, func(tx context.Context) error {
		_, err := r.db.ExecContext(tx, "DELETE FROM projects WHERE id=1")
		return err
	}); err != nil {
		return false, err
	}
	return r.OperationRepository.Reserve(ctx, surfaceID, key, hash, token, expires, inputs...)
}

func TestHistoryDeletedProjectBeforeRegistration(t *testing.T) {
	f := newNestingFixture(t)
	run := newFixtureUseCase(t, f.scoped, historyFault{})
	run.Operations = historyDeletionBeforeRegistration{run.Operations, f.scoped}
	_, err := run.Execute(t.Context(), f.input)
	expectCode(t, err, apperror.AppCodeNotFound)
	f.counts(t, 0, 0)
}

func TestHistoryDeletedProjectDuringComputation(t *testing.T) {
	f := newNestingFixture(t)
	optimizer := waitingLayoutOptimizer{started: make(chan struct{}, 1)}
	run := newFixtureUseCase(t, f.scoped, optimizer)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := run.Execute(ctx, f.input)
		done <- err
	}()
	select {
	case <-optimizer.started:
	case <-ctx.Done():
		t.Fatal("optimizer did not start")
	}
	if err := f.scoped.WithinProject(ctx, 1, 1, func(tx context.Context) error {
		_, err := f.scoped.ExecContext(tx, "DELETE FROM projects WHERE id=1")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		expectCode(t, err, apperror.AppCodeNotFound)
	case <-ctx.Done():
		t.Fatal("deleted operation did not stop")
	}
	f.counts(t, 0, 0)
}
