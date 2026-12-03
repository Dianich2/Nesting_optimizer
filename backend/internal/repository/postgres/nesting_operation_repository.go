package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/lib/pq"
	domainprojectsurface "server_nesting_optimizer/internal/domain/project_surface"
	nestingcase "server_nesting_optimizer/internal/usecase/nesting"
	"server_nesting_optimizer/pkg/apperror"
	"time"
)

type NestingOperationRepository struct {
	db DBTX
}

func NewNestingOperationRepository(db DBTX) *NestingOperationRepository {
	return &NestingOperationRepository{db: db}
}

func (r *NestingOperationRepository) Reserve(ctx context.Context, surfaceID int64, key uuid.UUID, hash []byte, token uuid.UUID, expires time.Time, inputs ...nestingcase.RunNestingInput) (bool, error) {
	var parameters any
	var algorithm string
	var keep bool
	var requested int
	if len(inputs) > 0 {
		input := inputs[0]
		encoded, err := json.Marshal(input)
		if err != nil {
			return false, err
		}
		parameters = string(encoded)
		algorithm = string(input.Algorithm)
		keep = input.KeepExisting
		for _, p := range input.Patterns {
			requested += p.Quantity
		}
	}
	var owned bool
	err := r.db.GetContext(ctx, &owned, `WITH registered AS (
 INSERT INTO nesting_operations(project_surface_id,operation_key,request_hash,response,state,lease_token,lease_expires_at)
 VALUES($1,$2,$3,'{"Status":"running"}','running',$4,clock_timestamp()+($5*interval '1 millisecond')) ON CONFLICT DO NOTHING RETURNING project_surface_id,operation_key
 ), history AS (
 INSERT INTO nesting_runs(project_surface_id,operation_key,algorithm,keep_existing,requested_count,parameters,status,started_at)
 SELECT project_surface_id,operation_key,$7,$8,$9,$6::jsonb,'running',clock_timestamp() FROM registered WHERE $6::jsonb IS NOT NULL RETURNING id
 ) SELECT EXISTS(SELECT 1 FROM registered)`, surfaceID, key, hash, token, max(int64(0), time.Until(expires).Milliseconds()), parameters, algorithm, keep, requested)
	// Deletion may win after the use case's ownership read. Only this exact FK
	// denotes a missing surface; other SQL failures remain internal errors.
	var sqlErr *pq.Error
	if errors.As(err, &sqlErr) && sqlErr.Code == "23503" &&
		(sqlErr.Constraint == "nesting_operations_project_surface_id_fkey" || sqlErr.Constraint == "nesting_runs_project_surface_id_fkey") {
		return false, domainprojectsurface.ErrNotFound
	}
	return owned, err
}

// FinalizeExpired is shared by status reads and can be called by a future worker.
// A single statement locks the operation first and updates its history atomically.
func (r *NestingOperationRepository) FinalizeExpired(ctx context.Context, surfaceID int64, key uuid.UUID) error {
	return r.finalizeExpired(ctx, surfaceID, &key, 0, 0)
}

// FinalizeExpiredForSurface reconciles abandoned jobs before listing history.
// Ownership is checked in the statement itself, not only by the caller.
func (r *NestingOperationRepository) FinalizeExpiredForSurface(ctx context.Context, userID, projectID, surfaceID int64) error {
	return r.finalizeExpired(ctx, surfaceID, nil, userID, projectID)
}

func (r *NestingOperationRepository) finalizeExpired(ctx context.Context, surfaceID int64, key *uuid.UUID, userID, projectID int64) error {
	_, err := r.expire(ctx, surfaceID, key, userID, projectID, nil, false)
	return err
}

// ExpireBatch never waits for a row owned by another finalizer/COMMIT.
func (r *NestingOperationRepository) ExpireBatch(ctx context.Context, limit int) (int, error) {
	return r.expire(ctx, 0, nil, 0, 0, limit, true)
}

func (r *NestingOperationRepository) expire(ctx context.Context, surfaceID int64, key *uuid.UUID, userID, projectID int64, limit any, global bool) (int, error) {
	lock := "FOR UPDATE"
	if global {
		lock += " SKIP LOCKED"
	}
	var count int
	err := r.db.GetContext(ctx, &count, `WITH cutoff AS MATERIALIZED(SELECT clock_timestamp() AS ts), picked AS MATERIALIZED (
 SELECT project_surface_id,operation_key FROM nesting_operations
 WHERE state='running' AND lease_expires_at<=(SELECT ts FROM cutoff)
 AND ($6 OR (project_surface_id=$1 AND (($2::uuid IS NOT NULL AND operation_key=$2::uuid) OR
 ($2::uuid IS NULL AND EXISTS(SELECT 1 FROM project_surfaces s JOIN projects p ON p.id=s.project_id WHERE s.id=$1 AND p.id=$3 AND p.user_id=$4)))))
 ORDER BY lease_expires_at,project_surface_id,operation_key LIMIT $5 `+lock+`
 ), expired AS (
 UPDATE nesting_operations o SET state='failed',finished_at=clock_timestamp(),
 response=CASE WHEN o.snapshot_hash IS NOT NULL AND o.cancel_requested THEN
 '{"Status":"failed","Failure":{"Code":"nesting_cancelled","Message":"nesting was cancelled"}}'::jsonb
 WHEN o.snapshot_hash IS NOT NULL THEN '{"Status":"failed","Failure":{"Code":"nesting_interrupted","Message":"nesting worker lease was lost"}}'::jsonb ELSE '{"Status":"failed","Failure":{"Code":"nesting_timeout","Message":"nesting execution timed out"}}'::jsonb END
 FROM picked p WHERE o.project_surface_id=p.project_surface_id AND o.operation_key=p.operation_key
 AND o.state='running' AND o.lease_expires_at<=clock_timestamp()
 RETURNING o.project_surface_id,o.operation_key,o.finished_at,o.response
 ), history AS (
 UPDATE nesting_runs n SET status=CASE e.response->'Failure'->>'Code' WHEN 'nesting_timeout' THEN 'timeout' WHEN 'nesting_cancelled' THEN 'cancelled' ELSE 'failed' END,
 finished_at=e.finished_at,error_code=e.response->'Failure'->>'Code',error_message=e.response->'Failure'->>'Message'
 FROM expired e WHERE n.project_surface_id=e.project_surface_id AND n.operation_key=e.operation_key AND n.status='running' RETURNING n.id
 ) SELECT count(*) FROM expired`, surfaceID, key, projectID, userID, limit, global)
	return count, err
}

func (r *NestingOperationRepository) CompactBatch(ctx context.Context, limit int, retention time.Duration) (int, error) {
	var count int
	err := r.db.GetContext(ctx, &count, `WITH cutoff AS MATERIALIZED(SELECT clock_timestamp()-($2*interval '1 second') AS ts), picked AS MATERIALIZED (
 SELECT project_surface_id,operation_key FROM nesting_operations
 WHERE state IN ('completed','failed') AND finished_at IS NOT NULL AND result_purged_at IS NULL
 AND finished_at<=(SELECT ts FROM cutoff)
 ORDER BY finished_at,project_surface_id,operation_key LIMIT $1 FOR UPDATE SKIP LOCKED
 ), compacted AS (
 UPDATE nesting_operations o SET response=jsonb_build_object('Status',o.state,'ResultExpired',true),result_purged_at=clock_timestamp()
 FROM picked p WHERE o.project_surface_id=p.project_surface_id AND o.operation_key=p.operation_key
 AND o.state IN ('completed','failed') AND o.finished_at IS NOT NULL AND o.result_purged_at IS NULL
 AND o.finished_at<=(SELECT ts FROM cutoff) RETURNING o.operation_key
 ) SELECT count(*) FROM compacted`, limit, retention.Seconds())
	return count, err
}

func (r *NestingOperationRepository) Find(ctx context.Context, surfaceID int64, key uuid.UUID) ([]byte, *nestingcase.OperationStatus, error) {
	err := r.FinalizeExpired(ctx, surfaceID, key)
	if err != nil {
		return nil, nil, err
	}
	var row struct {
		Hash                 []byte         `db:"request_hash"`
		Response             []byte         `db:"response"`
		Algorithm            sql.NullString `db:"algorithm"`
		Requested            sql.NullInt64  `db:"requested_count"`
		Phase                sql.NullString `db:"status"`
		AcceptedAt           *time.Time     `db:"started_at"`
		ComputationStartedAt *time.Time     `db:"computation_started_at"`
		FinishedAt           *time.Time     `db:"finished_at"`
	}
	err = r.db.GetContext(ctx, &row, `SELECT o.request_hash,o.response,h.algorithm,h.requested_count,h.status,h.started_at,
	  h.computation_started_at, COALESCE(h.finished_at,o.finished_at) AS finished_at
	  FROM nesting_operations o LEFT JOIN nesting_runs h USING(project_surface_id,operation_key)
	  WHERE o.project_surface_id=$1 AND o.operation_key=$2`, surfaceID, key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var output nestingcase.OperationStatus
	if err = json.Unmarshal(row.Response, &output); err != nil {
		return nil, nil, err
	}
	output.Key, output.Algorithm, output.RequestedCount = key, row.Algorithm.String, int(row.Requested.Int64)
	output.AcceptedAt, output.ComputationStartedAt, output.FinishedAt = row.AcceptedAt, row.ComputationStartedAt, row.FinishedAt
	output.Phase = row.Phase.String
	return row.Hash, &output, nil
}

func (r *NestingOperationRepository) Finish(ctx context.Context, surfaceID int64, key, token uuid.UUID, status nestingcase.OperationStatus) error {
	response, err := json.Marshal(status)
	if err != nil {
		return err
	}
	var metrics any
	if status.Result != nil {
		encoded, e := json.Marshal(status.Result.Metrics)
		if e != nil {
			return e
		}
		metrics = string(encoded)
	}
	var duration int64
	if status.Result != nil {
		duration = status.Result.ComputationMS
	}
	var finalized bool
	err = r.db.GetContext(ctx, &finalized, `WITH finalized AS (
 UPDATE nesting_operations SET state=$4,finished_at=clock_timestamp(),response=CASE
 WHEN $4='failed' AND snapshot_hash IS NOT NULL AND cancel_requested THEN '{"Status":"failed","Failure":{"Code":"nesting_cancelled","Message":"nesting was cancelled"}}'::jsonb
 WHEN $4='failed' AND lease_expires_at<=clock_timestamp() AND snapshot_hash IS NOT NULL THEN '{"Status":"failed","Failure":{"Code":"nesting_interrupted","Message":"nesting worker lease was lost"}}'::jsonb
 WHEN $4='failed' AND lease_expires_at<=clock_timestamp() THEN '{"Status":"failed","Failure":{"Code":"nesting_timeout","Message":"nesting execution timed out"}}'::jsonb
 WHEN $4='failed' AND cancel_requested THEN '{"Status":"failed","Failure":{"Code":"nesting_cancelled","Message":"nesting was cancelled"}}'::jsonb
 ELSE $5::jsonb END
 WHERE project_surface_id=$1 AND operation_key=$2 AND lease_token=$3 AND state='running'
 AND ($4<>'completed' OR (NOT cancel_requested AND lease_expires_at>clock_timestamp()))
 RETURNING project_surface_id,operation_key,state,response,finished_at
 ), history AS (
 UPDATE nesting_runs n SET status=CASE WHEN f.state='completed' THEN 'completed' WHEN f.response->'Failure'->>'Code'='nesting_cancelled' THEN 'cancelled' WHEN f.response->'Failure'->>'Code'='nesting_timeout' THEN 'timeout' ELSE 'failed' END,
 finished_at=f.finished_at,
 placed_count=CASE WHEN f.state='completed' THEN ($6::jsonb->>'PlacedCount')::integer END,
 surface_area=CASE WHEN f.state='completed' THEN ($6::jsonb->>'SurfaceArea')::float8 END,
 placed_area=CASE WHEN f.state='completed' THEN ($6::jsonb->>'PlacedArea')::float8 END,
 utilization=CASE WHEN f.state='completed' THEN ($6::jsonb->>'Utilization')::float8 END,
 quality=CASE WHEN f.state='completed' THEN f.response->'Result'->'Quality' END,
 duration_ms=CASE WHEN f.state='completed' THEN $7::bigint END,
 error_code=CASE WHEN f.state='failed' THEN f.response->'Failure'->>'Code' END,
 error_message=CASE WHEN f.state='failed' THEN f.response->'Failure'->>'Message' END
 FROM finalized f WHERE n.project_surface_id=f.project_surface_id AND n.operation_key=f.operation_key AND n.status='running'
 RETURNING n.id
 ) SELECT EXISTS(SELECT 1 FROM finalized)`, surfaceID, key, token, status.Status, string(response), metrics, duration)

	if err != nil {
		return err
	}
	if !finalized {
		var row struct {
			Cancelled bool `db:"cancel_requested"`
			Expired   bool `db:"expired"`
		}
		lookup := r.db.GetContext(ctx, &row, `SELECT cancel_requested,lease_expires_at<=clock_timestamp() AS expired FROM nesting_operations WHERE project_surface_id=$1 AND operation_key=$2 AND lease_token=$3`, surfaceID, key, token)
		if errors.Is(lookup, sql.ErrNoRows) {
			return apperror.NotFound("nesting operation not found")
		}
		if lookup != nil {
			return lookup
		}
		if row.Expired {
			return &apperror.AppError{Code: apperror.AppCodeTimeout, Message: "nesting execution timed out"}
		}
		if row.Cancelled {
			return &apperror.AppError{Code: apperror.AppCodeCancelled, Message: "nesting was cancelled"}
		}
		return &apperror.AppError{Code: apperror.AppCodeInterrupted, Message: "nesting operation is no longer active"}
	}
	return nil
}

func (r *NestingOperationRepository) Cancel(ctx context.Context, surfaceID int64, key uuid.UUID) (bool, error) {
	var changed bool
	err := r.db.GetContext(ctx, &changed, `WITH marked AS (
	  UPDATE nesting_operations SET cancel_requested=TRUE,
	    state=CASE WHEN state='queued' THEN 'failed' ELSE state END,
	    finished_at=CASE WHEN state='queued' THEN clock_timestamp() ELSE finished_at END,
	    response=CASE WHEN state='queued'
	      THEN '{"Status":"failed","Failure":{"Code":"nesting_cancelled","Message":"nesting was cancelled"}}'::jsonb
	      ELSE response END
	  WHERE project_surface_id=$1 AND operation_key=$2 AND
	    (state='queued' OR (state='running' AND lease_expires_at>clock_timestamp()))
	  RETURNING project_surface_id,operation_key,state,finished_at
	), history AS (
	  UPDATE nesting_runs h SET status='cancelled',finished_at=m.finished_at,
	    error_code='nesting_cancelled',error_message='nesting was cancelled'
	  FROM marked m WHERE h.project_surface_id=m.project_surface_id AND h.operation_key=m.operation_key
	    AND m.state='failed' AND h.status='queued'
	) SELECT EXISTS(SELECT 1 FROM marked)`, surfaceID, key)
	return changed, err
}

func (r *NestingOperationRepository) CancellationRequested(ctx context.Context, surfaceID int64, key, token uuid.UUID) (bool, error) {
	var active bool
	err := r.db.GetContext(ctx, &active, `SELECT state='running' AND NOT cancel_requested AND lease_expires_at>clock_timestamp() FROM nesting_operations WHERE project_surface_id=$1 AND operation_key=$2 AND lease_token=$3`, surfaceID, key, token)
	if errors.Is(err, sql.ErrNoRows) {
		return false, apperror.NotFound("nesting operation not found")
	}
	return !active, err
}
