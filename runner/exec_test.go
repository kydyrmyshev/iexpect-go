package runner

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestExecCaptureFromStdout(t *testing.T) {
	r := setup(t)
	f := parse(t, `
steps:
  - name: prepare
    exec:
      cmd: 'printf "{\"name\":\"Food %s\",\"n\":3}" "$IEXPECT_RUN_ID"'
    expect:
      body:
        n: 3
    capture:
      name: name
  - name: use it
    request: { method: POST, path: /categories, body: { name: "${name}" } }
    expect:
      status: 201
      body:
        data.name: Food test
`)
	res := r.RunFile(context.Background(), f)
	if !res.Passed() {
		t.Fatal(allErrors(res))
	}
	if s := res.Steps[0]; s.Method != "EXEC" || s.Status != 0 {
		t.Fatalf("exec step: method=%s status=%d", s.Method, s.Status)
	}
}

func TestExecExitCode(t *testing.T) {
	r := setup(t)

	res := r.RunFile(context.Background(), parse(t, `steps: [{ exec: { cmd: "echo oops >&2; exit 3" } }]`))
	if res.Passed() || !strings.Contains(allErrors(res), "exitCode: expected 0, got 3") {
		t.Fatalf("want exit code failure, got: %s", allErrors(res))
	}
	if got := res.Steps[0].Stderr; strings.TrimSpace(got) != "oops" {
		t.Fatalf("stderr = %q", got)
	}

	res = r.RunFile(context.Background(), parse(t, `steps: [{ exec: { cmd: "exit 3" }, expect: { exitCode: 3 } }]`))
	if !res.Passed() {
		t.Fatal(allErrors(res))
	}
}

func TestExecListArgsAndStdinAndEnv(t *testing.T) {
	r := setup(t)
	f := parse(t, `
vars:
  who: "Иван Петров; it's $HOME"
steps:
  - exec:
      # список — без shell: значение с пробелами, ; и $ приходит одним аргументом как есть
      cmd:
        - sh
        - -c
        - printf '{"arg":"%s","env":"%s","stdin":%s}' "$1" "$GREETING" "$(cat)"
        - sh
        - ${who}
      env: { GREETING: "hi ${who}" }
      stdin: { id: 7 }
    expect:
      body:
        arg: ${who}
        stdin.id: 7
        env: { $contains: hi Иван }
`)
	res := r.RunFile(context.Background(), f)
	if !res.Passed() {
		t.Fatal(allErrors(res), res.Steps[0].ResponseBody)
	}
}

func TestExecTimeoutAndMissingBinary(t *testing.T) {
	r := setup(t)
	res := r.RunFile(context.Background(), parse(t, `steps: [{ exec: { cmd: "sleep 5", timeout: 100ms } }]`))
	if !strings.Contains(allErrors(res), "timeout after 100ms") {
		t.Fatalf("want timeout, got: %s", allErrors(res))
	}
	if res.Duration > time.Second {
		t.Fatalf("timeout did not stop the command: %v", res.Duration)
	}

	res = r.RunFile(context.Background(), parse(t, `steps: [{ exec: { cmd: [no-such-binary-iexpect] } }]`))
	if res.Passed() || res.Steps[0].Status != -1 {
		t.Fatalf("want not started, got status %d: %s", res.Steps[0].Status, allErrors(res))
	}
}

func TestAlwaysRunsAfterFailure(t *testing.T) {
	r := setup(t)
	f := parse(t, `
steps:
  - name: breaks
    exec: { cmd: "exit 1" }
  - name: skipped
    exec: { cmd: "true" }
  - name: cleanup
    always: true
    exec: { cmd: "echo '{\"cleaned\":true}'" }
    expect: { body: { cleaned: true } }
`)
	res := r.RunFile(context.Background(), f)
	if res.Passed() {
		t.Fatal("file must fail")
	}
	if !res.Steps[1].Skipped {
		t.Fatal("step 2 must be skipped")
	}
	if c := res.Steps[2]; c.Skipped || !c.Passed() {
		t.Fatalf("cleanup must run and pass: skipped=%v errors=%v", c.Skipped, c.Errors)
	}
}
