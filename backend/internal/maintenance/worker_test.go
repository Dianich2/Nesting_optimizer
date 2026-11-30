package maintenance

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
)

type fakeRepo struct {
	expiry  func(context.Context, int) (int, error)
	compact func(context.Context, int, time.Duration) (int, error)
}

func (r fakeRepo) ExpireBatch(ctx context.Context, n int) (int, error) { return r.expiry(ctx, n) }
func (r fakeRepo) CompactBatch(ctx context.Context, n int, d time.Duration) (int, error) {
	return r.compact(ctx, n, d)
}
func options() Options {
	return Options{Enabled: true, ExpiryInterval: time.Second, CleanupInterval: time.Hour, Retention: 720 * time.Hour, QueryTimeout: time.Second, BatchSize: 3}
}
func receive[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(3 * time.Second):
		t.Fatal("maintenance barrier timed out")
		var zero T
		return zero
	}
}
func TestWorkerBoundedIndependentAndStop(t *testing.T) {
	ticks := make(chan chan time.Time, 2)
	expired := make(chan struct{}, 30)
	compacted := make(chan struct{}, 30)
	var calls atomic.Int32
	r := fakeRepo{expiry: func(ctx context.Context, n int) (int, error) {
		if n != 3 {
			t.Error(n)
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("missing SQL deadline")
		}
		calls.Add(1)
		expired <- struct{}{}
		return n, nil
	}, compact: func(ctx context.Context, _ int, d time.Duration) (int, error) {
		if d != 720*time.Hour {
			t.Error(d)
		}
		compacted <- struct{}{}
		<-ctx.Done()
		return 0, ctx.Err()
	}}
	w := New(r, options(), nil, func(time.Duration) (<-chan time.Time, func()) {
		c := make(chan time.Time, 1)
		ticks <- c
		return c, func() {}
	})
	w.Start()
	w.Start()
	defer w.Stop()
	a, b := receive(t, ticks), receive(t, ticks)
	for i := 0; i < MaxBatchesPerTick; i++ {
		receive(t, expired)
	}
	receive(t, compacted)
	if calls.Load() != MaxBatchesPerTick {
		t.Fatal("unbounded pass", calls.Load())
	}
	// Both tick sources may fire; expiry remains bounded, compaction has no overlap.
	a <- time.Now()
	b <- time.Now()
	for i := 0; i < MaxBatchesPerTick; i++ {
		receive(t, expired)
	}
	w.Stop()
	w.Stop()
	if calls.Load() != 2*MaxBatchesPerTick {
		t.Fatal("overlapping or unbounded passes", calls.Load())
	}
}
func TestWorkerDisabledAndStopBeforeStart(t *testing.T) {
	cfg := options()
	cfg.Enabled = false
	w := New(nil, cfg, nil, func(time.Duration) (<-chan time.Time, func()) { t.Error("disabled ticker"); return nil, func() {} })
	w.Start()
	w.Stop()
	w.Stop()
	w.Start()
	cfg.Enabled = true
	w = New(nil, cfg, nil, nil)
	w.Stop()
	w.Start()
}
func TestWorkerFailureRetriesOnlyOnTick(t *testing.T) {
	ticks := make(chan time.Time, 1)
	seen := make(chan int, 5)
	var calls atomic.Int32
	var logs bytes.Buffer
	r := fakeRepo{expiry: func(context.Context, int) (int, error) {
		n := int(calls.Add(1))
		seen <- n
		if n == 1 {
			return 0, errors.New("secret DSN")
		}
		return 0, nil
	}, compact: func(context.Context, int, time.Duration) (int, error) { return 0, nil }}
	w := New(r, options(), slog.New(slog.NewTextHandler(&logs, nil)), func(d time.Duration) (<-chan time.Time, func()) {
		if d == time.Second {
			return ticks, func() {}
		}
		return make(chan time.Time), func() {}
	})
	w.Start()
	if receive(t, seen) != 1 {
		t.Fatal("no immediate pass")
	}
	ticks <- time.Now()
	if receive(t, seen) != 2 {
		t.Fatal("no retry")
	}
	w.Stop()
	if calls.Load() != 2 || bytes.Contains(logs.Bytes(), []byte("secret")) {
		t.Fatal("unsafe retry/log", calls.Load())
	}
}
func TestWorkerQueryTimeout(t *testing.T) {
	done := make(chan error, 1)
	cfg := options()
	cfg.QueryTimeout = 10 * time.Millisecond
	r := fakeRepo{expiry: func(ctx context.Context, _ int) (int, error) { <-ctx.Done(); done <- ctx.Err(); return 0, ctx.Err() }, compact: func(context.Context, int, time.Duration) (int, error) { return 0, nil }}
	w := New(r, cfg, nil, func(time.Duration) (<-chan time.Time, func()) { return make(chan time.Time), func() {} })
	w.Start()
	defer w.Stop()
	if !errors.Is(receive(t, done), context.DeadlineExceeded) {
		t.Fatal("query did not time out")
	}
}
