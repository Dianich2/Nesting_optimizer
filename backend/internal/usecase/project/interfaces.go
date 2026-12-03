package project

import (
	"context"
	domainproject "server_nesting_optimizer/internal/domain/project"
	"server_nesting_optimizer/internal/usecase/listquery"
)

type ProjectRepository interface {
	Create(
		ctx context.Context,
		project domainproject.Project,
	) (domainproject.Project, error)

	GetByID(
		ctx context.Context,
		projectID int64,
		userID int64,
	) (domainproject.Project, error)

	ListByUserID(
		ctx context.Context,
		userID int64,
		limit int,
		offset int,
		query listquery.Options,
	) (ProjectListResult, error)

	Update(
		ctx context.Context,
		projectID int64,
		userID int64,
		name *string,
		description *string,
	) (domainproject.Project, error)

	Delete(
		ctx context.Context,
		projectID int64,
		userID int64,
	) error
}
