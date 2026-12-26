// Package report выводит результаты: в консоль и в JUnit XML для CI.
package report

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/kydyrmyshev/iexpect-go/runner"
)

type Console struct {
	W       io.Writer
	Color   bool
	Verbose bool // показывать шаги и у прошедших файлов
}

func (c Console) paint(code, s string) string {
	if !c.Color {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

func (c Console) green(s string) string { return c.paint("32", s) }
func (c Console) red(s string) string   { return c.paint("31", s) }
func (c Console) gray(s string) string  { return c.paint("90", s) }
func (c Console) bold(s string) string  { return c.paint("1", s) }

func ms(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return d.Round(10 * time.Millisecond).String()
}

// File печатает результат одного файла.
func (c Console) File(f runner.FileResult) {
	if f.Passed() {
		fmt.Fprintf(c.W, "%s %s %s\n", c.green("✓"), c.bold(f.Name),
			c.gray(fmt.Sprintf("%s · %d steps · %s", f.Path, len(f.Steps), ms(f.Duration))))
		if !c.Verbose {
			return
		}
	} else {
		fmt.Fprintf(c.W, "%s %s %s\n", c.red("✗"), c.bold(f.Name), c.gray(f.Path))
	}

	if f.Err != nil {
		fmt.Fprintf(c.W, "    %s\n", c.red(strings.ReplaceAll(f.Err.Error(), "\n", "\n    ")))
		return
	}

	for _, s := range f.Steps {
		switch {
		case s.Skipped:
			fmt.Fprintf(c.W, "    %s %s %s\n", c.gray("-"), s.Name, c.gray("(skipped)"))
		case s.Passed():
			fmt.Fprintf(c.W, "    %s %s %s\n", c.green("✓"), s.Name,
				c.gray(fmt.Sprintf("%s %s → %s (%s)", s.Method, s.URL, Outcome(s), timing(s))))
		default:
			fmt.Fprintf(c.W, "    %s %s %s\n", c.red("✗"), s.Name,
				fmt.Sprintf("%s %s → %s (%s)", s.Method, s.URL, Outcome(s), timing(s)))
			for _, e := range s.Errors {
				fmt.Fprintf(c.W, "        %s\n", c.red(strings.ReplaceAll(e, "\n", "\n        ")))
			}
			if s.RequestBody != "" {
				label := "request: "
				switch {
				case s.IsSQL():
					label = "args:    "
				case s.IsExec():
					label = "stdin:   "
				}
				fmt.Fprintf(c.W, "        %s %s\n", c.gray(label), truncate(s.RequestBody, 500))
			}
			if s.ResponseBody != "" {
				label := "response:"
				switch {
				case s.IsSQL():
					label = "result:  "
				case s.IsExec():
					label = "stdout:  "
				}
				fmt.Fprintf(c.W, "        %s %s\n", c.gray(label), truncate(s.ResponseBody, 500))
			}
			if s.Stderr != "" {
				fmt.Fprintf(c.W, "        %s %s\n", c.gray("stderr:  "), truncate(s.Stderr, 1000))
			}
		}
	}
}

// Summary печатает итог.
func (c Console) Summary(results []runner.FileResult, seed uint64, total time.Duration) {
	s := runner.Summarize(results)
	fmt.Fprintln(c.W)
	filesLine := fmt.Sprintf("files: %d passed", s.Files-s.FilesFailed)
	if s.FilesFailed > 0 {
		filesLine += ", " + c.red(fmt.Sprintf("%d failed", s.FilesFailed))
	}
	stepsLine := fmt.Sprintf("steps: %d passed", s.StepsPassed)
	if s.StepsFailed > 0 {
		stepsLine += ", " + c.red(fmt.Sprintf("%d failed", s.StepsFailed))
	}
	if s.Skips > 0 {
		stepsLine += fmt.Sprintf(", %d skipped", s.Skips)
	}
	fmt.Fprintf(c.W, "%s · %s · seed=%d · %s\n", filesLine, stepsLine, seed, ms(total))
}

// timing — длительность шага и число попыток, если был retry.
func timing(s runner.StepResult) string {
	if s.Attempts > 1 {
		return fmt.Sprintf("%s, %d attempts", ms(s.Duration), s.Attempts)
	}
	return ms(s.Duration)
}

// Outcome — чем закончился шаг: HTTP-статус, код выхода команды или число строк SQL.
func Outcome(s runner.StepResult) string {
	if s.IsSQL() {
		if len(s.Errors) > 0 && s.ResponseBody == "" {
			return "error"
		}
		if s.Status == 1 {
			return "1 row"
		}
		return fmt.Sprintf("%d rows", s.Status)
	}
	if s.IsExec() {
		if s.Status < 0 {
			return "not finished"
		}
		return fmt.Sprintf("exit %d", s.Status)
	}
	if s.Status == 0 {
		return "no response"
	}
	return fmt.Sprint(s.Status)
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
