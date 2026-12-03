package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	nestingrun "server_nesting_optimizer/internal/domain/nesting_run"
	"server_nesting_optimizer/internal/nesting"
)

type NestingRunRepository struct {
	db DBTX
}

func NewNestingRunRepository(
	db DBTX,
) *NestingRunRepository {
	return &NestingRunRepository{
		db: db,
	}
}

type NestingRunRow struct {
	ComputationStartedAt *time.Time `db:"computation_started_at"`
	Quality              []byte     `db:"quality"`
	OperationKey         *uuid.UUID `db:"operation_key"`
	Status               string     `db:"status"`
	StartedAt            *time.Time `db:"started_at"`
	FinishedAt           *time.Time `db:"finished_at"`
	ErrorCode            *string    `db:"error_code"`
	ErrorMessage         *string    `db:"error_message"`
	Parameters           []byte     `db:"parameters"`
	ID                   int64      `db:"id"`
	ProjectSurfaceID     int64      `db:"project_surface_id"`
	Algorithm            string     `db:"algorithm"`
	KeepExisting         bool       `db:"keep_existing"`
	RequestedCount       int        `db:"requested_count"`
	PlacedCount          *int       `db:"placed_count"`
	SurfaceArea          *float64   `db:"surface_area"`
	PlacedArea           *float64   `db:"placed_area"`
	Utilization          *float64   `db:"utilization"`
	DurationMS           *int64     `db:"duration_ms"`
	CreatedAt            time.Time  `db:"created_at"`
}

func (r *NestingRunRepository) Create(
	ctx context.Context,
	input nestingrun.NestingRun,
) (nestingrun.NestingRun, error) {
	var row NestingRunRow
	var durationMS *int64
	if input.Duration != nil {
		value := input.Duration.Milliseconds()
		durationMS = &value
	}

	quality, err := json.Marshal(input.Quality)
	if err != nil {
		return nestingrun.NestingRun{}, err
	}
	if err := r.db.GetContext(
		ctx,
		&row,
		createNestingRun,
		input.ProjectSurfaceID,
		input.Algorithm,
		input.KeepExisting,
		input.RequestedCount,
		input.PlacedCount,
		input.SurfaceArea,
		input.PlacedArea,
		input.Utilization,
		durationMS,
		string(input.Parameters),
		string(quality),
	); err != nil {
		return nestingrun.NestingRun{}, fmt.Errorf(
			"create nesting run: %w",
			err,
		)
	}

	return nestingRunRowToDomain(row)
}

func nestingRunRowToDomain(
	row NestingRunRow,
) (nestingrun.NestingRun, error) {
	var quality *nesting.RunQuality
	if len(row.Quality) != 0 {
		if err := json.Unmarshal(row.Quality, &quality); err != nil {
			return nestingrun.NestingRun{}, err
		}
	}
	var duration *time.Duration
	if row.DurationMS != nil {
		value := time.Duration(*row.DurationMS) * time.Millisecond
		duration = &value
	}
	return nestingrun.NestingRun{
		Quality:              quality,
		ComputationStartedAt: row.ComputationStartedAt,
		OperationKey:         row.OperationKey,
		Status:               row.Status,
		StartedAt:            row.StartedAt,
		FinishedAt:           row.FinishedAt,
		ErrorCode:            row.ErrorCode,
		ErrorMessage:         row.ErrorMessage,
		Parameters:           row.Parameters,
		ID:                   row.ID,
		ProjectSurfaceID:     row.ProjectSurfaceID,
		Algorithm:            nesting.Algorithm(row.Algorithm),
		KeepExisting:         row.KeepExisting,
		RequestedCount:       row.RequestedCount,
		PlacedCount:          row.PlacedCount,
		SurfaceArea:          row.SurfaceArea,
		PlacedArea:           row.PlacedArea,
		Utilization:          row.Utilization,
		Duration:             duration,
		CreatedAt:            row.CreatedAt,
	}, nil
}

func (r *NestingRunRepository) List(ctx context.Context, userID, projectID, surfaceID int64, limit, offset int) ([]nestingrun.NestingRun, error) {
	// Reconcile expired claims before reading; the next statement sees their
	// committed terminal states even if no client queried the operation UUID.
	if err := NewNestingOperationRepository(r.db).FinalizeExpiredForSurface(ctx, userID, projectID, surfaceID); err != nil {
		return nil, err
	}
	rows := make([]NestingRunRow, 0)
	err := r.db.SelectContext(ctx, &rows, `
 SELECT n.id,n.project_surface_id,n.algorithm,n.keep_existing,n.requested_count,n.placed_count,
        n.surface_area,n.placed_area,n.utilization,n.duration_ms,n.created_at,n.parameters,
        n.operation_key,n.status,n.started_at,n.finished_at,n.error_code,n.error_message,n.quality,n.computation_started_at
 FROM nesting_runs n
 JOIN project_surfaces s ON s.id=n.project_surface_id
 JOIN projects p ON p.id=s.project_id
 WHERE p.user_id=$1 AND p.id=$2 AND s.id=$3
 ORDER BY n.created_at DESC, n.id DESC LIMIT $4 OFFSET $5`, userID, projectID, surfaceID, limit, offset)
	if err != nil {
		return nil, err
	}
	result := make([]nestingrun.NestingRun, 0, len(rows))
	for _, row := range rows {
		run, err := nestingRunRowToDomain(row)
		if err != nil {
			return nil, err
		}
		result = append(result, run)
	}
	return result, nil
}
