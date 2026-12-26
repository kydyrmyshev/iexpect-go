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

const maxBodyBytes = 10 * 1024 * 1024

type Options struct {
	BaseURL string
	Headers map[string]any
	Vars    map[string]any
	Timeout time.Duration
	Seed    uint64
	RunID   string

	Client   *http.Client
	Gens     gen.Registry
	Matchers *matcher.Engine
	Env      func(string) (string, bool)

	Databases map[string]DB
}

type Runner struct {
	opts  Options
	pools lazyDBPools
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

func (r *Runner) RunAll(ctx context.Context, files []*spec.File, parallel int) []FileResult {
	return r.RunAllFunc(ctx, files, parallel, nil)
}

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

func (r *Runner) randSeededByFile(f *spec.File) *rand.Rand {
	h := fnv.New64a()
	h.Write([]byte(f.Path + "\x00" + f.Name))
	return rand.New(rand.NewPCG(r.opts.Seed, h.Sum64()))
}

func (r *Runner) RunFile(ctx context.Context, f *spec.File) (res FileResult) {
	start := time.Now()
	res = FileResult{Name: f.Name, Path: f.Path}
	defer func() { res.Duration = time.Since(start) }()

	vc := vars.New(r.opts.Gens, r.randSeededByFile(f))
	if r.opts.Env != nil {
		vc.Env = r.opts.Env
	}
	vc.Set("run", map[string]any{
		"id":   r.opts.RunID,
		"seed": float64(r.opts.Seed),
	})

	all := map[string]any{}
	for k, v := range r.opts.Vars {
		all[k] = v
	}
	for k, v := range f.Vars {
		all[k] = v
	}
	for _, p := range f.Params {
		if _, ok := all[p]; !ok {
			res.Err = fmt.Errorf("params.%s is not set: pass it via use/with or -var %s=...", p, p)
			return res
		}
	}
	if err := vc.Define(all); err != nil {
		res.Err = err
		return res
	}

	fr := &fileExecution{r: r, res: &res, evaluatedCommonVars: map[string]any{}}
	for k := range r.opts.Vars {
		if _, overridden := f.Vars[k]; !overridden {
			fr.evaluatedCommonVars[k] = vc.Vars[k]
		}
	}
	fr.runSteps(ctx, vc, f, "", false)
	fr.runDeferredCleanups(ctx)
	return res
}

func (r *Runner) runStepOnce(ctx context.Context, vc *vars.Context, step *spec.Step) StepResult {
	switch {
	case step.Exec != nil:
		return r.runExec(ctx, vc, step)
	case step.SQL != nil:
		return r.runSQL(ctx, vc, step)
	default:
		return r.runHTTPStep(ctx, vc, step)
	}
}

const DefaultRetryInterval = 500 * time.Millisecond

func (r *Runner) runWithRetry(ctx context.Context, vc *vars.Context, step *spec.Step) StepResult {
	start := time.Now()
	sr := r.runStepOnce(ctx, vc, step)
	sr.Attempts = 1
	if step.Retry == nil || sr.Passed() {
		return sr
	}

	timeout, err := interpolateDuration(vc, step.Retry.Timeout, 0)
	if err != nil {
		sr.fail("retry.timeout: %v", err)
		return sr
	}
	interval, err := interpolateDuration(vc, step.Retry.Interval, DefaultRetryInterval)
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
		sr = r.runStepOnce(ctx, vc, step)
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

func interpolateDuration(vc *vars.Context, v string, def time.Duration) (time.Duration, error) {
	if v == "" {
		return def, nil
	}
	s, err := vc.Text(v)
	if err != nil {
		return 0, err
	}
	return time.ParseDuration(s)
}

func (r *Runner) runHTTPStep(ctx context.Context, vc *vars.Context, step *spec.Step) (sr StepResult) {
	sr.Method = step.Request.Method

	req, err := r.buildHTTPRequest(ctx, vc, step.Request, &sr)
	if err != nil {
		sr.fail("%v", err)
		return sr
	}

	resp, respBody, err := r.sendHTTPRequest(req, &sr)
	if err != nil {
		sr.fail("%v", err)
		return sr
	}

	if want := step.Expect.Status; want != nil && *want != resp.StatusCode {
		sr.fail("status: expected %d, got %d", *want, resp.StatusCode)
	}
	r.checkMaxTime(vc, step.Expect, &sr)
	r.checkResponseHeaders(vc, step.Expect.Headers, resp.Header, &sr)
	r.checkBodyAndCapture(vc, step, respBody, &sr)
	return sr
}

func (r *Runner) buildHTTPRequest(ctx context.Context, vc *vars.Context, request spec.Request, sr *StepResult) (*http.Request, error) {
	u, err := r.interpolateURL(vc, request)
	if err != nil {
		return nil, err
	}
	sr.URL = u.String()

	var body io.Reader
	isJSON := false
	if request.Body != nil {
		var raw []byte
		raw, isJSON, err = encodeTextOrJSON(vc, request.Body)
		if err != nil {
			return nil, fmt.Errorf("request.body: %w", err)
		}
		sr.RequestBody = string(raw)
		body = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, request.Method, sr.URL, body)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if isJSON {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, headers := range []map[string]any{r.opts.Headers, request.Headers} {
		for _, k := range sortedKeys(headers) {
			v, err := vc.Interpolate(headers[k])
			if err != nil {
				return nil, fmt.Errorf("header %s: %w", k, err)
			}
			req.Header.Set(k, vars.ToText(v))
		}
	}
	return req, nil
}

func (r *Runner) interpolateURL(vc *vars.Context, request spec.Request) (*url.URL, error) {
	path, err := vc.Text(request.Path)
	if err != nil {
		return nil, fmt.Errorf("request.path: %w", err)
	}
	u, err := r.buildURL(path)
	if err != nil {
		return nil, fmt.Errorf("request.path: %w", err)
	}
	if len(request.Query) > 0 {
		q := u.Query()
		for _, k := range sortedKeys(request.Query) {
			v, err := vc.Interpolate(request.Query[k])
			if err != nil {
				return nil, fmt.Errorf("request.query.%s: %w", k, err)
			}
			q.Set(k, vars.ToText(v))
		}
		u.RawQuery = q.Encode()
	}
	return u, nil
}

func encodeTextOrJSON(vc *vars.Context, value any) (raw []byte, isJSON bool, err error) {
	v, err := vc.Interpolate(value)
	if err != nil {
		return nil, false, err
	}
	if s, ok := v.(string); ok {
		return []byte(s), false, nil
	}
	raw, err = json.Marshal(v)
	return raw, true, err
}

func (r *Runner) sendHTTPRequest(req *http.Request, sr *StepResult) (*http.Response, []byte, error) {
	start := time.Now()
	resp, err := r.opts.Client.Do(req)
	if err != nil {
		sr.Duration = time.Since(start)
		return nil, nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	sr.Duration = time.Since(start)
	sr.Status = resp.StatusCode
	sr.ResponseBody = string(body)
	if err != nil {
		return nil, nil, fmt.Errorf("read response: %w", err)
	}
	return resp, body, nil
}

func (r *Runner) checkResponseHeaders(vc *vars.Context, expectedHeaders map[string]any, actual http.Header, sr *StepResult) {
	for _, name := range sortedKeys(expectedHeaders) {
		expected, err := vc.Interpolate(expectedHeaders[name])
		if err != nil {
			sr.fail("header %s: %v", name, err)
			continue
		}
		if !matcher.IsOps(expected) && expected != nil {
			expected = vars.ToText(expected)
		}
		_, present := actual[http.CanonicalHeaderKey(name)]
		if err := r.opts.Matchers.Match(actual.Get(name), present, expected); err != nil {
			sr.fail("header %s: %v", name, indentMultilineError(err))
		}
	}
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

func (r *Runner) checkBodyAndCapture(vc *vars.Context, step *spec.Step, raw []byte, sr *StepResult) {
	var doc any
	bodyIsJSON := false
	if len(step.Expect.Body) > 0 || len(step.Capture) > 0 {
		if json.Unmarshal(raw, &doc) == nil {
			bodyIsJSON = true
		} else {
			nonJSONText := string(raw)
			doc = nonJSONText
		}
	}
	r.checkDocumentAndCapture(vc, step, doc, bodyIsJSON, sr)
}

func (r *Runner) checkDocumentAndCapture(vc *vars.Context, step *spec.Step, doc any, bodyIsJSON bool, sr *StepResult) {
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
			sr.fail("body[%q]: %v", path, indentMultilineError(err))
		}
	}

	allChecksPassed := len(sr.Errors) == 0
	if allChecksPassed {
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

func indentMultilineError(err error) string {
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
