package projectsurface

import (
	"context"
	domaingeometry "server_nesting_optimizer/internal/domain/geometry"
	domainprojectsurface "server_nesting_optimizer/internal/domain/project_surface"
	"server_nesting_optimizer/internal/usecase/listquery"
)

type ProjectSurfaceRepository interface {
	Create(
		ctx context.Context,
		projectSurface domainprojectsurface.ProjectSurface,
		userID int64,
	) (domainprojectsurface.ProjectSurface, error)

	GetByID(
		ctx context.Context,
		userID int64,
		projectID int64,
		projectSurfaceID int64,
	) (domainprojectsurface.ProjectSurface, error)

	ListByProjectID(
		ctx context.Context,
		userID int64,
		projectID int64,
		limit int,
		offset int,
		query listquery.Options,
	) (ProjectSurfaceListResult, error)

	Update(
		ctx context.Context,
		projectSurfaceID int64,
		projectID int64,
		userID int64,
		name *string,
		geometry *domaingeometry.Polygon,
	) (domainprojectsurface.ProjectSurface, error)

	Delete(
		ctx context.Context,
		projectSurfaceID int64,
		projectID int64,
		userID int64,
	) error

	HasActivePlacements(
		ctx context.Context,
		projectSurfaceID int64,
		projectID int64,
		userID int64,
	) (bool, error)
}
