package placement

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	dg "server_nesting_optimizer/internal/domain/geometry"
	domainplacement "server_nesting_optimizer/internal/domain/placement"
	domainprojectpattern "server_nesting_optimizer/internal/domain/project_pattern"
	domainprojectsurface "server_nesting_optimizer/internal/domain/project_surface"
	"server_nesting_optimizer/internal/geometry"
	geometryerror "server_nesting_optimizer/internal/usecase/geometry_error"
	projecttransaction "server_nesting_optimizer/internal/usecase/project_transaction"
	"server_nesting_optimizer/pkg/apperror"
)

type BulkRepository interface {
	DeleteByProjectSurface(context.Context, int64, int64, int64) error
	HasActiveNesting(context.Context, int64) (bool, error)
}

type PatternBatchRepository interface {
	GetByIDs(context.Context, int64, int64, []int64) ([]domainprojectpattern.ProjectPattern, error)
}

type RestorePose struct {
	CreatePlacementInput
	PatternVersion time.Time
}

// layoutVersion uses persisted row identity and update timestamps and includes
// the surface revision even for an empty layout.
func layoutVersion(surface domainprojectsurface.ProjectSurface, items []domainplacement.Placement) (string, error) {
	slices.SortFunc(items, func(a, b domainplacement.Placement) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	data, err := json.Marshal(struct {
		ID             int64
		SurfaceVersion time.Time
		Items          []domainplacement.Placement
	}{surface.ID, surface.UpdatedAt.UTC(), items})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

func (uc *CreatePlacementUseCase) ChangeLayout(ctx context.Context, input ListPlacementsInput, version string, restore []RestorePose) (ListPlacementsOutput, error) {
	if value, err := hex.DecodeString(version); err != nil || len(value) != sha256.Size {
		return ListPlacementsOutput{}, apperror.Validation("invalid layout version", apperror.NewFieldError("layout_version", apperror.FieldCodeInvalid, "expected layout version is required"))
	}
	if details := input.Validate(); len(details) > 0 {
		return ListPlacementsOutput{}, apperror.Validation("validation failed", details...)
	}
	return projecttransaction.Run(ctx, uc.Transactions, input.ProjectID, input.UserID, func(ctx context.Context) (ListPlacementsOutput, error) {
		surface, err := uc.projectSurfaceRepo.GetByID(ctx, input.UserID, input.ProjectID, input.ProjectSurfaceID)
		if errors.Is(err, domainprojectsurface.ErrNotFound) {
			return ListPlacementsOutput{}, apperror.NotFound("project surface not found")
		}
		if err != nil {
			return ListPlacementsOutput{}, err
		}
		active, err := uc.Bulk.HasActiveNesting(ctx, input.ProjectSurfaceID)
		if err != nil {
			return ListPlacementsOutput{}, err
		}
		if active {
			return ListPlacementsOutput{}, apperror.Conflict("nesting is active on this surface")
		}
		current, err := uc.placementRepo.ListPlacements(ctx, input.UserID, input.ProjectID, input.ProjectSurfaceID)
		if err != nil {
			return ListPlacementsOutput{}, err
		}
		expected, err := layoutVersion(surface, placementRows(current))
		if err != nil {
			return ListPlacementsOutput{}, err
		}
		if version != expected {
			return ListPlacementsOutput{}, placementConflict("layout_stale", "layout changed; reload placements")
		}

		if restore == nil {
			if err := uc.Bulk.DeleteByProjectSurface(ctx, input.UserID, input.ProjectID, input.ProjectSurfaceID); err != nil {
				return ListPlacementsOutput{}, err
			}
			empty, err := layoutVersion(surface, nil)
			return ListPlacementsOutput{Items: []ListPlacementsItem{}, LayoutVersion: empty}, err
		}
		if len(current) > 0 {
			return ListPlacementsOutput{}, apperror.Conflict("layout must be empty before restoring")
		}
		return uc.restoreLayout(ctx, input, surface, restore)
	})
}

func placementRows(items []PlacementWithPatternGeometry) []domainplacement.Placement {
	var rows []domainplacement.Placement
	for _, item := range items {
		rows = append(rows, item.Placement)
	}
	return rows
}

func (uc *CreatePlacementUseCase) restoreLayout(ctx context.Context, input ListPlacementsInput, surface domainprojectsurface.ProjectSurface, restore []RestorePose) (ListPlacementsOutput, error) {
	var ids []int64
	seen := make(map[int64]bool)
	for _, item := range restore {
		if !seen[item.ProjectPatternID] {
			ids = append(ids, item.ProjectPatternID)
			seen[item.ProjectPatternID] = true
		}
	}
	patterns, err := uc.BatchPatterns.GetByIDs(ctx, input.UserID, input.ProjectID, ids)
	if err != nil {
		return ListPlacementsOutput{}, err
	}
	byID := make(map[int64]domainprojectpattern.ProjectPattern, len(patterns))
	for _, pattern := range patterns {
		byID[pattern.ID] = pattern
	}
	output := ListPlacementsOutput{Items: make([]ListPlacementsItem, 0, len(restore))}
	rows := make([]domainplacement.Placement, 0, len(restore))
	shapes := make([]dg.Polygon, 0, len(restore))
	for _, pose := range restore {
		if err := ctx.Err(); err != nil {
			return ListPlacementsOutput{}, err
		}
		pattern, found := byID[pose.ProjectPatternID]
		if !found || !pose.PatternVersion.Equal(pattern.UpdatedAt) {
			return ListPlacementsOutput{}, placementConflict("layout_stale", "project pattern changed or no longer exists")
		}
		if details := pose.Validate(); len(details) > 0 {
			return ListPlacementsOutput{}, apperror.Validation("validation failed", details...)
		}
		rotation := geometry.NormalizeDegrees(pose.Rotation)
		shape, err := uc.geometryEngine.Transform(pattern.Geometry, pose.X, pose.Y, rotation)
		if err != nil {
			return ListPlacementsOutput{}, apperror.Validation("invalid pattern transform")
		}
		covered, err := uc.geometryEngine.CoveredBy(shape, surface.Geometry)
		if err != nil {
			return ListPlacementsOutput{}, restoreGeometryError(err)
		}
		if !covered {
			return ListPlacementsOutput{}, coverageConflict(uc.geometryEngine, shape, surface.Geometry)
		}
		for _, other := range shapes {
			overlap, err := uc.geometryEngine.InteriorsIntersect(shape, other)
			if err != nil {
				return ListPlacementsOutput{}, restoreGeometryError(err)
			}
			if overlap {
				return ListPlacementsOutput{}, placementConflict("placement_overlap", "placement overlaps another placement")
			}
		}
		saved, err := uc.placementRepo.Create(ctx, domainplacement.Placement{
			ProjectSurfaceID: surface.ID, ProjectPatternID: pattern.ID, X: pose.X, Y: pose.Y, Rotation: rotation,
		}, input.ProjectID, input.UserID)
		if err != nil {
			return ListPlacementsOutput{}, err
		}
		shapes = append(shapes, shape)
		rows = append(rows, saved)
		output.Items = append(output.Items, ListPlacementsItem{
			ID: saved.ID, ProjectSurfaceID: surface.ID, ProjectPatternID: pattern.ID,
			X: saved.X, Y: saved.Y, Rotation: saved.Rotation,
			Geometry: shape, CreatedAt: saved.CreatedAt, UpdatedAt: saved.UpdatedAt,
		})
	}
	output.LayoutVersion, err = layoutVersion(surface, rows)
	return output, err
}

func restoreGeometryError(err error) error {
	if errors.Is(err, geometry.ErrComplexity) {
		return geometryerror.Complexity(err)
	}
	return apperror.Internal("validate restored layout", err)
}
