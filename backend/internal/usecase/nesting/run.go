package nesting

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	domaingeometry "server_nesting_optimizer/internal/domain/geometry"
	nestingrun "server_nesting_optimizer/internal/domain/nesting_run"
	domainplacement "server_nesting_optimizer/internal/domain/placement"
	projectpattern "server_nesting_optimizer/internal/domain/project_pattern"
	domainprojectsurface "server_nesting_optimizer/internal/domain/project_surface"
	"server_nesting_optimizer/internal/geometry"
	"server_nesting_optimizer/internal/nesting"
	geometryerror "server_nesting_optimizer/internal/usecase/geometry_error"
	projecttransaction "server_nesting_optimizer/internal/usecase/project_transaction"
	"server_nesting_optimizer/pkg/apperror"
	"sort"
	"time"
)

type RunNestingUseCase struct {
	Background               *BackgroundQueue
	Budgets                  InputBudget
	Limiter                  *ComputeLimiter
	History                  HistoryRepository
	Operations               OperationRepository
	Transactions             projecttransaction.Executor
	projectSurfaceRepository ProjectSurfaceRepository
	projectPatternRepository ProjectPatternRepository
	placementRepository      PlacementRepository
	geometryEngine           geometry.Engine
	optimizerRegistry        *nesting.OptimizerRegistry
	unitOfWork               UnitOfWork
}

func NewRunNestingUseCase(
	projectSurfaceRepository ProjectSurfaceRepository,
	projectPatternRepository ProjectPatternRepository,
	placementRepository PlacementRepository,
	geometryEngine geometry.Engine,
	optimizerRegistry *nesting.OptimizerRegistry,
	unitOfWork UnitOfWork,
) *RunNestingUseCase {
	return &RunNestingUseCase{
		Limiter:                  NewComputeLimiter(2, 4),
		projectSurfaceRepository: projectSurfaceRepository,
		projectPatternRepository: projectPatternRepository,
		placementRepository:      placementRepository,
		geometryEngine:           geometryEngine,
		optimizerRegistry:        optimizerRegistry,
		unitOfWork:               unitOfWork,
	}
}

type preparedPlacement struct {
	Placement domainplacement.Placement
	Geometry  domaingeometry.Polygon
}

func (uc *RunNestingUseCase) Execute(
	ctx context.Context,
	input RunNestingInput,
) (RunNestingOutput, error) {
	return uc.ExecuteWithKey(ctx, input, "")
}

func (uc *RunNestingUseCase) ExecuteWithKey(ctx context.Context, input RunNestingInput, rawKey string) (RunNestingOutput, error) {
	if rawKey != "" {
		key, err := parseOperationKey(rawKey)
		if err != nil {
			return RunNestingOutput{}, err
		}
		return uc.runOperation(ctx, input, key)
	}
	return uc.runOperation(ctx, input, uuid.New())
}

type calculatedLayout struct {
	quality    nesting.RunQuality
	result     nesting.Result
	placements []preparedPlacement
	duration   time.Duration
	snapshot   preparedSnapshot
}

type preparedSnapshot struct {
	Placements []domainplacement.CollisionPlacement
	Problem    nesting.Problem
	Hash       [32]byte
}

func (uc *RunNestingUseCase) prepare(ctx context.Context, input RunNestingInput) (preparedSnapshot, error) {
	return projecttransaction.Run(ctx, uc.Transactions, input.ProjectID, input.UserID, func(ctx context.Context) (preparedSnapshot, error) {
		return uc.loadSnapshot(ctx, input)
	})
}

func (uc *RunNestingUseCase) loadSnapshot(ctx context.Context, input RunNestingInput) (preparedSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return preparedSnapshot{}, err
	}
	if details := input.Validate(); len(details) > 0 {
		return preparedSnapshot{}, apperror.Validation("validation failed", details...)
	}

	if uc.Budgets != nil {
		if err := uc.Budgets.CheckNestingBudget(ctx, input); err != nil {
			return preparedSnapshot{}, err
		}
	}

	projectSurface, err := uc.projectSurfaceRepository.GetByID(
		ctx,
		input.UserID,
		input.ProjectID,
		input.ProjectSurfaceID,
	)
	if err != nil {
		if errors.Is(err, domainprojectsurface.ErrNotFound) {
			return preparedSnapshot{}, apperror.NotFound(
				"project surface not found",
			)
		}

		if errors.Is(err, context.Canceled) {
			return preparedSnapshot{}, fmt.Errorf(
				"run nesting: %w",
				err,
			)
		}

		if errors.Is(err, context.DeadlineExceeded) {
			return preparedSnapshot{}, fmt.Errorf(
				"run nesting: %w",
				err,
			)
		}

		return preparedSnapshot{}, apperror.Internal(
			"failed to get project surface by id",
			err,
		)
	}

	projectPatternIDs := make([]int64, 0, len(input.Patterns))
	for _, projectPattern := range input.Patterns {
		projectPatternIDs = append(projectPatternIDs, projectPattern.ProjectPatternID)
	}

	projectPatternsFromRepository, err := uc.projectPatternRepository.GetByIDs(
		ctx,
		input.UserID,
		input.ProjectID,
		projectPatternIDs,
	)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return preparedSnapshot{}, fmt.Errorf(
				"run nesting: %w",
				err,
			)
		}

		if errors.Is(err, context.DeadlineExceeded) {
			return preparedSnapshot{}, fmt.Errorf(
				"run nesting: %w",
				err,
			)
		}

		return preparedSnapshot{}, apperror.Internal(
			"failed to get project patterns",
			err,
		)
	}

	foundIDs := make(map[int64]projectpattern.ProjectPattern)

	for _, projectPatternRepo := range projectPatternsFromRepository {
		foundIDs[projectPatternRepo.ID] = projectPatternRepo
	}

	for _, reqProjectPattern := range input.Patterns {
		_, ok := foundIDs[reqProjectPattern.ProjectPatternID]

		if !ok {
			return preparedSnapshot{}, apperror.NotFound(
				"project pattern not found",
			)
		}
	}

	var collisionPlacements []domainplacement.CollisionPlacement
	{
		collisionPlacements, err = uc.placementRepository.ListForCollisionCheck(
			ctx,
			input.ProjectSurfaceID,
			input.ProjectID,
			input.UserID,
		)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return preparedSnapshot{}, fmt.Errorf(
					"run nesting: %w",
					err,
				)
			}

			if errors.Is(err, context.DeadlineExceeded) {
				return preparedSnapshot{}, fmt.Errorf(
					"run nesting: %w",
					err,
				)
			}

			return preparedSnapshot{}, apperror.Internal(
				"failed to get collision placements",
				err,
			)
		}
	}

	sort.Slice(collisionPlacements, func(i, j int) bool { return collisionPlacements[i].ID < collisionPlacements[j].ID })
	problem, err := buildProblem(
		uc.geometryEngine,
		input,
		projectSurface.Geometry,
		projectPatternsFromRepository,
		nil,
	)
	if err != nil {
		return preparedSnapshot{}, apperror.Internal(
			"failed to build nesting problem",
			err,
		)
	}
	encoded, err := json.Marshal(struct {
		Problem    nesting.Problem
		Placements []domainplacement.CollisionPlacement
	}{problem, collisionPlacements})
	if err != nil {
		return preparedSnapshot{}, apperror.Internal("encode snapshot", err)
	}
	return preparedSnapshot{Problem: problem, Hash: sha256.Sum256(encoded), Placements: collisionPlacements}, nil
}

func (uc *RunNestingUseCase) calculate(ctx context.Context, input RunNestingInput) (layout calculatedLayout, calculationErr error) {
	defer func() {
		if failure := recover(); failure != nil {
			layout = calculatedLayout{}
			calculationErr = apperror.Internal("nesting calculation panicked", fmt.Errorf("%v", failure))
		}
	}()
	snapshot, err := uc.prepare(ctx, input)
	if err != nil {
		return calculatedLayout{}, err
	}
	return uc.calculateSnapshot(ctx, input, snapshot)
}

func (uc *RunNestingUseCase) calculateSnapshot(ctx context.Context, input RunNestingInput, snapshot preparedSnapshot) (layout calculatedLayout, calculationErr error) {
	optimizer, err := uc.optimizerRegistry.Get(input.Algorithm)
	if err != nil {
		return calculatedLayout{}, apperror.Validation("unsupported algorithm")
	}
	problem := snapshot.Problem
	if input.KeepExisting {
		for _, placement := range snapshot.Placements {
			if err := ctx.Err(); err != nil {
				return calculatedLayout{}, err
			}
			transformed, err := uc.geometryEngine.Transform(placement.PatternGeometry, placement.X, placement.Y, placement.Rotation)
			if err != nil {
				return calculatedLayout{}, apperror.Internal("prepare obstacle geometry", err)
			}
			problem.Obstacles = append(problem.Obstacles, transformed)
		}
	}
	snapshot.Problem = problem

	startAt := time.Now()

	result, err := optimizer.Optimize(
		ctx,
		problem,
	)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return calculatedLayout{}, fmt.Errorf(
				"run nesting: %w",
				err,
			)
		}

		if errors.Is(err, context.DeadlineExceeded) {
			return calculatedLayout{}, fmt.Errorf(
				"run nesting: %w",
				err,
			)
		}

		if errors.Is(err, geometry.ErrComplexity) {
			return calculatedLayout{}, geometryerror.Complexity(err)
		}
		return calculatedLayout{}, apperror.Internal(
			"failed to optimize nesting problem",
			err,
		)
	}

	duration := time.Since(startAt)
	preparedPlacements, err := validateResult(ctx, uc.geometryEngine, input.ProjectSurfaceID, problem, result)
	if err != nil {
		if errors.Is(err, geometry.ErrComplexity) {
			return calculatedLayout{}, geometryerror.Complexity(err)
		}
		return calculatedLayout{}, apperror.Internal("optimizer returned an invalid layout", err)
	}

	layout = calculatedLayout{result: result, placements: preparedPlacements, duration: duration, snapshot: snapshot}
	layout.quality, err = uc.measureQuality(layout, input.KeepExisting)
	if err != nil {
		return calculatedLayout{}, apperror.Internal("measure layout quality", err)
	}
	return layout, nil
}

func (uc *RunNestingUseCase) executeAndCommit(ctx context.Context, input RunNestingInput, finish func(context.Context, RunNestingOutput) error) (RunNestingOutput, error) {
	computed, err := uc.calculate(ctx, input)
	if err != nil {
		return RunNestingOutput{}, err
	}
	return uc.commit(ctx, input, computed, finish)
}

func (uc *RunNestingUseCase) commit(ctx context.Context, input RunNestingInput, computed calculatedLayout, finish func(context.Context, RunNestingOutput) error) (RunNestingOutput, error) {
	// Geometry is checked outside the write transaction. Under the final lock,
	// matching the complete source hash proves these same inputs are still valid.
	placements, err := validateResult(ctx, uc.geometryEngine, input.ProjectSurfaceID, computed.snapshot.Problem, computed.result)
	if err != nil {
		if errors.Is(err, geometry.ErrComplexity) {
			return RunNestingOutput{}, geometryerror.Complexity(err)
		}
		return RunNestingOutput{}, apperror.Internal("revalidate nesting result", err)
	}
	computed.placements = placements
	if uc.Background != nil {
		writeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		ctx = writeCtx
	}

	return projecttransaction.Run(ctx, uc.Transactions, input.ProjectID, input.UserID, func(ctx context.Context) (RunNestingOutput, error) {
		current, err := uc.loadSnapshot(ctx, input)
		if err != nil {
			return RunNestingOutput{}, err
		}
		if !bytes.Equal(current.Hash[:], computed.snapshot.Hash[:]) {
			return RunNestingOutput{}, &apperror.AppError{Code: apperror.AppCodeStale, Message: "nesting source data changed; recalculate"}
		}

		output, err := uc.persist(ctx, input, computed)
		if err != nil {
			return RunNestingOutput{}, err
		}
		if finish != nil {
			if err := finish(ctx, output); err != nil {
				return RunNestingOutput{}, err
			}
		}
		return output, nil
	})
}

func (uc *RunNestingUseCase) persist(ctx context.Context, input RunNestingInput, computed calculatedLayout) (RunNestingOutput, error) {
	var err error

	result := computed.result
	preparedPlacements := computed.placements

	parameters, err := json.Marshal(input)
	if err != nil {
		return RunNestingOutput{}, apperror.Internal("encode nesting history parameters", err)
	}
	nestingRun := nestingrun.NestingRun{
		Quality:          &computed.quality,
		Parameters:       parameters,
		ProjectSurfaceID: input.ProjectSurfaceID,
		Algorithm:        input.Algorithm,
		KeepExisting:     input.KeepExisting,

		RequestedCount: result.Metrics.RequestedCount,
		PlacedCount:    &result.Metrics.PlacedCount,
		SurfaceArea:    &result.Metrics.SurfaceArea,
		PlacedArea:     &result.Metrics.PlacedArea,
		Utilization:    &result.Metrics.Utilization,

		Duration: &computed.duration,
	}

	savedPlacements := make([]domainplacement.Placement, 0, len(result.Placements))

	err = uc.unitOfWork.WithinTransaction(
		ctx,
		func(repositories TransactionRepositories) error {
			if !input.KeepExisting {
				err := repositories.Placements.DeleteByProjectSurface(
					ctx,
					input.UserID,
					input.ProjectID,
					input.ProjectSurfaceID,
				)
				if err != nil {
					return fmt.Errorf("delete existing placements: %w", err)
				}
			}

			for _, placementToCreate := range preparedPlacements {
				savedPlacement, err := repositories.Placements.Create(
					ctx,
					placementToCreate.Placement,
					input.ProjectID,
					input.UserID,
				)
				if err != nil {
					return fmt.Errorf("create nesting placement: %w", err)
				}

				savedPlacements = append(savedPlacements, savedPlacement)
			}

			if input.OperationKey == uuid.Nil {
				_, err := repositories.NestingRuns.Create(
					ctx,
					nestingRun,
				)
				if err != nil {
					return fmt.Errorf("create nesting run: %w", err)
				}

			}
			return nil
		},
	)
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled):
			return RunNestingOutput{}, fmt.Errorf(
				"run nesting: %w",
				err,
			)

		case errors.Is(err, context.DeadlineExceeded):
			return RunNestingOutput{}, fmt.Errorf(
				"run nesting: %w",
				err,
			)

		default:
			return RunNestingOutput{}, apperror.Internal(
				"failed to persist nesting result",
				err,
			)
		}
	}

	runNestingOutput := RunNestingOutput{
		Quality:    &computed.quality,
		Placements: make([]PlacementItem, 0, len(savedPlacements)),
		Unplaced:   result.Unplaced,
		Metrics:    result.Metrics,
	}

	for i, savedPlacement := range savedPlacements {
		preparedPlacement := preparedPlacements[i]

		runNestingOutput.Placements = append(
			runNestingOutput.Placements,
			PlacementItem{
				ID:               savedPlacement.ID,
				ProjectSurfaceID: savedPlacement.ProjectSurfaceID,
				ProjectPatternID: savedPlacement.ProjectPatternID,
				X:                savedPlacement.X,
				Y:                savedPlacement.Y,
				Rotation:         savedPlacement.Rotation,
				Geometry:         preparedPlacement.Geometry,
				CreatedAt:        savedPlacement.CreatedAt,
				UpdatedAt:        savedPlacement.UpdatedAt,
			},
		)
	}

	runNestingOutput.ComputationMS = computed.duration.Milliseconds()
	return runNestingOutput, nil
}
