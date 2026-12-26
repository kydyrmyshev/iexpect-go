// Package spec описывает формат тестового файла и его загрузку.
package spec

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// File — один тестовый файл. Шаги внутри выполняются последовательно,
// разные файлы — параллельно.
type File struct {
	Name  string         `yaml:"name" json:"name"`
	Vars  map[string]any `yaml:"vars" json:"vars"`
	Steps []Step         `yaml:"steps" json:"steps"`

	// Path — откуда загружен файл. Не читается из YAML, заполняется в Load.
	Path string `yaml:"-" json:"-"`
}

// Step — HTTP-запрос (request), запуск команды (exec) или SQL-запрос (sql)
// и ожидания к результату. В шаге должно быть ровно одно из трёх.
type Step struct {
	Name    string            `yaml:"name" json:"name"`
	Request Request           `yaml:"request" json:"request"`
	Exec    *Exec             `yaml:"exec" json:"exec"`
	SQL     *SQL              `yaml:"sql" json:"sql"`
	Expect  Expect            `yaml:"expect" json:"expect"`
	Capture map[string]string `yaml:"capture" json:"capture"` // имя переменной -> путь в ответе

	// Always — выполнять шаг, даже если предыдущий упал (уборка тестовых данных).
	Always bool `yaml:"always" json:"always"`
	// Retry — повторять шаг, пока проверки не пройдут (асинхронные записи, статусы).
	Retry *Retry `yaml:"retry" json:"retry"`
}

// SQL — запрос к базе из iexpect.yaml (databases). Результат проверяется через
// expect.body / capture как документ {"rows": [...], "count": N, "row": первая строка}.
type SQL struct {
	DB      string `yaml:"db" json:"db"` // имя базы; можно не указывать, если база одна
	Query   string `yaml:"query" json:"query"`
	Args    []any  `yaml:"args" json:"args"`       // параметры $1, $2…
	Timeout string `yaml:"timeout" json:"timeout"` // по умолчанию — общий timeout
}

// Retry — повтор упавшего шага через Interval, пока не истечёт Timeout.
type Retry struct {
	Timeout  string `yaml:"timeout" json:"timeout"`   // обязателен
	Interval string `yaml:"interval" json:"interval"` // по умолчанию 500ms
}

// Exec — запуск внешней команды, например Python-скрипта для подготовки данных.
// stdout разбирается как JSON и проверяется через expect.body / capture,
// как тело HTTP-ответа; код выхода — через expect.exitCode (по умолчанию 0).
type Exec struct {
	// Cmd: строка выполняется через sh -c; список — напрямую, без shell
	// (безопасно для значений с пробелами и кавычками).
	Cmd     any            `yaml:"cmd" json:"cmd"`
	Env     map[string]any `yaml:"env" json:"env"`
	Stdin   any            `yaml:"stdin" json:"stdin"` // объект/массив -> JSON, строка — как есть
	Dir     string         `yaml:"dir" json:"dir"`
	Timeout string         `yaml:"timeout" json:"timeout"` // по умолчанию 60s
}

type Request struct {
	Method  string         `yaml:"method" json:"method"`
	Path    string         `yaml:"path" json:"path"`
	Headers map[string]any `yaml:"headers" json:"headers"`
	Query   map[string]any `yaml:"query" json:"query"`
	// Body: объект/массив отправляется как JSON, строка — как есть.
	Body any `yaml:"body" json:"body"`
}

type Expect struct {
	// Указатель, чтобы отличать "не указан" (nil) от "указан 0".
	Status *int `yaml:"status" json:"status"`
	// ExitCode — для exec-шагов; не указан — ожидается 0.
	ExitCode *int           `yaml:"exitCode" json:"exitCode"`
	MaxTime  string         `yaml:"maxTime" json:"maxTime"`
	Headers  map[string]any `yaml:"headers" json:"headers"`
	Body     map[string]any `yaml:"body" json:"body"`
}

var allowedMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true,
	"DELETE": true, "HEAD": true, "OPTIONS": true,
}

// Exts — расширения файлов, которые считаются тестами.
var Exts = map[string]bool{".yaml": true, ".yml": true, ".json": true}

// Load читает файл (.yaml, .yml или .json), разбирает и валидирует его.
func Load(path string) (*File, error) {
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
	return f, nil
}

// Parse разбирает содержимое по расширению (".yaml", ".yml", ".json").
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

// Decode разбирает YAML или JSON в v, запрещая неизвестные ключи:
// опечатка (stauts) — это ошибка, а не тихо пропущенная проверка.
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

// Validate проверяет структуру и приводит метод к верхнему регистру.
// Возвращает все найденные ошибки разом, а не только первую.
func (f *File) Validate() error {
	if len(f.Steps) == 0 {
		return errors.New("no steps")
	}

	var errs []error
	for i := range f.Steps {
		s := &f.Steps[i]
		where := fmt.Sprintf("steps[%d]", i)
		if s.Name != "" {
			where += fmt.Sprintf(" %q", s.Name)
		}

		r := s.Request
		hasRequest := r.Method != "" || r.Path != "" || r.Headers != nil || r.Query != nil || r.Body != nil
		kinds := 0
		for _, has := range []bool{hasRequest, s.Exec != nil, s.SQL != nil} {
			if has {
				kinds++
			}
		}
		if kinds > 1 {
			errs = append(errs, fmt.Errorf("%s: use only one of request, exec, sql", where))
		}

		switch {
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
			errs = append(errs, checkDuration(where, "retry.timeout", s.Retry.Timeout)...)
			errs = append(errs, checkDuration(where, "retry.interval", s.Retry.Interval)...)
		}
	}
	return errors.Join(errs...)
}

// checkDuration проверяет длительность, если она задана и не содержит ${...}.
func checkDuration(where, field, v string) []error {
	if v == "" || strings.Contains(v, "${") {
		return nil
	}
	if _, err := time.ParseDuration(v); err != nil {
		return []error{fmt.Errorf("%s: %s: %v", where, field, err)}
	}
	return nil
}

func (s *Step) validateSQL(where string) []error {
	var errs []error
	if strings.TrimSpace(s.SQL.Query) == "" {
		errs = append(errs, fmt.Errorf("%s: sql.query is required", where))
	}
	errs = append(errs, checkDuration(where, "sql.timeout", s.SQL.Timeout)...)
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
	errs = append(errs, checkDuration(where, "exec.timeout", s.Exec.Timeout)...)
	if s.Expect.Status != nil || s.Expect.Headers != nil {
		errs = append(errs, fmt.Errorf("%s: expect.status/headers are for HTTP steps, use expect.exitCode", where))
	}
	return errs
}
