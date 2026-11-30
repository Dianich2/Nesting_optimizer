package integration

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"server_nesting_optimizer/internal/repository/postgres"
	usecase "server_nesting_optimizer/internal/usecase/nesting"
	"server_nesting_optimizer/pkg/apperror"
)

func TestHistoryLifecycleRegisteredBeforeCompute(t *testing.T) {
	f := newNestingFixture(t)
	key := uuid.NewString()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := f.uc.ExecuteWithKey(ctx, f.input, key); done <- err }()
	awaitStart(t, f.gate)
	rows, _, err := f.uc.ListHistory(ctx, 1, 1, 1, 1, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("read running history: %v %v", rows, err)
	}
	run := rows[0]
	if run.Status != "running" || run.OperationKey == nil || run.OperationKey.String() != key || run.StartedAt == nil || run.FinishedAt != nil || run.RequestedCount != 1 || run.PlacedCount != nil || run.SurfaceArea != nil || run.PlacedArea != nil || run.Utilization != nil || run.Duration != nil || run.ErrorCode != nil || run.ErrorMessage != nil {
		t.Fatalf("invalid running history: %+v", run)
	}
	id := run.ID
	close(f.gate.release)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	rows, _, err = f.uc.ListHistory(ctx, 1, 1, 1, 1, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("read completed history: %v %v", rows, err)
	}
	run = rows[0]
	if run.ID != id || run.Status != "completed" || run.FinishedAt == nil || run.StartedAt == nil || run.FinishedAt.Before(*run.StartedAt) || run.PlacedCount == nil || *run.PlacedCount != 1 || run.SurfaceArea == nil || run.PlacedArea == nil || run.Utilization == nil || run.Duration == nil || run.ErrorCode != nil || run.ErrorMessage != nil {
		t.Fatalf("invalid completed history: %+v", run)
	}
	if _, err = f.uc.ExecuteWithKey(ctx, f.input, key); err != nil {
		t.Fatal(err)
	}
	f.counts(t, 1, 1)
	if f.gate.calls.Load() != 1 {
		t.Fatal("replay recomputed")
	}
}

func TestHistoryLifecycleCancellation(t *testing.T) {
	f := newNestingFixture(t)
	key := uuid.NewString()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := f.uc.ExecuteWithKey(ctx, f.input, key); done <- err }()
	awaitStart(t, f.gate)
	if ok, err := f.uc.CancelOperation(ctx, 1, 1, 1, key); err != nil || !ok {
		t.Fatalf("cancel: %v %v", ok, err)
	}
	expectCode(t, <-done, apperror.AppCodeCancelled)
	rows, _, err := f.uc.ListHistory(ctx, 1, 1, 1, 1, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("read cancelled history: %v %v", rows, err)
	}
	run := rows[0]
	if run.Status != "cancelled" || run.FinishedAt == nil || run.ErrorCode == nil || *run.ErrorCode != string(apperror.AppCodeCancelled) || run.PlacedCount != nil || run.SurfaceArea != nil || run.PlacedArea != nil || run.Utilization != nil || run.Duration != nil {
		t.Fatalf("invalid cancelled history: %+v", run)
	}
	if _, err = f.uc.ExecuteWithKey(ctx, f.input, key); err == nil {
		t.Fatal("cancelled operation replay succeeded")
	}
	f.counts(t, 0, 1)
	if f.gate.calls.Load() != 1 {
		t.Fatal("cancelled operation recomputed")
	}
}

func TestHistoryLifecycleExpiresOnHistoryRead(t *testing.T) {
	f := newNestingFixture(t)
	ctx := t.Context()
	repo := postgres.NewNestingOperationRepository(f.scoped)
	reserve := func(input usecase.RunNestingInput, expiry time.Time) uuid.UUID {
		t.Helper()
		key := uuid.New()
		hash, err := usecase.Fingerprint(input)
		if err != nil {
			t.Fatal(err)
		}
		owned, err := repo.Reserve(ctx, input.ProjectSurfaceID, key, hash[:], uuid.New(), expiry, input)
		if err != nil || !owned {
			t.Fatalf("reserve: %v %v", owned, err)
		}
		return key
	}
	expired := reserve(f.input, time.Now().Add(-time.Second))
	active := reserve(f.input, time.Now().Add(time.Minute))
	other := f.input
	other.ProjectSurfaceID = 2
	otherKey := reserve(other, time.Now().Add(-time.Second))
	// A repository call without ownership cannot finalize another user's history.
	if _, err := postgres.NewNestingRunRepository(f.scoped).List(ctx, 2, 1, 1, 10, 0); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := f.db.Get(&state, "SELECT state FROM nesting_operations WHERE operation_key=$1", expired); err != nil || state != "running" {
		t.Fatalf("unauthorized history read changed state: %q %v", state, err)
	}
	rows, _, err := f.uc.ListHistory(ctx, 1, 1, 1, 1, 10)
	if err != nil || len(rows) != 2 {
		t.Fatalf("history: %v %v", rows, err)
	}
	for _, run := range rows {
		if run.OperationKey == nil {
			t.Fatal("missing key")
		}
		switch *run.OperationKey {
		case expired:
			if run.Status != "timeout" || run.ErrorCode == nil || *run.ErrorCode != string(apperror.AppCodeTimeout) || run.FinishedAt == nil || run.PlacedCount != nil || run.Duration != nil {
				t.Fatalf("expired history: %+v", run)
			}
		case active:
			if run.Status != "running" || run.FinishedAt != nil {
				t.Fatalf("active history changed: %+v", run)
			}
		default:
			t.Fatalf("unexpected history: %+v", run)
		}
	}
	if err := f.db.Get(&state, "SELECT state FROM nesting_operations WHERE operation_key=$1", otherKey); err != nil || state != "running" {
		t.Fatalf("unrelated surface changed: %q %v", state, err)
	}
	status, err := f.uc.GetOperation(ctx, 1, 1, 1, expired.String())
	if err != nil || status.Status != "failed" || status.Failure == nil || status.Failure.Code != apperror.AppCodeTimeout {
		t.Fatalf("technical state: %+v %v", status, err)
	}
	if _, err = f.uc.ExecuteWithKey(ctx, f.input, expired.String()); err == nil {
		t.Fatal("expired key replay succeeded")
	}
	if f.gate.calls.Load() != 0 {
		t.Fatal("expired key recomputed")
	}
}

func TestHistoryLifecycleWithoutClientKey(t *testing.T) {
	f := newNestingFixture(t)
	close(f.gate.release)
	if _, err := f.uc.Execute(t.Context(), f.input); err != nil {
		t.Fatal(err)
	}
	rows, _, err := f.uc.ListHistory(t.Context(), 1, 1, 1, 1, 10)
	if err != nil || len(rows) != 1 || rows[0].Status != "completed" || rows[0].OperationKey == nil {
		t.Fatalf("history without client key: %+v %v", rows, err)
	}
	f.counts(t, 1, 1)
}
