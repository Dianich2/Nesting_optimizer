-- +goose Up
ALTER TABLE nesting_runs ADD COLUMN quality JSONB;
ALTER TABLE nesting_runs ADD CONSTRAINT nesting_run_quality_completed CHECK (
    quality IS NULL OR (status = 'completed' AND jsonb_typeof(quality) = 'object')
);

-- +goose Down
LOCK TABLE nesting_runs IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM nesting_runs WHERE quality IS NOT NULL) THEN
        RAISE EXCEPTION 'cannot downgrade nesting history containing computed quality metrics';
    END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE nesting_runs DROP CONSTRAINT nesting_run_quality_completed, DROP COLUMN quality;
