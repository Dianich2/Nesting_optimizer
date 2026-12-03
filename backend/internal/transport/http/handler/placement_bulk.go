package handler

import (
	"github.com/gofiber/fiber/v3"

	"server_nesting_optimizer/internal/transport/http/dto"
	httperror "server_nesting_optimizer/internal/transport/http/errors"
	"server_nesting_optimizer/internal/transport/http/mapper"
	placementusecase "server_nesting_optimizer/internal/usecase/placement"
	"server_nesting_optimizer/pkg/apperror"
)

// @Summary Clear the confirmed saved layout
// @Tags Placements
// @Produce json
// @Security BearerAuth
// @Param project_id path int true "Project ID"
// @Param project_surface_id path int true "Project surface ID"
// @Param X-Layout-Version header string true "Version from the placement collection"
// @Success 200 {object} dto.ListPlacementsResponse
// @Failure 409 {object} httperror.ErrorResponse
// @Router /api/v1/projects/{project_id}/surfaces/{project_surface_id}/placements [delete]
func (h *PlacementHandler) ClearLayout(c fiber.Ctx) error {
	return h.changeLayout(c, nil)
}

// @Summary Restore the confirmed empty layout in one transaction
// @Tags Placements
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param project_id path int true "Project ID"
// @Param project_surface_id path int true "Project surface ID"
// @Param X-Layout-Version header string true "Version from the placement collection"
// @Param request body dto.RestoreLayoutRequest true "Layout to restore"
// @Success 200 {object} dto.ListPlacementsResponse
// @Failure 409 {object} httperror.ErrorResponse
// @Router /api/v1/projects/{project_id}/surfaces/{project_surface_id}/placements/restore [post]
func (h *PlacementHandler) RestoreLayout(c fiber.Ctx) error {
	var input dto.RestoreLayoutRequest
	if err := parseBody(c, &input); err != nil {
		return err
	}
	if len(input.Items) == 0 {
		return httperror.Handle(c, apperror.Validation("at least one placement is required"))
	}
	return h.changeLayout(c, input.Items)
}

func (h *PlacementHandler) changeLayout(c fiber.Ctx, items []dto.RestorePlacementItem) error {
	userID, err := getUserID(c)
	if err != nil {
		return err
	}
	projectID, err := getIDFromPath(c, "project_id")
	if err != nil {
		return err
	}
	surfaceID, err := getIDFromPath(c, "project_surface_id")
	if err != nil {
		return err
	}
	var poses []placementusecase.RestorePose
	for _, item := range items {
		poses = append(poses, placementusecase.RestorePose{
			CreatePlacementInput: mapper.ToCreatePlacementInput(item.CreatePlacementRequest, userID, projectID, surfaceID),
			PatternVersion:       item.PatternVersion,
		})
	}
	layout, err := h.createPlacementUseCase.ChangeLayout(c.Context(), placementusecase.ListPlacementsInput{
		UserID: userID, ProjectID: projectID, ProjectSurfaceID: surfaceID,
	}, c.Get("X-Layout-Version"), poses)
	if err != nil {
		return httperror.Handle(c, err)
	}
	return c.JSON(mapper.ToListPlacementsResponse(layout))
}
