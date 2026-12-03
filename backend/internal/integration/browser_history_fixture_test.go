package integration

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	opt "server_nesting_optimizer/internal/nesting"
	"server_nesting_optimizer/internal/repository/postgres"
	uc "server_nesting_optimizer/internal/usecase/nesting"
	"server_nesting_optimizer/pkg/apperror"
)

// Only the isolated test executable exposes this loopback diagnostic fixture.
// State changes use the production operation repository. Historical rows model
// old releases; there is no wait for a 120s real-time timeout in UI tests.
func browserHistoryFixture(ctx context.Context, db *sqlx.DB, r *http.Request) (map[string]any, error) {
	var database, schema string
	if e := db.GetContext(ctx, &database, "SELECT current_database()"); e != nil {
		return nil, e
	}
	if e := db.GetContext(ctx, &schema, "SELECT current_schema()"); e != nil {
		return nil, e
	}
	if database != "nesting_test" || len(schema) < 5 || schema[:5] != "test_" {
		return nil, errors.New("unsafe fixture target")
	}
	id, e := strconv.ParseInt(r.URL.Query().Get("surface_id"), 10, 64)
	if e != nil {
		return nil, e
	}
	if r.URL.Query().Get("history_fixture") == "columns" {
		result, err := db.ExecContext(ctx, `
			INSERT INTO nesting_runs (
				project_surface_id, algorithm, keep_existing, status, requested_count,
				placed_count, surface_area, placed_area, utilization, duration_ms, quality,
				operation_key, started_at, finished_at, parameters, error_code, error_message
			)
			SELECT $1, 'baseline', count = 2, state, count,
				CASE WHEN state = 'completed' THEN placed END,
				CASE WHEN state = 'completed' THEN 10000 END,
				CASE count WHEN 1 THEN 80 WHEN 2 THEN 50 WHEN 3 THEN 0 END,
				CASE count WHEN 1 THEN 0.008 WHEN 2 THEN 0.005 WHEN 3 THEN 0 END,
				CASE count WHEN 1 THEN 1250 WHEN 2 THEN 500 WHEN 3 THEN 0 END,
				quality::jsonb,
				CASE WHEN count <> 2 THEN gen_random_uuid() END,
				CASE WHEN count <> 2 THEN now() END,
				CASE WHEN state NOT IN ('queued', 'running') AND count <> 2 THEN now() + interval '2 seconds' END,
				CASE WHEN count <> 2 THEN '{}'::jsonb END,
				CASE state WHEN 'cancelled' THEN 'nesting_cancelled' WHEN 'failed' THEN 'internal_error' END,
				CASE WHEN state IN ('cancelled', 'failed') THEN 'fixture error' END
			FROM (VALUES
				(1, 'completed', 1, '{"used_width":10,"used_height":8,"used_area":80,"packing_density":1,"comparison_fingerprint":"fixture"}'),
				(2, 'completed', 1, NULL),
				(3, 'completed', 0, '{"used_width":0,"used_height":0,"used_area":0,"packing_density":0,"comparison_fingerprint":"fixture"}'),
				(4, 'queued', NULL, NULL),
				(5, 'running', NULL, NULL),
				(6, 'cancelled', NULL, NULL),
				(7, 'failed', NULL, NULL)
			) AS fixture(count, state, placed, quality)`, id)
		if err != nil {
			return nil, err
		}
		rows, err := result.RowsAffected()
		return map[string]any{"rows": rows}, err
	}
	repo := postgres.NewNestingOperationRepository(db)
	if r.URL.Query().Get("history_fixture") == "compact" {
		key, e := uuid.Parse(r.URL.Query().Get("key"))
		if e != nil {
			return nil, e
		}
		if _, e = db.ExecContext(ctx, "UPDATE nesting_operations SET finished_at=clock_timestamp()-interval '31 days' WHERE project_surface_id=$1 AND operation_key=$2 AND state IN ('completed','failed')", id, key); e != nil {
			return nil, e
		}
		n, e := repo.CompactBatch(ctx, 100, 720*time.Hour)
		return map[string]any{"compacted": n}, e
	}
	zero := uc.RunNestingOutput{Metrics: opt.Metrics{RequestedCount: 1, PlacedCount: 0, SurfaceArea: 10000}}
	if r.URL.Query().Get("history_fixture") == "finish" {
		key, e := uuid.Parse(r.URL.Query().Get("key"))
		if e != nil {
			return nil, e
		}
		var token uuid.UUID
		if e = db.GetContext(ctx, &token, "SELECT lease_token FROM nesting_operations WHERE project_surface_id=$1 AND operation_key=$2", id, key); e != nil {
			return nil, e
		}
		return map[string]any{"done": true}, repo.Finish(ctx, id, key, token, uc.OperationStatus{Status: "completed", Result: &zero})
	}
	var input uc.RunNestingInput
	input.ProjectSurfaceID = id
	input.Algorithm = opt.BaselineAlgorithm
	input.AllowedRotations = []float64{0}
	if e = db.GetContext(ctx, &input.ProjectID, "SELECT project_id FROM project_surfaces WHERE id=$1", id); e != nil {
		return nil, e
	}
	if e = db.GetContext(ctx, &input.UserID, "SELECT user_id FROM projects WHERE id=$1", input.ProjectID); e != nil {
		return nil, e
	}
	var pattern int64
	if e = db.GetContext(ctx, &pattern, "SELECT id FROM project_patterns WHERE project_id=$1 LIMIT 1", input.ProjectID); e != nil {
		return nil, e
	}
	input.Patterns = []uc.RunNestingPatternInput{{ProjectPatternID: pattern, Quantity: 1}}
	hash, e := uc.Fingerprint(input)
	if e != nil {
		return nil, e
	}
	if _, e = db.ExecContext(ctx, `INSERT INTO nesting_runs(project_surface_id,algorithm,keep_existing,requested_count,placed_count,surface_area,placed_area,utilization,duration_ms) SELECT $1,'baseline',true,1,0,10000,0,0,0 FROM generate_series(1,12)`, id); e != nil {
		return nil, e
	}
	var running string
	for _, state := range []string{"failed", "cancelled", "timeout", "running"} {
		key, token := uuid.New(), uuid.New()
		expiry := time.Now().Add(10 * time.Minute)
		if state == "timeout" {
			expiry = time.Now().Add(-time.Second)
		}
		owned, e := repo.Reserve(ctx, id, key, hash[:], token, expiry, input)
		if e != nil || !owned {
			return nil, errors.New("fixture reserve failed")
		}
		switch state {
		case "failed":
			e = repo.Finish(ctx, id, key, token, uc.OperationStatus{Status: "failed", Failure: &uc.OperationFailure{Code: apperror.AppCodeInternal, Message: "SELECT private fixture detail"}})
		case "cancelled":
			if _, e = repo.Cancel(ctx, id, key); e == nil {
				e = repo.Finish(ctx, id, key, token, uc.OperationStatus{Status: "failed", Failure: &uc.OperationFailure{Code: apperror.AppCodeCancelled, Message: "nesting was cancelled"}})
			}
		case "running":
			running = key.String()
		}
		if e != nil {
			return nil, e
		}
	}
	return map[string]any{"key": running}, nil
}
