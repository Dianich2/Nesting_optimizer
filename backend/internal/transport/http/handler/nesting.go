package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"io"
	"server_nesting_optimizer/internal/transport/http/dto"
	httperror "server_nesting_optimizer/internal/transport/http/errors"
	"server_nesting_optimizer/internal/transport/http/mapper"
	nestingusecase "server_nesting_optimizer/internal/usecase/nesting"
	"time"

	"github.com/gofiber/fiber/v3"
	"server_nesting_optimizer/pkg/apperror"
)

type NestingHandler struct {
	executions        nestingExecutions
	runNestingUseCase *nestingusecase.RunNestingUseCase
}

func NewNestingHandler(
	runNestingUseCase *nestingusecase.RunNestingUseCase,
) *NestingHandler {
	return &NestingHandler{
		runNestingUseCase: runNestingUseCase,
	}
}

// godoc: RunNesting godoc
// @Summary Run automatic nesting
// @Description Register an automatic nesting job and return 202. Success and failure replays preserve their existing HTTP contracts. Writes are atomic and reject stale source snapshots. A reused UUID checks fingerprint first (409 on mismatch), then returns the durable response or 410 nesting_result_expired after compaction, without recomputing. The JSON body must contain only documented fields.
// @Accept json
// @Produce json
// @Param project_id path int true "Project ID"
// @Param project_surface_id path int true "Project Surface ID"
// @Param Idempotency-Key header string false "UUID for safe retry"
// @Failure 409 {object} httperror.ErrorResponse
// @Failure 410 {object} httperror.ErrorResponse "nesting_result_expired: original technical payload removed; UUID remains protected"
// @Failure 408 {object} httperror.ErrorResponse
// @Param nestingParams body dto.RunNestingRequest true "Nesting Params"
// @Success 200 {object} dto.RunNestingResponse
// @Success 202 {object} dto.NestingOperationResponse
// @Failure 400 {object} httperror.ErrorResponse
// @Failure 401 {object} httperror.ErrorResponse
// @Failure 404 {object} httperror.ErrorResponse
// @Failure 500 {object} httperror.ErrorResponse
// @Failure 503 {object} httperror.ErrorResponse
// @Resource Nesting
// @Security BearerAuth
// @Router /api/v1/projects/{project_id}/surfaces/{project_surface_id}/nesting [post]
func (h *NestingHandler) Run(c fiber.Ctx) error {
	projectID, err := getIDFromPath(c, "project_id")
	if err != nil {
		return err
	}

	projectSurfaceID, err := getIDFromPath(c, "project_surface_id")
	if err != nil {
		return err
	}

	userID, err := getUserID(c)
	if err != nil {
		return err
	}

	var req *dto.RunNestingRequest
	decoder := json.NewDecoder(bytes.NewReader(c.Body()))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&req); err != nil || req == nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return httperror.Handle(c, apperror.Validation("invalid nesting request body"))
	}

	inputRunNestingUseCase := mapper.ToRunNestingInput(
		*req,
		userID,
		projectID,
		projectSurfaceID,
	)

	key, err := parseExecutionKey(c.Get("Idempotency-Key"))
	if err != nil {
		return err
	}
	if h.runNestingUseCase.Background != nil {
		ctx, cancel := context.WithTimeout(c.Context(), 10*time.Second)
		defer cancel()
		status, err := h.runNestingUseCase.Submit(ctx, inputRunNestingUseCase, key)
		if err != nil {
			return httperror.Handle(c, err)
		}
		if status.Status == "completed" && status.Result != nil {
			return c.JSON(mapper.ToRunNestingResponse(*status.Result))
		}
		if status.Failure != nil {
			return httperror.Handle(c, &apperror.AppError{Code: status.Failure.Code, Message: status.Failure.Message, Details: status.Failure.Details})
		}
		return c.Status(fiber.StatusAccepted).JSON(operationResponse(status))
	}
	executionKey := nestingExecution{userID: userID, projectID: projectID, surfaceID: projectSurfaceID, key: key}
	ctx, finish := h.executions.begin(c.Context(), executionKey)
	defer finish()
	outputRunNestingUseCase, err := h.runNestingUseCase.ExecuteWithKey(ctx, inputRunNestingUseCase, key)
	if err != nil {
		if ctx.Err() != nil {
			return nestingResponseError(c, ctx, err)
		}
		return httperror.Handle(c, err)
	}

	runNestingResp := mapper.ToRunNestingResponse(outputRunNestingUseCase)

	return c.Status(fiber.StatusOK).JSON(runNestingResp)
}

// @Summary Read nesting operation status
// @Description Owner-scoped status. Compacted operations return 410 nesting_result_expired; unknown UUID retains unknown status.
// @Produce json
// @Param project_id path int true "Project ID"
// @Param project_surface_id path int true "Project surface ID"
// @Param kind query string false "Operation type (default: save)" Enums(save)
// @Param operation_key path string true "Idempotency UUID"
// @Success 200 {object} dto.NestingOperationResponse
// @Failure 410 {object} httperror.ErrorResponse "nesting_result_expired"
// @Failure 400 {object} httperror.ErrorResponse
// @Failure 404 {object} httperror.ErrorResponse
// @Security BearerAuth
// @Router /api/v1/projects/{project_id}/surfaces/{project_surface_id}/nesting/operations/{operation_key} [get]
func (h *NestingHandler) GetOperation(c fiber.Ctx) error {
	projectID, err := getIDFromPath(c, "project_id")
	if err != nil {
		return err
	}
	surfaceID, err := getIDFromPath(c, "project_surface_id")
	if err != nil {
		return err
	}
	userID, err := getUserID(c)
	if err != nil {
		return err
	}
	if err := validateNestingOperationKind(c); err != nil {
		return httperror.Handle(c, err)
	}
	status, err := h.runNestingUseCase.GetOperation(c.Context(), userID, projectID, surfaceID, c.Params("operation_key"))
	if err != nil {
		return err
	}
	return c.JSON(operationResponse(status))
}

func operationResponse(status nestingusecase.OperationStatus) dto.NestingOperationResponse {
	response := dto.NestingOperationResponse{
		Status: status.Status, Algorithm: status.Algorithm, RequestedCount: status.RequestedCount,
		Phase: status.Phase, AcceptedAt: status.AcceptedAt, ComputationStartedAt: status.ComputationStartedAt, FinishedAt: status.FinishedAt,
	}
	if status.Key != uuid.Nil {
		response.OperationKey = status.Key.String()
	}
	if status.Failure != nil {
		response.Failure = &dto.NestingOperationFailure{Code: string(status.Failure.Code), Message: status.Failure.Message}
	}
	if status.Result != nil {
		result := mapper.ToRunNestingResponse(*status.Result)
		response.Result = &result
	}
	return response
}

// @Summary Discover the current queued or running nesting job
// @Produce json
// @Param project_id path int true "Project ID"
// @Param project_surface_id path int true "Project surface ID"
// @Success 200 {object} dto.NestingOperationResponse
// @Failure 404 {object} httperror.ErrorResponse
// @Security BearerAuth
// @Router /api/v1/projects/{project_id}/surfaces/{project_surface_id}/nesting/operations/active [get]
func (h *NestingHandler) ActiveOperation(c fiber.Ctx) error {
	projectID, err := getIDFromPath(c, "project_id")
	if err != nil {
		return err
	}
	surfaceID, err := getIDFromPath(c, "project_surface_id")
	if err != nil {
		return err
	}
	userID, err := getUserID(c)
	if err != nil {
		return err
	}
	status, err := h.runNestingUseCase.ActiveOperation(c.Context(), userID, projectID, surfaceID)
	if err != nil {
		return httperror.Handle(c, err)
	}
	response := operationResponse(status)
	response.BackgroundEnabled = h.runNestingUseCase.Background != nil
	return c.JSON(response)
}

// @Summary List nesting run lifecycle history
// @Description Includes running, completed, cancelled, timeout and failed runs. Unknown metrics and timestamps are null. duration_ms measures computation; started_at/finished_at measure the full lifecycle.
// @Produce json
// @Param project_id path int true "Project ID"
// @Param project_surface_id path int true "Project surface ID"
// @Param page query int false "Page"
// @Param page_size query int false "Page size"
// @Success 200 {object} dto.NestingHistoryResponse
// @Failure 404 {object} httperror.ErrorResponse
// @Security BearerAuth
// @Router /api/v1/projects/{project_id}/surfaces/{project_surface_id}/nesting/history [get]
func (h *NestingHandler) History(c fiber.Ctx) error {
	projectID, err := getIDFromPath(c, "project_id")
	if err != nil {
		return err
	}
	surfaceID, err := getIDFromPath(c, "project_surface_id")
	if err != nil {
		return err
	}
	userID, err := getUserID(c)
	if err != nil {
		return err
	}
	page, size, err := parsePagination(c)
	if err != nil {
		return err
	}
	runs, hasNext, err := h.runNestingUseCase.ListHistory(c.Context(), userID, projectID, surfaceID, page, size)
	if err != nil {
		return httperror.Handle(c, err)
	}
	response := dto.NestingHistoryResponse{Items: make([]dto.NestingHistoryItem, 0, len(runs)), HasNext: hasNext}
	for _, run := range runs {
		var key *string
		if run.OperationKey != nil {
			value := run.OperationKey.String()
			key = &value
		}
		var durationMS *int64
		if run.Duration != nil {
			value := run.Duration.Milliseconds()
			durationMS = &value
		}
		response.Items = append(response.Items, dto.NestingHistoryItem{
			Quality:              run.Quality,
			OperationKey:         key,
			ComputationStartedAt: run.ComputationStartedAt,
			Status:               run.Status,
			StartedAt:            run.StartedAt,
			FinishedAt:           run.FinishedAt,
			ErrorCode:            run.ErrorCode,
			ErrorMessage:         run.ErrorMessage,
			Parameters:           run.Parameters,
			ID:                   run.ID, Algorithm: string(run.Algorithm), KeepExisting: run.KeepExisting,
			RequestedCount: run.RequestedCount, PlacedCount: run.PlacedCount, SurfaceArea: run.SurfaceArea,
			PlacedArea: run.PlacedArea, Utilization: run.Utilization, DurationMS: durationMS, CreatedAt: run.CreatedAt,
		})
	}
	return c.JSON(response)
}
