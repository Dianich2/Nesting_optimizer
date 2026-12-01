// healthcheck is container readiness, not a new public API: HTTP liveness plus
// a read-only database/schema gate. It emits no credentials or driver errors.
package main

import (
	"context"
	"github.com/ilyakaznacheev/cleanenv"
	"net/http"
	"os"
	"server_nesting_optimizer/internal/config"
	"server_nesting_optimizer/internal/repository/postgres"
	"strconv"
	"time"
)

func ready() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	port := os.Getenv("HTTP_PORT")
	if port == "" {
		port = "8082"
	}
	if n, e := strconv.Atoi(port); e != nil || n < 1 || n > 65535 {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:"+port+"/health", nil)
	if err != nil {
		return false
	}
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		return false
	}
	var cfg struct {
		DB config.DBConfig `env-prefix:"DB_"`
	}
	if err = cleanenv.ReadEnv(&cfg); err != nil {
		return false
	}
	db, err := postgres.New(ctx, cfg.DB)
	if err != nil {
		return false
	}
	defer func() { _ = db.Close() }()
	return postgres.ValidateSchema(ctx, db) == nil
}
func main() {
	if !ready() {
		os.Exit(1)
	}
}
