package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	nestingcase "server_nesting_optimizer/internal/usecase/nesting"
	"server_nesting_optimizer/pkg/apperror"
)

// Enqueue runs inside the existing project transaction. The database-level
// advisory lock serializes capacity checks without holding it during a job.
func (r *NestingOperationRepository) Enqueue(ctx context.Context, input nestingcase.RunNestingInput, key uuid.UUID, hash, snapshot []byte, capacity int) (bool, error) {
	if _, err := r.db.ExecContext(ctx, `SELECT pg_advisory_xact_lock(198324712, 4)`); err != nil {
		return false, apperror.Internal("lock nesting admission", err)
	}
	if err := r.FinalizeExpiredForSurface(ctx, input.UserID, input.ProjectID, input.ProjectSurfaceID); err != nil {
		return false, apperror.Internal("reconcile expired nesting job", err)
	}
	var counts struct {
		Total   int `db:"total"`
		Surface int `db:"surface"`
	}
	if err := r.db.GetContext(ctx, &counts, `SELECT count(*) AS total,
	    count(*) FILTER (WHERE project_surface_id=$1) AS surface FROM nesting_operations
	    WHERE state='queued' OR (state='running' AND (lease_expires_at IS NULL OR lease_expires_at>clock_timestamp()))`, input.ProjectSurfaceID); err != nil {
		return false, apperror.Internal("read nesting admission", err)
	}
	if counts.Surface > 0 {
		return false, apperror.Conflict("nesting is already active on this surface")
	}
	if counts.Total >= capacity {
		return false, &apperror.AppError{Code: apperror.AppCodeOverloaded, Message: "nesting capacity is full"}
	}
	parameters, err := json.Marshal(input)
	if err != nil {
		return false, err
	}
	requested := 0
	for _, p := range input.Patterns {
		requested += p.Quantity
	}
	var inserted bool
	err = r.db.GetContext(ctx, &inserted, `WITH queued AS (
	  INSERT INTO nesting_operations(project_surface_id,operation_key,request_hash,snapshot_hash,response,state)
	  VALUES($1,$2,$3,$4,'{"Status":"queued"}','queued')
	  ON CONFLICT DO NOTHING RETURNING project_surface_id,operation_key
	), history AS (
	  INSERT INTO nesting_runs(project_surface_id,operation_key,algorithm,keep_existing,requested_count,parameters,status,started_at)
	  SELECT project_surface_id,operation_key,$5,$6,$7,$8::jsonb,'queued',clock_timestamp() FROM queued
	)
	SELECT EXISTS(SELECT 1 FROM queued)`, input.ProjectSurfaceID, key, hash, snapshot, input.Algorithm, input.KeepExisting, requested, string(parameters))
	if err != nil {
		return false, apperror.Internal("register nesting job", err)
	}
	return inserted, nil
}

func (r *NestingOperationRepository) Claim(ctx context.Context, token uuid.UUID, lease time.Duration, limit int) (*nestingcase.QueuedJob, error) {
	scoped, ok := r.db.(*ScopedDB)
	if !ok {
		return nil, errors.New("nesting claim requires the scoped database")
	}
	tx, err := scoped.DB.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	txContext := context.WithValue(ctx, projectTransactionKey{}, tx)
	var acquired bool
	if err := tx.GetContext(txContext, &acquired, `SELECT pg_try_advisory_xact_lock(198324712, 4)`); err != nil || !acquired {
		return nil, err
	}

	// A separate statement at READ COMMITTED observes claims committed by
	// the previous lock owner. No two backend pools can overbook the limit.
	var running int
	if err := tx.GetContext(txContext, &running, `SELECT count(*) FROM nesting_operations WHERE state='running'
	    AND (lease_expires_at IS NULL OR lease_expires_at>clock_timestamp())`); err != nil || running >= limit {
		return nil, err
	}
	job, err := r.claim(txContext, token, lease)
	if err != nil || job == nil {
		return nil, err
	}
	return job, tx.Commit()
}

func (r *NestingOperationRepository) claim(ctx context.Context, token uuid.UUID, lease time.Duration) (*nestingcase.QueuedJob, error) {
	var row struct {
		SurfaceID  int64     `db:"project_surface_id"`
		Key        uuid.UUID `db:"operation_key"`
		Parameters []byte    `db:"parameters"`
		Snapshot   []byte    `db:"snapshot_hash"`
	}
	err := r.db.GetContext(ctx, &row, `WITH picked AS (
	  SELECT o.project_surface_id,o.operation_key
	  FROM nesting_operations o JOIN nesting_runs h USING(project_surface_id,operation_key)
	  WHERE o.state='queued' AND NOT o.cancel_requested AND h.status='queued'
	    AND NOT EXISTS (SELECT 1 FROM nesting_operations old WHERE old.project_surface_id=o.project_surface_id
	      AND old.state='running' AND (old.lease_expires_at IS NULL OR old.lease_expires_at>clock_timestamp()))
	  ORDER BY h.started_at,o.project_surface_id,o.operation_key LIMIT 1 FOR UPDATE OF o SKIP LOCKED
	), claimed AS (
	  UPDATE nesting_operations o SET state='running',response='{"Status":"running"}',
	    lease_token=$1,lease_expires_at=clock_timestamp()+($2*interval '1 millisecond')
	  FROM picked p WHERE o.project_surface_id=p.project_surface_id AND o.operation_key=p.operation_key
	    AND o.state='queued' AND NOT o.cancel_requested
	  RETURNING o.project_surface_id,o.operation_key,o.snapshot_hash
	), history AS (
	  UPDATE nesting_runs h SET status='running',computation_started_at=clock_timestamp()
	  FROM claimed c WHERE h.project_surface_id=c.project_surface_id AND h.operation_key=c.operation_key
	  RETURNING h.project_surface_id,h.operation_key,h.parameters
	) SELECT c.project_surface_id,c.operation_key,c.snapshot_hash,h.parameters
	  FROM claimed c JOIN history h USING(project_surface_id,operation_key)`, token, lease.Milliseconds())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &nestingcase.QueuedJob{SurfaceID: row.SurfaceID, OperationKey: row.Key, Token: token, Parameters: row.Parameters, SnapshotHash: row.Snapshot}, nil
}

func (r *NestingOperationRepository) Renew(ctx context.Context, surfaceID int64, key, token uuid.UUID, lease time.Duration) (bool, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE nesting_operations
	    SET lease_expires_at=clock_timestamp()+($4*interval '1 millisecond')
	    WHERE project_surface_id=$1 AND operation_key=$2 AND lease_token=$3
	    AND state='running' AND NOT cancel_requested AND lease_expires_at>clock_timestamp()`,
		surfaceID, key, token, lease.Milliseconds())
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (r *NestingOperationRepository) ActiveKey(ctx context.Context, surfaceID int64) (uuid.UUID, error) {
	var key uuid.UUID
	err := r.db.GetContext(ctx, &key, `SELECT operation_key FROM nesting_operations WHERE project_surface_id=$1
	    AND (state='queued' OR (state='running' AND (lease_expires_at IS NULL OR lease_expires_at>clock_timestamp())))
	    ORDER BY (snapshot_hash IS NOT NULL) DESC,operation_key LIMIT 1`, surfaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, nil
	}
	return key, err
}
