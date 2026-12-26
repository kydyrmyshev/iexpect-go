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
		{float32(1.1), "FLOAT", 1.1},
		{float64(float32(1.1)), "REAL", 1.1},
		{float64(float32(1.1)), "FLOAT4", 1.1},
		{uint64(42), "UNSIGNED BIGINT", 42.0},
		{[]byte("12.50"), "DECIMAL", 12.5},
		{[]byte("12.5000"), "MONEY", 12.5},
		{[]byte{1, 2}, "BIT", 258.0},
		{ts, "TIME", "10:30:00"},
		{[]byte{0x78, 0x56, 0x34, 0x12, 0xbc, 0x9a, 0xf0, 0xde, 1, 2, 3, 4, 5, 6, 7, 8}, "UNIQUEIDENTIFIER", "12345678-9abc-def0-0102-030405060708"},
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

// Интеграционный тест: нужен MySQL (команда запуска — в README, «Разработка»).
func TestSQLMySQL(t *testing.T) {
	dsn := os.Getenv("IEXPECT_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("IEXPECT_TEST_MYSQL_DSN not set")
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	r := New(Options{Seed: 7, RunID: "mytest", Databases: map[string]DB{
		"main":  {Driver: "mysql", DSN: dsn},
		"batch": {Driver: "mysql", DSN: dsn + sep + "multiStatements=true&interpolateParams=true"},
	}})
	defer r.Close()

	res := r.RunFile(context.Background(), parse(t, `
vars:
  email: test+${run.id}@example.com
steps:
  - sql: { db: main, query: "DROP TABLE IF EXISTS iexpect_users" }
  - sql:
      db: main
      query: |
        CREATE TABLE iexpect_users (
          id bigint unsigned AUTO_INCREMENT PRIMARY KEY, email varchar(100) NOT NULL UNIQUE,
          balance decimal(10,2), rate float, active boolean, flags bit(4), meta json, born date,
          created_at datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3), deleted_at datetime)
  - name: insert and id in one batch
    sql:
      db: batch
      query: |
        INSERT INTO iexpect_users (email, balance, rate, active, flags, meta, born) VALUES (?, ?, 1.1, ?, b'101', ?, '2000-01-02');
        SELECT LAST_INSERT_ID() AS id
      args: ["${email}", 12.5, true, { plan: pro, tags: [a, b] }]
    expect: { body: { count: 1, row.id: { $type: integer } } }
    capture: { id: row.id }
  - name: binary protocol
    sql: { db: main, query: "SELECT * FROM iexpect_users WHERE id = ?", args: ["${id}"] }
    expect: &row
      body:
        count: 1
        row.id: ${id}
        row.email: ${email}
        row.balance: 12.5
        row.rate: 1.1
        row.active: 1
        row.flags: 5
        row.meta: { plan: pro, tags: [a, b] }
        row.born: "2000-01-02"
        row.created_at: { $regex: "^\\d{4}-\\d{2}-\\d{2}T" }
        row.deleted_at: null
  - name: text protocol
    sql: { db: main, query: "SELECT * FROM iexpect_users" }
    expect: *row
  - name: insert returns no rows
    sql: { db: main, query: "INSERT INTO iexpect_users (email) VALUES (?)", args: [second] }
    expect: { body: { count: 0, row: null } }
  - name: cleanup
    always: true
    sql: { db: main, query: "DROP TABLE iexpect_users" }
`))
	if !res.Passed() {
		t.Fatal(allErrors(res), res.Steps)
	}

	// Ошибка второй команды пакета не должна потеряться.
	res = r.RunFile(context.Background(), parse(t, `steps: [{ sql: { db: batch, query: "SELECT 1 AS n; SELECT * FROM no_such_table_iexpect" } }]`))
	if !strings.Contains(allErrors(res), "doesn't exist") {
		t.Fatalf("want sql error, got: %s", allErrors(res))
	}
}

func TestSQLMySQLURL(t *testing.T) {
	r := New(Options{Seed: 1, Databases: map[string]DB{"main": {Driver: "mysql", DSN: "mysql://u:p@localhost/app"}}})
	res := r.RunFile(context.Background(), parse(t, `steps: [{ sql: { query: "select 1" } }]`))
	if !strings.Contains(allErrors(res), "use user:password@tcp(host:3306)/dbname") {
		t.Fatalf("got: %s", allErrors(res))
	}
}

// Интеграционный тест: нужен MS SQL (команда запуска — в README, «Разработка»).
func TestSQLMSSQL(t *testing.T) {
	dsn := os.Getenv("IEXPECT_TEST_MSSQL_DSN")
	if dsn == "" {
		t.Skip("IEXPECT_TEST_MSSQL_DSN not set")
	}
	r := New(Options{Seed: 7, RunID: "mstest", Databases: map[string]DB{"main": {Driver: "mssql", DSN: dsn}}})
	defer r.Close()

	res := r.RunFile(context.Background(), parse(t, `
vars:
  email: test+${run.id}@example.com
steps:
  - sql: { query: "DROP TABLE IF EXISTS iexpect_users" }
  - sql:
      query: |
        CREATE TABLE iexpect_users (
          id bigint IDENTITY PRIMARY KEY, email nvarchar(100) NOT NULL UNIQUE,
          uid uniqueidentifier, balance decimal(10,2), price money, rate real, active bit,
          meta nvarchar(max), born date, wake time(0),
          created_at datetime2 NOT NULL DEFAULT sysutcdatetime(), deleted_at datetimeoffset)
  - name: insert with OUTPUT
    sql:
      query: |
        INSERT INTO iexpect_users (email, uid, balance, price, rate, active, meta, born, wake)
        OUTPUT inserted.id
        VALUES (@p1, '12345678-9abc-def0-0102-030405060708', @p2, 3.5, 1.1, @p3, @p4, '2000-01-02', '07:30:00')
      args: ["${email}", 12.5, true, { plan: pro }]
    expect: { body: { count: 1, row.id: { $type: integer } } }
    capture: { id: row.id }
  - name: select
    sql: { query: "SELECT * FROM iexpect_users WHERE id = @p1", args: ["${id}"] }
    expect:
      body:
        count: 1
        row.id: ${id}
        row.email: ${email}
        row.uid: 12345678-9abc-def0-0102-030405060708
        row.balance: 12.5
        row.price: 3.5
        row.rate: 1.1
        row.active: true
        row.meta: { $contains: pro }
        row.born: "2000-01-02"
        row.wake: "07:30:00"
        row.created_at: { $regex: "^\\d{4}-\\d{2}-\\d{2}T" }
        row.deleted_at: null
  - name: batch, rows come from SELECT
    sql: { query: "INSERT INTO iexpect_users (email) VALUES (@p1); SELECT COUNT(*) AS n FROM iexpect_users", args: [second] }
    expect: { body: { count: 1, row.n: 2 } }
  - name: cleanup
    always: true
    sql: { query: "DROP TABLE iexpect_users" }
`))
	if !res.Passed() {
		t.Fatal(allErrors(res), res.Steps)
	}

	// Ошибка второй команды пакета не должна потеряться.
	res = r.RunFile(context.Background(), parse(t, `steps: [{ sql: { query: "SELECT 1 AS n; SELECT * FROM no_such_table_iexpect" } }]`))
	if !strings.Contains(allErrors(res), "Invalid object name") {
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
