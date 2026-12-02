package nesting

import (
	"testing"

	"server_nesting_optimizer/internal/geometry/nfp"
	"server_nesting_optimizer/internal/geometry/simplefeatures"
)

func baseline9COptimizer(t *testing.T, algorithm Algorithm, seed int64) (Optimizer, func() (uint64, uint64)) {
	t.Helper()
	engine := simplefeatures.NewEngine()
	builder := nfp.NewCachedBuilder(nfp.NewBuilder(engine))
	// The measurement overlay adds a read-only accessor to the concrete
	// production cache. No trace wrapper changes the builder's identity.
	counters, ok := any(builder).(interface{ Baseline9CCounters() (uint64, uint64) })
	if !ok {
		t.Fatal("9C benchmark requires the frozen measurement overlay")
	}
	return baselineOptimizerWithBuilder(t, algorithm, seed, engine, builder), counters.Baseline9CCounters
}
