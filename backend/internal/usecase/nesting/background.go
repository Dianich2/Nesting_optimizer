package nesting

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	projecttransaction "server_nesting_optimizer/internal/usecase/project_transaction"
	"server_nesting_optimizer/pkg/apperror"
)

const jobLease = 15 * time.Second

type QueuedJob struct {
	OperationKey uuid.UUID
	Token        uuid.UUID
	SurfaceID    int64
	Parameters   []byte
	SnapshotHash []byte
}

type JobRepository interface {
	Enqueue(context.Context, RunNestingInput, uuid.UUID, []byte, []byte, int) (bool, error)
	Claim(context.Context, uuid.UUID, time.Duration, int) (*QueuedJob, error)
	Renew(context.Context, int64, uuid.UUID, uuid.UUID, time.Duration) (bool, error)
	ActiveKey(context.Context, int64) (uuid.UUID, error)
}

// BackgroundQueue owns a fixed number of consumers. PostgreSQL holds queued
// work until a consumer acquires a fenced lease. It also bounds admission
// across processes connected to the same application database.
type BackgroundQueue struct {
	uc       *RunNestingUseCase
	repo     JobRepository
	capacity int
	workers  int
	log      *slog.Logger
	wake     chan struct{}
	ctx      context.Context
	cancel   context.CancelCauseFunc
	start    sync.Once
	wait     sync.WaitGroup
}

func (uc *RunNestingUseCase) EnableBackground(repo JobRepository, workers, queued int, log *slog.Logger) *BackgroundQueue {
	if workers < 1 {
		workers = 2
	}
	if log == nil {
		log = slog.Default()
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	queue := &BackgroundQueue{
		uc: uc, repo: repo, workers: workers, capacity: workers + max(0, queued), log: log,
		wake: make(chan struct{}, workers), ctx: ctx, cancel: cancel,
	}
	uc.Background = queue
	return queue
}

func (q *BackgroundQueue) Start() {
	q.start.Do(func() {
		for range q.workers {
			q.wait.Go(q.work)
		}
	})
}

func (q *BackgroundQueue) Stop() {
	q.cancel(interrupted())
	// Synchronize with Start before waiting, including shutdown before Run.
	q.start.Do(func() {})
	q.wait.Wait()
}

func interrupted() error {
	return &apperror.AppError{Code: apperror.AppCodeInterrupted, Message: "nesting execution interrupted"}
}

func (q *BackgroundQueue) notify() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (uc *RunNestingUseCase) Submit(ctx context.Context, input RunNestingInput, rawKey string) (OperationStatus, error) {
	if details := input.Validate(); len(details) != 0 {
		return OperationStatus{}, apperror.Validation("validation failed", details...)
	}
	if uc.Background.ctx.Err() != nil {
		return OperationStatus{}, &apperror.AppError{Code: apperror.AppCodeOverloaded, Message: "nesting is shutting down"}
	}
	key := uuid.New()
	if rawKey != "" {
		parsed, err := parseOperationKey(rawKey)
		if err != nil {
			return OperationStatus{}, err
		}
		key = parsed
	}
	hash, err := Fingerprint(input)
	if err != nil {
		return OperationStatus{}, apperror.Internal("encode nesting parameters", err)
	}
	if _, err := uc.projectSurfaceRepository.GetByID(ctx, input.UserID, input.ProjectID, input.ProjectSurfaceID); err != nil {
		return OperationStatus{}, operationSurfaceError(err)
	}
	saved, err := uc.replayStatus(ctx, input.ProjectSurfaceID, key, hash[:])
	if err != nil || saved.Status != "unknown" {
		return saved, err
	}

	// The project lock makes accepting a snapshot and inserting its receipt
	// atomic with manual mutations, bulk operations and final saves.
	status, err := projecttransaction.Run(ctx, uc.Transactions, input.ProjectID, input.UserID, func(ctx context.Context) (OperationStatus, error) {
		saved, err := uc.replayStatus(ctx, input.ProjectSurfaceID, key, hash[:])
		if err != nil || saved.Status != "unknown" {
			return saved, err
		}
		snapshot, err := uc.loadSnapshot(ctx, input)
		if err != nil {
			return OperationStatus{}, err
		}
		_, err = uc.Background.repo.Enqueue(ctx, input, key, hash[:], snapshot.Hash[:], uc.Background.capacity)
		if err != nil {
			return OperationStatus{}, err
		}
		return uc.replayStatus(ctx, input.ProjectSurfaceID, key, hash[:])
	})
	if err == nil && status.Status == "queued" {
		uc.Background.notify()
	}
	return status, err
}

func (uc *RunNestingUseCase) replayStatus(ctx context.Context, surfaceID int64, key uuid.UUID, hash []byte) (OperationStatus, error) {
	storedHash, status, err := uc.Operations.Find(ctx, surfaceID, key)
	if err != nil {
		return OperationStatus{}, apperror.Internal("read nesting operation", err)
	}
	if status == nil {
		return OperationStatus{Status: "unknown"}, nil
	}
	if !bytes.Equal(storedHash, hash) {
		return OperationStatus{}, apperror.Conflict("idempotency key already used for different nesting parameters")
	}
	if status.ResultExpired {
		return OperationStatus{}, resultExpired()
	}
	return *status, nil
}

func (uc *RunNestingUseCase) ActiveOperation(ctx context.Context, userID, projectID, surfaceID int64) (OperationStatus, error) {
	if _, err := uc.projectSurfaceRepository.GetByID(ctx, userID, projectID, surfaceID); err != nil {
		return OperationStatus{}, operationSurfaceError(err)
	}
	if uc.Background == nil {
		return OperationStatus{Status: "unknown"}, nil
	}
	key, err := uc.Background.repo.ActiveKey(ctx, surfaceID)
	if err != nil {
		return OperationStatus{}, apperror.Internal("read active nesting operation", err)
	}
	if key == uuid.Nil {
		return OperationStatus{Status: "unknown"}, nil
	}
	return uc.GetOperation(ctx, userID, projectID, surfaceID, key.String())
}

func (q *BackgroundQueue) work() {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-q.ctx.Done():
			return
		case <-q.wake:
		case <-timer.C:
		}
		if q.ctx.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(q.ctx, 5*time.Second)
		job, err := q.repo.Claim(ctx, uuid.New(), jobLease, q.workers)
		cancel()
		switch {
		case err != nil:
			if q.ctx.Err() == nil {
				q.log.Warn("claim nesting job failed")
			}
			timer.Reset(time.Second)
		case job == nil:
			timer.Reset(400 * time.Millisecond)
		default:
			q.run(*job)
			timer.Reset(0)
		}
	}
}

func (q *BackgroundQueue) run(job QueuedJob) {
	ctx, cancel := context.WithCancelCause(q.ctx)
	defer cancel(nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(400 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				io, stop := context.WithTimeout(ctx, 2*time.Second)
				active, err := q.repo.Renew(io, job.SurfaceID, job.OperationKey, job.Token, jobLease)
				stop()
				if err != nil || !active {
					cancel(interrupted())
					return
				}
			}
		}
	}()
	err := q.uc.executeJob(ctx, job)
	if err != nil && context.Cause(ctx) != nil {
		err = context.Cause(ctx)
	}
	cancel(nil)
	<-done
	if err != nil {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		failure := terminalFailure(err, context.Background())
		if err := q.uc.Operations.Finish(cleanup, job.SurfaceID, job.OperationKey, job.Token, OperationStatus{Status: "failed", Failure: failure}); err != nil {
			q.log.Warn("finalize nesting job failed")
		}
	}
}

func (uc *RunNestingUseCase) executeJob(ctx context.Context, job QueuedJob) (runErr error) {
	defer func() {
		if failure := recover(); failure != nil {
			runErr = apperror.Internal("nesting worker panicked", fmt.Errorf("%v", failure))
		}
	}()
	input, err := decodeQueuedInput(job)
	if err != nil {
		return apperror.Internal("invalid saved nesting job", err)
	}
	read, stop := context.WithTimeout(ctx, 10*time.Second)
	snapshot, err := uc.prepare(read, input)
	stop()
	if err != nil {
		return err
	}
	if !bytes.Equal(job.SnapshotHash, snapshot.Hash[:]) {
		return &apperror.AppError{Code: apperror.AppCodeStale, Message: "nesting source data changed; recalculate"}
	}
	computed, err := uc.calculateSnapshot(ctx, input, snapshot)
	if err != nil {
		return err
	}
	_, err = uc.commit(ctx, input, computed, func(tx context.Context, result RunNestingOutput) error {
		return uc.Operations.Finish(tx, job.SurfaceID, job.OperationKey, job.Token, OperationStatus{Status: "completed", Result: &result})
	})
	return err
}

func decodeQueuedInput(job QueuedJob) (RunNestingInput, error) {
	var input RunNestingInput
	if err := json.Unmarshal(job.Parameters, &input); err != nil {
		return input, err
	}
	if input.ProjectSurfaceID != job.SurfaceID || len(job.SnapshotHash) != 32 {
		return input, fmt.Errorf("saved job identity mismatch")
	}
	input.OperationKey = job.OperationKey
	return input, nil
}
