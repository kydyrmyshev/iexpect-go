package runner

import (
	"fmt"
	"time"
)

type StepResult struct {
	Name     string
	Method   string
	URL      string
	Status   int
	Duration time.Duration
	Skipped  bool
	Errors   []string
	Attempts int

	RequestBody  string
	ResponseBody string
	Stderr       string
}

func (s StepResult) Passed() bool { return !s.Skipped && len(s.Errors) == 0 }

func (s StepResult) IsSQL() bool { return s.Method == "SQL" }

func (s StepResult) IsUse() bool { return s.Method == "USE" }

func (s StepResult) IsExec() bool { return s.Method == "EXEC" }

func (s *StepResult) fail(format string, args ...any) {
	s.Errors = append(s.Errors, fmt.Sprintf(format, args...))
}

type FileResult struct {
	Name     string
	Path     string
	Steps    []StepResult
	Err      error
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
