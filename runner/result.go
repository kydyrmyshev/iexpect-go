package runner

import (
	"fmt"
	"time"
)

// StepResult — результат одного шага.
type StepResult struct {
	Name     string
	Method   string
	URL      string
	Status   int
	Duration time.Duration
	Skipped  bool
	Errors   []string
	Attempts int // попыток с retry; 0 или 1 — без повторов

	RequestBody  string
	ResponseBody string // у exec-шага — stdout
	Stderr       string // только у exec-шага
}

func (s StepResult) Passed() bool { return !s.Skipped && len(s.Errors) == 0 }

// IsSQL — шаг выполнял SQL-запрос; Status тогда — число строк.
func (s StepResult) IsSQL() bool { return s.Method == "SQL" }

// IsExec — шаг запускал команду, а не HTTP-запрос; Status тогда — код выхода
// (-1: процесс не запустился или был убит).
func (s StepResult) IsExec() bool { return s.Method == "EXEC" }

func (s *StepResult) fail(format string, args ...any) {
	s.Errors = append(s.Errors, fmt.Sprintf(format, args...))
}

// FileResult — результат одного тестового файла.
type FileResult struct {
	Name     string
	Path     string
	Steps    []StepResult
	Err      error // ошибка уровня файла (например, не вычислились vars)
	Duration time.Duration
}

func (f FileResult) Passed() bool {
	if f.Err != nil {
		return false
	}
	for _, s := range f.Steps {
		if !s.Passed() {
			return false
		}
	}
	return true
}

// Summary — итог прогона.
type Summary struct {
	Files, FilesFailed                     int
	Steps, StepsPassed, StepsFailed, Skips int
}

func Summarize(results []FileResult) Summary {
	var s Summary
	for _, f := range results {
		s.Files++
		if !f.Passed() {
			s.FilesFailed++
		}
		for _, st := range f.Steps {
			s.Steps++
			switch {
			case st.Skipped:
				s.Skips++
			case len(st.Errors) > 0:
				s.StepsFailed++
			default:
				s.StepsPassed++
			}
		}
	}
	return s
}
