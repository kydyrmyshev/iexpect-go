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

var FileNames = []string{"iexpect.yaml", "iexpect.yml", "iexpect.json"}

type Config struct {
	BaseURL    string              `yaml:"baseUrl" json:"baseUrl"`
	Timeout    string              `yaml:"timeout" json:"timeout"`
	DefaultEnv string              `yaml:"defaultEnv" json:"defaultEnv"`
	Headers    map[string]any      `yaml:"headers" json:"headers"`
	Vars       map[string]any      `yaml:"vars" json:"vars"`
	Envs       map[string]Env      `yaml:"envs" json:"envs"`
	Databases  map[string]Database `yaml:"databases" json:"databases"`

	Path string `yaml:"-" json:"-"`
}

type Env struct {
	BaseURL   string              `yaml:"baseUrl" json:"baseUrl"`
	Timeout   string              `yaml:"timeout" json:"timeout"`
	Headers   map[string]any      `yaml:"headers" json:"headers"`
	Vars      map[string]any      `yaml:"vars" json:"vars"`
	Databases map[string]Database `yaml:"databases" json:"databases"`
}

type Database struct {
	Driver string `yaml:"driver" json:"driver"`
	DSN    string `yaml:"dsn" json:"dsn"`
}

var Drivers = map[string]string{
	"postgres": "postgres", "postgresql": "postgres", "pgx": "postgres",
	"mysql": "mysql", "mariadb": "mysql",
	"mssql": "mssql", "sqlserver": "mssql",
}

type Resolved struct {
	Env       string
	BaseURL   string
	Timeout   time.Duration
	Headers   map[string]any
	Vars      map[string]any
	Databases map[string]Database
}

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

func (c *Config) Resolve(env string) (*Resolved, error) {
	if env == "" {
		env = c.DefaultEnv
	}

	r := &Resolved{
		Env:     env,
		BaseURL: c.BaseURL,
		Headers: mergeWithOverrides(nil, c.Headers),
		Vars:    mergeWithOverrides(nil, c.Vars),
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
		r.Headers = mergeWithOverrides(r.Headers, e.Headers)
		r.Vars = mergeWithOverrides(r.Vars, e.Vars)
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

func mergeWithOverrides(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}
