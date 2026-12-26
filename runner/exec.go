package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/kydyrmyshev/iexpect-go/spec"
	"github.com/kydyrmyshev/iexpect-go/vars"
)

const DefaultExecTimeout = 60 * time.Second

const (
	exitCodeNotFinished    = -1
	waitForOutputAfterKill = 2 * time.Second
)

func (r *Runner) runExec(ctx context.Context, vc *vars.Context, step *spec.Step) (sr StepResult) {
	sr.Method = "EXEC"
	sr.Status = exitCodeNotFinished

	argv, err := execArgv(vc, step.Exec.Cmd, &sr)
	if err != nil {
		sr.fail("%v", err)
		return sr
	}
	timeout, err := interpolateDuration(vc, step.Exec.Timeout, DefaultExecTimeout)
	if err != nil {
		sr.fail("exec.timeout: %v", err)
		return sr
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	killProcessGroupOnCancel(cmd)
	cmd.WaitDelay = waitForOutputAfterKill
	if err := r.configureExecCommand(vc, cmd, step.Exec, &sr); err != nil {
		sr.fail("%v", err)
		return sr
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &truncatingWriter{buf: &stdout, max: maxBodyBytes}
	cmd.Stderr = &truncatingWriter{buf: &stderr, max: maxBodyBytes}

	start := time.Now()
	err = cmd.Run()
	sr.Duration = time.Since(start)
	sr.ResponseBody = stdout.String()
	sr.Stderr = stderr.String()

	var exitErr *exec.ExitError
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		sr.fail("exec: timeout after %s", timeout)
		return sr
	case errors.As(err, &exitErr):
		sr.Status = exitErr.ExitCode()
	case err != nil:
		sr.fail("exec: %v", err)
		return sr
	default:
		sr.Status = 0
	}

	checkExitCode(step.Expect, &sr)
	r.checkMaxTime(vc, step.Expect, &sr)
	r.checkBodyAndCapture(vc, step, stdout.Bytes(), &sr)
	return sr
}

func execArgv(vc *vars.Context, cmd any, sr *StepResult) ([]string, error) {
	switch c := cmd.(type) {
	case string:
		shellCommand, err := vc.Text(c)
		if err != nil {
			return nil, fmt.Errorf("exec.cmd: %w", err)
		}
		sr.URL = shellCommand
		return []string{"sh", "-c", shellCommand}, nil
	case []any:
		argv := make([]string, len(c))
		for i, a := range c {
			v, err := vc.Interpolate(a)
			if err != nil {
				return nil, fmt.Errorf("exec.cmd[%d]: %w", i, err)
			}
			argv[i] = vars.ToText(v)
		}
		sr.URL = quoteArgsForReport(argv)
		return argv, nil
	default:
		return nil, errors.New("exec.cmd must be a string or a list")
	}
}

func (r *Runner) configureExecCommand(vc *vars.Context, cmd *exec.Cmd, ex *spec.Exec, sr *StepResult) error {
	if ex.Dir != "" {
		dir, err := vc.Text(ex.Dir)
		if err != nil {
			return fmt.Errorf("exec.dir: %w", err)
		}
		cmd.Dir = dir
	}

	cmd.Env = append(os.Environ(),
		"IEXPECT_BASE_URL="+r.opts.BaseURL,
		"IEXPECT_RUN_ID="+r.opts.RunID,
		fmt.Sprintf("IEXPECT_SEED=%d", r.opts.Seed),
	)
	for _, k := range sortedKeys(ex.Env) {
		v, err := vc.Interpolate(ex.Env[k])
		if err != nil {
			return fmt.Errorf("exec.env.%s: %w", k, err)
		}
		cmd.Env = append(cmd.Env, k+"="+vars.ToText(v))
	}

	if ex.Stdin != nil {
		raw, _, err := encodeTextOrJSON(vc, ex.Stdin)
		if err != nil {
			return fmt.Errorf("exec.stdin: %w", err)
		}
		sr.RequestBody = string(raw)
		cmd.Stdin = bytes.NewReader(raw)
	}
	return nil
}

func checkExitCode(expect spec.Expect, sr *StepResult) {
	want := 0
	if expect.ExitCode != nil {
		want = *expect.ExitCode
	}
	if sr.Status != want {
		sr.fail("exitCode: expected %d, got %d", want, sr.Status)
	}
}

func quoteArgsForReport(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		if a == "" || strings.ContainsAny(a, " \t\"'") {
			a = fmt.Sprintf("%q", a)
		}
		parts[i] = a
	}
	return strings.Join(parts, " ")
}

type truncatingWriter struct {
	buf *bytes.Buffer
	max int
}

func (w *truncatingWriter) Write(p []byte) (int, error) {
	if room := w.max - w.buf.Len(); room > 0 {
		if len(p) > room {
			w.buf.Write(p[:room])
		} else {
			w.buf.Write(p)
		}
	}
	return len(p), nil
}
