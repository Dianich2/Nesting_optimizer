package nesting

import (
	dg "server_nesting_optimizer/internal/domain/geometry"
	"server_nesting_optimizer/internal/geometry"
)

// Compactness uses the same surface-origin extent as the search fitness.
type Compactness struct {
	UsedWidth      float64  `json:"used_width"`
	UsedHeight     float64  `json:"used_height"`
	UsedArea       float64  `json:"used_area"`
	PackingDensity *float64 `json:"packing_density"`
}

type RunQuality struct {
	Compactness
	ComparisonFingerprint string `json:"comparison_fingerprint"`
}

func MeasureCompactness(engine geometry.Engine, surface dg.Polygon, shapes []dg.Polygon, placedArea float64) (Compactness, error) {
	if len(shapes) == 0 {
		return Compactness{}, nil
	}
	bounds, err := engine.Bounds(surface)
	if err != nil {
		return Compactness{}, err
	}
	maxX, maxY := bounds.MinX, bounds.MinY
	for _, shape := range shapes {
		placed, err := engine.Bounds(shape)
		if err != nil {
			return Compactness{}, err
		}
		maxX, maxY = max(maxX, placed.MaxX), max(maxY, placed.MaxY)
	}
	width, height := maxX-bounds.MinX, maxY-bounds.MinY
	result := Compactness{UsedWidth: width, UsedHeight: height, UsedArea: width * height}
	if result.UsedArea > 0 {
		density := placedArea / result.UsedArea
		result.PackingDensity = &density
	}
	return result, nil
}
