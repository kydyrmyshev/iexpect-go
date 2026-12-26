package spec

import (
	"strings"
	"testing"
)

func TestLoadYAML(t *testing.T) {
	f, err := Load("testdata/crud.yaml")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if f.Name != "Category CRUD" {
		t.Errorf("name = %q", f.Name)
	}
	if len(f.Steps) != 2 {
		t.Fatalf("steps = %d, want 2", len(f.Steps))
	}

	create := f.Steps[0]
	if create.Request.Method != "POST" {
		t.Errorf("method = %q, want POST (uppercased)", create.Request.Method)
	}
	if create.Expect.Status == nil || *create.Expect.Status != 201 {
		t.Errorf("status = %v, want 201", create.Expect.Status)
	}
	if create.Capture["id"] != "data.id" {
		t.Errorf("capture id = %q", create.Capture["id"])
	}
	if _, ok := create.Expect.Body["data.id"]; !ok {
		t.Errorf("expect.body has no data.id key")
	}
	if f.Vars["name"] != "Food" {
		t.Errorf("vars.name = %v", f.Vars["name"])
	}
}

func TestLoadJSON(t *testing.T) {
	f, err := Load("testdata/crud.json")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if f.Steps[0].Request.Method != "GET" {
		t.Errorf("method = %q", f.Steps[0].Request.Method)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		wantErr string
	}{
		{"missing path", "testdata/broken.yaml", `steps[0] "no path": request.path is required`},
		{"no such file", "testdata/nope.yaml", "no such file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(tt.path)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		ext     string
		wantErr string
	}{
		{"unknown ext", `name: x`, ".txt", "unsupported file extension"},
		{"no steps", `name: x`, ".yaml", "no steps"},
		{"bad method", "steps:\n  - request: { method: FETCH, path: / }", ".yaml", `unknown method "FETCH"`},
		{"no method", "steps:\n  - request: { path: / }", ".yaml", "request.method is required"},
		{"bad status", "steps:\n  - request: { method: GET, path: / }\n    expect: { status: 42 }", ".yaml", "not a valid HTTP status"},
		{"typo in key", "steps:\n  - request: { method: GET, path: / }\n    expect: { stauts: 200 }", ".yaml", "stauts"},
		{"typo in json", `{"steps":[{"request":{"method":"GET","path":"/"},"expct":{}}]}`, ".json", "expct"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.src), tt.ext)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidateCollectsAllErrors(t *testing.T) {
	src := `
steps:
  - name: a
    request: { method: GET }
  - name: b
    request: { path: /x }
`
	_, err := Parse([]byte(src), ".yaml")
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	for _, want := range []string{`steps[0] "a": request.path`, `steps[1] "b": request.method`} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not contain %q", msg, want)
		}
	}
}

func TestExecValidation(t *testing.T) {
	ok := []string{
		`steps: [{ exec: { cmd: "python3 x.py" } }]`,
		`steps: [{ exec: { cmd: [python3, x.py, 1] }, expect: { exitCode: 2, body: { a: 1 } }, always: true }]`,
	}
	for _, src := range ok {
		if _, err := Parse([]byte(src), ".yaml"); err != nil {
			t.Errorf("%s: unexpected error %v", src, err)
		}
	}

	bad := map[string]string{
		`steps: [{ exec: {} }]`:                                                   "exec.cmd is required",
		`steps: [{ exec: { cmd: "" } }]`:                                          "exec.cmd is empty",
		`steps: [{ exec: { cmd: [] } }]`:                                          "exec.cmd is empty",
		`steps: [{ exec: { cmd: x }, request: { method: GET, path: / } }]`:        "only one of request, exec, sql",
		`steps: [{ exec: { cmd: x }, expect: { status: 200 } }]`:                  "use expect.exitCode",
		`steps: [{ exec: { cmd: x, timeout: soon } }]`:                            "exec.timeout",
		`steps: [{ request: { method: GET, path: / }, expect: { exitCode: 0 } }]`: "only for exec steps",
		`steps: [{ exec: { cmd: x, shell: bash } }]`:                              "shell",
	}
	for src, want := range bad {
		_, err := Parse([]byte(src), ".yaml")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want error containing %q, got %v", src, want, err)
		}
	}
}

func TestSQLAndRetryValidation(t *testing.T) {
	ok := []string{
		`steps: [{ sql: { query: "select 1" } }]`,
		`steps: [{ sql: { db: main, query: "select $1", args: [1, x], timeout: 2s }, expect: { body: { count: 1 } }, retry: { timeout: 5s, interval: 100ms } }]`,
		`steps: [{ request: { method: GET, path: / }, retry: { timeout: "${t}" } }]`,
	}
	for _, src := range ok {
		if _, err := Parse([]byte(src), ".yaml"); err != nil {
			t.Errorf("%s: unexpected error %v", src, err)
		}
	}
	bad := map[string]string{
		`steps: [{ sql: {} }]`:                                                      "sql.query is required",
		`steps: [{ sql: { query: x }, exec: { cmd: y } }]`:                          "only one of request, exec, sql",
		`steps: [{ sql: { query: x }, expect: { status: 200 } }]`:                   "not for sql steps",
		`steps: [{ sql: { query: x, timeout: soon } }]`:                             "sql.timeout",
		`steps: [{ request: { method: GET, path: / }, retry: { interval: 1s } }]`:   "retry.timeout is required",
		`steps: [{ request: { method: GET, path: / }, retry: { timeout: later } }]`: "retry.timeout",
	}
	for src, want := range bad {
		_, err := Parse([]byte(src), ".yaml")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want error containing %q, got %v", src, want, err)
		}
	}
}
