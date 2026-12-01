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
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	_ "github.com/lib/pq"
	"server_nesting_optimizer/internal/config"
)

const gooseVersion = "v3.29.0"

// A file is a separate source, not a way to export arbitrary variables to the
// process. In environment mode the working directory's .env is never consulted.
func loadDatabase(path string) (config.DBConfig, error) {
	lookup := os.LookupEnv
	if path != "" {
		values, err := godotenv.Read(path)
		if err != nil {
			return config.DBConfig{}, fmt.Errorf("cannot read explicit DB env-file")
		}
		lookup = func(key string) (string, bool) {
			value, ok := values[key]
			return value, ok
		}
	}
	var cfg config.DBConfig
	// Keep defaults in DBConfig's existing tags rather than duplicating them here.
	value := reflect.ValueOf(&cfg).Elem()
	for i := 0; i < value.NumField(); i++ {
		field := value.Type().Field(i)
		raw, ok := lookup("DB_" + field.Tag.Get("env"))
		if !ok {
			raw = field.Tag.Get("env-default")
		}
		switch value.Field(i).Kind() {
		case reflect.String:
			value.Field(i).SetString(raw)
		case reflect.Int:
			n, err := strconv.Atoi(raw)
			if err != nil {
				return cfg, fmt.Errorf("invalid DB port")
			}
			value.Field(i).SetInt(int64(n))
		default:
			return cfg, fmt.Errorf("unsupported DB configuration field")
		}
	}
	if cfg.Host == "" || cfg.User == "" || cfg.DBName == "" || cfg.Port < 1 || cfg.Port > 65535 {
		return cfg, fmt.Errorf("DB_HOST/USER/NAME and valid DB_PORT are required")
	}
	return cfg, nil
}

// Goose parses flags even after a command. Only our small command grammar may
// reach it; no trailing flags, driver/DSN positional arguments or arbitrary SQL.
func validateCommand(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("choose check/up/up-to/down/down-to/status/version/reset")
	}
	switch args[0] {
	case "check", "up", "down", "status", "version", "reset":
		if len(args) != 1 {
			return fmt.Errorf("migration command takes no additional arguments")
		}
	case "up-to", "down-to":
		if len(args) != 2 || args[1] == "" {
			return fmt.Errorf("migration command requires one nonnegative decimal version")
		}
		for _, c := range args[1] {
			if c < '0' || c > '9' {
				return fmt.Errorf("invalid migration version")
			}
		}
		if _, err := strconv.ParseUint(args[1], 10, 63); err != nil {
			return fmt.Errorf("invalid migration version")
		}
	default:
		return fmt.Errorf("unsupported migration command")
	}
	return nil
}
func gooseEnvironment(cfg config.DBConfig, parent []string) []string {
	env := make([]string, 0, len(parent)+2)
	for _, entry := range parent {
		if !strings.HasPrefix(entry, "GOOSE_") {
			env = append(env, entry)
		}
	}
	return append(env, "GOOSE_DRIVER=postgres", "GOOSE_DBSTRING="+cfg.DSN())
}
func gooseCommand(cfg config.DBConfig, dir string, args []string) *exec.Cmd {
	command := exec.Command("goose", append([]string{"-env=none", "-dir", dir, "-table", "goose_db_version"}, args...)...)
	command.Env = gooseEnvironment(cfg, os.Environ())
	return command
}

func run(args []string, out io.Writer) error {
	f := flag.NewFlagSet("migrate", flag.ContinueOnError)
	f.SetOutput(out)
	expectedHost := f.String("expect-host", os.Getenv("MIGRATE_EXPECT_HOST"), "required client-side database host")
	expectedPort := f.String("expect-port", os.Getenv("MIGRATE_EXPECT_PORT"), "required client-side database port")
	expectedDB := f.String("expect-database", os.Getenv("MIGRATE_EXPECT_DATABASE"), "required database identity")
	expectedUser := f.String("expect-user", os.Getenv("MIGRATE_EXPECT_USER"), "required database role")
	expectedSchema := f.String("expect-schema", "public", "required active schema")
	envfile := f.String("env-file", "", "explicit DB env-file; omit for environment-only mode (no automatic .env)")
	directory := f.String("dir", "migrations", "migration directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *expectedHost == "" || *expectedDB == "" || *expectedUser == "" || *expectedSchema == "" {
		return fmt.Errorf("supply expected host/port/database/user/schema before accessing a database")
	}
	port, err := strconv.Atoi(*expectedPort)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("supply a valid expected database port")
	}
	explicitEmptyFile := false
	f.Visit(func(v *flag.Flag) {
		if v.Name == "env-file" && *envfile == "" {
			explicitEmptyFile = true
		}
	})
	if explicitEmptyFile {
		return fmt.Errorf("explicit env-file must not be empty; omit the flag for environment mode")
	}
	if err := validateCommand(f.Args()); err != nil {
		return err
	}
	cfg, err := loadDatabase(*envfile)
	if err != nil {
		return err
	}
	if cfg.Host != *expectedHost || cfg.Port != port || cfg.DBName != *expectedDB || cfg.User != *expectedUser {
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
	var serverAddress sql.NullString
	var serverPort sql.NullInt64
	if err = tx.QueryRowContext(ctx, "SELECT current_database(),current_user,current_schema(),postgis_version(),inet_server_addr()::text,inet_server_port()").Scan(&database, &user, &schema, &postgis, &serverAddress, &serverPort); err != nil {
		return fmt.Errorf("cannot verify database/schema/PostGIS")
	}
	if database != *expectedDB || user != *expectedUser || schema != *expectedSchema {
		return fmt.Errorf("actual database identity does not match expected target")
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("database read-only check failed")
	}
	if _, err = fmt.Fprintf(out, "Verified target host=%s port=%d database=%s user=%s schema=%s PostGIS=%s server_address=%s server_port=%d\n", cfg.Host, cfg.Port, database, user, schema, postgis, serverAddress.String, serverPort.Int64); err != nil {
		return fmt.Errorf("cannot report verified target")
	}
	if f.Arg(0) == "check" {
		return nil
	}
	versionCommand := exec.Command("goose", "-env=none", "--version")
	versionCommand.Env = gooseEnvironment(cfg, os.Environ())
	version, err := versionCommand.CombinedOutput()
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
	command := gooseCommand(cfg, dir, f.Args())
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
