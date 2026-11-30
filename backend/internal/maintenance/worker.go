// Package maintenance schedules bounded independent expiry and compaction passes.
package maintenance

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

const MaxBatchesPerTick = 10

type Repository interface {
	ExpireBatch(context.Context, int) (int, error)
	CompactBatch(context.Context, int, time.Duration) (int, error)
}
type Options struct {
	Enabled                                                  bool
	ExpiryInterval, CleanupInterval, Retention, QueryTimeout time.Duration
	BatchSize                                                int
}
type TickSource func(time.Duration) (<-chan time.Time, func())

type Worker struct {
	repo             Repository
	options          Options
	log              *slog.Logger
	ticks            TickSource
	mu               sync.Mutex
	started, stopped bool
	ctx              context.Context
	cancel           context.CancelFunc
	wg               sync.WaitGroup
}

func New(repo Repository, options Options, log *slog.Logger, ticks TickSource) *Worker {
	if log == nil {
		log = slog.Default()
	}
	if ticks == nil {
		ticks = func(d time.Duration) (<-chan time.Time, func()) { t := time.NewTicker(d); return t.C, t.Stop }
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Worker{repo: repo, options: options, log: log, ticks: ticks, ctx: ctx, cancel: cancel}
}
func (w *Worker) Start() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.started || w.stopped || !w.options.Enabled {
		return
	}
	w.started = true
	w.wg.Add(2)
	go w.loop("expiry", w.options.ExpiryInterval, w.repo.ExpireBatch)
	go w.loop("compaction", w.options.CleanupInterval, func(ctx context.Context, n int) (int, error) { return w.repo.CompactBatch(ctx, n, w.options.Retention) })
}
func (w *Worker) Stop() {
	w.mu.Lock()
	w.stopped = true
	w.cancel()
	w.mu.Unlock()
	w.wg.Wait()
}
func (w *Worker) loop(task string, interval time.Duration, batch func(context.Context, int) (int, error)) {
	defer w.wg.Done()
	ticks, stop := w.ticks(interval)
	defer stop()
	for {
		if w.ctx.Err() != nil {
			return
		}
		began := time.Now()
		total := 0
		failed := false
		for i := 0; i < MaxBatchesPerTick && w.ctx.Err() == nil; i++ {
			ctx, cancel := context.WithTimeout(w.ctx, w.options.QueryTimeout)
			count, err := batch(ctx, w.options.BatchSize)
			cancel()
			if err != nil {
				failed = true
				break
			}
			total += count
			if count == 0 {
				break
			}
		}
		// Never log a driver error, payload or DSN. One event per nonempty/error pass.
		if w.ctx.Err() != nil {
			return
		}
		if failed {
			w.log.Warn("nesting maintenance", "task", task, "rows", total, "duration", time.Since(began), "failed", true)
		} else if total > 0 {
			w.log.Info("nesting maintenance", "task", task, "rows", total, "duration", time.Since(began), "failed", false)
		}
		select {
		case <-w.ctx.Done():
			return
		case <-ticks:
		}
	}
}
