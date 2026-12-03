package integration

import (
	"context"
	"fmt"
	"math"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"server_nesting_optimizer/internal/app/container"
	"server_nesting_optimizer/internal/config"
	sf "server_nesting_optimizer/internal/geometry/simplefeatures"
	opt "server_nesting_optimizer/internal/nesting"
	nestingcase "server_nesting_optimizer/internal/usecase/nesting"
)

func TestFinalUXQualityMatrix(t *testing.T) {
	if os.Getenv("NESTING_FINAL_UX_MATRIX") != "1" {
		t.Skip("explicit final UX matrix")
	}
	type fixture struct {
		name, sheet string
		patterns    []string
		quantity    int
		angles      []float64
		area        float64
		maxPlaced   int
	}
	rect := func(w, h int) string { return fmt.Sprintf("POLYGON((0 0,%d 0,%d %d,0 %d,0 0))", w, w, h, h) }
	cases := []fixture{
		{"simple", rect(1000, 600), []string{rect(100, 60), rect(80, 80), rect(150, 40), rect(200, 120)}, 3, []float64{0, 90, 180, 270}, 600000, 12},
		{"concave-hole", "POLYGON((0 0,1000 0,1000 300,600 300,600 600,0 600,0 0),(150 150,150 350,350 350,350 150,150 150))",
			[]string{"POLYGON((0 0,120 0,60 100,0 0))", "POLYGON((0 0,140 0,110 80,30 80,0 0))",
				"POLYGON((0 0,120 0,120 40,40 40,40 120,0 120,0 0))", "POLYGON((0 0,120 0,120 120,80 120,80 40,40 40,40 120,0 120,0 0))"},
			2, []float64{0, 90, 180, 270}, 440000, 8},
		{"partial", rect(1000, 600), []string{rect(200, 120)}, 30, []float64{0}, 600000, 25},
		{"zero", rect(1000, 600), []string{rect(1200, 720)}, 1, []float64{0, 90}, 600000, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newNestingFixture(t)
			if _, err := f.db.ExecContext(t.Context(), "UPDATE project_surfaces SET geometry=ST_GeomFromText($1) WHERE id=1", tc.sheet); err != nil {
				t.Fatal(err)
			}
			if _, err := f.db.Exec("DELETE FROM project_patterns"); err != nil {
				t.Fatal(err)
			}
			for n, pattern := range tc.patterns {
				if _, err := f.db.Exec("INSERT INTO project_patterns(id,project_id,name,geometry) VALUES ($1,1,$2,ST_GeomFromText($3))", n+1, fmt.Sprintf("Pattern %d", n+1), pattern); err != nil {
					t.Fatal(err)
				}
			}
			deps, err := container.New(f.db, config.Config{})
			if err != nil {
				t.Fatal(err)
			}
			input := f.input
			input.AllowedRotations = tc.angles
			input.Patterns = nil
			for i := range tc.patterns {
				input.Patterns = append(input.Patterns, nestingcase.RunNestingPatternInput{ProjectPatternID: int64(i + 1), Quantity: tc.quantity})
			}
			var comparison string
			for _, algorithm := range []opt.Algorithm{opt.BaselineAlgorithm, opt.NFPGreedyAlgorithm, opt.GeneticAlgorithm, opt.SimulatedAnnealingAlgorithm, opt.HybridAlgorithm} {
				repeat := 1
				if (tc.name == "simple" || tc.name == "concave-hole") && (algorithm == opt.GeneticAlgorithm || algorithm == opt.SimulatedAnnealingAlgorithm || algorithm == opt.HybridAlgorithm) {
					repeat = 2
				}
				for i := 1; i <= repeat; i++ {
					t.Run(fmt.Sprintf("%s/%d", algorithm, i), func(t *testing.T) {
						input.Algorithm = algorithm
						// This bound protects the opt-in experiment only.
						ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
						defer cancel()
						start := time.Now()
						got, err := deps.RunNestingUseCase.ExecuteWithKey(ctx, input, uuid.NewString())
						if err != nil {
							t.Fatalf("matrix compute failed after %v: %v", time.Since(start), err)
						}
						if got.Quality == nil || got.Metrics.SurfaceArea != tc.area || len(got.Placements) > tc.maxPlaced ||
							got.Metrics.RequestedCount != len(tc.patterns)*tc.quantity {
							t.Fatalf("unexpected metrics: %+v", got.Metrics)
						}
						if comparison == "" {
							comparison = got.Quality.ComparisonFingerprint
						}
						if got.Quality.ComparisonFingerprint != comparison {
							t.Fatal("independent replacement of identical inputs changed comparison fingerprint")
						}

						var shapes pq.ByteaArray
						for _, placed := range got.Placements {
							wkb, err := sf.NewCodec().EncodeWKB(placed.Geometry)
							if err != nil {
								t.Fatal(err)
							}
							shapes = append(shapes, wkb)
						}
						if shapes == nil {
							shapes = pq.ByteaArray{}
						}
						var audit struct {
							Count   int     `db:"count"`
							Invalid int     `db:"invalid"`
							Overlap int     `db:"overlap"`
							Area    float64 `db:"area"`
							Width   float64 `db:"width"`
							Height  float64 `db:"height"`
						}
						err = f.db.GetContext(ctx, &audit, `WITH submitted AS (
						  SELECT ord,ST_GeomFromWKB(wkb) AS g FROM unnest($1::bytea[]) WITH ORDINALITY AS x(wkb,ord)
						), sheet AS (SELECT geometry AS g FROM project_surfaces WHERE id=1)
						SELECT count(*) AS count,
						  count(*) FILTER(WHERE NOT ST_IsValid(p.g) OR NOT ST_CoveredBy(p.g,s.g)) AS invalid,
						  (SELECT count(*) FROM submitted a JOIN submitted b ON a.ord<b.ord AND ST_Relate(a.g,b.g,'T********')) AS overlap,
						  COALESCE(sum(ST_Area(p.g)),0) AS area,COALESCE(max(ST_XMax(p.g)-ST_XMin(s.g)),0) AS width,
						  COALESCE(max(ST_YMax(p.g)-ST_YMin(s.g)),0) AS height
						FROM submitted p CROSS JOIN sheet s`, shapes)
						if err != nil {
							t.Fatal(err)
						}
						quality := got.Quality
						if audit.Invalid != 0 || audit.Overlap != 0 || audit.Count != got.Metrics.PlacedCount ||
							math.Abs(audit.Area-got.Metrics.PlacedArea) > 1e-6 ||
							math.Abs(audit.Width-quality.UsedWidth) > 1e-7 || math.Abs(audit.Height-quality.UsedHeight) > 1e-7 ||
							math.Abs(audit.Width*audit.Height-quality.UsedArea) > 1e-6 {
							t.Fatalf("independent SQL mismatch: %+v, %+v", audit, quality)
						}
						if quality.UsedArea > 0 {
							if quality.PackingDensity == nil || math.Abs(*quality.PackingDensity-audit.Area/quality.UsedArea) > 1e-8 {
								t.Fatal("density mismatch")
							}
						} else if quality.PackingDensity != nil {
							t.Fatal("zero density must be nil")
						}
						t.Logf("FINAL_UX_MATRIX %s %s repeat=%d placed=%d/%d area=%.6f util=%.6f used=%.6f dims=%.6fx%.6f compute_ms=%d wall=%s",
							tc.name, algorithm, i, got.Metrics.PlacedCount, got.Metrics.RequestedCount, audit.Area,
							got.Metrics.Utilization, quality.UsedArea, quality.UsedWidth, quality.UsedHeight, got.ComputationMS, time.Since(start))
					})
				}
			}
		})
	}
}
