package dto

import (
	"encoding/json"
	"server_nesting_optimizer/internal/nesting"
	"time"
)

type RunNestingPatternRequest struct {
	ProjectPatternID int64 `json:"project_pattern_id"`
	Quantity         int   `json:"quantity"`
}

type RunNestingUnplacedPatternResponse struct {
	ProjectPatternID int64 `json:"project_pattern_id"`
	Quantity         int   `json:"quantity"`
}

type RunNestingRequest struct {
	Algorithm        string                     `json:"algorithm"`
	Patterns         []RunNestingPatternRequest `json:"patterns"`
	AllowedRotations []float64                  `json:"allowed_rotations"`
	KeepExisting     bool                       `json:"keep_existing"`
}

type RunNestingPlacementResponse struct {
	ID               int64           `json:"id"`
	ProjectSurfaceID int64           `json:"project_surface_id"`
	ProjectPatternID int64           `json:"project_pattern_id"`
	X                float64         `json:"x"`
	Y                float64         `json:"y"`
	Rotation         float64         `json:"rotation"`
	Geometry         PolygonGeometry `json:"geometry"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

type RunNestingMetricsResponse struct {
	RequestedCount int `json:"requested_count"`
	PlacedCount    int `json:"placed_count"`

	SurfaceArea float64 `json:"surface_area"`
	PlacedArea  float64 `json:"placed_area"`

	Utilization float64 `json:"utilization"`
}

type RunNestingResponse struct {
	Quality       *nesting.RunQuality                 `json:"quality,omitempty"`
	ComputationMS *int64                              `json:"computation_ms,omitempty"`
	Placements    []RunNestingPlacementResponse       `json:"placements"`
	Unplaced      []RunNestingUnplacedPatternResponse `json:"unplaced"`
	Metrics       RunNestingMetricsResponse           `json:"metrics"`
}

type NestingHistoryItem struct {
	ComputationStartedAt *time.Time          `json:"computation_started_at" extensions:"x-nullable"`
	Quality              *nesting.RunQuality `json:"quality" extensions:"x-nullable"`
	OperationKey         *string             `json:"operation_key" extensions:"x-nullable"`
	Status               string              `json:"status" enums:"queued,running,completed,cancelled,timeout,failed"`
	StartedAt            *time.Time          `json:"started_at" extensions:"x-nullable"`
	FinishedAt           *time.Time          `json:"finished_at" extensions:"x-nullable"`
	ErrorCode            *string             `json:"error_code" extensions:"x-nullable"`
	ErrorMessage         *string             `json:"error_message" extensions:"x-nullable"`
	Parameters           json.RawMessage     `json:"parameters,omitempty" swaggertype:"object"`
	ID                   int64               `json:"id"`
	Algorithm            string              `json:"algorithm"`
	KeepExisting         bool                `json:"keep_existing"`
	RequestedCount       int                 `json:"requested_count"`
	PlacedCount          *int                `json:"placed_count" extensions:"x-nullable"`
	SurfaceArea          *float64            `json:"surface_area" extensions:"x-nullable"`
	PlacedArea           *float64            `json:"placed_area" extensions:"x-nullable"`
	Utilization          *float64            `json:"utilization" extensions:"x-nullable"`
	DurationMS           *int64              `json:"duration_ms" extensions:"x-nullable"`
	CreatedAt            time.Time           `json:"created_at"`
}

type NestingHistoryResponse struct {
	Items   []NestingHistoryItem `json:"items"`
	HasNext bool                 `json:"has_next"`
}

type NestingOperationResponse struct {
	BackgroundEnabled    bool                     `json:"background_enabled,omitempty"`
	OperationKey         string                   `json:"operation_key,omitempty"`
	Algorithm            string                   `json:"algorithm,omitempty"`
	RequestedCount       int                      `json:"requested_count,omitempty"`
	Phase                string                   `json:"phase,omitempty"`
	AcceptedAt           *time.Time               `json:"accepted_at,omitempty"`
	ComputationStartedAt *time.Time               `json:"computation_started_at,omitempty"`
	FinishedAt           *time.Time               `json:"finished_at,omitempty"`
	Failure              *NestingOperationFailure `json:"failure,omitempty"`
	Status               string                   `json:"status"`
	Result               *RunNestingResponse      `json:"result,omitempty"`
}

type NestingOperationFailure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
