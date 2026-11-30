package app

import (
	"context"
	"fmt"
	"log/slog"
	"server_nesting_optimizer/internal/app/container"
	"server_nesting_optimizer/internal/config"
	"server_nesting_optimizer/internal/maintenance"
	"server_nesting_optimizer/internal/repository/postgres"
	httptransport "server_nesting_optimizer/internal/transport/http"
	"server_nesting_optimizer/pkg/logger"
	"sync"

	"github.com/gofiber/fiber/v3"
	"github.com/jmoiron/sqlx"
)

type App struct {
	cfg      config.Config
	log      *slog.Logger
	server   *fiber.App
	db       *sqlx.DB
	worker   *maintenance.Worker
	stopOnce sync.Once
}

func New() (*App, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}

	log := logger.New(cfg.Log.Level)

	ctx := context.Background()

	db, err := postgres.New(ctx, cfg.DB)

	if err != nil {
		return nil, fmt.Errorf("create db connection pool: %w", err)
	}

	if err = postgres.ValidateSchema(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}

	deps, err := container.New(db, cfg)
	if err != nil {
		if err := db.Close(); err != nil {
			log.Error("failed to close DB", "error", err)
		}

		return nil, fmt.Errorf("create dependencies: %w", err)
	}

	server := httptransport.NewRouter(deps, cfg)
	n := cfg.Nesting
	worker := maintenance.New(postgres.NewNestingOperationRepository(db), maintenance.Options{Enabled: n.CleanupEnabled, ExpiryInterval: n.ExpiryInterval, CleanupInterval: n.CleanupInterval, Retention: n.ResultRetention, BatchSize: n.CleanupBatchSize, QueryTimeout: n.CleanupQueryTimeout}, log, nil)

	return &App{
		cfg:    cfg,
		worker: worker,
		log:    log,
		server: server,
		db:     db,
	}, nil
}

func (a *App) Run() error {
	a.worker.Start()
	defer a.worker.Stop()
	addr := fmt.Sprintf(":%d", a.cfg.HTTP.Port)

	a.log.Info(
		"starting http server",
		"addr", addr,
		"env", a.cfg.App.Env,
	)

	return a.server.Listen(addr)
}

func (a *App) Stop() {
	a.stopOnce.Do(func() {
		if a.worker != nil {
			a.worker.Stop()
		}
		if a.server != nil {
			if err := a.server.Shutdown(); err != nil {
				a.log.Error("failed to shutdown server", "error", err)
			}
		}
		if a.db != nil {
			if err := a.db.Close(); err != nil {
				a.log.Error("failed to close DB", "error", err)
			}
		}

		a.log.Info("application stopped")
	})
}
