package integration

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"
)

func seedBrowserLargeLayout(ctx context.Context, db *sqlx.DB, surfaceID int64) error {
	result, err := db.ExecContext(ctx, `
		WITH fixture AS (
			SELECT s.project_id, s.geometry AS sheet, p.geometry AS part, pr.user_id
			FROM project_surfaces s
			JOIN projects pr ON pr.id = s.project_id
			JOIN project_patterns p ON p.project_id = pr.id
			WHERE s.id = $1
		), library_surfaces AS (
			INSERT INTO surfaces (user_id,name,geometry)
			SELECT user_id,'Review sheet ' || lpad(i::text,4,'0'),sheet
			FROM fixture CROSS JOIN generate_series(1,999) i
			RETURNING id,name,geometry
		), library_patterns AS (
			INSERT INTO patterns (user_id,name,geometry)
			SELECT user_id,'Review part ' || lpad(i::text,4,'0'),part
			FROM fixture CROSS JOIN generate_series(1,999) i
			RETURNING id,name,geometry
		), added_surfaces AS (
			INSERT INTO project_surfaces (project_id,source_surface_id,name,geometry)
			SELECT project_id,id,name,geometry FROM fixture CROSS JOIN library_surfaces
		), added_patterns AS (
			INSERT INTO project_patterns (project_id,source_pattern_id,name,geometry)
			SELECT project_id,id,name,geometry FROM fixture CROSS JOIN library_patterns
			RETURNING id,name
		), groups AS (
			SELECT id,row_number() OVER (ORDER BY name) AS n
			FROM added_patterns ORDER BY name LIMIT 20
		), grid AS (
			SELECT n, 12 + 24 * ((n-1) % 40) AS x, 12 + 24 * ((n-1) / 40) AS y
			FROM generate_series(1,1000) n
		)
		INSERT INTO placements (project_surface_id,project_pattern_id,x,y,rotation)
		SELECT $1,groups.id,x,y,0
		FROM grid JOIN groups ON groups.n = 1 + (grid.n-1)/50 ORDER BY grid.n`, surfaceID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1000 {
		return fmt.Errorf("seeded %d placements, expected 1000", n)
	}
	return nil
}
