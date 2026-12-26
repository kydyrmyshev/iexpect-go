// Package runner выполняет тестовые файлы: шаги внутри файла — по порядку,
// файлы — параллельно.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kydyrmyshev/iexpect-go/gen"
	"github.com/kydyrmyshev/iexpect-go/jsonpath"
	"github.com/kydyrmyshev/iexpect-go/matcher"
	"github.com/kydyrmyshev/iexpect-go/spec"
	"github.com/kydyrmyshev/iexpect-go/vars"
)

const maxBodyBytes = 10 << 20 // 10 MB

// Options — общие настройки прогона.
type Options struct {
	BaseURL string
	Headers map[string]any // заголовки для всех запросов (из конфига)
	Vars    map[string]any // общие переменные (конфиг + -var), могут содержать ${...}
	Timeout time.Duration
	Seed    uint64
	RunID   string

	Client   *http.Client                // nil — создаётся с Timeout
	Gens     gen.Registry                // nil — gen.Default()
	Matchers *matcher.Engine             // nil — matcher.New()
	Env      func(string) (string, bool) // nil — os.LookupEnv

	// Databases — подключения для sql-шагов по имени.
	Databases map[string]DB
}

type Runner struct {
	opts  Options
	pools pools
}

func New(opts Options) *Runner {
	if opts.Timeout == 0 {
		opts.Timeout = 30 * time.Second
	}
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: opts.Timeout}
	}
	if opts.Gens == nil {
		opts.Gens = gen.Default()
	}
	if opts.Matchers == nil {
		opts.Matchers = matcher.New()
	}
	return &Runner{opts: opts}
}

// RunAll запускает файлы параллельно (не больше parallel одновременно).
// Результаты возвращаются в том же порядке, что и files.
func (r *Runner) RunAll(ctx context.Context, files []*spec.File, parallel int) []FileResult {
	return r.RunAllFunc(ctx, files, parallel, nil)
}

// RunAllFunc — как RunAll, но вызывает onDone для каждого файла сразу после
// его завершения (в порядке завершения). Вызовы onDone не пересекаются,
// поэтому внутри можно печатать без своей синхронизации.
func (r *Runner) RunAllFunc(ctx context.Context, files []*spec.File, parallel int, onDone func(FileResult)) []FileResult {
	if parallel < 1 {
		parallel = 1
	}
	results := make([]FileResult, len(files))
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	var mu sync.Mutex

	for i, f := range files {
		wg.Add(1)
		go func(i int, f *spec.File) {
			defer wg.Done()
			sem <- struct{}{}
			res := r.RunFile(ctx, f)
			<-sem
			results[i] = res
			if onDone != nil {
				mu.Lock()
				onDone(res)
				mu.Unlock()
			}
		}(i, f)
	}
	wg.Wait()
	return results
}

// rngFor даёт каждому файлу свой генератор, зависящий от seed и пути файла.
// Так данные воспроизводимы при том же seed, независимо от порядка
// параллельного выполнения.
func (r *Runner) rngFor(f *spec.File) *rand.Rand {
	h := fnv.New64a()
	h.Write([]byte(f.Path + "\x00" + f.Name))
	return rand.New(rand.NewPCG(r.opts.Seed, h.Sum64()))
}

// RunFile выполняет один файл.
// Результат именованный: иначе defer менял бы локальную копию, а наружу
// уходил бы Duration = 0.
func (r *Runner) RunFile(ctx context.Context, f *spec.File) (res FileResult) {
	start := time.Now()
	res = FileResult{Name: f.Name, Path: f.Path}
	defer func() { res.Duration = time.Since(start) }()

	vc := vars.New(r.opts.Gens, r.rngFor(f))
	if r.opts.Env != nil {
		vc.Env = r.opts.Env
	}
	vc.Set("run", map[string]any{
		"id":   r.opts.RunID,
		"seed": float64(r.opts.Seed),
	})

	// Общие переменные и переменные файла вычисляются вместе,
	// файл может переопределить общие.
	all := map[string]any{}
	for k, v := range r.opts.Vars {
		all[k] = v
	}
	for k, v := range f.Vars {
		all[k] = v
	}
	if err := vc.Define(all); err != nil {
		res.Err = err
		return res
	}

	failed := false
	for i := range f.Steps {
		step := &f.Steps[i]
		name := step.Name
		if name == "" {
			name = fmt.Sprintf("step %d", i+1)
		}
		if failed && !step.Always {
			method := step.Request.Method
			switch {
			case step.Exec != nil:
				method = "EXEC"
			case step.SQL != nil:
				method = "SQL"
			}
			res.Steps = append(res.Steps, StepResult{Name: name, Method: method, Skipped: true})
			continue
		}
		sr := r.runWithRetry(ctx, vc, step)
		sr.Name = name
		res.Steps = append(res.Steps, sr)
		if len(sr.Errors) > 0 {
			// Следующие шаги обычно зависят от capture этого шага — пропускаем.
			failed = true
		}
	}
	return res
}

// runOnce выполняет шаг один раз — HTTP, exec или sql.
func (r *Runner) runOnce(ctx context.Context, vc *vars.Context, step *spec.Step) StepResult {
	switch {
	case step.Exec != nil:
		return r.runExec(ctx, vc, step)
	case step.SQL != nil:
		return r.runSQL(ctx, vc, step)
	default:
		return r.runStep(ctx, vc, step)
	}
}

// DefaultRetryInterval — пауза между попытками, если не задан retry.interval.
const DefaultRetryInterval = 500 * time.Millisecond

// runWithRetry выполняет шаг и, если задан retry, повторяет его, пока проверки
// не пройдут или не истечёт retry.timeout. capture делается только на успешной
// попытке, поэтому неудачные попытки переменные не портят.
func (r *Runner) runWithRetry(ctx context.Context, vc *vars.Context, step *spec.Step) StepResult {
	start := time.Now()
	sr := r.runOnce(ctx, vc, step)
	sr.Attempts = 1
	if step.Retry == nil || sr.Passed() {
		return sr
	}

	timeout, err := durationVar(vc, step.Retry.Timeout, 0)
	if err != nil {
		sr.fail("retry.timeout: %v", err)
		return sr
	}
	interval, err := durationVar(vc, step.Retry.Interval, DefaultRetryInterval)
	if err != nil {
		sr.fail("retry.interval: %v", err)
		return sr
	}

	deadline := start.Add(timeout)
	attempts := 1
	for time.Now().Add(interval).Before(deadline) {
		select {
		case <-ctx.Done():
			sr.fail("retry: interrupted")
			return sr
		case <-time.After(interval):
		}
		attempts++
		sr = r.runOnce(ctx, vc, step)
		if sr.Passed() {
			break
		}
	}
	sr.Attempts = attempts
	sr.Duration = time.Since(start)
	if !sr.Passed() {
		sr.fail("retry: still failing after %d attempts in %s", attempts, sr.Duration.Round(time.Millisecond))
	}
	return sr
}

// durationVar разбирает длительность с подстановкой ${...}; пустая — def.
func durationVar(vc *vars.Context, v string, def time.Duration) (time.Duration, error) {
	if v == "" {
		return def, nil
	}
	s, err := vc.Text(v)
	if err != nil {
		return 0, err
	}
	return time.ParseDuration(s)
}

func (r *Runner) runStep(ctx context.Context, vc *vars.Context, step *spec.Step) (sr StepResult) {
	sr.Method = step.Request.Method
	fail := func(format string, args ...any) StepResult {
		sr.Errors = append(sr.Errors, fmt.Sprintf(format, args...))
		return sr
	}

	// --- Строим запрос ---
	path, err := vc.Text(step.Request.Path)
	if err != nil {
		return fail("request.path: %v", err)
	}
	u, err := r.buildURL(path)
	if err != nil {
		return fail("request.path: %v", err)
	}
	if len(step.Request.Query) > 0 {
		q := u.Query()
		for _, k := range sortedKeys(step.Request.Query) {
			v, err := vc.Interpolate(step.Request.Query[k])
			if err != nil {
				return fail("request.query.%s: %v", k, err)
			}
			q.Set(k, vars.ToText(v))
		}
		u.RawQuery = q.Encode()
	}
	sr.URL = u.String()

	var body io.Reader
	isJSON := false
	if step.Request.Body != nil {
		b, err := vc.Interpolate(step.Request.Body)
		if err != nil {
			return fail("request.body: %v", err)
		}
		var raw []byte
		if s, ok := b.(string); ok {
			raw = []byte(s)
		} else {
			raw, err = json.Marshal(b)
			if err != nil {
				return fail("request.body: %v", err)
			}
			isJSON = true
		}
		sr.RequestBody = string(raw)
		body = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, step.Request.Method, sr.URL, body)
	if err != nil {
		return fail("build request: %v", err)
	}
	if isJSON {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, hs := range []map[string]any{r.opts.Headers, step.Request.Headers} {
		for _, k := range sortedKeys(hs) {
			v, err := vc.Interpolate(hs[k])
			if err != nil {
				return fail("header %s: %v", k, err)
			}
			req.Header.Set(k, vars.ToText(v))
		}
	}

	// --- Отправляем ---
	start := time.Now()
	resp, err := r.opts.Client.Do(req)
	if err != nil {
		sr.Duration = time.Since(start)
		return fail("request failed: %v", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	sr.Duration = time.Since(start)
	sr.Status = resp.StatusCode
	sr.ResponseBody = string(respBody)
	if err != nil {
		return fail("read response: %v", err)
	}

	// --- Проверки ---
	exp := step.Expect
	if exp.Status != nil && *exp.Status != resp.StatusCode {
		fail("status: expected %d, got %d", *exp.Status, resp.StatusCode)
	}

	r.checkMaxTime(vc, exp, &sr)

	for _, name := range sortedKeys(exp.Headers) {
		expected, err := vc.Interpolate(exp.Headers[name])
		if err != nil {
			fail("header %s: %v", name, err)
			continue
		}
		// Заголовки — всегда строки, поэтому "Content-Length: 12" сравниваем как текст.
		if !matcher.IsOps(expected) && expected != nil {
			expected = vars.ToText(expected)
		}
		_, present := resp.Header[http.CanonicalHeaderKey(name)]
		if err := r.opts.Matchers.Match(resp.Header.Get(name), present, expected); err != nil {
			fail("header %s: %v", name, indent(err))
		}
	}

	r.checkBodyAndCapture(vc, step, respBody, &sr)
	return sr
}

func (r *Runner) checkMaxTime(vc *vars.Context, exp spec.Expect, sr *StepResult) {
	if exp.MaxTime == "" {
		return
	}
	s, err := vc.Text(exp.MaxTime)
	if err == nil {
		var d time.Duration
		d, err = time.ParseDuration(s)
		if err == nil && sr.Duration > d {
			sr.fail("maxTime: expected <= %s, took %s", d, sr.Duration.Round(time.Millisecond))
		}
	}
	if err != nil {
		sr.fail("maxTime: %v", err)
	}
}

// checkBodyAndCapture проверяет expect.body и делает capture по телу ответа
// (у exec-шага — по stdout). Общая часть для HTTP и exec.
func (r *Runner) checkBodyAndCapture(vc *vars.Context, step *spec.Step, raw []byte, sr *StepResult) {
	// Тело разбираем, только если оно нужно для проверок или capture.
	var doc any
	bodyIsJSON := false
	if len(step.Expect.Body) > 0 || len(step.Capture) > 0 {
		if json.Unmarshal(raw, &doc) == nil {
			bodyIsJSON = true
		} else {
			doc = string(raw) // не JSON — доступен только как "$"
		}
	}
	r.checkDoc(vc, step, doc, bodyIsJSON, sr)
}

// checkDoc проверяет expect.body и делает capture по готовому документу
// (разобранное тело ответа, stdout или результат SQL).
func (r *Runner) checkDoc(vc *vars.Context, step *spec.Step, doc any, bodyIsJSON bool, sr *StepResult) {
	exp := step.Expect

	for _, path := range sortedKeys(exp.Body) {
		expected, err := vc.Interpolate(exp.Body[path])
		if err != nil {
			sr.fail("body[%q]: %v", path, err)
			continue
		}
		if !bodyIsJSON && len(jsonpath.Split(path)) > 0 {
			sr.fail("body[%q]: response is not JSON", path)
			continue
		}
		actual, found := jsonpath.Get(doc, path)
		if err := r.opts.Matchers.Match(actual, found, expected); err != nil {
			sr.fail("body[%q]: %v", path, indent(err))
		}
	}

	// Capture делаем, только если проверки прошли — иначе данные недостоверны.
	if len(sr.Errors) == 0 {
		for _, name := range sortedStrKeys(step.Capture) {
			path := step.Capture[name]
			v, found := jsonpath.Get(doc, path)
			if !found {
				sr.fail("capture %s: path %q not found in response", name, path)
				continue
			}
			vc.Set(name, v)
		}
	}
}

func (r *Runner) buildURL(path string) (*url.URL, error) {
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return url.Parse(path)
	}
	if r.opts.BaseURL == "" {
		return nil, fmt.Errorf("relative path %q but baseUrl is not set (use iexpect.yaml or -base-url)", path)
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return url.Parse(strings.TrimRight(r.opts.BaseURL, "/") + path)
}

// indent делает многострочные ошибки (errors.Join) читаемыми в отчёте.
func indent(err error) string {
	return strings.ReplaceAll(err.Error(), "\n", "\n    ")
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedStrKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
