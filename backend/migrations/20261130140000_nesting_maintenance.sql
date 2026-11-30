-- +goose Up
ALTER TABLE nesting_operations ADD COLUMN finished_at TIMESTAMPTZ,
 ADD COLUMN result_purged_at TIMESTAMPTZ;
-- Only exact identities with consistent terminal classification provide a date.
UPDATE nesting_operations o SET finished_at=r.finished_at FROM nesting_runs r
 WHERE o.project_surface_id=r.project_surface_id AND o.operation_key=r.operation_key
 AND r.finished_at IS NOT NULL AND
 ((o.state='completed' AND r.status='completed') OR
  (o.state='failed' AND r.status=CASE o.response->'Failure'->>'Code'
   WHEN 'nesting_timeout' THEN 'timeout' WHEN 'nesting_cancelled' THEN 'cancelled' ELSE 'failed' END));
ALTER TABLE nesting_operations ADD CONSTRAINT nesting_operations_maintenance CHECK (
 (state<>'running' OR (finished_at IS NULL AND result_purged_at IS NULL))
 AND ((result_purged_at IS NULL AND NOT(response ? 'ResultExpired')) OR
      (result_purged_at IS NOT NULL AND state IN ('completed','failed')
       AND finished_at IS NOT NULL AND result_purged_at>=finished_at
       AND response=jsonb_build_object('Status',state,'ResultExpired',true)))
);
CREATE INDEX nesting_operations_global_expiry ON nesting_operations(lease_expires_at,project_surface_id,operation_key) WHERE state='running';
CREATE INDEX nesting_operations_compaction ON nesting_operations(finished_at,project_surface_id,operation_key)
 WHERE state IN ('completed','failed') AND finished_at IS NOT NULL AND result_purged_at IS NULL;

-- +goose Down
-- Payload cannot be recovered. Refuse atomically instead of losing UUID protection
-- or letting the old application interpret a marker as a successful result.
LOCK TABLE nesting_operations IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM nesting_operations WHERE result_purged_at IS NOT NULL) THEN
  RAISE EXCEPTION 'cannot downgrade nesting maintenance with purged results';
 END IF;
END $$;
-- +goose StatementEnd
DROP INDEX nesting_operations_global_expiry;
DROP INDEX nesting_operations_compaction;
ALTER TABLE nesting_operations DROP CONSTRAINT nesting_operations_maintenance,
 DROP COLUMN result_purged_at, DROP COLUMN finished_at;
-- Compatible rollback preserves payload/keys; new timestamp metadata is lost.
