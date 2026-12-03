package postgres

const createProjectQuery = `
	INSERT INTO projects (
		user_id,
		name,
		description
	)
	SELECT $1, $2, $3
	FROM users u
	WHERE u.id = $1
	RETURNING 
		id, 
		user_id,
		name,
		description,
		created_at, 
		updated_at
`

const getProjectByIDQuery = `
	SELECT
		id,
		user_id,
		name,
		description,
		created_at,
		updated_at
	FROM projects
	WHERE id = $1 
		AND user_id = $2
`

const listProjectsQuery = `
	WITH filtered AS (
		SELECT
			id,
			user_id,
			name,
			description,
			created_at,
			updated_at,
			COUNT(*) OVER() AS total
		FROM projects
		WHERE user_id = $1
			AND ($4 = '' OR id = $5 OR strpos(lower(name), lower($4)) > 0)
	),
	paged AS (
		SELECT 
			id,
			user_id,
			name,
			description,
			created_at,
			updated_at,
			total
		FROM filtered
		ORDER BY CASE WHEN $6 = 'name' THEN lower(name) END NULLS LAST,
		CASE WHEN $6 = '-name' THEN lower(name) END DESC NULLS LAST,
		CASE WHEN $6 = 'created_at' THEN created_at END NULLS LAST,
		CASE WHEN $6 = '-created_at' THEN created_at END DESC NULLS LAST,
		CASE WHEN $6 = '' THEN updated_at END DESC NULLS LAST,
		id DESC NULLS LAST
		LIMIT $2
		OFFSET $3
	),
	meta AS (
		SELECT COALESCE(MAX(total), 0) AS total
		FROM filtered
	)
	SELECT
		p.id,
		p.user_id,
		p.name,
		p.description,
		p.created_at,
		p.updated_at,
		COALESCE(p.total, m.total) AS total
	FROM meta m LEFT JOIN paged p ON TRUE
	ORDER BY 
		CASE WHEN $6 = 'name' THEN lower(p.name) END NULLS LAST,
		CASE WHEN $6 = '-name' THEN lower(p.name) END DESC NULLS LAST,
		CASE WHEN $6 = 'created_at' THEN p.created_at END NULLS LAST,
		CASE WHEN $6 = '-created_at' THEN p.created_at END DESC NULLS LAST,
		CASE WHEN $6 = '' THEN p.updated_at END DESC NULLS LAST,
		p.id DESC NULLS LAST
`

const updateProjectQuery = `
	UPDATE projects
	SET
		name = COALESCE($1, name),
		description = COALESCE($2, description),
		updated_at = NOW()
	WHERE id = $3
		AND user_id = $4
	RETURNING 
		id, 
		user_id,
		name,
		description,
		created_at, 
		updated_at
`

const deleteProjectQuery = `
	DELETE FROM projects
	WHERE id = $1
		AND user_id = $2
`
