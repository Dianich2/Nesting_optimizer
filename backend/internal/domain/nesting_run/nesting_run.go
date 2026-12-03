package nestingrun

import (
	"server_nesting_optimizer/internal/nesting"
	"time"

	"github.com/google/uuid"
)

type NestingRun struct {
	ComputationStartedAt *time.Time
	Quality              *nesting.RunQuality
	Parameters           []byte
	ID                   int64
	ProjectSurfaceID     int64
	Algorithm            nesting.Algorithm
	KeepExisting         bool
	OperationKey         *uuid.UUID
	Status               string
	StartedAt            *time.Time
	FinishedAt           *time.Time
	ErrorCode            *string
	ErrorMessage         *string

	RequestedCount int
	PlacedCount    *int
	SurfaceArea    *float64
	PlacedArea     *float64
	Utilization    *float64

	Duration *time.Duration

	CreatedAt time.Time
}
