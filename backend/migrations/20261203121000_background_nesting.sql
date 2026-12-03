-- +goose Up
ALTER TABLE nesting_operations ADD COLUMN snapshot_hash BYTEA;
ALTER TABLE nesting_operations DROP CONSTRAINT nesting_operations_state_check;
ALTER TABLE nesting_operations ADD CONSTRAINT nesting_operations_state_check CHECK (
    state IN ('queued','running','completed','failed')
);
ALTER TABLE nesting_operations ADD CONSTRAINT nesting_operation_queue_shape CHECK (
    (snapshot_hash IS NULL OR octet_length(snapshot_hash) = 32)
    AND (state <> 'queued' OR (
        snapshot_hash IS NOT NULL AND lease_token IS NULL AND lease_expires_at IS NULL
        AND finished_at IS NULL AND result_purged_at IS NULL AND NOT cancel_requested
    ))
    AND (state <> 'running' OR snapshot_hash IS NULL OR (lease_token IS NOT NULL AND lease_expires_at IS NOT NULL))
);
CREATE UNIQUE INDEX nesting_operation_active_surface ON nesting_operations(project_surface_id)
    WHERE snapshot_hash IS NOT NULL AND state IN ('queued','running');
CREATE INDEX nesting_operation_queue_order ON nesting_operations(project_surface_id, operation_key)
    WHERE state = 'queued';

ALTER TABLE nesting_runs ADD COLUMN computation_started_at TIMESTAMPTZ;
ALTER TABLE nesting_runs DROP CONSTRAINT nesting_runs_lifecycle;
ALTER TABLE nesting_runs ADD CONSTRAINT nesting_runs_lifecycle CHECK (
    status IN ('queued','running','completed','cancelled','timeout','failed')
    AND (operation_key IS NULL OR operation_key <> '00000000-0000-0000-0000-000000000000'::uuid)
    AND (computation_started_at IS NULL OR (
        started_at IS NOT NULL AND computation_started_at >= started_at
        AND (finished_at IS NULL OR computation_started_at <= finished_at)))
    AND ((started_at IS NULL AND finished_at IS NULL AND operation_key IS NULL AND status = 'completed')
        OR (started_at IS NOT NULL AND operation_key IS NOT NULL AND
            ((status IN ('queued','running') AND finished_at IS NULL)
             OR (status NOT IN ('queued','running') AND finished_at IS NOT NULL AND finished_at >= started_at))))
    AND (status <> 'queued' OR computation_started_at IS NULL)
    AND ((status = 'completed' AND num_nonnulls(placed_count,surface_area,placed_area,utilization,duration_ms) = 5)
        OR (status <> 'completed' AND num_nonnulls(placed_count,surface_area,placed_area,utilization,duration_ms) = 0))
    AND ((status IN ('queued','running','completed') AND error_code IS NULL AND error_message IS NULL)
        OR (status IN ('cancelled','timeout','failed') AND error_code IS NOT NULL AND error_message IS NOT NULL))
    AND (operation_key IS NULL OR parameters IS NOT NULL)
);

-- +goose Down
LOCK TABLE nesting_operations, nesting_runs IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM nesting_operations WHERE snapshot_hash IS NOT NULL OR state = 'queued')
       OR EXISTS (SELECT 1 FROM nesting_runs WHERE status = 'queued' OR computation_started_at IS NOT NULL) THEN
        RAISE EXCEPTION 'cannot downgrade while background nesting records exist';
    END IF;
END $$;
-- +goose StatementEnd
DROP INDEX nesting_operation_queue_order;
DROP INDEX nesting_operation_active_surface;
ALTER TABLE nesting_operations DROP CONSTRAINT nesting_operation_queue_shape, DROP COLUMN snapshot_hash;
ALTER TABLE nesting_operations DROP CONSTRAINT nesting_operations_state_check;
ALTER TABLE nesting_operations ADD CONSTRAINT nesting_operations_state_check CHECK (state IN ('running','completed','failed'));
ALTER TABLE nesting_runs DROP CONSTRAINT nesting_runs_lifecycle, DROP COLUMN computation_started_at;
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
