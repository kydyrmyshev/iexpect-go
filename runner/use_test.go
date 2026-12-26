package runner

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kydyrmyshev/iexpect-go/spec"
)

const userFile = `
name: user
vars: { name: "${fake.fio(ru)}", email: "${fake.email}" }
steps:
  - name: create
    request: { method: POST, path: /users, body: { name: "${name}", email: "${email}" } }
    expect: { status: 201 }
    capture: { userId: data.id }
  - name: delete
    always: true
    request: { method: DELETE, path: "/users/${userId}" }
    expect: { status: 204 }
`

const postFile = `
name: post
vars: { title: My first post }
steps:
  - use: user.yaml
  - name: create
    request: { method: POST, path: /posts, body: { userId: "${userId}", title: "${title}" } }
    expect: { status: 201 }
    capture: { postId: data.id }
  - name: cleanup
    always: true
    request: { method: GET, path: "/posts/${postId}" }
    expect: { status: 200 }
`

func loadMainWithUserAndPost(t *testing.T, main string, extra map[string]string) *spec.File {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{"user.yaml": userFile, "post.yaml": postFile, "main.yaml": main}
	for k, v := range extra {
		files[k] = v
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, err := spec.Load(filepath.Join(dir, "main.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	f.Path = "main.yaml"
	return f
}

func stepLog(res FileResult) []string {
	var out []string
	for _, s := range res.Steps {
		switch {
		case s.Skipped:
			out = append(out, "- "+s.Name)
		case s.Passed():
			out = append(out, "+ "+s.Name)
		default:
			out = append(out, "x "+s.Name)
		}
	}
	return out
}

func wantLog(t *testing.T, res FileResult, want ...string) {
	t.Helper()
	if got := stepLog(res); !reflect.DeepEqual(got, want) {
		t.Fatalf("steps:\n got %q\nwant %q\n%s", got, want, allErrors(res))
	}
}

func TestUseChain(t *testing.T) {
	res := setup(t).RunFile(context.Background(), loadMainWithUserAndPost(t, `
steps:
  - use: post.yaml
    with: { title: Breaking news }
  - name: check
    request: { method: GET, path: "/posts/${postId}" }
    expect: { status: 200, body: { data.userId: "${userId}", data.title: Breaking news } }
`, nil))
	wantLog(t, res, "+ post › user › create", "+ post › create", "+ check",
		"+ post › cleanup", "+ post › user › delete")
}

func TestUseCleanupAfterFailure(t *testing.T) {
	res := setup(t).RunFile(context.Background(), loadMainWithUserAndPost(t, `
steps:
  - use: post.yaml
  - name: boom
    request: { method: GET, path: /nope }
    expect: { status: 200 }
  - { name: second, use: user.yaml }
`, nil))
	wantLog(t, res, "+ post › user › create", "+ post › create", "x boom", "- second",
		"+ post › cleanup", "+ post › user › delete")
}

func TestUseFailureInsideSkipsRest(t *testing.T) {
	res := setup(t).RunFile(context.Background(), loadMainWithUserAndPost(t, `
steps:
  - { name: post, use: post.yaml, with: { title: "" } }
  - name: after
    request: { method: GET, path: /health }
`, nil))
	got := stepLog(res)
	want := []string{"+ post › user › create", "x post › create", "- after", "x post › cleanup", "+ post › user › delete"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestUseTwiceWithRename(t *testing.T) {
	res := setup(t).RunFile(context.Background(), loadMainWithUserAndPost(t, `
steps:
  - use: user.yaml
  - name: second user
    use: user.yaml
    with: { email: second@example.com }
    capture: { secondUserId: userId, secondUserEmail: email }
  - name: different
    request: { method: GET, path: "/users/${userId}" }
    expect: { status: 200, body: { data.id: { $ne: "${secondUserId}" }, data.email: { $ne: second@example.com } } }
  - name: second user data
    request: { method: GET, path: "/users/${secondUserId}" }
    expect: { status: 200, body: { data.email: "${secondUserEmail}" } }
`, nil))
	wantLog(t, res, "+ user › create", "+ second user › create", "+ different", "+ second user data",
		"+ second user › delete", "+ user › delete")
}

func TestUseIsolationAndCommonVars(t *testing.T) {
	r := setup(t)
	r.opts.Vars = map[string]any{"tag": "${uuid}", "lang": "ru"}
	echo := `
vars: { v: "" }
steps:
  - exec: { cmd: [printf, "%s", '{"tag":"${tag}","lang":"${lang}","secret":"${secret:-none}"}'] }
    capture: { tag2: tag, lang2: lang, secret2: secret }
`
	res := r.RunFile(context.Background(), loadMainWithUserAndPost(t, `
vars: { secret: s3, lang: kg }
steps:
  - use: echo.yaml
    with: { v: "$${literal}" }
    capture: { tag2: tag2, lang2: lang2, secret2: secret2, v: v }
  - exec: { cmd: [printf, "%s", '{"same":"${tag2}","lang":"${lang2}","secret":"${secret2}","v":"${v}"}'] }
    expect: { body: { same: "${tag}", lang: ru, secret: none, v: "$${literal}" } }
`, map[string]string{"echo.yaml": echo}))
	if !res.Passed() {
		t.Fatal(allErrors(res))
	}
}

func TestUseOwnErrors(t *testing.T) {
	for want, step := range map[string]string{
		"with.email: unknown variable ${nope}": `{ use: user.yaml, with: { email: "${nope}" } }`,
		`capture x: "nope" not found`:          `{ use: user.yaml, capture: { x: nope } }`,
	} {
		res := setup(t).RunFile(context.Background(), loadMainWithUserAndPost(t, "steps: ["+step+"]", nil))
		if res.Passed() || !strings.Contains(allErrors(res), want) {
			t.Errorf("want %q, got:\n%s", want, allErrors(res))
		}
	}
}

func TestUseSameSeedSameData(t *testing.T) {
	r := setup(t)
	f := loadMainWithUserAndPost(t, `steps: [{ use: user.yaml }, { use: user.yaml }]`, nil)
	a, b := r.RunFile(context.Background(), f), r.RunFile(context.Background(), f)
	if a.Steps[0].RequestBody != b.Steps[0].RequestBody || a.Steps[1].RequestBody != b.Steps[1].RequestBody {
		t.Error("same seed must give the same data")
	}
	if a.Steps[0].RequestBody == a.Steps[1].RequestBody {
		t.Error("two uses must give different data")
	}
}

func TestParamsOnDirectRun(t *testing.T) {
	r := setup(t)
	f := parse(t, `
params: [id]
steps: [{ request: { method: GET, path: "/health?id=${id}" }, expect: { status: 200 } }]`)
	if res := r.RunFile(context.Background(), f); res.Err == nil || !strings.Contains(res.Err.Error(), "params.id is not set") {
		t.Fatalf("err = %v", res.Err)
	}
	r.opts.Vars = map[string]any{"id": "1"}
	if res := r.RunFile(context.Background(), f); !res.Passed() {
		t.Fatal(allErrors(res))
	}
}
