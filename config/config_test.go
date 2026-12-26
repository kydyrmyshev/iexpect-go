package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(t *testing.T, src string) *Config {
	t.Helper()
	p := filepath.Join(t.TempDir(), "iexpect.yaml")
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDatabasesResolve(t *testing.T) {
	c := load(t, `
databases:
  main: { driver: postgresql, dsn: "postgres://local/app" }
  audit: { dsn: "postgres://local/audit" }
  my: { driver: MariaDB, dsn: "u:p@tcp(localhost)/app" }
  ms: { driver: sqlserver, dsn: "sqlserver://localhost" }
envs:
  local: {}
  staging:
    databases:
      main: { dsn: "postgres://staging/app" }
`)
	r, err := c.Resolve("local")
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Databases["main"]; got.Driver != "postgres" || got.DSN != "postgres://local/app" {
		t.Fatalf("local main = %+v", got)
	}
	if got := r.Databases["audit"]; got.Driver != "postgres" {
		t.Fatalf("driver default: %+v", got)
	}
	if my, ms := r.Databases["my"].Driver, r.Databases["ms"].Driver; my != "mysql" || ms != "mssql" {
		t.Fatalf("driver synonyms: %q, %q", my, ms)
	}

	r, err = c.Resolve("staging")
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Databases["main"]; got.DSN != "postgres://staging/app" || got.Driver != "postgres" {
		t.Fatalf("staging main = %+v", got)
	}
}

func TestDatabasesErrors(t *testing.T) {
	cases := map[string]string{
		`databases: { main: { driver: oracle, dsn: x } }`: `unknown driver "oracle"`,
		`databases: { main: { driver: postgres } }`:       "dsn is required",
	}
	for src, want := range cases {
		_, err := load(t, src).Resolve("")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", src, want, err)
		}
	}
}
