package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	domainplacement "server_nesting_optimizer/internal/domain/placement"
	"server_nesting_optimizer/internal/geometry"
	nestingusecase "server_nesting_optimizer/internal/usecase/nesting"
	placementusecase "server_nesting_optimizer/internal/usecase/placement"
	"time"
)

type PlacementRepository struct {
	db            DBTX
	geometryCodec geometry.Codec
}

func NewPlacementRepository(
	db DBTX,
	geometryCodec geometry.Codec,
) *PlacementRepository {
	return &PlacementRepository{
		db:            db,
		geometryCodec: geometryCodec,
	}
}

var _ nestingusecase.PlacementRepository = (*PlacementRepository)(nil)
var _ nestingusecase.PlacementWriter = (*PlacementRepository)(nil)

type PlacementRow struct {
	ID               int64     `db:"id"`
	ProjectSurfaceID int64     `db:"project_surface_id"`
	ProjectPatternID int64     `db:"project_pattern_id"`
	X                float64   `db:"x"`
	Y                float64   `db:"y"`
	Rotation         float64   `db:"rotation"`
	CreatedAt        time.Time `db:"created_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

func (r *PlacementRepository) Create(
	ctx context.Context,
	input domainplacement.Placement,
	projectID int64,
	userID int64,
) (domainplacement.Placement, error) {
	var placement PlacementRow
	if err := r.db.GetContext(
		ctx,
		&placement,
		createPlacementQuery,
		projectID,
		input.ProjectSurfaceID,
		input.ProjectPatternID,
		input.X,
		input.Y,
		input.Rotation,
		userID,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domainplacement.Placement{}, domainplacement.ErrNotFound
		}

		return domainplacement.Placement{}, fmt.Errorf(
			"create placement: %w",
			err,
		)
	}

	return placementRowToDomain(placement), nil
}

type CollisionPlacementRow struct {
	ID              int64   `db:"id"`
	PatternGeometry []byte  `db:"pattern_geometry"`
	X               float64 `db:"x"`
	Y               float64 `db:"y"`
	Rotation        float64 `db:"rotation"`
}

func (r *PlacementRepository) ListForCollisionCheck(
	ctx context.Context,
	projectSurfaceID int64,
	projectID int64,
	userID int64,
) ([]domainplacement.CollisionPlacement, error) {
	var rows []CollisionPlacementRow

	if err := r.db.SelectContext(
		ctx,
		&rows,
		listPlacementsForCollisionCheckQuery,
		projectSurfaceID,
		projectID,
		userID,
	); err != nil {
		return nil, fmt.Errorf(
			"list placements for collision check: %w",
			err,
		)
	}

	placements := make([]domainplacement.CollisionPlacement, 0, len(rows))

	for _, row := range rows {
		placement, err := r.toCollisionPlacement(row)
		if err != nil {
			return nil, err
		}

		placements = append(placements, placement)
	}

	return placements, nil
}

type PlacementWithPatternGeometryDB struct {
	ID               int64     `db:"id"`
	ProjectSurfaceID int64     `db:"project_surface_id"`
	ProjectPatternID int64     `db:"project_pattern_id"`
	X                float64   `db:"x"`
	Y                float64   `db:"y"`
	Rotation         float64   `db:"rotation"`
	PatternGeometry  []byte    `db:"pattern_geometry"`
	CreatedAt        time.Time `db:"created_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

func (r *PlacementRepository) GetByIDWithPatternGeometry(
	ctx context.Context,
	userID int64,
	projectID int64,
	placementID int64,
) (placementusecase.PlacementWithPatternGeometry, error) {
	var placementWithPattern PlacementWithPatternGeometryDB
	if err := r.db.GetContext(
		ctx,
		&placementWithPattern,
		getPlacementByIDQuery,
		placementID,
		projectID,
		userID,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return placementusecase.PlacementWithPatternGeometry{},
				domainplacement.ErrNotFound
		}

		return placementusecase.PlacementWithPatternGeometry{}, fmt.Errorf(
			"get placement by id: %w",
			err,
		)
	}

	polygon, err := r.geometryCodec.DecodeWKB(placementWithPattern.PatternGeometry)
	if err != nil {
		return placementusecase.PlacementWithPatternGeometry{}, fmt.Errorf(
			"decode placement pattern geometry: %w",
			err,
		)
	}

	return placementusecase.PlacementWithPatternGeometry{
		Placement: domainplacement.Placement{
			ID:               placementWithPattern.ID,
			ProjectSurfaceID: placementWithPattern.ProjectSurfaceID,
			ProjectPatternID: placementWithPattern.ProjectPatternID,
			X:                placementWithPattern.X,
			Y:                placementWithPattern.Y,
			Rotation:         placementWithPattern.Rotation,
			CreatedAt:        placementWithPattern.CreatedAt,
			UpdatedAt:        placementWithPattern.UpdatedAt,
		},
		PatternGeometry: polygon,
	}, nil
}

func (r *PlacementRepository) ListPlacements(
	ctx context.Context,
	userID int64,
	projectID int64,
	projectSurfaceID int64,
) ([]placementusecase.PlacementWithPatternGeometry, error) {
	var placementsWithPattern []PlacementWithPatternGeometryDB
	if err := r.db.SelectContext(
		ctx,
		&placementsWithPattern,
		listPlacementsQuery,
		projectSurfaceID,
		projectID,
		userID,
	); err != nil {
		return nil, fmt.Errorf(
			"list placements: %w",
			err,
		)
	}

	placements := make([]placementusecase.PlacementWithPatternGeometry, 0, len(placementsWithPattern))

	for _, item := range placementsWithPattern {
		polygon, err := r.geometryCodec.DecodeWKB(item.PatternGeometry)
		if err != nil {
			return nil, fmt.Errorf(
				"decode placement pattern geometry: %w",
				err,
			)
		}

		placements = append(placements, placementusecase.PlacementWithPatternGeometry{
			Placement: domainplacement.Placement{
				ID:               item.ID,
				ProjectSurfaceID: item.ProjectSurfaceID,
				ProjectPatternID: item.ProjectPatternID,
				X:                item.X,
				Y:                item.Y,
				Rotation:         item.Rotation,
				CreatedAt:        item.CreatedAt,
				UpdatedAt:        item.UpdatedAt,
			},
			PatternGeometry: polygon,
		})
	}

	return placements, nil
}

func (r *PlacementRepository) Update(
	ctx context.Context,
	placement domainplacement.Placement,
	projectID int64,
	userID int64,
) (domainplacement.Placement, error) {
	var placementNew PlacementRow
	if err := r.db.GetContext(
		ctx,
		&placementNew,
		updatePlacementQuery,
		placement.ID,
		projectID,
		userID,
		placement.X,
		placement.Y,
		placement.Rotation,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domainplacement.Placement{},
				domainplacement.ErrNotFound
		}

		return domainplacement.Placement{}, fmt.Errorf(
			"update placement: %w",
			err,
		)
	}

	return placementRowToDomain(placementNew), nil
}

func (r *PlacementRepository) ListForCollisionCheckExcluding(
	ctx context.Context,
	projectSurfaceID int64,
	projectID int64,
	userID int64,
	excludePlacementID int64,
) ([]placementusecase.PlacementWithPatternGeometry, error) {
	var rows []PlacementWithPatternGeometryDB

	if err := r.db.SelectContext(
		ctx,
		&rows,
		listPlacementsForCollisionCheckExcludingQuery,
		projectSurfaceID,
		projectID,
		userID,
		excludePlacementID,
	); err != nil {
		return nil, fmt.Errorf(
			"list placements for collision check: %w",
			err,
		)
	}

	placements := make([]placementusecase.PlacementWithPatternGeometry, 0, len(rows))

	for _, item := range rows {
		polygon, err := r.geometryCodec.DecodeWKB(item.PatternGeometry)
		if err != nil {
			return nil, fmt.Errorf(
				"decode placement pattern geometry: %w",
				err,
			)
		}

		placements = append(placements, placementusecase.PlacementWithPatternGeometry{
			Placement: domainplacement.Placement{
				ID:               item.ID,
				ProjectSurfaceID: item.ProjectSurfaceID,
				ProjectPatternID: item.ProjectPatternID,
				X:                item.X,
				Y:                item.Y,
				Rotation:         item.Rotation,
				CreatedAt:        item.CreatedAt,
				UpdatedAt:        item.UpdatedAt,
			},
			PatternGeometry: polygon,
		})
	}

	return placements, nil
}

func (r *PlacementRepository) Delete(
	ctx context.Context,
	placementID int64,
	projectID int64,
	userID int64,
) error {
	affected, err := execAffected(
		ctx,
		r.db,
		deletePlacementQuery,
		placementID,
		projectID,
		userID,
	)
	if err != nil {
		return fmt.Errorf("delete placement: %w", err)
	}

	if affected == 0 {
		return fmt.Errorf(
			"delete placement: %w",
			domainplacement.ErrNotFound,
		)
	}

	return nil
}

func (r *PlacementRepository) DeleteByProjectSurface(
	ctx context.Context,
	userID int64,
	projectID int64,
	projectSurfaceID int64,
) error {
	_, err := r.db.ExecContext(
		ctx,
		deletePlacementsQuery,
		projectSurfaceID,
		projectID,
		userID,
	)
	if err != nil {
		return fmt.Errorf("delete placement: %w", err)
	}

	return nil
}

func (r *PlacementRepository) HasActiveNesting(ctx context.Context, surfaceID int64) (bool, error) {
	var active bool
	err := r.db.GetContext(ctx, &active, `SELECT EXISTS (
		SELECT 1 FROM nesting_operations WHERE project_surface_id=$1
			AND (state='queued' OR (state='running' AND (lease_expires_at IS NULL OR lease_expires_at>clock_timestamp())))
	)`, surfaceID)
	return active, err
}
