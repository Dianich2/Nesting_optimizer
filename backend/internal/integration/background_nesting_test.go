package integration

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"server_nesting_optimizer/internal/repository/postgres"
	usecase "server_nesting_optimizer/internal/usecase/nesting"
	"server_nesting_optimizer/pkg/apperror"
)

func waitJob(t *testing.T, f nestingFixture, key uuid.UUID, surfaceID int64, status string) usecase.OperationStatus {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for {
		current, err := f.uc.GetOperation(ctx, 1, 1, surfaceID, key.String())
		if err != nil {
			t.Fatalf("get job: %v", err)
		}
		if current.Status == status {
			return current
		}
		select {
		case <-ctx.Done():
			t.Fatalf("job status %s, expected %s, failure=%+v", current.Status, status, current.Failure)
		case <-time.After(30 * time.Millisecond):
		}
	}
}

func expectAccepted(t *testing.T, f nestingFixture, input usecase.RunNestingInput, key uuid.UUID) {
	t.Helper()
	status, err := f.uc.Submit(context.Background(), input, key.String())
	if err != nil || status.Status != "queued" || status.Key != key || status.AcceptedAt == nil {
		t.Fatalf("admission status=%+v err=%v", status, err)
	}
}

func TestBackgroundNestingQueueLifecycle(t *testing.T) {
	f := newNestingFixture(t)
	repo := postgres.NewNestingOperationRepository(f.scoped)
	q := f.uc.EnableBackground(repo, 1, 1, nil)
	t.Cleanup(q.Stop)
	ctx := context.Background()
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	expectAccepted(t, f, f.input, a)
	other := f.input
	other.ProjectSurfaceID = 2
	expectAccepted(t, f, other, b)

	if _, err := f.db.Exec(`INSERT INTO project_surfaces(id,project_id,name,geometry)
	    SELECT 3,project_id,'S3',geometry FROM project_surfaces WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	third := other
	third.ProjectSurfaceID = 3
	_, err := f.uc.Submit(ctx, third, c.String())
	expectCode(t, err, apperror.AppCodeOverloaded)
	_, err = f.uc.Submit(ctx, f.input, c.String())
	expectCode(t, err, apperror.AppCodeConflict)
	mismatch := f.input
	mismatch.KeepExisting = true
	_, err = f.uc.Submit(ctx, mismatch, a.String())
	expectCode(t, err, apperror.AppCodeConflict)
	_, err = f.uc.ActiveOperation(ctx, 2, 1, 1)
	expectCode(t, err, apperror.AppCodeNotFound)
	if cancelled, err := f.uc.CancelOperation(ctx, 1, 1, 2, b.String()); err != nil || !cancelled {
		t.Fatalf("cancel queued: %v / %v", cancelled, err)
	}
	cancelled := waitJob(t, f, b, 2, "failed")
	if cancelled.Phase != "cancelled" || cancelled.ComputationStartedAt != nil {
		t.Fatalf("bad queued cancellation: %+v", cancelled)
	}
	expectAccepted(t, f, third, c)
	q.Start()
	awaitStart(t, f.gate)

	active, err := f.uc.ActiveOperation(ctx, 1, 1, 1)
	if err != nil || active.Key != a || active.Status != "running" || active.ComputationStartedAt == nil {
		t.Fatalf("active job: %+v / %v", active, err)
	}
	var duplicates sync.WaitGroup
	for range 12 {
		duplicates.Go(func() {
			status, err := f.uc.Submit(ctx, f.input, a.String())
			if err != nil || status.Key != a || status.Status != "running" {
				t.Errorf("duplicate: %+v / %v", status, err)
			}
		})
	}
	duplicates.Wait()
	if _, err = f.db.Exec("UPDATE project_surfaces SET geometry=ST_Scale(geometry,1.1,1) WHERE id=3"); err != nil {
		t.Fatal(err)
	}
	close(f.gate.release)
	completed := waitJob(t, f, a, 1, "completed")
	if completed.Phase != "completed" || completed.Result == nil || completed.Result.Quality == nil || len(completed.Result.Placements) != 1 {
		t.Fatalf("completed job: %+v", completed)
	}
	stale := waitJob(t, f, c, 3, "failed")
	if stale.Failure == nil || stale.Failure.Code != apperror.AppCodeStale || f.gate.calls.Load() != 1 {
		t.Fatalf("queued stale snapshot executed: %+v, calls=%d", stale, f.gate.calls.Load())
	}
	if ok, err := f.uc.CancelOperation(ctx, 1, 1, 1, a.String()); err != nil || ok {
		t.Fatalf("completed cancel: %v %v", ok, err)
	}
	f.counts(t, 1, 3)
	f.historyStatuses(t, "completed", "cancelled", "failed")
}

type backgroundFinishGate struct {
	usecase.OperationRepository
	scoped  *postgres.ScopedDB
	staged  chan []int64
	release chan struct{}
}

func (g backgroundFinishGate) Finish(ctx context.Context, surfaceID int64, key, token uuid.UUID, status usecase.OperationStatus) error {
	if status.Status == "completed" {
		var ids []int64
		if err := g.scoped.SelectContext(ctx, &ids, "SELECT id FROM placements WHERE project_surface_id=$1 ORDER BY id", surfaceID); err != nil {
			return err
		}
		g.staged <- ids
		select {
		case <-g.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return g.OperationRepository.Finish(ctx, surfaceID, key, token, status)
}

func TestBackgroundNestingCancelBeforeCommitRollsBackReplacement(t *testing.T) {
	f := newNestingFixture(t)
	var originalID int64
	err := f.db.Get(&originalID, `INSERT INTO placements (project_surface_id, project_pattern_id, x, y, rotation)
		VALUES (1, 1, 65, 65, 0) RETURNING id`)
	if err != nil {
		t.Fatal(err)
	}
	const snapshot = "SELECT to_jsonb(p)::text FROM placements p WHERE project_surface_id=1"
	var before string
	if err := f.db.Get(&before, snapshot); err != nil {
		t.Fatal(err)
	}
	repo := postgres.NewNestingOperationRepository(f.scoped)
	gate := backgroundFinishGate{repo, f.scoped, make(chan []int64, 1), make(chan struct{})}
	f.uc.Operations = gate
	queue := f.uc.EnableBackground(repo, 1, 0, nil)
	t.Cleanup(queue.Stop)
	release := sync.OnceFunc(func() { close(gate.release) })
	defer release()

	key := uuid.New()
	expectAccepted(t, f, f.input, key)
	queue.Start()
	awaitStart(t, f.gate)
	close(f.gate.release)
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	select {
	case ids := <-gate.staged:
		if len(ids) != 1 || ids[0] == originalID {
			t.Fatalf("replacement was not staged: original=%d, staged=%v", originalID, ids)
		}
	case <-ctx.Done():
		t.Fatal("worker did not reach transaction finalization")
	}
	var visible string
	if err := f.db.GetContext(ctx, &visible, snapshot); err != nil || visible != before {
		t.Fatalf("uncommitted replacement became visible: %v", err)
	}
	if ok, err := f.uc.CancelOperation(ctx, 1, 1, 1, key.String()); err != nil || !ok {
		t.Fatalf("late cancellation: %v / %v", ok, err)
	}
	release()

	outcome := waitJob(t, f, key, 1, "failed")
	if outcome.Phase != "cancelled" || outcome.Result != nil || outcome.Failure == nil || outcome.Failure.Code != apperror.AppCodeCancelled {
		t.Fatalf("unexpected result after cancellation: %+v", outcome)
	}
	if err := f.db.Get(&visible, snapshot); err != nil || visible != before {
		t.Fatalf("previous placement was changed: %v", err)
	}
	f.counts(t, 1, 1)
	f.historyStatuses(t, "cancelled")
}

func TestBackgroundNestingOrphanAndShutdown(t *testing.T) {
	f := newNestingFixture(t)
	repo := postgres.NewNestingOperationRepository(f.scoped)
	q := f.uc.EnableBackground(repo, 1, 1, nil)
	t.Cleanup(q.Stop)
	ctx := context.Background()
	orphan, run, queued := uuid.New(), uuid.New(), uuid.New()
	expectAccepted(t, f, f.input, orphan)
	claim, err := repo.Claim(ctx, uuid.New(), time.Second, 1)
	if err != nil || claim == nil {
		t.Fatalf("claim orphan: %+v %v", claim, err)
	}
	if _, err = f.db.Exec("UPDATE nesting_operations SET lease_expires_at=clock_timestamp()-interval '1 second' WHERE operation_key=$1", orphan); err != nil {
		t.Fatal(err)
	}
	lost := waitJob(t, f, orphan, 1, "failed")
	if lost.Failure == nil || lost.Failure.Code != apperror.AppCodeInterrupted || lost.Phase != "failed" {
		t.Fatalf("orphan outcome: %+v", lost)
	}
	if renewed, err := repo.Renew(ctx, 1, orphan, claim.Token, time.Hour); err != nil || renewed {
		t.Fatalf("orphan renewed: %v %v", renewed, err)
	}
	if err := repo.Finish(ctx, 1, orphan, claim.Token, usecase.OperationStatus{Status: "completed"}); err == nil {
		t.Fatal("fenced worker finalized an orphan")
	}

	expectAccepted(t, f, f.input, run)
	second := f.input
	second.ProjectSurfaceID = 2
	expectAccepted(t, f, second, queued)
	q.Start()
	awaitStart(t, f.gate)
	q.Stop()
	stopped := waitJob(t, f, run, 1, "failed")
	if stopped.Failure == nil || stopped.Failure.Code != apperror.AppCodeInterrupted {
		t.Fatalf("shutdown status: %+v", stopped)
	}
	waitJob(t, f, queued, 2, "queued")
	close(f.gate.release)
	restarted := f.uc.EnableBackground(repo, 1, 1, nil)
	t.Cleanup(restarted.Stop)
	restarted.Start()
	waitJob(t, f, queued, 2, "completed")
	f.counts(t, 1, 3)
}

func TestBackgroundNestingPastFormerDeadline(t *testing.T) {
	if os.Getenv("NESTING_TEST_LONG_BACKGROUND") != "1" {
		t.Skip("explicit real 131-second isolated lease check")
	}
	f := newNestingFixture(t)
	repo := postgres.NewNestingOperationRepository(f.scoped)
	q := f.uc.EnableBackground(repo, 1, 0, nil)
	t.Cleanup(q.Stop)
	key := uuid.New()
	expectAccepted(t, f, f.input, key)
	q.Start()
	awaitStart(t, f.gate)
	var original time.Time
	if err := f.db.Get(&original, "SELECT lease_expires_at FROM nesting_operations WHERE operation_key=$1", key); err != nil {
		t.Fatal(err)
	}
	// Age lifecycle timestamps without changing wall time or the lease clock.
	if _, err := f.db.Exec(`UPDATE nesting_runs SET started_at=started_at-interval '4 hours',
	    computation_started_at=computation_started_at-interval '4 hours' WHERE operation_key=$1`, key); err != nil {
		t.Fatal(err)
	}
	time.Sleep(131 * time.Second)
	active := waitJob(t, f, key, 1, "running")
	var renewed time.Time
	if err := f.db.Get(&renewed, "SELECT lease_expires_at FROM nesting_operations WHERE operation_key=$1", key); err != nil {
		t.Fatal(err)
	}
	if active.AcceptedAt == nil || time.Since(*active.AcceptedAt) < 4*time.Hour || renewed.Sub(original) < 125*time.Second {
		t.Fatalf("lease did not renew across the old deadline: %v to %v", original, renewed)
	}
	close(f.gate.release)
	result := waitJob(t, f, key, 1, "completed")
	if result.Result == nil || result.Result.ComputationMS < 130_000 {
		t.Fatalf("job did not compute past the old wall deadline: %+v", result)
	}
	f.counts(t, 1, 1)
}
