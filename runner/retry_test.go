package runner

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestRetryUntilPasses(t *testing.T) {
	r := setup(t)
	counter := filepath.Join(t.TempDir(), "n")
	f := parse(t, `
steps:
  - name: flaky
    exec:
      # проходит с 3-й попытки
      cmd: 'n=$(cat `+counter+` 2>/dev/null || echo 0); n=$((n+1)); echo $n > `+counter+`; echo "{\"n\":$n}"; [ $n -ge 3 ]'
    retry: { timeout: 5s, interval: 50ms }
    capture: { n: n }
  - name: uses capture from successful attempt
    exec: { cmd: "echo '{\"n\":${n}}'" }
    expect: { body: { n: 3 } }
`)
	res := r.RunFile(context.Background(), f)
	if !res.Passed() {
		t.Fatal(allErrors(res))
	}
	if a := res.Steps[0].Attempts; a != 3 {
		t.Fatalf("attempts = %d, want 3", a)
	}
}

func TestRetryGivesUp(t *testing.T) {
	r := setup(t)
	res := r.RunFile(context.Background(), parse(t, `
steps:
  - exec: { cmd: "exit 1" }
    retry: { timeout: 300ms, interval: 50ms }
`))
	errs := allErrors(res)
	if res.Passed() || !strings.Contains(errs, "exitCode: expected 0, got 1") || !strings.Contains(errs, "retry: still failing after") {
		t.Fatalf("got: %s", errs)
	}
	if a := res.Steps[0].Attempts; a < 3 {
		t.Fatalf("attempts = %d, want several", a)
	}
}

func TestNoRetrySingleAttempt(t *testing.T) {
	r := setup(t)
	res := r.RunFile(context.Background(), parse(t, `steps: [{ request: { method: GET, path: /nope }, expect: { status: 200 } }]`))
	if res.Passed() || res.Steps[0].Attempts != 1 {
		t.Fatalf("passed=%v attempts=%d", res.Passed(), res.Steps[0].Attempts)
	}
}
