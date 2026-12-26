package spec

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type File struct {
	Name   string         `yaml:"name" json:"name"`
	Vars   map[string]any `yaml:"vars" json:"vars"`
	Params []string       `yaml:"params" json:"params"`
	Steps  []Step         `yaml:"steps" json:"steps"`

	Path string `yaml:"-" json:"-"`
}

type Step struct {
	Name    string            `yaml:"name" json:"name"`
	Request Request           `yaml:"request" json:"request"`
	Exec    *Exec             `yaml:"exec" json:"exec"`
	SQL     *SQL              `yaml:"sql" json:"sql"`
	Expect  Expect            `yaml:"expect" json:"expect"`
	Capture map[string]string `yaml:"capture" json:"capture"`

	Always bool   `yaml:"always" json:"always"`
	Retry  *Retry `yaml:"retry" json:"retry"`

	Use  string         `yaml:"use" json:"use"`
	With map[string]any `yaml:"with" json:"with"`
	Used *File          `yaml:"-" json:"-"`
}

type SQL struct {
	DB      string `yaml:"db" json:"db"`
	Query   string `yaml:"query" json:"query"`
	Args    []any  `yaml:"args" json:"args"`
	Timeout string `yaml:"timeout" json:"timeout"`
}

type Retry struct {
	Timeout  string `yaml:"timeout" json:"timeout"`
	Interval string `yaml:"interval" json:"interval"`
}

type Exec struct {
	Cmd     any            `yaml:"cmd" json:"cmd"`
	Env     map[string]any `yaml:"env" json:"env"`
	Stdin   any            `yaml:"stdin" json:"stdin"`
	Dir     string         `yaml:"dir" json:"dir"`
	Timeout string         `yaml:"timeout" json:"timeout"`
}

type Request struct {
	Method  string         `yaml:"method" json:"method"`
	Path    string         `yaml:"path" json:"path"`
	Headers map[string]any `yaml:"headers" json:"headers"`
	Query   map[string]any `yaml:"query" json:"query"`
	Body    any            `yaml:"body" json:"body"`
}

type Expect struct {
	Status   *int           `yaml:"status" json:"status"`
	ExitCode *int           `yaml:"exitCode" json:"exitCode"`
	MaxTime  string         `yaml:"maxTime" json:"maxTime"`
	Headers  map[string]any `yaml:"headers" json:"headers"`
	Body     map[string]any `yaml:"body" json:"body"`
}

var allowedMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true,
	"DELETE": true, "HEAD": true, "OPTIONS": true,
}

var Exts = map[string]bool{".yaml": true, ".yml": true, ".json": true}

func Load(path string) (*File, error) {
	return loadWithUseChain(path, nil)
}

type fileInUseChain struct{ path, absolutePath string }

func loadWithUseChain(path string, chain []fileInUseChain) (*File, error) {
	cur := fileInUseChain{path: path, absolutePath: absolutePathWithoutSymlinks(path)}
	for i, v := range chain {
		if v.absolutePath == cur.absolutePath {
			var names []string
			for _, c := range append(chain[i:len(chain):len(chain)], cur) {
				names = append(names, c.path)
			}
			return nil, fmt.Errorf("use cycle: %s", strings.Join(names, " → "))
		}
	}
	chain = append(chain[:len(chain):len(chain)], cur)

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", path, err)
	}

	f, err := Parse(raw, filepath.Ext(path))
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", path, err)
	}
	f.Path = path
	if f.Name == "" {
		f.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}

	var errs []error
	for i := range f.Steps {
		s := &f.Steps[i]
		if s.Use == "" {
			continue
		}
		where := s.errorLocation(i)
		s.Used, err = loadWithUseChain(filepath.Join(filepath.Dir(path), filepath.FromSlash(s.Use)), chain)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: use: %w", where, err))
			continue
		}
		errs = append(errs, s.validateWithAgainstUsedFile(where)...)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("load %s: %w", path, err)
	}
	return f, nil
}

func absolutePathWithoutSymlinks(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		path = p
	}
	if p, err := filepath.Abs(path); err == nil {
		path = p
	}
	return path
}

func (s *Step) validateWithAgainstUsedFile(where string) []error {
	var errs []error
	for _, k := range slices.Sorted(maps.Keys(s.With)) {
		if _, ok := s.Used.Vars[k]; !ok && !slices.Contains(s.Used.Params, k) {
			errs = append(errs, fmt.Errorf("%s: with.%s: no such name in vars or params of %s", where, k, s.Used.Path))
		}
	}
	for _, p := range s.Used.Params {
		if _, ok := s.With[p]; !ok {
			errs = append(errs, fmt.Errorf("%s: with.%s is required by %s", where, p, s.Used.Path))
		}
	}
	return errs
}

func (s *Step) errorLocation(i int) string {
	w := fmt.Sprintf("steps[%d]", i)
	if s.Name != "" {
		w += fmt.Sprintf(" %q", s.Name)
	}
	return w
}

func Parse(raw []byte, ext string) (*File, error) {
	var f File
	if err := Decode(raw, ext, &f); err != nil {
		return nil, err
	}

	f.normalize()
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

func Decode(raw []byte, ext string, v any) error {
	switch strings.ToLower(ext) {
	case ".yaml", ".yml":
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if err := dec.Decode(v); err != nil {
			return fmt.Errorf("parse yaml: %w", err)
		}
	case ".json":
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(v); err != nil {
			return fmt.Errorf("parse json: %w", err)
		}
	default:
		return fmt.Errorf("unsupported file extension %q", ext)
	}
	return nil
}

func (f *File) normalize() {
	f.Vars = NormalizeMap(f.Vars)
	for i := range f.Steps {
		s := &f.Steps[i]
		s.With = NormalizeMap(s.With)
		s.Request.Headers = NormalizeMap(s.Request.Headers)
		s.Request.Query = NormalizeMap(s.Request.Query)
		s.Request.Body = Normalize(s.Request.Body)
		s.Expect.Headers = NormalizeMap(s.Expect.Headers)
		s.Expect.Body = NormalizeMap(s.Expect.Body)
		if s.Exec != nil {
			s.Exec.Cmd = Normalize(s.Exec.Cmd)
			s.Exec.Env = NormalizeMap(s.Exec.Env)
			s.Exec.Stdin = Normalize(s.Exec.Stdin)
		}
		if s.SQL != nil {
			for j := range s.SQL.Args {
				s.SQL.Args[j] = Normalize(s.SQL.Args[j])
			}
		}
	}
}

func (f *File) Validate() error {
	if len(f.Steps) == 0 {
		return errors.New("no steps")
	}

	var errs []error
	for _, p := range f.Params {
		if strings.TrimSpace(p) == "" {
			errs = append(errs, errors.New("params: name is empty"))
		}
		if _, ok := f.Vars[p]; ok {
			errs = append(errs, fmt.Errorf("params: %s is also in vars, keep it in one place", p))
		}
	}
	for i := range f.Steps {
		s := &f.Steps[i]
		where := s.errorLocation(i)

		r := s.Request
		hasRequest := r.Method != "" || r.Path != "" || r.Headers != nil || r.Query != nil || r.Body != nil
		kinds := 0
		for _, has := range []bool{hasRequest, s.Exec != nil, s.SQL != nil, s.Use != ""} {
			if has {
				kinds++
			}
		}
		if kinds > 1 {
			errs = append(errs, fmt.Errorf("%s: use only one of request, exec, sql, use", where))
		}

		if s.With != nil && s.Use == "" {
			errs = append(errs, fmt.Errorf("%s: with is only for use steps", where))
		}

		switch {
		case s.Use != "":
			errs = append(errs, s.validateUse(where)...)
		case s.Exec != nil:
			errs = append(errs, s.validateExec(where)...)
		case s.SQL != nil:
			errs = append(errs, s.validateSQL(where)...)
		default:
			s.Request.Method = strings.ToUpper(strings.TrimSpace(s.Request.Method))
			switch {
			case s.Request.Method == "":
				errs = append(errs, fmt.Errorf("%s: request.method is required", where))
			case !allowedMethods[s.Request.Method]:
				errs = append(errs, fmt.Errorf("%s: unknown method %q", where, s.Request.Method))
			}

			if strings.TrimSpace(s.Request.Path) == "" {
				errs = append(errs, fmt.Errorf("%s: request.path is required", where))
			}
			if s.Expect.ExitCode != nil {
				errs = append(errs, fmt.Errorf("%s: expect.exitCode is only for exec steps", where))
			}
		}

		if st := s.Expect.Status; st != nil && (*st < 100 || *st > 599) {
			errs = append(errs, fmt.Errorf("%s: expect.status %d is not a valid HTTP status", where, *st))
		}

		for name, path := range s.Capture {
			if path == "" {
				errs = append(errs, fmt.Errorf("%s: capture.%s: path is empty", where, name))
			}
		}

		if s.Retry != nil {
			if s.Retry.Timeout == "" {
				errs = append(errs, fmt.Errorf("%s: retry.timeout is required", where))
			}
			errs = append(errs, validateDurationLiteral(where, "retry.timeout", s.Retry.Timeout)...)
			errs = append(errs, validateDurationLiteral(where, "retry.interval", s.Retry.Interval)...)
		}
	}
	return errors.Join(errs...)
}

func validateDurationLiteral(where, field, v string) []error {
	if v == "" || strings.Contains(v, "${") {
		return nil
	}
	if _, err := time.ParseDuration(v); err != nil {
		return []error{fmt.Errorf("%s: %s: %v", where, field, err)}
	}
	return nil
}

func (s *Step) validateUse(where string) []error {
	var errs []error
	if strings.Contains(s.Use, "${") {
		errs = append(errs, fmt.Errorf("%s: use: ${...} is not supported in the path", where))
	}
	e := s.Expect
	if e.Status != nil || e.ExitCode != nil || e.MaxTime != "" || e.Headers != nil || e.Body != nil {
		errs = append(errs, fmt.Errorf("%s: expect is not for use steps, checks belong to the used file", where))
	}
	if s.Retry != nil {
		errs = append(errs, fmt.Errorf("%s: retry is not for use steps", where))
	}
	return errs
}

func (s *Step) validateSQL(where string) []error {
	var errs []error
	if strings.TrimSpace(s.SQL.Query) == "" {
		errs = append(errs, fmt.Errorf("%s: sql.query is required", where))
	}
	errs = append(errs, validateDurationLiteral(where, "sql.timeout", s.SQL.Timeout)...)
	if s.Expect.Status != nil || s.Expect.Headers != nil || s.Expect.ExitCode != nil {
		errs = append(errs, fmt.Errorf("%s: expect.status/headers/exitCode are not for sql steps, use expect.body (rows, count, row)", where))
	}
	return errs
}

func (s *Step) validateExec(where string) []error {
	var errs []error
	switch c := s.Exec.Cmd.(type) {
	case string:
		if strings.TrimSpace(c) == "" {
			errs = append(errs, fmt.Errorf("%s: exec.cmd is empty", where))
		}
	case []any:
		if len(c) == 0 {
			errs = append(errs, fmt.Errorf("%s: exec.cmd is empty", where))
		}
		for i, a := range c {
			switch a.(type) {
			case string, float64, bool:
			default:
				errs = append(errs, fmt.Errorf("%s: exec.cmd[%d] must be a string", where, i))
			}
		}
	case nil:
		errs = append(errs, fmt.Errorf("%s: exec.cmd is required", where))
	default:
		errs = append(errs, fmt.Errorf("%s: exec.cmd must be a string or a list", where))
	}
	errs = append(errs, validateDurationLiteral(where, "exec.timeout", s.Exec.Timeout)...)
	if s.Expect.Status != nil || s.Expect.Headers != nil {
		errs = append(errs, fmt.Errorf("%s: expect.status/headers are for HTTP steps, use expect.exitCode", where))
	}
	return errs
}
