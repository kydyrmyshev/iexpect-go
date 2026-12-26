// Package config — общий конфиг iexpect.yaml с окружениями.
//
//	baseUrl: http://localhost:8080
//	timeout: 10s
//	defaultEnv: local
//	headers:
//	  Content-Type: application/json
//	vars:
//	  runTag: autotest
//	databases:
//	  main:
//	    driver: postgres # или mysql, mssql
//	    dsn: postgres://app:${env.DB_PASSWORD}@localhost:5432/app?sslmode=disable
//	envs:
//	  local:
//	    baseUrl: http://localhost:8080
//	  staging:
//	    baseUrl: https://staging.example.kg
//	    headers:
//	      Authorization: Bearer ${env.STAGING_TOKEN}
//	    databases:
//	      main: { dsn: "postgres://app:${env.STAGING_DB_PASSWORD}@db.staging:5432/app" }
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kydyrmyshev/iexpect-go/spec"
)

// FileNames — имена конфига, которые ищутся автоматически.
var FileNames = []string{"iexpect.yaml", "iexpect.yml", "iexpect.json"}

type Config struct {
	BaseURL    string         `yaml:"baseUrl" json:"baseUrl"`
	Timeout    string         `yaml:"timeout" json:"timeout"`
	DefaultEnv string         `yaml:"defaultEnv" json:"defaultEnv"`
	Headers    map[string]any `yaml:"headers" json:"headers"`
	Vars       map[string]any `yaml:"vars" json:"vars"`
	Envs       map[string]Env `yaml:"envs" json:"envs"`
	// Databases — подключения для sql-шагов, по имени.
	Databases map[string]Database `yaml:"databases" json:"databases"`

	Path string `yaml:"-" json:"-"`
}

type Env struct {
	BaseURL string         `yaml:"baseUrl" json:"baseUrl"`
	Timeout string         `yaml:"timeout" json:"timeout"`
	Headers map[string]any `yaml:"headers" json:"headers"`
	Vars    map[string]any `yaml:"vars" json:"vars"`
	// Databases перекрывают общие по имени (заданные поля заменяются).
	Databases map[string]Database `yaml:"databases" json:"databases"`
}

// Database — подключение к базе. DSN может содержать ${env.X}.
type Database struct {
	Driver string `yaml:"driver" json:"driver"`
	DSN    string `yaml:"dsn" json:"dsn"`
}

// Drivers — поддерживаемые драйверы (синонимы -> каноничное имя).
var Drivers = map[string]string{
	"postgres": "postgres", "postgresql": "postgres", "pgx": "postgres",
	"mysql": "mysql", "mariadb": "mysql",
	"mssql": "mssql", "sqlserver": "mssql",
}

// Resolved — итоговые настройки для выбранного окружения.
type Resolved struct {
	Env       string
	BaseURL   string
	Timeout   time.Duration
	Headers   map[string]any
	Vars      map[string]any
	Databases map[string]Database
}

// Load читает конфиг. Пустой path — ищем стандартные имена в текущей папке;
// если ничего не нашли — пустой конфиг (это не ошибка).
func Load(path string) (*Config, error) {
	if path == "" {
		for _, name := range FileNames {
			if _, err := os.Stat(name); err == nil {
				path = name
				break
			}
		}
		if path == "" {
			return &Config{}, nil
		}
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	var c Config
	if err := spec.Decode(raw, filepath.Ext(path), &c); err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	c.Path = path
	c.Headers = spec.NormalizeMap(c.Headers)
	c.Vars = spec.NormalizeMap(c.Vars)
	for name, e := range c.Envs {
		e.Headers = spec.NormalizeMap(e.Headers)
		e.Vars = spec.NormalizeMap(e.Vars)
		c.Envs[name] = e
	}
	return &c, nil
}

// Resolve сливает общие настройки с настройками окружения env.
// Пустой env — берётся defaultEnv (если задан).
func (c *Config) Resolve(env string) (*Resolved, error) {
	if env == "" {
		env = c.DefaultEnv
	}

	r := &Resolved{
		Env:     env,
		BaseURL: c.BaseURL,
		Headers: merge(nil, c.Headers),
		Vars:    merge(nil, c.Vars),
	}
	timeout := c.Timeout

	if env != "" {
		e, ok := c.Envs[env]
		if !ok {
			return nil, fmt.Errorf("unknown env %q (available: %s)", env, strings.Join(c.EnvNames(), ", "))
		}
		if e.BaseURL != "" {
			r.BaseURL = e.BaseURL
		}
		if e.Timeout != "" {
			timeout = e.Timeout
		}
		r.Headers = merge(r.Headers, e.Headers)
		r.Vars = merge(r.Vars, e.Vars)
	}

	dbs, err := c.resolveDatabases(env)
	if err != nil {
		return nil, err
	}
	r.Databases = dbs

	r.Timeout = 30 * time.Second
	if timeout != "" {
		d, err := time.ParseDuration(timeout)
		if err != nil {
			return nil, fmt.Errorf("timeout: %w", err)
		}
		r.Timeout = d
	}
	return r, nil
}

// resolveDatabases сливает общие базы с базами окружения и проверяет их.
func (c *Config) resolveDatabases(env string) (map[string]Database, error) {
	out := make(map[string]Database, len(c.Databases))
	for name, db := range c.Databases {
		out[name] = db
	}
	if env != "" {
		for name, over := range c.Envs[env].Databases {
			db := out[name]
			if over.Driver != "" {
				db.Driver = over.Driver
			}
			if over.DSN != "" {
				db.DSN = over.DSN
			}
			out[name] = db
		}
	}

	names := make([]string, 0, len(out))
	for name := range out {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		db := out[name]
		if db.Driver == "" {
			db.Driver = "postgres"
		}
		canon, ok := Drivers[strings.ToLower(db.Driver)]
		if !ok {
			return nil, fmt.Errorf("databases.%s: unknown driver %q (supported: postgres, mysql, mssql)", name, db.Driver)
		}
		db.Driver = canon
		if strings.TrimSpace(db.DSN) == "" {
			return nil, fmt.Errorf("databases.%s: dsn is required", name)
		}
		out[name] = db
	}
	return out, nil
}

func (c *Config) EnvNames() []string {
	names := make([]string, 0, len(c.Envs))
	for n := range c.Envs {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func merge(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}
