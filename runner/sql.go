package runner

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"      // драйвер "pgx" для database/sql
	mssql "github.com/microsoft/go-mssqldb" // и драйвер "sqlserver" для database/sql

	"github.com/kydyrmyshev/iexpect-go/spec"
	"github.com/kydyrmyshev/iexpect-go/vars"
)

// DB — подключение к базе для sql-шагов. DSN может содержать ${env.X}.
type DB struct {
	Driver string // "postgres", "mysql" или "mssql"
	DSN    string
}

// openDB создаёт пул для драйвера (каноничное имя из config.Drivers).
func openDB(driver, dsn string) (*sql.DB, error) {
	switch driver {
	case "postgres":
		return sql.Open("pgx", dsn)
	case "mssql":
		return sql.Open("sqlserver", dsn)
	case "mysql":
		if strings.HasPrefix(dsn, "mysql://") {
			return nil, fmt.Errorf("dsn: mysql:// URLs are not supported, use user:password@tcp(host:3306)/dbname")
		}
		cfg, err := mysql.ParseDSN(dsn)
		if err != nil {
			return nil, err
		}
		cfg.ParseTime = true // иначе DATETIME придёт текстом, а не временем
		conn, err := mysql.NewConnector(cfg)
		if err != nil {
			return nil, err
		}
		return sql.OpenDB(conn), nil
	default:
		return nil, fmt.Errorf("unsupported driver %q", driver)
	}
}

// pools — открытые подключения, общие для всех файлов прогона.
// Открываются лениво: если sql-шагов нет, к базе никто не подключается.
type pools struct {
	mu  sync.Mutex
	dbs map[string]*sql.DB
}

// Close закрывает подключения к базам. Вызывать в конце прогона.
func (r *Runner) Close() error {
	r.pools.mu.Lock()
	defer r.pools.mu.Unlock()
	var first error
	for name, db := range r.pools.dbs {
		if err := db.Close(); err != nil && first == nil {
			first = fmt.Errorf("close db %s: %w", name, err)
		}
	}
	r.pools.dbs = nil
	return first
}

// dbFor возвращает пул для базы по имени (пустое имя — единственная база).
func (r *Runner) dbFor(vc *vars.Context, name string) (*sql.DB, string, error) {
	if name == "" {
		switch len(r.opts.Databases) {
		case 0:
			return nil, "", fmt.Errorf("no databases configured (add databases: to iexpect.yaml)")
		case 1:
			for n := range r.opts.Databases {
				name = n
			}
		default:
			return nil, "", fmt.Errorf("several databases configured (%s): set sql.db", strings.Join(dbNames(r.opts.Databases), ", "))
		}
	}
	cfg, ok := r.opts.Databases[name]
	if !ok {
		return nil, name, fmt.Errorf("unknown database %q (configured: %s)", name, strings.Join(dbNames(r.opts.Databases), ", "))
	}

	r.pools.mu.Lock()
	defer r.pools.mu.Unlock()
	if db, ok := r.pools.dbs[name]; ok {
		return db, name, nil
	}
	dsn, err := vc.Text(cfg.DSN)
	if err != nil {
		return nil, name, fmt.Errorf("database %s: dsn: %v", name, err)
	}
	db, err := openDB(cfg.Driver, dsn)
	if err != nil {
		return nil, name, fmt.Errorf("database %s: %v", name, err)
	}
	if r.pools.dbs == nil {
		r.pools.dbs = map[string]*sql.DB{}
	}
	r.pools.dbs[name] = db
	return db, name, nil
}

func dbNames(m map[string]DB) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// runSQL выполняет sql-шаг. Результат — документ
// {"rows": [...], "count": N, "row": первая строка или null},
// по нему работают expect.body и capture.
func (r *Runner) runSQL(ctx context.Context, vc *vars.Context, step *spec.Step) (sr StepResult) {
	sr.Method = "SQL"
	q := step.SQL

	query, err := vc.Text(q.Query)
	if err != nil {
		sr.fail("sql.query: %v", err)
		return sr
	}
	args := make([]any, len(q.Args))
	for i, a := range q.Args {
		v, err := vc.Interpolate(a)
		if err != nil {
			sr.fail("sql.args[%d]: %v", i, err)
			return sr
		}
		args[i] = sqlArg(v)
	}
	if len(args) > 0 {
		raw, _ := json.Marshal(args)
		sr.RequestBody = string(raw)
	}

	db, name, err := r.dbFor(vc, q.DB)
	sr.URL = firstLine(query, 80)
	if name != "" {
		sr.URL = name + ": " + sr.URL
	}
	if err != nil {
		sr.fail("%v", err)
		return sr
	}

	timeout := r.opts.Timeout
	if q.Timeout != "" {
		s, err := vc.Text(q.Timeout)
		if err == nil {
			timeout, err = time.ParseDuration(s)
		}
		if err != nil {
			sr.fail("sql.timeout: %v", err)
			return sr
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		sr.Duration = time.Since(start)
		sr.fail("sql: %v", err)
		return sr
	}
	defer rows.Close()
	list, err := readResult(rows)
	sr.Duration = time.Since(start)
	if err != nil {
		sr.fail("sql: %v", err)
		return sr
	}

	var first any
	if len(list) > 0 {
		first = list[0]
	}
	items := make([]any, len(list))
	for i, m := range list {
		items[i] = m
	}
	doc := map[string]any{"rows": items, "count": float64(len(list)), "row": first}
	sr.Status = len(list)
	if raw, err := json.Marshal(doc); err == nil {
		sr.ResponseBody = string(raw)
	}

	r.checkMaxTime(vc, step.Expect, &sr)
	r.checkDoc(vc, step, doc, true, &sr)
	return sr
}

// sqlArg приводит значение из теста к типу для драйвера: целые float64 -> int64
// (иначе "$1 = 42" сравнивал бы integer с 42.0), объекты и массивы -> JSON-текст.
func sqlArg(v any) any {
	switch t := v.(type) {
	case float64:
		if t == float64(int64(t)) {
			return int64(t)
		}
		return t
	case map[string]any, []any:
		raw, _ := json.Marshal(t)
		return string(raw)
	default:
		return v
	}
}

// readResult возвращает строки первого набора с колонками: в пакете
// "INSERT …; SELECT …" у INSERT колонок нет. Остальные наборы дочитываются,
// чтобы не потерять ошибки следующих команд пакета.
func readResult(rows *sql.Rows) ([]map[string]any, error) {
	out := []map[string]any{}
	found := false
	for {
		if !found {
			cols, err := rows.Columns()
			if err != nil {
				return nil, err
			}
			if len(cols) > 0 {
				found = true
				if out, err = readRows(rows); err != nil {
					return nil, err
				}
			}
		}
		if !rows.NextResultSet() {
			return out, rows.Err()
		}
	}
}

// readRows читает все строки в []map[колонка]значение с JSON-совместимыми типами.
func readRows(rows *sql.Rows) ([]map[string]any, error) {
	cols, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			m[c.Name()] = sqlValue(vals[i], c.DatabaseTypeName())
		}
		out = append(out, m)
		if len(out) > 10000 {
			return nil, fmt.Errorf("query returned more than 10000 rows, add WHERE/LIMIT")
		}
	}
	return out, rows.Err()
}

// sqlValue приводит значение из базы к типам, как у JSON-ответа API:
// числа -> float64, NUMERIC -> число, JSON/JSONB -> объект, время -> RFC3339.
func sqlValue(v any, dbType string) any {
	dbType = strings.ToUpper(dbType)
	switch t := v.(type) {
	case nil:
		return nil
	case int64:
		return float64(t)
	case int32:
		return float64(t)
	case int16:
		return float64(t)
	case float32:
		return widen(t)
	case float64:
		if dbType == "REAL" || dbType == "FLOAT4" { // драйверы MS SQL и Postgres уже расширили float32
			return widen(float32(t))
		}
		return t
	case bool:
		return t
	case time.Time:
		switch dbType {
		case "DATE":
			return t.Format("2006-01-02")
		case "TIME": // MS SQL
			return t.Format("15:04:05.999999999")
		}
		return t.Format(time.RFC3339Nano)
	case []byte:
		switch dbType {
		case "UNIQUEIDENTIFIER": // MS SQL хранит первые три группы в обратном порядке байт
			var id mssql.UniqueIdentifier
			if id.Scan(t) == nil {
				return strings.ToLower(id.String())
			}
		case "BIT": // MySQL: BIT(n) — до 8 байт, старший первым
			var n uint64
			for _, b := range t {
				n = n<<8 | uint64(b)
			}
			return float64(n)
		}
		return sqlText(string(t), dbType)
	case string:
		return sqlText(t, dbType)
	case [16]byte: // uuid
		return fmt.Sprintf("%x-%x-%x-%x-%x", t[0:4], t[4:6], t[6:8], t[8:10], t[10:16])
	default:
		// Остальное (массивы, интервалы…) — через JSON, чтобы можно было сравнивать.
		raw, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprint(t)
		}
		var out any
		if json.Unmarshal(raw, &out) != nil {
			return string(raw)
		}
		return out
	}
}

// widen переводит float32 в float64 через текст: float64(float32(1.1)) дал бы 1.10000002384.
func widen(f float32) float64 {
	out, _ := strconv.ParseFloat(strconv.FormatFloat(float64(f), 'g', -1, 32), 64)
	return out
}

func sqlText(s, dbType string) any {
	switch dbType {
	case "JSON", "JSONB":
		var out any
		if json.Unmarshal([]byte(s), &out) == nil {
			return out
		}
	case "NUMERIC", "DECIMAL", "MONEY", "SMALLMONEY":
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f
		}
	}
	return s
}

// firstLine — первая непустая строка запроса для отчёта, не длиннее n символов.
func firstLine(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i]) + " …"
	}
	if r := []rune(s); len(r) > n {
		s = string(r[:n]) + "…"
	}
	return s
}
