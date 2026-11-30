-- +goose Up
ALTER TABLE nesting_runs
 ADD COLUMN operation_key UUID,
 ADD COLUMN status TEXT NOT NULL DEFAULT 'completed',
 ADD COLUMN started_at TIMESTAMPTZ,
 ADD COLUMN finished_at TIMESTAMPTZ,
 ADD COLUMN error_code TEXT,
 ADD COLUMN error_message TEXT,
 ALTER COLUMN placed_count DROP NOT NULL,
 ALTER COLUMN surface_area DROP NOT NULL,
 ALTER COLUMN placed_area DROP NOT NULL,
 ALTER COLUMN utilization DROP NOT NULL,
 ALTER COLUMN duration_ms DROP NOT NULL;
CREATE INDEX nesting_operations_running_expiry ON nesting_operations(project_surface_id,lease_expires_at) WHERE state='running';
CREATE UNIQUE INDEX nesting_runs_operation ON nesting_runs(project_surface_id,operation_key) WHERE operation_key IS NOT NULL;
ALTER TABLE nesting_runs ADD CONSTRAINT nesting_runs_lifecycle CHECK (
 status IN ('running','completed','cancelled','timeout','failed')
 AND (operation_key IS NULL OR operation_key <> '00000000-0000-0000-0000-000000000000'::uuid)
 AND ((started_at IS NULL AND finished_at IS NULL AND operation_key IS NULL AND status='completed')
      OR (started_at IS NOT NULL AND (operation_key IS NOT NULL)
          AND ((status='running' AND finished_at IS NULL) OR (status<>'running' AND finished_at IS NOT NULL AND finished_at>=started_at))))
 AND ((status='completed' AND placed_count IS NOT NULL AND surface_area IS NOT NULL AND placed_area IS NOT NULL AND utilization IS NOT NULL AND duration_ms IS NOT NULL)
      OR (status<>'completed' AND placed_count IS NULL AND surface_area IS NULL AND placed_area IS NULL AND utilization IS NULL AND duration_ms IS NULL))
 AND ((status IN ('running','completed') AND error_code IS NULL AND error_message IS NULL)
      OR (status IN ('cancelled','timeout','failed') AND error_code IS NOT NULL AND error_message IS NOT NULL))
 AND (operation_key IS NULL OR parameters IS NOT NULL)
);

-- +goose Down
-- The old schema cannot represent unfinished/unsuccessful runs. Refuse instead
-- of deleting them or inventing metrics. Export/reconcile such rows explicitly
-- before an operator-approved downgrade. Completed rows retain their metrics.
LOCK TABLE nesting_operations, nesting_runs IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM nesting_runs WHERE status <> 'completed') THEN
  RAISE EXCEPTION 'cannot downgrade nesting history containing non-completed runs';
 END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE nesting_runs DROP CONSTRAINT nesting_runs_lifecycle;
DROP INDEX nesting_runs_operation;
DROP INDEX nesting_operations_running_expiry;
ALTER TABLE nesting_runs
 ALTER COLUMN placed_count SET NOT NULL,
 ALTER COLUMN surface_area SET NOT NULL,
 ALTER COLUMN placed_area SET NOT NULL,
 ALTER COLUMN utilization SET NOT NULL,
 ALTER COLUMN duration_ms SET NOT NULL,
 DROP COLUMN operation_key,
 DROP COLUMN status,
 DROP COLUMN started_at,
 DROP COLUMN finished_at,
 DROP COLUMN error_code,
 DROP COLUMN error_message;
