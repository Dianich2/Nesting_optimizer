package nesting

import (
	"encoding/json"
	"testing"
)

func TestBenchmarkDecodeObservation(t *testing.T) {
	stats := newBenchmarkDecodeObservation(true)
	ctx := withBenchmarkDecodeObservation(t.Context(), stats)
	recordBenchmarkDecode(ctx, Chromosome{Genes: []Gene{{PatternID: 1, InstanceID: 1}}})
	recordBenchmarkDecode(ctx, Chromosome{Genes: []Gene{{PatternID: 1, InstanceID: 2}}})
	recordBenchmarkDecode(ctx, Chromosome{Genes: []Gene{{PatternID: 1, InstanceID: 2}}})
	recordBenchmarkMemoHit(ctx)
	recordBenchmarkMemoBytes(ctx, 32)
	recordBenchmarkMemoBytes(ctx, 16)
	data, err := json.Marshal(stats)
	if err != nil || string(data) != `{"physical_decodes":3,"unique_exact":2,"unique_semantic":1,"memo_hits":1,"memo_peak_bytes":32}` {
		t.Fatalf("invalid diagnostic evidence: %s %v", data, err)
	}
}
