package runner

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSQLValue(t *testing.T) {
	ts := time.Date(2026, 12, 24, 10, 30, 0, 0, time.UTC)
	cases := []struct {
		in     any
		dbType string
		want   any
	}{
		{nil, "TEXT", nil},
		{int64(42), "INT8", 42.0},
		{int32(7), "INT4", 7.0},
		{"12.50", "NUMERIC", 12.5},
		{"abc", "NUMERIC", "abc"},
		{`{"a":1}`, "JSONB", map[string]any{"a": 1.0}},
		{[]byte(`[1,2]`), "JSON", []any{1.0, 2.0}},
		{ts, "TIMESTAMPTZ", "2026-12-24T10:30:00Z"},
		{ts, "DATE", "2026-12-24"},
		{true, "BOOL", true},
		{[16]byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0, 1, 2, 3, 4, 5, 6, 7, 8}, "UUID", "12345678-9abc-def0-0102-030405060708"},
	}
	for _, c := range cases {
		got := sqlValue(c.in, c.dbType)
		if !equal(got, c.want) {
			t.Errorf("sqlValue(%#v, %s) = %#v, want %#v", c.in, c.dbType, got, c.want)
		}
	}
}

func equal(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestSQLConfigErrors(t *testing.T) {
	r := New(Options{Seed: 1})
	res := r.RunFile(context.Background(), parse(t, `steps: [{ sql: { query: "select 1" } }]`))
	if !strings.Contains(allErrors(res), "no databases configured") {
		t.Fatalf("got: %s", allErrors(res))
	}

	r = New(Options{Seed: 1, Databases: map[string]DB{"a": {Driver: "postgres", DSN: "x"}, "b": {Driver: "postgres", DSN: "y"}}})
	res = r.RunFile(context.Background(), parse(t, `steps: [{ sql: { query: "select 1" } }]`))
	if !strings.Contains(allErrors(res), "set sql.db") {
		t.Fatalf("got: %s", allErrors(res))
	}
	res = r.RunFile(context.Background(), parse(t, `steps: [{ sql: { db: c, query: "select 1" } }]`))
	if !strings.Contains(allErrors(res), `unknown database "c"`) {
		t.Fatalf("got: %s", allErrors(res))
	}
}

// Интеграционный тест: нужен Postgres, например
//
//	docker run -d --rm -e POSTGRES_PASSWORD=pw -p 55432:5432 postgres:17-alpine
//	IEXPECT_TEST_PG_DSN='postgres://postgres:pw@localhost:55432/postgres?sslmode=disable' go test ./runner -run SQL
func TestSQLPostgres(t *testing.T) {
	dsn := os.Getenv("IEXPECT_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("IEXPECT_TEST_PG_DSN not set")
	}
	r := New(Options{Seed: 7, RunID: "pgtest", Databases: map[string]DB{"main": {Driver: "postgres", DSN: dsn}}})
	defer r.Close()

	f := parse(t, `
vars:
  email: test+${run.id}@example.com
steps:
  - name: schema
    sql:
      query: |
        CREATE TABLE IF NOT EXISTS iexpect_users (
          id serial PRIMARY KEY, email text NOT NULL, balance numeric(10,2),
          meta jsonb, created_at timestamptz NOT NULL DEFAULT now(), deleted_at timestamptz)

  - name: insert
    sql:
      query: INSERT INTO iexpect_users (email, balance, meta) VALUES ($1, $2, $3) RETURNING id
      args: ["${email}", 12.5, { plan: pro, tags: [a, b] }]
    expect:
      body: { count: 1, row.id: { $type: integer } }
    capture: { id: row.id }

  - name: select
    sql:
      db: main
      query: SELECT id, email, balance, meta, created_at, deleted_at FROM iexpect_users WHERE id = $1
      args: ["${id}"]
    expect:
      body:
        count: 1
        row.id: ${id}
        row.email: ${email}
        row.balance: 12.5
        row.meta.plan: pro
        row.meta.tags: { $contains: b }
        row.created_at: { $regex: "^\\d{4}-\\d{2}-\\d{2}T" }
        row.deleted_at: null
        rows: { $each: { email: { $type: string } } }

  - name: cleanup
    always: true
    sql:
      query: DELETE FROM iexpect_users WHERE id = $1 RETURNING id
      args: ["${id}"]
    expect: { body: { count: 1 } }
`)
	res := r.RunFile(context.Background(), f)
	if !res.Passed() {
		t.Fatal(allErrors(res), res.Steps)
	}

	// Ошибка SQL и неверное ожидание показывают понятную причину и результат.
	res = r.RunFile(context.Background(), parse(t, `
steps:
  - sql: { query: "SELECT 1 AS n" }
    expect: { body: { row.n: 2 } }
`))
	if res.Passed() || !strings.Contains(allErrors(res), `body["row.n"]`) || !strings.Contains(res.Steps[0].ResponseBody, `"n":1`) {
		t.Fatalf("want mismatch with result, got: %s / %s", allErrors(res), res.Steps[0].ResponseBody)
	}
	res = r.RunFile(context.Background(), parse(t, `steps: [{ sql: { query: "SELECT * FROM no_such_table_iexpect" } }]`))
	if !strings.Contains(allErrors(res), "does not exist") {
		t.Fatalf("want sql error, got: %s", allErrors(res))
	}
}

// Retry ждёт асинхронную запись: строка появляется через ~1с после старта шага.
func TestSQLRetryWaitsForAsyncWrite(t *testing.T) {
	dsn := os.Getenv("IEXPECT_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("IEXPECT_TEST_PG_DSN not set")
	}
	r := New(Options{Seed: 7, RunID: "retry", Databases: map[string]DB{"main": {Driver: "postgres", DSN: dsn}}})
	defer r.Close()
	f := parse(t, `
steps:
  - sql: { query: "CREATE TABLE IF NOT EXISTS iexpect_jobs (id text PRIMARY KEY, status text)" }
  - sql: { query: "DELETE FROM iexpect_jobs WHERE id = 'job-retry'" }
  - name: async worker
    exec: { cmd: "true" }
  - name: wait for row
    sql: { query: "SELECT status FROM iexpect_jobs WHERE id = 'job-retry'" }
    retry: { timeout: 5s, interval: 200ms }
    expect: { body: { row.status: done } }
`)
	go func() {
		time.Sleep(time.Second)
		w := New(Options{Seed: 1, Databases: map[string]DB{"main": {Driver: "postgres", DSN: dsn}}})
		defer w.Close()
		w.RunFile(context.Background(), parse(t, `steps: [{ sql: { query: "INSERT INTO iexpect_jobs VALUES ('job-retry', 'done')" } }]`))
	}()
	res := r.RunFile(context.Background(), f)
	if !res.Passed() {
		t.Fatal(allErrors(res))
	}
	if a := res.Steps[3].Attempts; a < 3 {
		t.Fatalf("want several attempts, got %d", a)
	}
}
