package integration

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"server_nesting_optimizer/internal/maintenance"
	"server_nesting_optimizer/internal/repository/postgres"
	uc "server_nesting_optimizer/internal/usecase/nesting"
	"server_nesting_optimizer/pkg/apperror"
)

func reserveMaintenance(t *testing.T, f nestingFixture, r *postgres.NestingOperationRepository, expiry time.Time, legacy bool) (uuid.UUID, uuid.UUID) {
	t.Helper()
	key, token := uuid.New(), uuid.New()
	hash, e := uc.Fingerprint(f.input)
	if e != nil {
		t.Fatal(e)
	}
	var owned bool
	if legacy {
		owned, e = r.Reserve(t.Context(), 1, key, hash[:], token, expiry)
	} else {
		owned, e = r.Reserve(t.Context(), 1, key, hash[:], token, expiry, f.input)
	}
	if e != nil || !owned {
		t.Fatal("reserve", e)
	}
	return key, token
}
func assertMaintenanceLinks(t *testing.T, f nestingFixture, legacy ...uuid.UUID) {
	t.Helper()
	assertHistoryAgreement(t, f)
	var legacyKeys = make([]string, len(legacy))
	for i, key := range legacy {
		legacyKeys[i] = key.String()
	}
	var missing int
	requireProcessGet(t, f.db, &missing, `SELECT count(*) FROM nesting_operations o FULL JOIN nesting_runs r USING(project_surface_id,operation_key)
 WHERE (o.operation_key IS NULL AND r.operation_key IS NOT NULL) OR
 (r.operation_key IS NULL AND o.operation_key IS NOT NULL AND NOT(o.operation_key=ANY($1::uuid[])))`, pq.Array(legacyKeys))
	if missing != 0 {
		t.Fatal("missing new operation/history", missing)
	}
}
func TestMaintenanceBackgroundExpiry(t *testing.T) {
	f := newNestingFixture(t)
	r := postgres.NewNestingOperationRepository(f.scoped)
	key, _ := reserveMaintenance(t, f, r, time.Now().Add(-time.Hour), false)
	if _, err := r.Cancel(t.Context(), 1, key); err != nil {
		t.Fatal(err)
	}
	// Model cancellation recorded before lease elapsed; timeout must still win.
	if _, err := f.db.Exec("UPDATE nesting_operations SET cancel_requested=true WHERE operation_key=$1", key); err != nil {
		t.Fatal(err)
	}
	legacy, _ := reserveMaintenance(t, f, r, time.Now().Add(-time.Hour), true)
	if _, err := f.db.Exec(`UPDATE nesting_operations SET response=response||'{"LegacyFixture":true}' WHERE operation_key=$1`, legacy); err != nil {
		t.Fatal(err)
	}
	active, _ := reserveMaintenance(t, f, r, time.Now().Add(time.Hour), false)
	// A malformed legacy NULL lease is deliberately left alone, matching API semantics.
	nullLease, _ := reserveMaintenance(t, f, r, time.Now().Add(time.Hour), true)
	if _, err := f.db.Exec(`UPDATE nesting_operations SET lease_expires_at=NULL,response=response||'{"LegacyFixture":true}' WHERE operation_key=$1`, nullLease); err != nil {
		t.Fatal(err)
	}
	w := maintenance.New(r, maintenance.Options{Enabled: true, ExpiryInterval: time.Hour, CleanupInterval: time.Hour, Retention: 720 * time.Hour, BatchSize: 1, QueryTimeout: time.Second}, nil, nil)
	w.Start()
	defer w.Stop()
	processEventually(t, func() bool {
		var n int
		requireProcessGet(t, f.db, &n, "SELECT count(*) FROM nesting_operations WHERE state='failed'")
		return n == 2
	})
	w.Stop()
	w.Stop()
	var bad int
	requireProcessGet(t, f.db, &bad, `SELECT count(*) FROM nesting_operations o JOIN nesting_runs r USING(project_surface_id,operation_key) WHERE o.operation_key=$1 AND (o.finished_at IS DISTINCT FROM r.finished_at OR r.status<>'timeout' OR r.placed_count IS NOT NULL)`, key)
	if bad != 0 {
		t.Fatal("incorrect timestamps/history")
	}
	for _, k := range []uuid.UUID{active, nullLease} {
		var state string
		requireProcessGet(t, f.db, &state, "SELECT state FROM nesting_operations WHERE operation_key=$1", k)
		if state != "running" {
			t.Fatal("active/null lease modified")
		}
	}
	f.counts(t, 0, 2)
	assertMaintenanceLinks(t, f, legacy, nullLease)
}
func TestMaintenanceCompactionReplay(t *testing.T) {
	f := newNestingFixture(t)
	close(f.gate.release)
	key := uuid.New()
	if _, err := f.uc.ExecuteWithKey(t.Context(), f.input, key.String()); err != nil {
		t.Fatal(err)
	}
	r := postgres.NewNestingOperationRepository(f.scoped)
	failed, token := reserveMaintenance(t, f, r, time.Now().Add(time.Hour), false)
	if err := r.Finish(t.Context(), 1, failed, token, uc.OperationStatus{Status: "failed", Failure: &uc.OperationFailure{Code: apperror.AppCodeCancelled, Message: "cancelled"}}); err != nil {
		t.Fatal(err)
	}
	young, token := reserveMaintenance(t, f, r, time.Now().Add(time.Hour), false)
	if err := r.Finish(t.Context(), 1, young, token, uc.OperationStatus{Status: "failed", Failure: &uc.OperationFailure{Code: apperror.AppCodeInternal, Message: "safe"}}); err != nil {
		t.Fatal(err)
	}
	legacy, token := reserveMaintenance(t, f, r, time.Now().Add(time.Hour), true)
	if err := r.Finish(t.Context(), 1, legacy, token, uc.OperationStatus{Status: "failed", Failure: &uc.OperationFailure{Code: apperror.AppCodeInternal, Message: "safe"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE nesting_operations SET finished_at=NULL,response=response||'{"LegacyFixture":true}' WHERE operation_key=$1`, legacy); err != nil {
		t.Fatal(err)
	}
	reserveMaintenance(t, f, r, time.Now().Add(time.Hour), false)
	if _, err := f.db.Exec(`UPDATE nesting_operations SET finished_at=clock_timestamp()-interval '31 days',response=jsonb_set(response,'{SyntheticPayload}',to_jsonb(repeat('X',131072))) WHERE operation_key IN($1,$2)`, key, failed); err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		var s string
		requireProcessGet(t, f.db, &s, `SELECT jsonb_build_object('history',(SELECT jsonb_agg(to_jsonb(r) ORDER BY id) FROM nesting_runs r),'placements',(SELECT jsonb_agg(to_jsonb(p) ORDER BY id) FROM placements p),'keys',(SELECT jsonb_agg(jsonb_build_array(project_surface_id,operation_key,encode(request_hash,'hex'),state,finished_at) ORDER BY operation_key) FROM nesting_operations))::text`)
		return s
	}
	before := snapshot()
	var beforeSize, afterSize int
	requireProcessGet(t, f.db, &beforeSize, "SELECT sum(octet_length(response::text)) FROM nesting_operations WHERE operation_key IN($1,$2)", key, failed)
	batchBegan := time.Now()
	n, err := r.CompactBatch(t.Context(), 1, 720*time.Hour)
	t.Logf("COMPACTION_BATCH rows=%d elapsed=%s", n, time.Since(batchBegan))
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	n, err = r.CompactBatch(t.Context(), 1, 720*time.Hour)
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	var purge string
	requireProcessGet(t, f.db, &purge, "SELECT string_agg(result_purged_at::text,',' ORDER BY operation_key) FROM nesting_operations WHERE result_purged_at IS NOT NULL")
	n, err = r.CompactBatch(t.Context(), 100, 720*time.Hour)
	if err != nil || n != 0 {
		t.Fatal(n, err)
	}
	var again string
	requireProcessGet(t, f.db, &again, "SELECT string_agg(result_purged_at::text,',' ORDER BY operation_key) FROM nesting_operations WHERE result_purged_at IS NOT NULL")
	if purge != again || snapshot() != before {
		t.Fatal("compaction changed persistent identity/history/placements")
	}
	requireProcessGet(t, f.db, &afterSize, "SELECT sum(octet_length(response::text)) FROM nesting_operations WHERE operation_key IN($1,$2)", key, failed)
	if afterSize >= beforeSize/100 {
		t.Fatal("payload not reduced")
	}
	t.Logf("PAYLOAD bytes_before=%d bytes_after=%d", beforeSize, afterSize)
	for _, k := range []uuid.UUID{key, failed} {
		_, err = f.uc.ExecuteWithKey(t.Context(), f.input, k.String())
		expectCode(t, err, apperror.AppCodeResultExpired)
		_, err = f.uc.GetOperation(t.Context(), 1, 1, 1, k.String())
		expectCode(t, err, apperror.AppCodeResultExpired)
		different := f.input
		different.KeepExisting = !different.KeepExisting
		_, err = f.uc.ExecuteWithKey(t.Context(), different, k.String())
		expectCode(t, err, apperror.AppCodeConflict)
		_, err = f.uc.GetOperation(t.Context(), 2, 1, 1, k.String())
		expectCode(t, err, apperror.AppCodeNotFound)
		ok, e := f.uc.CancelOperation(t.Context(), 1, 1, 1, k.String())
		if e != nil || ok {
			t.Fatal("terminal cancellation", ok, e)
		}
	}
	if f.gate.calls.Load() != 1 {
		t.Fatal("old UUID recomputed")
	}
	if _, err = f.uc.ExecuteWithKey(t.Context(), f.input, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	assertHistoryAgreement(t, f)
	if _, err = f.db.Exec("DELETE FROM projects WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	f.counts(t, 0, 0)
	var rows int
	requireProcessGet(t, f.db, &rows, "SELECT count(*) FROM nesting_operations")
	if rows != 0 {
		t.Fatal("cascade lost")
	}
}
func TestMaintenanceSkipLockedAndAtomicFaults(t *testing.T) {
	f := newNestingFixture(t)
	r := postgres.NewNestingOperationRepository(f.scoped)
	for range 3 {
		reserveMaintenance(t, f, r, time.Now().Add(-time.Hour), false)
	}
	tx, err := f.db.Beginx()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var locked uuid.UUID
	if err = tx.Get(&locked, "SELECT operation_key FROM nesting_operations ORDER BY lease_expires_at,project_surface_id,operation_key LIMIT 1 FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	n, err := r.ExpireBatch(ctx, 1)
	if err != nil || n != 1 {
		t.Fatal("SKIP LOCKED failed", n, err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec(`CREATE FUNCTION maintenance_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic fault'; END $$; CREATE TRIGGER maintenance_history_fault BEFORE UPDATE ON nesting_runs FOR EACH ROW EXECUTE FUNCTION maintenance_fault()`); err != nil {
		t.Fatal(err)
	}
	if _, err = r.ExpireBatch(t.Context(), 10); err == nil {
		t.Fatal("fault accepted")
	}
	var pending int
	requireProcessGet(t, f.db, &pending, "SELECT count(*) FROM nesting_operations WHERE state='running' AND finished_at IS NULL")
	if pending != 2 {
		t.Fatal("partial finalization", pending)
	}
	if _, err = f.db.Exec("DROP TRIGGER maintenance_history_fault ON nesting_runs"); err != nil {
		t.Fatal(err)
	}
	if n, err = r.ExpireBatch(t.Context(), 10); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if _, err = f.db.Exec("UPDATE nesting_operations SET finished_at=clock_timestamp()-interval '31 days';CREATE TRIGGER maintenance_compact_fault BEFORE UPDATE ON nesting_operations FOR EACH ROW EXECUTE FUNCTION maintenance_fault()"); err != nil {
		t.Fatal(err)
	}
	if _, err = r.CompactBatch(t.Context(), 10, 720*time.Hour); err == nil {
		t.Fatal("compaction fault accepted")
	}
	requireProcessGet(t, f.db, &pending, "SELECT count(*) FROM nesting_operations WHERE result_purged_at IS NULL AND NOT(response ? 'ResultExpired')")
	if pending != 3 {
		t.Fatal("partial compaction")
	}
	if _, err = f.db.Exec("DROP TRIGGER maintenance_compact_fault ON nesting_operations"); err != nil {
		t.Fatal(err)
	}
	tx, err = f.db.Beginx()
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Get(&locked, "SELECT operation_key FROM nesting_operations ORDER BY finished_at,project_surface_id,operation_key LIMIT 1 FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithTimeout(t.Context(), time.Second)
	defer cancel2()
	if n, err = r.CompactBatch(ctx2, 1, 720*time.Hour); err != nil || n != 1 {
		t.Fatal("compaction SKIP LOCKED", n, err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n, err = r.CompactBatch(t.Context(), 10, 720*time.Hour); err != nil || n != 2 {
		t.Fatal("remaining compaction backlog", n, err)
	}
	assertMaintenanceLinks(t, f)
}
func TestMaintenanceConcurrentPools(t *testing.T) {
	f := newNestingFixture(t)
	var schema string
	requireProcessGet(t, f.db, &schema, "SELECT current_schema()")
	second, err := sqlx.Connect("postgres", historyTestDSN(schema))
	if err != nil {
		t.Fatal("second test pool unavailable")
	}
	defer func() { _ = second.Close() }()
	repos := []*postgres.NestingOperationRepository{postgres.NewNestingOperationRepository(f.db), postgres.NewNestingOperationRepository(second)}
	const count = 120
	keys := make([]uuid.UUID, count)
	tokens := make([]uuid.UUID, count)
	for i := range count {
		keys[i], tokens[i] = reserveMaintenance(t, f, repos[0], time.Now().Add(-time.Hour), false)
	}
	began := time.Now()
	var wg sync.WaitGroup
	var maxBatch atomic.Int64
	record := func(start time.Time) {
		n := time.Since(start).Nanoseconds()
		for {
			old := maxBatch.Load()
			if n <= old || maxBatch.CompareAndSwap(old, n) {
				return
			}
		}
	}
	for i := range 8 {
		wg.Go(func() {
			r := repos[i%2]
			for j := range count {
				batchStart := time.Now()
				if _, e := r.ExpireBatch(t.Context(), 7); e != nil {
					t.Error(e)
				}
				record(batchStart)
				batchStart = time.Now()
				if _, e := r.CompactBatch(t.Context(), 9, time.Nanosecond); e != nil {
					t.Error(e)
				}
				record(batchStart)
				if i%2 == 0 {
					_ = r.Finish(t.Context(), 1, keys[j], tokens[j], uc.OperationStatus{Status: "failed", Failure: &uc.OperationFailure{Code: apperror.AppCodeCancelled, Message: "cancel"}})
				} else {
					_, e := r.Cancel(t.Context(), 1, keys[j])
					if e != nil {
						t.Error(e)
					}
				}
				if _, _, e := r.Find(t.Context(), 1, keys[j]); e != nil {
					t.Error(e)
				}
			}
		})
	}
	wg.Wait()
	var purged int
	requireProcessGet(t, f.db, &purged, "SELECT count(*) FROM nesting_operations WHERE result_purged_at IS NOT NULL AND state='failed'")
	if purged != count {
		t.Fatal("backlog", purged)
	}
	assertMaintenanceLinks(t, f)
	f.counts(t, 0, count)
	t.Logf("MAINTENANCE_LOAD operations=%d pools=2 goroutines=8 elapsed=%s max_batch=%s", count, time.Since(began), time.Duration(maxBatch.Load()))
}

func TestMaintenanceRetentionBoundary(t *testing.T) {
	f := newNestingFixture(t)
	r := postgres.NewNestingOperationRepository(f.scoped)
	keys := make([]uuid.UUID, 3)
	for i := range keys {
		key, token := reserveMaintenance(t, f, r, time.Now().Add(time.Hour), false)
		keys[i] = key
		if err := r.Finish(t.Context(), 1, key, token, uc.OperationStatus{Status: "failed", Failure: &uc.OperationFailure{Code: apperror.AppCodeInternal, Message: "safe"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec(`UPDATE nesting_operations SET finished_at=clock_timestamp()-interval '30 days'+CASE WHEN operation_key=$1 THEN interval '-1 minute' WHEN operation_key=$2 THEN interval '0 seconds' ELSE interval '1 minute' END`, keys[0], keys[1]); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	n, err := r.CompactBatch(ctx, 10, 720*time.Hour)
	if err != nil || n != 2 {
		t.Fatal("retention boundary", n, err)
	}
	var young bool
	requireProcessGet(t, f.db, &young, "SELECT result_purged_at IS NULL FROM nesting_operations WHERE operation_key=$1", keys[2])
	if !young {
		t.Fatal("inside retention was purged")
	}
	assertMaintenanceLinks(t, f)
}

func TestMaintenanceConcurrentCascade(t *testing.T) {
	for _, resource := range []string{"surface", "project", "account"} {
		t.Run(resource, func(t *testing.T) {
			f := newNestingFixture(t)
			r := postgres.NewNestingOperationRepository(f.scoped)
			for i := range 40 {
				key, token := reserveMaintenance(t, f, r, time.Now().Add(-time.Hour), false)
				if i%2 == 0 {
					if err := r.Finish(t.Context(), 1, key, token, uc.OperationStatus{Status: "failed", Failure: &uc.OperationFailure{Code: apperror.AppCodeInternal, Message: "safe"}}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, err := f.db.Exec("UPDATE nesting_operations SET finished_at=clock_timestamp()-interval '31 days' WHERE state='failed'"); err != nil {
				t.Fatal(err)
			}
			w := maintenance.New(r, maintenance.Options{Enabled: true, ExpiryInterval: time.Hour, CleanupInterval: time.Hour, Retention: 720 * time.Hour, BatchSize: 3, QueryTimeout: time.Second}, nil, nil)
			w.Start()
			defer w.Stop()
			query := "DELETE FROM project_surfaces WHERE project_id=1"
			if resource == "project" {
				query = "DELETE FROM projects WHERE id=1"
			}
			if resource == "account" {
				query = "DELETE FROM users WHERE id=1"
			}
			if err := f.scoped.WithinProject(t.Context(), 1, 1, func(ctx context.Context) error { _, err := f.scoped.ExecContext(ctx, query); return err }); err != nil {
				t.Fatal("concurrent cascade", err)
			}
			w.Stop()
			f.counts(t, 0, 0)
			var rows int
			requireProcessGet(t, f.db, &rows, "SELECT count(*) FROM nesting_operations")
			if rows != 0 {
				t.Fatal("maintenance retained deleted keys", rows)
			}
		})
	}
}
