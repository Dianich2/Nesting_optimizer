package nesting

import (
	"context"
	"encoding/binary"
	"math"
)

type benchmarkDecodeObservationKey struct{}

// The benchmark snapshot adds calls to these probes. Sequence tracking is
// enabled only for the pilot, so its allocations are separate from timing.
type benchmarkDecodeObservation struct {
	PhysicalDecodes  uint64 `json:"physical_decodes"`
	UniqueExact      int    `json:"unique_exact"`
	UniqueSemantic   int    `json:"unique_semantic"`
	MemoHits         uint64 `json:"memo_hits"`
	MemoPeakBytes    int    `json:"memo_peak_bytes"`
	exactSequences   map[string]struct{}
	logicalSequences map[string]struct{}
}

func newBenchmarkDecodeObservation(trackSequences bool) *benchmarkDecodeObservation {
	observation := &benchmarkDecodeObservation{}
	if trackSequences {
		observation.exactSequences = make(map[string]struct{})
		observation.logicalSequences = make(map[string]struct{})
	}
	return observation
}

func withBenchmarkDecodeObservation(ctx context.Context, stats *benchmarkDecodeObservation) context.Context {
	return context.WithValue(ctx, benchmarkDecodeObservationKey{}, stats)
}

func recordBenchmarkDecode(ctx context.Context, chromosome Chromosome) {
	observation, _ := ctx.Value(benchmarkDecodeObservationKey{}).(*benchmarkDecodeObservation)
	if observation == nil {
		return
	}
	observation.PhysicalDecodes++
	if observation.exactSequences == nil {
		return
	}
	observation.exactSequences[benchmarkSequenceKey(chromosome, true)] = struct{}{}
	observation.logicalSequences[benchmarkSequenceKey(chromosome, false)] = struct{}{}
	observation.UniqueExact = len(observation.exactSequences)
	observation.UniqueSemantic = len(observation.logicalSequences)
}

func benchmarkSequenceKey(chromosome Chromosome, exact bool) string {
	width := 16
	if exact {
		width = 24
	}
	key := make([]byte, 0, len(chromosome.Genes)*width)
	for _, gene := range chromosome.Genes {
		if exact {
			key = binary.LittleEndian.AppendUint64(key, uint64(gene.InstanceID))
		}
		key = binary.LittleEndian.AppendUint64(key, uint64(gene.PatternID))
		key = binary.LittleEndian.AppendUint64(key, math.Float64bits(gene.Rotation))
	}
	return string(key)
}

func recordBenchmarkMemoHit(ctx context.Context) {
	if observation, _ := ctx.Value(benchmarkDecodeObservationKey{}).(*benchmarkDecodeObservation); observation != nil {
		observation.MemoHits++
	}
}

func recordBenchmarkMemoBytes(ctx context.Context, retainedBytes int) {
	if observation, _ := ctx.Value(benchmarkDecodeObservationKey{}).(*benchmarkDecodeObservation); observation != nil {
		observation.MemoPeakBytes = max(observation.MemoPeakBytes, retainedBytes)
	}
}
