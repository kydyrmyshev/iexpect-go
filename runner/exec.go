package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/kydyrmyshev/iexpect-go/spec"
	"github.com/kydyrmyshev/iexpect-go/vars"
)

// DefaultExecTimeout — таймаут exec-шага, если не задан exec.timeout.
const DefaultExecTimeout = 60 * time.Second

// runExec запускает команду шага. stdout становится «телом ответа»:
// по нему работают expect.body и capture. Код выхода сверяется с
// expect.exitCode (по умолчанию 0).
//
// Команде передаются переменные окружения процесса и дополнительно:
// IEXPECT_BASE_URL, IEXPECT_RUN_ID, IEXPECT_SEED и exec.env.
func (r *Runner) runExec(ctx context.Context, vc *vars.Context, step *spec.Step) (sr StepResult) {
	sr.Method = "EXEC"
	sr.Status = -1
	ex := step.Exec

	// --- Команда ---
	var argv []string
	switch c := ex.Cmd.(type) {
	case string:
		s, err := vc.Text(c)
		if err != nil {
			sr.fail("exec.cmd: %v", err)
			return sr
		}
		argv = []string{"sh", "-c", s}
		sr.URL = s
	case []any:
		for i, a := range c {
			v, err := vc.Interpolate(a)
			if err != nil {
				sr.fail("exec.cmd[%d]: %v", i, err)
				return sr
			}
			argv = append(argv, vars.ToText(v))
		}
		sr.URL = displayArgs(argv)
	}

	timeout := DefaultExecTimeout
	if ex.Timeout != "" {
		s, err := vc.Text(ex.Timeout)
		if err == nil {
			timeout, err = time.ParseDuration(s)
		}
		if err != nil {
			sr.fail("exec.timeout: %v", err)
			return sr
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	// По таймауту убиваем всю группу процессов (sh -c, python и их детей),
	// а если кто-то всё же держит stdout — не ждём его дольше 2 секунд.
	killProcessGroup(cmd)
	cmd.WaitDelay = 2 * time.Second

	if ex.Dir != "" {
		d, err := vc.Text(ex.Dir)
		if err != nil {
			sr.fail("exec.dir: %v", err)
			return sr
		}
		cmd.Dir = d
	}

	cmd.Env = append(os.Environ(),
		"IEXPECT_BASE_URL="+r.opts.BaseURL,
		"IEXPECT_RUN_ID="+r.opts.RunID,
		fmt.Sprintf("IEXPECT_SEED=%d", r.opts.Seed),
	)
	for _, k := range sortedKeys(ex.Env) {
		v, err := vc.Interpolate(ex.Env[k])
		if err != nil {
			sr.fail("exec.env.%s: %v", k, err)
			return sr
		}
		cmd.Env = append(cmd.Env, k+"="+vars.ToText(v))
	}

	if ex.Stdin != nil {
		in, err := vc.Interpolate(ex.Stdin)
		if err != nil {
			sr.fail("exec.stdin: %v", err)
			return sr
		}
		var raw []byte
		if s, ok := in.(string); ok {
			raw = []byte(s)
		} else if raw, err = json.Marshal(in); err != nil {
			sr.fail("exec.stdin: %v", err)
			return sr
		}
		sr.RequestBody = string(raw)
		cmd.Stdin = bytes.NewReader(raw)
	}

	// --- Запуск ---
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, max: maxBodyBytes}
	cmd.Stderr = &limitedWriter{buf: &stderr, max: maxBodyBytes}

	start := time.Now()
	err := cmd.Run()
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

	// --- Проверки ---
	want := 0
	if step.Expect.ExitCode != nil {
		want = *step.Expect.ExitCode
	}
	if sr.Status != want {
		sr.fail("exitCode: expected %d, got %d", want, sr.Status)
	}
	r.checkMaxTime(vc, step.Expect, &sr)
	r.checkBodyAndCapture(vc, step, stdout.Bytes(), &sr)
	return sr
}

// displayArgs — команда для отчёта; аргументы с пробелами в кавычках.
func displayArgs(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		if a == "" || strings.ContainsAny(a, " \t\"'") {
			a = fmt.Sprintf("%q", a)
		}
		parts[i] = a
	}
	return strings.Join(parts, " ")
}

// limitedWriter пишет не больше max байт, остальное молча отбрасывает,
// чтобы болтливый скрипт не съел память.
type limitedWriter struct {
	buf *bytes.Buffer
	max int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if room := w.max - w.buf.Len(); room > 0 {
		if len(p) > room {
			w.buf.Write(p[:room])
		} else {
			w.buf.Write(p)
		}
	}
	return len(p), nil
}
