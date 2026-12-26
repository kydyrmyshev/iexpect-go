package spec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const okStep = `{ request: { method: GET, path: / } }`

func TestUseLoadsNestedRelativeToEachFile(t *testing.T) {
	dir := write(t, map[string]string{
		"posts/publish.yaml": `steps: [{ use: create.yaml, with: { likes: 5 } }]`,
		"posts/create.yaml":  "vars: { likes: 1 }\nsteps: [{ use: ../users/create.yaml }]",
		"users/create.yaml":  `steps: [` + okStep + `]`,
	})
	f, err := Load(filepath.Join(dir, "posts/publish.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Steps[0].With["likes"] != float64(5) {
		t.Errorf("with is not normalized: %T", f.Steps[0].With["likes"])
	}
	user := f.Steps[0].Used.Steps[0].Used
	if user == nil || user.Path != filepath.Join(dir, "users/create.yaml") {
		t.Fatalf("nested use not loaded: %+v", user)
	}
}

func TestUseSameFileTwiceIsNotACycle(t *testing.T) {
	dir := write(t, map[string]string{
		"a.yaml": `steps: [{ use: b.yaml }, { use: b.yaml }]`,
		"b.yaml": `steps: [` + okStep + `]`,
	})
	if _, err := Load(filepath.Join(dir, "a.yaml")); err != nil {
		t.Fatal(err)
	}
}

func TestUseLoadErrors(t *testing.T) {
	b := `steps: [` + okStep + `]`
	cases := map[string]struct{ a, b, want string }{
		"cycle":         {`steps: [{ use: b.yaml }]`, `steps: [{ use: a.yaml }]`, "use cycle: "},
		"self":          {`steps: [{ use: ./a.yaml }]`, b, "use cycle: "},
		"missing file":  {`steps: [{ use: nope.yaml }]`, b, "nope.yaml"},
		"unknown with":  {`steps: [{ use: b.yaml, with: { lieks: 1 } }]`, "vars: { likes: 1 }\n" + b, "with.lieks: no such name"},
		"missing param": {`steps: [{ use: b.yaml }]`, "params: [id]\n" + b, "with.id is required"},
		"param and var": {`steps: [{ use: b.yaml }]`, "params: [id]\nvars: { id: 1 }\n" + b, "also in vars"},
		"with request":  {`steps: [{ use: b.yaml, request: { method: GET, path: / } }]`, b, "only one of"},
		"with expect":   {`steps: [{ use: b.yaml, expect: { status: 200 } }]`, b, "expect is not for use"},
		"with retry":    {`steps: [{ use: b.yaml, retry: { timeout: 1s } }]`, b, "retry is not for use"},
		"with w/o use":  {`steps: [{ with: { a: 1 }, request: { method: GET, path: / } }]`, b, "with is only for use"},
		"var in path":   {`steps: [{ use: "${x}.yaml" }]`, b, "not supported in the path"},
		"broken used":   {`steps: [{ use: b.yaml }]`, `steps: []`, "no steps"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := write(t, map[string]string{"a.yaml": c.a, "b.yaml": c.b})
			_, err := Load(filepath.Join(dir, "a.yaml"))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
		})
	}
}
