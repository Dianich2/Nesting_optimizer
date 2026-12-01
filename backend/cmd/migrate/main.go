// migrate is an explicit, identity-checked Goose launcher. Credentials travel in
// the child environment, never command arguments or Make's expanded recipes.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ilyakaznacheev/cleanenv"
	_ "github.com/lib/pq"
	"server_nesting_optimizer/internal/config"
)

const gooseVersion = "v3.29.0"

type databaseConfig struct {
	DB config.DBConfig `env-prefix:"DB_"`
}

func loadDatabase(path string) (config.DBConfig, error) {
	var c databaseConfig
	if _, err := os.Stat(path); err == nil {
		if err = cleanenv.ReadConfig(path, &c); err != nil {
			return c.DB, fmt.Errorf("invalid DB env-file")
		}
	} else if os.IsNotExist(err) {
		if err = cleanenv.ReadEnv(&c); err != nil {
			return c.DB, fmt.Errorf("invalid DB environment")
		}
	} else {
		return c.DB, fmt.Errorf("cannot read DB env-file")
	}
	if c.DB.Host == "" || c.DB.User == "" || c.DB.DBName == "" || c.DB.Port < 1 || c.DB.Port > 65535 {
		return c.DB, fmt.Errorf("DB_HOST/USER/NAME and valid DB_PORT are required")
	}
	return c.DB, nil
}
func run(args []string, out io.Writer) error {
	f := flag.NewFlagSet("migrate", flag.ContinueOnError)
	f.SetOutput(out)
	expectedDB := f.String("expect-database", os.Getenv("MIGRATE_EXPECT_DATABASE"), "required database identity")
	expectedUser := f.String("expect-user", os.Getenv("MIGRATE_EXPECT_USER"), "required database role")
	expectedSchema := f.String("expect-schema", "public", "required active schema")
	envfile := f.String("env-file", ".env", "DB env-file (environment used if missing)")
	directory := f.String("dir", "migrations", "migration directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *expectedDB == "" || *expectedUser == "" || *expectedSchema == "" {
		return fmt.Errorf("supply -expect-database and -expect-user before accessing a database")
	}
	commands := map[string]bool{"check": true, "up": true, "up-to": true, "down": true, "down-to": true, "status": true, "version": true, "reset": true}
	if f.NArg() == 0 || !commands[f.Arg(0)] {
		return fmt.Errorf("choose check/up/up-to/down/down-to/status/version/reset")
	}
	cfg, err := loadDatabase(*envfile)
	if err != nil {
		return err
	}
	if cfg.DBName != *expectedDB || cfg.User != *expectedUser {
		return fmt.Errorf("configured DB identity does not match explicit expected target")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", cfg.DSN())
	if err != nil {
		return fmt.Errorf("database configuration rejected")
	}
	defer func() { _ = db.Close() }()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("database identity check connection failed")
	}
	defer func() { _ = tx.Rollback() }()
	var database, user, schema, postgis string
	if err = tx.QueryRowContext(ctx, "SELECT current_database(),current_user,current_schema(),postgis_version()").Scan(&database, &user, &schema, &postgis); err != nil {
		return fmt.Errorf("cannot verify database/schema/PostGIS")
	}
	if database != *expectedDB || user != *expectedUser || schema != *expectedSchema {
		return fmt.Errorf("actual database identity does not match expected target")
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("database read-only check failed")
	}
	if _, err = fmt.Fprintf(out, "Verified target host=%s port=%d database=%s user=%s schema=%s PostGIS=%s\n", cfg.Host, cfg.Port, database, user, schema, postgis); err != nil {
		return fmt.Errorf("cannot report verified target")
	}
	if f.Arg(0) == "check" {
		return nil
	}
	version, err := exec.Command("goose", "--version").CombinedOutput()
	if err != nil || strings.TrimSpace(string(version)) != "goose version: "+gooseVersion {
		return fmt.Errorf("install Goose %s before running migrations", gooseVersion)
	}
	dir, err := filepath.Abs(*directory)
	if err != nil {
		return fmt.Errorf("invalid migration directory")
	}
	if files, e := filepath.Glob(filepath.Join(dir, "*.sql")); e != nil || len(files) == 0 {
		return fmt.Errorf("no SQL migrations found")
	}
	command := exec.Command("goose", append([]string{"-dir", dir}, f.Args()...)...)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GOOSE_") {
			command.Env = append(command.Env, entry)
		}
	}
	command.Env = append(command.Env, "GOOSE_DRIVER=postgres", "GOOSE_DBSTRING="+cfg.DSN())
	data, runErr := command.CombinedOutput()
	text := string(data)
	for _, secret := range []string{cfg.DSN(), cfg.Password, url.QueryEscape(cfg.Password), url.PathEscape(cfg.Password)} {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	_, _ = io.WriteString(out, text)
	if runErr != nil {
		return fmt.Errorf("goose command failed; inspect the verified target and migration status")
	}
	return nil
}
func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
