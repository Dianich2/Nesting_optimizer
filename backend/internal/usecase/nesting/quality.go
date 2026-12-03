package nesting

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	dg "server_nesting_optimizer/internal/domain/geometry"
	"server_nesting_optimizer/internal/nesting"
)

func (uc *RunNestingUseCase) measureQuality(layout calculatedLayout, keepExisting bool) (nesting.RunQuality, error) {
	problem := layout.snapshot.Problem
	shapes := make([]dg.Polygon, 0, len(layout.placements))
	for _, item := range layout.placements {
		shapes = append(shapes, item.Geometry)
	}
	compactness, err := nesting.MeasureCompactness(uc.geometryEngine, problem.Surface, shapes, layout.result.Metrics.PlacedArea)
	if err != nil {
		return nesting.RunQuality{}, err
	}

	patterns := slices.Clone(problem.Patterns)
	slices.SortFunc(patterns, func(a, b nesting.PatternItem) int {
		if a.PatternID < b.PatternID {
			return -1
		}
		if a.PatternID > b.PatternID {
			return 1
		}
		return 0
	})
	angles := slices.Clone(problem.AllowedRotations)
	slices.Sort(angles)
	obstacles := make([]json.RawMessage, 0, len(problem.Obstacles))
	for _, obstacle := range problem.Obstacles {
		encoded, err := json.Marshal(obstacle)
		if err != nil {
			return nesting.RunQuality{}, err
		}
		obstacles = append(obstacles, encoded)
	}
	slices.SortFunc(obstacles, func(a, b json.RawMessage) int { return strings.Compare(string(a), string(b)) })
	encoded, err := json.Marshal(struct {
		Version   int
		Surface   dg.Polygon
		Patterns  []nesting.PatternItem
		Rotations []float64
		Keep      bool
		Obstacles []json.RawMessage
	}{1, problem.Surface, patterns, angles, keepExisting, obstacles})
	if err != nil {
		return nesting.RunQuality{}, err
	}
	hash := sha256.Sum256(encoded)
	return nesting.RunQuality{Compactness: compactness, ComparisonFingerprint: hex.EncodeToString(hash[:])}, nil
}
