package runner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kydyrmyshev/iexpect-go/internal/demoapi"
	"github.com/kydyrmyshev/iexpect-go/spec"
)

func setup(t *testing.T) *Runner {
	t.Helper()
	srv := httptest.NewServer(demoapi.Handler())
	t.Cleanup(srv.Close)
	return New(Options{BaseURL: srv.URL, Seed: 42, RunID: "test"})
}

func parse(t *testing.T, src string) *spec.File {
	t.Helper()
	f, err := spec.Parse([]byte(src), ".yaml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	f.Path = t.Name() + ".yaml"
	return f
}

func allErrors(res FileResult) string {
	var b strings.Builder
	if res.Err != nil {
		b.WriteString(res.Err.Error() + "\n")
	}
	for _, s := range res.Steps {
		for _, e := range s.Errors {
			b.WriteString(s.Name + ": " + e + "\n")
		}
	}
	return b.String()
}

func TestCRUDWithCapture(t *testing.T) {
	r := setup(t)
	f := parse(t, `
name: crud
vars:
  name: Food
steps:
  - name: create
    request: { method: POST, path: /categories, body: { name: "${name}" } }
    expect:
      status: 201
      body:
        data.name: ${name}
        data.id: { $type: string }
    capture: { id: data.id }
  - name: read
    request: { method: GET, path: "/categories/${id}" }
    expect: { status: 200, body: { data.id: "${id}" } }
  - name: delete
    request: { method: DELETE, path: "/categories/${id}" }
    expect: { status: 204 }
  - name: gone
    request: { method: GET, path: "/categories/${id}" }
    expect: { status: 404 }
`)
	res := r.RunFile(context.Background(), f)
	if !res.Passed() {
		t.Fatalf("expected pass:\n%s", allErrors(res))
	}
	if len(res.Steps) != 4 {
		t.Fatalf("steps = %d", len(res.Steps))
	}
}

func TestFailureSkipsRest(t *testing.T) {
	r := setup(t)
	f := parse(t, `
steps:
  - name: create
    request: { method: POST, path: /categories, body: { name: Food } }
    expect:
      status: 200
      body:
        data.name: food
    capture: { id: data.id }
  - name: read
    request: { method: GET, path: "/categories/${id}" }
`)
	res := r.RunFile(context.Background(), f)
	if res.Passed() {
		t.Fatal("expected failure")
	}
	errs := allErrors(res)
	for _, want := range []string{"status: expected 200, got 201", `body["data.name"]: expected "food", got "Food"`} {
		if !strings.Contains(errs, want) {
			t.Errorf("errors do not contain %q:\n%s", want, errs)
		}
	}
	if !res.Steps[1].Skipped {
		t.Error("second step should be skipped")
	}
	if res.Steps[0].ResponseBody == "" {
		t.Error("response body should be kept for the report")
	}
}

func TestGeneratedDataAccepted(t *testing.T) {
	r := setup(t)
	f := parse(t, `
vars:
  p: ${fake.person(kg)}
  phone: ${fake.phone(kg)}
  card: ${fake.card(visa)}
steps:
  - name: create client
    request:
      method: POST
      path: /clients
      body: { fullName: "${p.fullName}", phone: "${phone}", card: "${card}", email: "${fake.email}" }
    expect:
      status: 201
      body:
        data.phone: ${phone}
        data.fullName: ${p.fullName}
`)
	res := r.RunFile(context.Background(), f)
	if !res.Passed() {
		t.Fatalf("expected pass:\n%s", allErrors(res))
	}
}

func TestSeedIsReproducible(t *testing.T) {
	r := setup(t)
	src := `
vars:
  phone: ${fake.phone(kg)}
steps:
  - request: { method: POST, path: /categories, body: { name: "${phone}" } }
    expect: { status: 201 }
`
	a := r.RunFile(context.Background(), parse(t, src))
	b := r.RunFile(context.Background(), parse(t, src))
	if a.Steps[0].RequestBody != b.Steps[0].RequestBody {
		t.Errorf("same seed, different data: %s vs %s", a.Steps[0].RequestBody, b.Steps[0].RequestBody)
	}
}

func TestBadVars(t *testing.T) {
	r := setup(t)
	f := parse(t, `
vars:
  a: ${missing}
steps:
  - request: { method: GET, path: /health }
`)
	res := r.RunFile(context.Background(), f)
	if res.Err == nil || !strings.Contains(res.Err.Error(), "unknown variable ${missing}") {
		t.Fatalf("expected vars error, got %v", res.Err)
	}
}

func TestCaptureMissing(t *testing.T) {
	r := setup(t)
	f := parse(t, `
steps:
  - request: { method: GET, path: /health }
    capture: { x: data.nope }
`)
	res := r.RunFile(context.Background(), f)
	if !strings.Contains(allErrors(res), `capture x: path "data.nope" not found`) {
		t.Fatalf("got:\n%s", allErrors(res))
	}
}

func TestHeadersAndQuery(t *testing.T) {
	r := setup(t)
	f := parse(t, `
steps:
  - request:
      method: GET
      path: /categories
      query: { page: 2, q: "a b" }
    expect:
      headers:
        Content-Type: application/json
        X-Missing: { $exists: false }
`)
	res := r.RunFile(context.Background(), f)
	if !res.Passed() {
		t.Fatalf("expected pass:\n%s", allErrors(res))
	}
	if !strings.Contains(res.Steps[0].URL, "page=2") || !strings.Contains(res.Steps[0].URL, "q=a+b") {
		t.Errorf("url = %s", res.Steps[0].URL)
	}
}

func TestRunAllKeepsOrder(t *testing.T) {
	r := setup(t)
	var files []*spec.File
	for i := 0; i < 10; i++ {
		f := parse(t, `steps: [{ request: { method: GET, path: /health }, expect: { status: 200 } }]`)
		f.Name = string(rune('a' + i))
		files = append(files, f)
	}
	results := r.RunAll(context.Background(), files, 3)
	for i, res := range results {
		if res.Name != string(rune('a'+i)) || !res.Passed() {
			t.Fatalf("result %d: %s passed=%v", i, res.Name, res.Passed())
		}
	}
}

func TestRunAllFuncReportsEachFileOnce(t *testing.T) {
	r := setup(t)
	var files []*spec.File
	for i := 0; i < 10; i++ {
		f := parse(t, `steps: [{ request: { method: GET, path: /health }, expect: { status: 200 } }]`)
		f.Name = string(rune('a' + i))
		files = append(files, f)
	}

	seen := map[string]int{}
	inside := 0 // >1 значит, onDone вызвали одновременно из двух горутин
	results := r.RunAllFunc(context.Background(), files, 4, func(fr FileResult) {
		inside++
		if inside > 1 {
			t.Errorf("onDone called concurrently")
		}
		seen[fr.Name]++
		inside--
	})

	if len(seen) != len(files) {
		t.Fatalf("onDone saw %d files, want %d", len(seen), len(files))
	}
	for name, n := range seen {
		if n != 1 {
			t.Errorf("file %s reported %d times", name, n)
		}
	}
	for i, res := range results {
		if res.Name != string(rune('a'+i)) {
			t.Fatalf("results order broken at %d: %s", i, res.Name)
		}
	}
}

func TestRunFileSetsDuration(t *testing.T) {
	r := setup(t)
	f := parse(t, `steps: [{ request: { method: GET, path: /health }, expect: { status: 200 } }]`)
	if res := r.RunFile(context.Background(), f); res.Duration <= 0 {
		t.Fatalf("Duration = %v, want > 0", res.Duration)
	}
}
