package nesting

// Opt-in cold-run diagnostics. No production endpoints, RNG or cache changes.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"runtime/metrics"
	"runtime/pprof"
	"strconv"
	"syscall"
	"testing"
	"time"

	dg "server_nesting_optimizer/internal/domain/geometry"
	"server_nesting_optimizer/internal/geometry"
	"server_nesting_optimizer/internal/geometry/nfp"
	"server_nesting_optimizer/internal/geometry/simplefeatures"
)

func baselineProblems() []benchmarkProblem {
	cases := benchmarkProblems()
	for _, name := range []string{"rect6", "rect20", "rect50", "rect100", "concave10", "concave20", "holes10", "holes20", "radial12", "radial32", "radial64", "occupied2_24", "occupied2_100", "occupied50", "occupied100", "zero", "touch_shifted", "angles2", "angles4", "angles12", "angles36", "full", "empty2", "stress500"} {
		p := Problem{Surface: rectangle(100, 100), Patterns: []PatternItem{{PatternID: 1, Quantity: 10, Geometry: rectangle(10, 10)}}, AllowedRotations: []float64{0, 90}}
		switch name {
		case "rect6":
			p.Patterns[0].Quantity = 6
		case "rect20":
			p.Patterns[0].Quantity = 20
		case "rect50":
			p.Patterns[0].Quantity = 50
		case "rect100":
			p.Patterns[0].Quantity = 100
		case "concave10", "concave20":
			p.Patterns[0].Geometry = dg.Polygon{Exterior: dg.Ring{Points: []dg.Point{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 4}, {X: 4, Y: 4}, {X: 4, Y: 10}, {X: 0, Y: 10}}}}
			if name == "concave20" {
				p.Patterns[0].Quantity = 20
			}
		case "holes10", "holes20":
			p.Surface.Holes = []dg.Ring{rectangle(20, 20).Exterior}
			p.Surface.Holes[0] = benchmarkRectangleAt(40, 40, 20, 20).Exterior
			if name == "holes20" {
				p.Patterns[0].Quantity = 20
			}
		case "radial12", "radial32", "radial64":
			n, _ := strconv.Atoi(name[6:])
			p.Patterns[0].Geometry = experimentPolygon(n)
			p.Patterns[0].Quantity = 2
		case "occupied2_24", "occupied2_100", "occupied50", "occupied100":
			p.Surface = rectangle(1000, 1000)
			p.Patterns[0].Quantity = 2
			n := 24
			if name == "occupied2_100" {
				n = 100
			}
			if name == "occupied50" {
				p.Patterns[0].Quantity = 50
			}
			if name == "occupied100" {
				p.Patterns[0].Quantity = 100
			}
			for i := 0; i < n; i++ {
				p.Obstacles = append(p.Obstacles, benchmarkRectangleAt(200+float64(i%10)*20, 200+float64(i/10)*20, 10, 10))
			}
		case "zero":
			p.Surface = rectangle(5, 5)
		case "touch_shifted":
			p.Surface = benchmarkRectangleAt(100000, 100000, 20.00001, 10)
			p.Patterns[0].Quantity = 2
		case "angles2", "angles4", "angles12", "angles36":
			n, _ := strconv.Atoi(name[6:])
			p.Patterns[0].Quantity = 2
			p.AllowedRotations = nil
			for i := 0; i < n; i++ {
				p.AllowedRotations = append(p.AllowedRotations, 360*float64(i)/float64(n))
			}
		case "full":
			p.Surface = rectangle(10, 10)
			p.Obstacles = []dg.Polygon{rectangle(10, 10)}
			p.Patterns[0].Quantity = 2
		case "empty2":
			p.Surface = rectangle(1000, 1000)
			p.Patterns[0].Quantity = 2
		case "stress500":
			p.Surface = rectangle(1000, 1000)
			p.Patterns[0].Quantity = 500
		}
		cases = append(cases, benchmarkProblem{name: name, problem: p})
	}
	return cases
}

func baselineOptimizer(t *testing.T, a Algorithm, seed int64) (Optimizer, *geometryTrace, *geometryTrace) {
	t.Helper()
	e := simplefeatures.NewEngine()
	miss := &geometryTrace{delegate: nfp.NewBuilder(e)}
	calls := &geometryTrace{delegate: nfp.NewCachedBuilder(miss)}
	return baselineOptimizerWithBuilder(t, a, seed, e, calls), calls, miss
}

func baselineOptimizerWithBuilder(t *testing.T, a Algorithm, seed int64, e geometry.Engine, builder geometry.NFPBuilder) Optimizer {
	t.Helper()
	ga, err := NewGeneticOptimizer(e, builder, DefaultGeneticConfig())
	if err != nil {
		t.Fatal(err)
	}
	ga.rng = newBenchmarkRandom(seed)
	sa, err := NewSimulatedAnnealingOptimizer(e, builder, DefaultAnnealingConfig())
	if err != nil {
		t.Fatal(err)
	}
	sa.rng = newBenchmarkRandom(seed + 1)
	hybrid, err := NewHybridOptimizer(e, ga, sa, DefaultCompactionConfig())
	if err != nil {
		t.Fatal(err)
	}
	return map[Algorithm]Optimizer{BaselineAlgorithm: NewBaselineOptimizer(e), NFPGreedyAlgorithm: NewNFPGreedyOptimizer(e, builder), GeneticAlgorithm: ga, SimulatedAnnealingAlgorithm: sa, HybridAlgorithm: hybrid}[a]
}
func baselineJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func TestPerformanceBaselineManifest(t *testing.T) {
	if os.Getenv("NESTING_BASELINE") != "1" {
		t.Skip("opt-in performance manifest")
	}
	for _, c := range baselineProblems() {
		b := baselineJSON(t, c.problem)
		t.Logf("BASELINE_FIXTURE %s", baselineJSON(t, map[string]any{"case": c.name, "sha256": fmt.Sprintf("%x", sha256.Sum256(b)), "problem": c.problem, "genetic": DefaultGeneticConfig(), "annealing": DefaultAnnealingConfig(), "compaction": DefaultCompactionConfig(), "cache": "production request-local cached builder; cold optimizer each run"}))
	}
}
func TestPerformanceBaselineRun(t *testing.T) {
	if os.Getenv("NESTING_BASELINE") != "1" {
		t.Skip("opt-in bounded baseline")
	}
	fixtureStart := time.Now()
	var p Problem
	found := false
	for _, c := range baselineProblems() {
		if c.name == os.Getenv("BASELINE_CASE") {
			p = c.problem
			found = true
			break
		}
	}
	if !found {
		t.Fatal("unknown baseline fixture")
	}
	seed, err := strconv.ParseInt(os.Getenv("BASELINE_SEED"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	a := Algorithm(os.Getenv("BASELINE_ALGORITHM"))
	var optimizer func() (Optimizer, func() (hits, misses uint64))
	if os.Getenv("BASELINE_9C") == "1" {
		optimizer = func() (Optimizer, func() (uint64, uint64)) {
			return baseline9COptimizer(t, a, seed)
		}
	} else {
		optimizer = func() (Optimizer, func() (uint64, uint64)) {
			solver, calls, miss := baselineOptimizer(t, a, seed)
			return solver, func() (uint64, uint64) {
				misses := miss.calls.Load()
				return calls.calls.Load() - misses, misses
			}
		}
	}
	solver, cacheStatistics := optimizer()
	if solver == nil {
		t.Fatal("unknown algorithm")
	}
	original := sha256.Sum256(baselineJSON(t, p))
	fixtureMS := float64(time.Since(fixtureStart).Nanoseconds()) / 1e6
	seconds, err := strconv.Atoi(os.Getenv("BASELINE_LIMIT"))
	if err != nil || seconds < 1 || seconds > 120 {
		t.Fatal("require explicit 1..120s diagnostic limit")
	}
	statistics := &CandidateStatistics{}
	native9C := os.Getenv("BASELINE_9C") == "1"
	baseContext := WithCandidateStatistics(t.Context(), statistics)
	var observation *benchmarkDecodeObservation
	if native9C {
		observation = newBenchmarkDecodeObservation(os.Getenv("BASELINE_9C_TRACK_SEQUENCES") == "1")
		baseContext = withBenchmarkDecodeObservation(baseContext, observation)
	}
	ctx, cancel := context.WithTimeout(baseContext, time.Duration(seconds)*time.Second)
	defer cancel()
	// Allocation sampling at 4 KiB only in separate profiled runs.
	defer runtime.KeepAlive(solver)
	if os.Getenv("BASELINE_PROFILE") != "" {
		if os.Getenv("BASELINE_CPU_ONLY") != "1" {
			runtime.MemProfileRate = 4096
		}
		file, e := os.Create(os.Getenv("BASELINE_PROFILE") + ".cpu.pprof")
		if e != nil {
			t.Fatal(e)
		}
		if e = pprof.StartCPUProfile(file); e != nil {
			t.Fatal(e)
		}
		defer func() {
			pprof.StopCPUProfile()
			_ = file.Close()
			runtime.GC()
			f, e := os.Create(os.Getenv("BASELINE_PROFILE") + ".heap.pprof")
			if e != nil {
				t.Error(e)
				return
			}
			defer func() { _ = f.Close() }()
			if e = pprof.WriteHeapProfile(f); e != nil {
				t.Error(e)
			}
		}()
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	var cpu1, cpu2 syscall.Rusage
	if e := syscall.Getrusage(syscall.RUSAGE_SELF, &cpu1); e != nil {
		t.Fatal(e)
	}
	operations := 1
	if raw := os.Getenv("BASELINE_BLOCK"); native9C && raw != "" {
		operations, err = strconv.Atoi(raw)
		if err != nil || operations < 1 || operations > 256 || (operations > 1 && a != BaselineAlgorithm && a != NFPGreedyAlgorithm) {
			t.Fatal("short-guard blocks require 1..256 fresh baseline or NFP operations")
		}
	} else if !native9C && os.Getenv("BASELINE_PROFILE") != "" && (a == BaselineAlgorithm || a == NFPGreedyAlgorithm) {
		operations = 100
	}
	var result Result
	var runErr error
	var cacheHits, cacheMisses uint64
	var setup, optimize time.Duration
	latencies := make([]float64, 0, operations)
	var firstJSON []byte
	start := time.Now()
	for i := 0; i < operations && runErr == nil; i++ {
		operationContext := ctx
		operationCancel := func() {}
		setupStart := time.Now()
		if i != 0 || (native9C && operations > 1) {
			solver, cacheStatistics = optimizer()
		}
		if native9C {
			operationContext, operationCancel = context.WithTimeout(baseContext, time.Duration(seconds)*time.Second)
		}
		setup += time.Since(setupStart)
		optimizeStart := time.Now()
		result, runErr = solver.Optimize(operationContext, p)
		latency := time.Since(optimizeStart)
		optimize += latency
		operationCancel()
		latencies = append(latencies, float64(latency.Nanoseconds())/1e6)
		hits, misses := cacheStatistics()
		if native9C {
			cacheHits += hits
			cacheMisses += misses
		} else {
			cacheHits, cacheMisses = hits, misses
		}
		if native9C && operations > 1 && runErr == nil {
			data := baselineJSON(t, result)
			if i == 0 {
				firstJSON = data
			} else if !bytes.Equal(firstJSON, data) {
				t.Fatal("fresh operations in short-guard block produced different results")
			}
		}
	}
	elapsed := time.Since(start)
	if native9C && operations == 1 {
		elapsed = optimize
	}
	if e := syscall.Getrusage(syscall.RUSAGE_SELF, &cpu2); e != nil {
		t.Fatal(e)
	}
	runtime.ReadMemStats(&after)
	live := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(live)
	row := map[string]any{"case": os.Getenv("BASELINE_CASE"), "algorithm": a, "seed": seed, "limit_s": seconds, "duration_ms": float64(elapsed.Nanoseconds()) / 1e6, "cpu_ms": float64(cpu2.Utime.Nano()+cpu2.Stime.Nano()-cpu1.Utime.Nano()-cpu1.Stime.Nano()) / 1e6, "total_alloc_bytes": after.TotalAlloc - before.TotalAlloc, "allocs": after.Mallocs - before.Mallocs, "heap_alloc_bytes": after.HeapAlloc, "gc_heap_live_bytes": live[0].Value.Uint64(), "gc_count": after.NumGC - before.NumGC, "gc_pause_ns": after.PauseTotalNs - before.PauseTotalNs, "rss_peak_kib": cpu2.Maxrss, "fixture_ms": fixtureMS, "candidates": statistics.Generated.Load(), "nfp_calls": cacheHits + cacheMisses, "cache_misses": cacheMisses, "cache_hits": cacheHits, "status": "COMPLETED", "quality": nil, "validation_ms": nil}
	if native9C {
		row["decode_observation"] = observation
		row["operations"] = operations
		row["setup_ms"] = float64(setup.Nanoseconds()) / 1e6
		row["optimize_total_ms"] = float64(optimize.Nanoseconds()) / 1e6
		row["latencies_ms"] = latencies
	}
	if original != sha256.Sum256(baselineJSON(t, p)) {
		t.Fatal("source mutation on Optimize path")
	}
	if runErr != nil {
		row["status"] = baseline9BStatus(runErr)
		if errors.Is(runErr, context.DeadlineExceeded) {
			row["status"] = "TIMEOUT"
		}
		row["error"] = runErr.Error()
	} else {
		validationStart := time.Now()
		validateExperiment(t, p, result)
		e := simplefeatures.NewEngine()
		fitness, e2 := calculatePlacementsFitness(e, p, result.Placements)
		if e2 != nil {
			t.Fatal(e2)
		}
		area, areaErr := e.Area(p.Surface)
		if areaErr != nil || !floatsEqual(area, result.Metrics.SurfaceArea) || !floatsEqual(fitness.PlacedArea, result.Metrics.PlacedArea) {
			t.Fatal("area metric invariant")
		}
		quantities := map[int64]int{}
		for _, it := range p.Patterns {
			quantities[it.PatternID] = it.Quantity
		}
		for _, pl := range result.Placements {
			quantities[pl.PatternID]--
			allowed := false
			for _, angle := range p.AllowedRotations {
				if pl.Rotation == angle {
					allowed = true
				}
			}
			if !allowed || quantities[pl.PatternID] < 0 {
				t.Fatal("rotation/count invariant")
			}
		}
		unplaced := 0
		for _, it := range result.Unplaced {
			unplaced += it.Quantity
			quantities[it.PatternID] -= it.Quantity
		}
		for _, remaining := range quantities {
			if remaining != 0 {
				t.Fatal("quantity lost")
			}
		}
		if result.Metrics.RequestedCount != len(result.Placements)+unplaced || original != sha256.Sum256(baselineJSON(t, p)) {
			t.Fatal("count/source mutation")
		}
		formed := make([]dg.Polygon, 0, len(result.Placements))
		for _, pl := range result.Placements {
			var source dg.Polygon
			for _, it := range p.Patterns {
				if it.PatternID == pl.PatternID {
					source = it.Geometry
				}
			}
			g, er := e.Transform(source, pl.X, pl.Y, pl.Rotation)
			if er != nil {
				t.Fatal(er)
			}
			area, _ := e.Area(g)
			origArea, _ := e.Area(source)
			if math.Abs(area-origArea) > 1e-8*math.Max(1, origArea) {
				t.Fatal("transformed area changed")
			}
			formed = append(formed, g)
		}
		row["validation_ms"] = float64(time.Since(validationStart).Nanoseconds()) / 1e6
		row["quality"] = map[string]any{"metrics": result.Metrics, "unplaced": unplaced, "fitness": fitness, "valid": true}
		row["corpus"] = map[string]any{"Name": os.Getenv("BASELINE_CASE"), "Algorithm": a, "Problem": p, "Result": result, "Formed": formed}
	}
	row["run_id"] = os.Getenv("BASELINE_RUN_ID")
	row["input_hash"] = fmt.Sprintf("%x", original)
	if corpus, ok := row["corpus"].(map[string]any); ok {
		corpus["RunID"] = os.Getenv("BASELINE_RUN_ID")
	}
	t.Logf("BASELINE_RUN %s", baselineJSON(t, row))
}

func baseline9BStatus(err error) string {
	switch {
	case err == nil:
		return "COMPLETED"
	case errors.Is(err, context.DeadlineExceeded):
		return "TIMEOUT"
	case errors.Is(err, context.Canceled):
		return "CANCELLED"
	case errors.Is(err, geometry.ErrComplexity):
		return "COMPLEXITY"
	default:
		return "ALGORITHM_ERROR"
	}
}
func TestBaseline9BErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status string
	}{{nil, "COMPLETED"}, {fmt.Errorf("wrapped: %w", context.DeadlineExceeded), "TIMEOUT"}, {context.Canceled, "CANCELLED"}, {geometry.ErrComplexity, "COMPLEXITY"}, {fmt.Errorf("real failure"), "ALGORITHM_ERROR"}} {
		if got := baseline9BStatus(tc.err); got != tc.status {
			t.Fatalf("status=%s want=%s", got, tc.status)
		}
	}
}
