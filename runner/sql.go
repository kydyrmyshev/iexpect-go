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
	_ "github.com/jackc/pgx/v5/stdlib"
	mssql "github.com/microsoft/go-mssqldb"

	"github.com/kydyrmyshev/iexpect-go/spec"
	"github.com/kydyrmyshev/iexpect-go/vars"
)

const maxSQLRows = 10000

type DB struct {
	Driver string
	DSN    string
}

func openDBPool(driver, dsn string) (*sql.DB, error) {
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
		cfg.ParseTime = true
		conn, err := mysql.NewConnector(cfg)
		if err != nil {
			return nil, err
		}
		return sql.OpenDB(conn), nil
	default:
		return nil, fmt.Errorf("unsupported driver %q", driver)
	}
}

type lazyDBPools struct {
	mu  sync.Mutex
	dbs map[string]*sql.DB
}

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

func (r *Runner) dbPoolFor(vc *vars.Context, name string) (*sql.DB, string, error) {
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
	db, err := openDBPool(cfg.Driver, dsn)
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
		args[i] = toDriverArg(v)
	}
	if len(args) > 0 {
		raw, _ := json.Marshal(args)
		sr.RequestBody = string(raw)
	}

	db, name, err := r.dbPoolFor(vc, q.DB)
	sr.URL = firstLinePreview(query, 80)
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
	list, err := readFirstResultSetWithColumns(rows)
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
	r.checkDocumentAndCapture(vc, step, doc, true, &sr)
	return sr
}

func toDriverArg(v any) any {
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

func readFirstResultSetWithColumns(rows *sql.Rows) ([]map[string]any, error) {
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
			m[c.Name()] = toJSONCompatible(vals[i], c.DatabaseTypeName())
		}
		out = append(out, m)
		if len(out) > maxSQLRows {
			return nil, fmt.Errorf("query returned more than %d rows, add WHERE/LIMIT", maxSQLRows)
		}
	}
	return out, rows.Err()
}

func toJSONCompatible(v any, dbType string) any {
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
		return float32ToDecimalEqualFloat64(t)
	case float64:
		driverWidenedFloat32 := dbType == "REAL" || dbType == "FLOAT4"
		if driverWidenedFloat32 {
			return float32ToDecimalEqualFloat64(float32(t))
		}
		return t
	case bool:
		return t
	case time.Time:
		switch dbType {
		case "DATE":
			return t.Format("2006-01-02")
		case "TIME":
			return t.Format("15:04:05.999999999")
		}
		return t.Format(time.RFC3339Nano)
	case []byte:
		switch dbType {
		case "UNIQUEIDENTIFIER":
			if id, ok := mssqlGUIDToText(t); ok {
				return id
			}
		case "BIT":
			return mysqlBigEndianBitsToNumber(t)
		}
		return parseTextByDBType(string(t), dbType)
	case string:
		return parseTextByDBType(t, dbType)
	case [16]byte:
		return uuidToText(t)
	default:
		return convertThroughJSON(t)
	}
}

func mssqlGUIDToText(raw []byte) (string, bool) {
	var id mssql.UniqueIdentifier
	if id.Scan(raw) != nil {
		return "", false
	}
	return strings.ToLower(id.String()), true
}

func mysqlBigEndianBitsToNumber(bits []byte) float64 {
	var n uint64
	for _, b := range bits {
		n = n<<8 | uint64(b)
	}
	return float64(n)
}

func uuidToText(id [16]byte) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:16])
}

func convertThroughJSON(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	var out any
	if json.Unmarshal(raw, &out) != nil {
		return string(raw)
	}
	return out
}

func float32ToDecimalEqualFloat64(f float32) float64 {
	out, _ := strconv.ParseFloat(strconv.FormatFloat(float64(f), 'g', -1, 32), 64)
	return out
}

func parseTextByDBType(s, dbType string) any {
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

func firstLinePreview(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i]) + " …"
	}
	if r := []rune(s); len(r) > n {
		s = string(r[:n]) + "…"
	}
	return s
}
