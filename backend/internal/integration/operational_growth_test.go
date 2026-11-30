package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"runtime"
	usecase "server_nesting_optimizer/internal/usecase/nesting"
	"server_nesting_optimizer/pkg/apperror"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestOperationalGrowth(t *testing.T) {
	if os.Getenv("NESTING_OPERATIONAL_EXPERIMENT") != "1" {
		t.Skip("explicit bounded operational experiment")
	}
	f := newNestingFixture(t)
	f.db.SetMaxOpenConns(8)
	f.db.SetMaxIdleConns(4)
	close(f.gate.release)
	ctx, cancel := context.WithTimeout(t.Context(), 240*time.Second)
	defer cancel()
	beforeGoroutines := runtime.NumGoroutine()
	started := time.Now()
	var schema string
	requireProcessGet(t, f.db, &schema, "SELECT current_schema()")
	t.Log("OPERATION_SCHEMA " + schema)
	const committedSaves = 5000
	durations := make([]float64, 0, committedSaves)
	var firstSave, latestSave string
	var firstResult, latestResult usecase.RunNestingOutput
	hash, err := usecase.Fingerprint(f.input)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= committedSaves; i++ {
		saveKey := uuid.NewString()
		begin := time.Now()
		result, err := f.uc.ExecuteWithKey(ctx, f.input, saveKey)
		if err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
		durations = append(durations, float64(time.Since(begin))/float64(time.Millisecond))
		if i == 1 {
			firstSave, firstResult = saveKey, result
		}
		if i == committedSaves {
			latestSave, latestResult = saveKey, result
		}
		if i%50 == 0 {
			key, token := uuid.New(), uuid.New()
			owned, e := f.uc.Operations.Reserve(ctx, 1, key, hash[:], token, time.Now().Add(-time.Second), f.input)
			if e != nil || !owned {
				t.Fatalf("reserve expired fixture: %v", e)
			}
			_, state, e := f.uc.Operations.Find(ctx, 1, key)
			if e != nil || state == nil || state.Status != "failed" || state.Failure == nil || state.Failure.Code != apperror.AppCodeTimeout {
				t.Fatalf("expired lease recovery failed: %+v, %v", state, e)
			}
		}
		if i == 100 || i == 1000 || i == committedSaves {
			operationalSnapshot(t, f, i, started, durations)
		}
	}
	f.counts(t, 1, committedSaves+committedSaves/50)
	if f.gate.calls.Load() != committedSaves {
		t.Fatalf("actual Optimize count %d want %d", f.gate.calls.Load(), committedSaves)
	}
	var running, completed, expired int
	requireProcessGet(t, f.db, &running, "SELECT count(*) FROM nesting_operations WHERE state='running'")
	requireProcessGet(t, f.db, &completed, "SELECT count(*) FROM nesting_operations WHERE state='completed'")
	requireProcessGet(t, f.db, &expired, "SELECT count(*) FROM nesting_operations WHERE state='failed' AND response #>> '{Failure,Code}'='nesting_timeout'")
	if running != 0 || completed != committedSaves || expired != committedSaves/50 {
		t.Fatalf("unexpected SQL terminal counts: running=%d completed=%d expired=%d", running, completed, expired)
	}
	assertHistoryAgreement(t, f)
	// Both the oldest and newest receipts remain replayable. Reading the oldest
	// receipt must leave the newest placement in place.
	for _, c := range []struct {
		key  string
		want usecase.RunNestingOutput
	}{{firstSave, firstResult}, {latestSave, latestResult}} {
		replay, e := f.uc.ExecuteWithKey(ctx, f.input, c.key)
		want, wantErr := json.Marshal(c.want)
		actual, actualErr := json.Marshal(replay)
		if e != nil || wantErr != nil || actualErr != nil || !bytes.Equal(actual, want) {
			t.Fatalf("permanent save replay changed: %v", e)
		}
	}
	f.counts(t, 1, committedSaves+committedSaves/50)
	var placementID int64
	requireProcessGet(t, f.db, &placementID, "SELECT id FROM placements")
	if placementID != latestResult.Placements[0].ID || f.gate.calls.Load() != committedSaves {
		t.Fatal("historical replay altered active layout or recomputed")
	}
	if runtime.NumGoroutine() > beforeGoroutines+10 {
		t.Fatal("operation goroutines leaked")
	}
	encoded, _ := json.Marshal(map[string]any{
		"actual_native_optimize_calls": f.gate.calls.Load(),
		"committed_saves":              completed,
		"expired_leases":               expired,
		"total_ms":                     float64(time.Since(started)) / float64(time.Millisecond),
		"goroutines_before":            beforeGoroutines,
		"goroutines_after":             runtime.NumGoroutine(),
	})
	t.Log("GROWTH_SUMMARY " + string(encoded))
}

func operationalSnapshot(t *testing.T, f nestingFixture, n int, started time.Time, durations []float64) {
	t.Helper()
	type countRow struct {
		State string `db:"state"`
		Count int    `db:"count"`
	}
	var states []countRow
	if err := f.db.Select(&states, "SELECT state,count(*) AS count FROM nesting_operations GROUP BY state ORDER BY state"); err != nil {
		t.Fatal(err)
	}
	var logical, stored, total, index int64
	requireProcessGet(t, f.db, &logical, "SELECT coalesce(sum(octet_length(response::text)),0) FROM nesting_operations")
	requireProcessGet(t, f.db, &stored, "SELECT coalesce(sum(pg_column_size(response)),0) FROM nesting_operations")
	requireProcessGet(t, f.db, &total, "SELECT pg_total_relation_size('nesting_operations')")
	requireProcessGet(t, f.db, &index, "SELECT pg_indexes_size('nesting_operations')")
	operations := map[string]any{"states": states, "logical_json_bytes": logical, "stored_json_bytes": stored, "total_relation_bytes": total, "index_bytes": index}
	values := append([]float64(nil), durations...)
	sort.Float64s(values)
	stats := f.db.Stats()
	row := map[string]any{
		"checkpoint_saves":  n,
		"elapsed_ms":        float64(time.Since(started)) / float64(time.Millisecond),
		"operations":        map[string]any{"nesting_operations": operations},
		"uc_latency_p50_ms": values[len(values)/2],
		"uc_latency_p95_ms": values[len(values)*95/100],
		"uc_latency_max_ms": values[len(values)-1],
		"pool_open":         stats.OpenConnections,
		"pool_in_use":       stats.InUse,
		"pool_wait_count":   stats.WaitCount,
		"goroutines":        runtime.NumGoroutine(),
	}
	encoded, _ := json.Marshal(row)
	t.Log("GROWTH_ROW " + string(encoded))
}
