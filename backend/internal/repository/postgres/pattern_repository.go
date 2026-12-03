package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	domaingeometry "server_nesting_optimizer/internal/domain/geometry"
	domainpattern "server_nesting_optimizer/internal/domain/pattern"
	"server_nesting_optimizer/internal/geometry"
	"server_nesting_optimizer/internal/usecase/listquery"
	patternusecase "server_nesting_optimizer/internal/usecase/pattern"
	"time"
)

type PatternRepository struct {
	db            DBTX
	geometryCodec geometry.Codec
}

func NewPatternRepository(
	db DBTX,
	geometryCodec geometry.Codec,
) *PatternRepository {
	return &PatternRepository{
		db:            db,
		geometryCodec: geometryCodec,
	}
}

var _ patternusecase.PatternRepository = (*PatternRepository)(nil)

type PatternRow struct {
	ID        int64     `db:"id"`
	UserID    int64     `db:"user_id"`
	Name      string    `db:"name"`
	Geometry  []byte    `db:"geometry"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

func (r *PatternRepository) Create(
	ctx context.Context,
	input domainpattern.Pattern,
) (domainpattern.Pattern, error) {
	encoded, err := r.geometryCodec.EncodeWKB(input.Geometry)
	if err != nil {
		return domainpattern.Pattern{}, fmt.Errorf(
			"create pattern: encode geometry: %w",
			err,
		)
	}

	var patternRow PatternRow
	if err := r.db.GetContext(
		ctx,
		&patternRow,
		createPatternQuery,
		input.UserID,
		input.Name,
		encoded,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domainpattern.Pattern{}, fmt.Errorf(
				"create pattern: %w",
				domainpattern.ErrOwnerNotFound,
			)
		}

		return domainpattern.Pattern{}, fmt.Errorf(
			"create pattern: %w",
			err,
		)
	}

	pattern, err := r.patternRowToDomain(patternRow)
	if err != nil {
		return domainpattern.Pattern{}, fmt.Errorf(
			"create pattern: map row: %w",
			err,
		)
	}

	return pattern, nil
}

func (r *PatternRepository) GetByID(
	ctx context.Context,
	patternID int64,
	userID int64,
) (domainpattern.Pattern, error) {
	var pattern PatternRow
	if err := r.db.GetContext(
		ctx,
		&pattern,
		getPatternByIDQuery,
		patternID,
		userID,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domainpattern.Pattern{}, fmt.Errorf(
				"get pattern: %w",
				domainpattern.ErrNotFound,
			)
		}

		return domainpattern.Pattern{}, fmt.Errorf(
			"get pattern: %w",
			err,
		)
	}

	patternD, err := r.patternRowToDomain(pattern)
	if err != nil {
		return domainpattern.Pattern{}, fmt.Errorf(
			"get pattern: map row: %w",
			err,
		)
	}

	return patternD, nil
}

type PatternListRow struct {
	ID        sql.NullInt64  `db:"id"`
	UserID    sql.NullInt64  `db:"user_id"`
	Name      sql.NullString `db:"name"`
	Geometry  []byte         `db:"geometry"`
	CreatedAt sql.NullTime   `db:"created_at"`
	UpdatedAt sql.NullTime   `db:"updated_at"`
	Total     int64          `db:"total"`
}

func (r *PatternRepository) ListByUserID(
	ctx context.Context,
	userID int64,
	limit int,
	offset int,
	query listquery.Options,
) (patternusecase.PatternListResult, error) {
	rows := make([]PatternListRow, 0)

	if err := r.db.SelectContext(
		ctx,
		&rows,
		listPatternsQuery,
		userID,
		limit,
		offset,
		query.Search,
		query.ID,
	); err != nil {
		return patternusecase.PatternListResult{}, fmt.Errorf(
			"list patterns by user id: %w",
			err,
		)
	}

	listOfPatterns := patternusecase.PatternListResult{
		Patterns: make([]domainpattern.Pattern, 0),
		Total:    0,
	}

	for _, row := range rows {
		listOfPatterns.Total = row.Total

		if !row.ID.Valid {
			continue
		}

		pattern, err := r.patternListRowToDomain(row)
		if err != nil {
			return patternusecase.PatternListResult{}, fmt.Errorf(
				"list patterns: map row: %w",
				err,
			)
		}

		listOfPatterns.Patterns = append(
			listOfPatterns.Patterns,
			pattern,
		)
	}

	return listOfPatterns, nil
}

func (r *PatternRepository) Update(
	ctx context.Context,
	patternID int64,
	userID int64,
	name *string,
	geometry *domaingeometry.Polygon,
) (domainpattern.Pattern, error) {
	var encodedGeometry []byte

	if geometry != nil {
		encoded, err := r.geometryCodec.EncodeWKB(*geometry)
		if err != nil {
			return domainpattern.Pattern{}, fmt.Errorf(
				"update pattern: encode geometry: %w",
				err,
			)
		}

		encodedGeometry = encoded
	}

	var patternRow PatternRow
	if err := r.db.GetContext(
		ctx,
		&patternRow,
		updatePatternQuery,
		patternID,
		userID,
		name,
		encodedGeometry,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domainpattern.Pattern{}, fmt.Errorf(
				"update pattern: %w",
				domainpattern.ErrNotFound,
			)
		}

		return domainpattern.Pattern{}, fmt.Errorf(
			"update pattern: %w",
			err,
		)
	}

	pattern, err := r.patternRowToDomain(patternRow)
	if err != nil {
		return domainpattern.Pattern{}, fmt.Errorf(
			"update pattern: map row: %w",
			err,
		)
	}

	return pattern, nil
}

func (r *PatternRepository) Delete(
	ctx context.Context,
	patternID int64,
	userID int64,
) error {
	affected, err := execAffected(
		ctx,
		r.db,
		deletePatternQuery,
		patternID,
		userID,
	)
	if err != nil {
		return fmt.Errorf("delete pattern: %w", err)
	}

	if affected == 0 {
		return fmt.Errorf(
			"delete pattern: %w",
			domainpattern.ErrNotFound,
		)
	}

	return nil
}
