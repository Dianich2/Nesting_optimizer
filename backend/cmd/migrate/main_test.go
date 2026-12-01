package main

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestExplicitTargetRequiredBeforeDatabaseAccess(t *testing.T) {
	t.Setenv("MIGRATE_EXPECT_DATABASE", "")
	t.Setenv("MIGRATE_EXPECT_USER", "")
	var output bytes.Buffer
	if err := run([]string{"up"}, &output); err == nil {
		t.Fatal("implicit target accepted")
	}
	if output.Len() != 0 {
		t.Fatal("unverified target emitted")
	}
}
func TestEnvFilePasswordIsURLSafe(t *testing.T) {
	for _, key := range []string{"DB_USER", "DB_PASSWORD", "DB_NAME", "DB_HOST", "DB_PORT", "DB_SSL_MODE"} {
		t.Setenv(key, "")
		_ = os.Unsetenv(key)
	}
	password := `synthetic:@/#%$+?=\!`
	path := filepath.Join(t.TempDir(), "target.env")
	if err := os.WriteFile(path, []byte("DB_HOST=127.0.0.1\nDB_PORT=5432\nDB_USER=lab\nDB_NAME=lab_db\nDB_SSL_MODE=disable\nDB_PASSWORD='"+password+"'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(cfg.DSN())
	if err != nil {
		t.Fatal("invalid URL")
	}
	actual, _ := parsed.User.Password()
	if actual != password || parsed.Path != "/lab_db" {
		t.Fatal("password was expanded or DSN corrupted")
	}
}

func targetArgs() []string {
	return []string{"-expect-host", "127.0.0.1", "-expect-port", "65431", "-expect-database", "isolated", "-expect-user", "isolated"}
}
func setTargetEnvironment(t *testing.T) {
	t.Helper()
	for key, value := range map[string]string{"DB_HOST": "127.0.0.1", "DB_PORT": "65431", "DB_NAME": "isolated", "DB_USER": "isolated", "DB_PASSWORD": "synthetic-only", "DB_SSL_MODE": "disable"} {
		t.Setenv(key, value)
	}
}
func TestExplicitFileAndTargetFailuresBeforeConnection(t *testing.T) {
	setTargetEnvironment(t)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"missing file", []string{"-env-file", filepath.Join(t.TempDir(), "missing.env"), "up"}, "cannot read explicit DB env-file"},
		{"empty explicit file", []string{"-env-file", "", "up"}, "explicit env-file must not be empty"},
		{"host mismatch", []string{"-expect-host", "localhost", "up"}, "configured DB identity does not match"},
		{"port mismatch", []string{"-expect-port", "65430", "up"}, "configured DB identity does not match"},
		{"bad port", []string{"-expect-port", "0", "up"}, "valid expected database port"},
		{"trailing flag", []string{"up", "-dir", "/other"}, "no additional arguments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			err := run(append(targetArgs(), tc.args...), &output)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unexpected result: %v", err)
			}
			if output.Len() != 0 {
				t.Fatal("unverified target emitted")
			}
		})
	}
}
func TestCommandGrammar(t *testing.T) {
	for _, args := range [][]string{{"check"}, {"up"}, {"down"}, {"status"}, {"version"}, {"reset"}, {"up-to", "20261130120000"}, {"down-to", "0"}} {
		if err := validateCommand(args); err != nil {
			t.Fatalf("valid command %v: %v", args, err)
		}
	}
	for _, args := range [][]string{nil, {"create", "oops"}, {"up", "-dir", "/other"}, {"up", "-table", "other"}, {"up", "-env", "other.env"}, {"up", "-no-versioning"}, {"up", "postgres", "postgres://other"}, {"up-to"}, {"up-to", "-1"}, {"down-to", "1", "-table", "other"}, {"up-to", "1e3"}, {"up-to", "9223372036854775808"}, {"status", "-h"}} {
		if err := validateCommand(args); err == nil {
			t.Fatalf("unsafe command accepted: %v", args)
		}
	}
}
func TestConfigurationSourcesAndGooseIsolation(t *testing.T) {
	setTargetEnvironment(t)
	t.Setenv("GOOSE_TABLE", "ambient_table")
	t.Setenv("GOOSE_DBSTRING", "ambient_target")
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("DB_HOST=filehost\nDB_PORT=5432\nDB_USER=fileuser\nDB_NAME=filedb\nGOOSE_TABLE=file_table\nGOOSE_DBSTRING=file_target\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	cfg, err := loadDatabase("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "127.0.0.1" || cfg.Port != 65431 {
		t.Fatal("environment mode read implicit .env")
	}
	cfg, err = loadDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "filehost" || cfg.User != "fileuser" || cfg.DBName != "filedb" {
		t.Fatal("explicit file was overridden by ambient DB variables")
	}
	if os.Getenv("GOOSE_TABLE") != "ambient_table" || os.Getenv("GOOSE_DBSTRING") != "ambient_target" {
		t.Fatal("file exported arbitrary variables")
	}
	cmd := gooseCommand(cfg, "/fixed/migrations", []string{"up"})
	want := []string{"goose", "-env=none", "-dir", "/fixed/migrations", "-table", "goose_db_version", "up"}
	if !reflect.DeepEqual(cmd.Args, want) {
		t.Fatalf("unfixed Goose arguments: %v", cmd.Args)
	}
	env := gooseEnvironment(cfg, []string{"PATH=/safe/bin", "GOOSE_TABLE=evil", "GOOSE_MIGRATION_DIR=/evil", "GOOSE_DRIVER=sqlite3", "GOOSE_DBSTRING=evil", "GOOSE_ENV=evil", "GOOSE_VERBOSE=true"})
	if !reflect.DeepEqual(env, []string{"PATH=/safe/bin", "GOOSE_DRIVER=postgres", "GOOSE_DBSTRING=" + cfg.DSN()}) {
		t.Fatal("ambient Goose settings survived")
	}
}
func TestEnvironmentPasswordIsURLSafe(t *testing.T) {
	setTargetEnvironment(t)
	password := `synthetic:@/#%$+?=\!`
	t.Setenv("DB_PASSWORD", password)
	cfg, err := loadDatabase("")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(cfg.DSN())
	if err != nil {
		t.Fatal("invalid URL")
	}
	actual, _ := parsed.User.Password()
	if actual != password {
		t.Fatal("environment password corrupted")
	}
}

func TestEveryExpectedTargetComponentRequired(t *testing.T) {
	setTargetEnvironment(t)
	for _, key := range []string{"MIGRATE_EXPECT_HOST", "MIGRATE_EXPECT_PORT", "MIGRATE_EXPECT_DATABASE", "MIGRATE_EXPECT_USER"} {
		t.Setenv(key, "")
	}
	for _, name := range []string{"host", "port", "database", "user", "schema"} {
		t.Run(name, func(t *testing.T) {
			args := append(targetArgs(), "-expect-"+name, "", "up")
			var output bytes.Buffer
			err := run(args, &output)
			if err == nil || !strings.Contains(err.Error(), "supply") {
				t.Fatalf("missing expected %s did not fail before connection: %v", name, err)
			}
			if output.Len() != 0 {
				t.Fatal("unverified target emitted")
			}
		})
	}
}
