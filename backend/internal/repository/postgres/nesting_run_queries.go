package postgres

const createNestingRun = `
    INSERT INTO nesting_runs (
        project_surface_id, algorithm, keep_existing,
        requested_count, placed_count, surface_area, placed_area,
        utilization, duration_ms, parameters, quality
    )
    VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NULLIF($10,'')::jsonb, NULLIF($11,'null')::jsonb)
    RETURNING
        id, project_surface_id, algorithm, keep_existing,
        requested_count, placed_count, surface_area, placed_area,
        utilization, duration_ms, created_at, parameters,
        operation_key, status, started_at, finished_at, error_code, error_message, quality
`
