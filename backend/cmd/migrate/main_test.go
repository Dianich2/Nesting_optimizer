package main

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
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
