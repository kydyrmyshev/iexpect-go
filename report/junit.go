package report

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/kydyrmyshev/iexpect-go/runner"
)

type junitSuites struct {
	XMLName  xml.Name     `xml:"testsuites"`
	Tests    int          `xml:"tests,attr"`
	Failures int          `xml:"failures,attr"`
	Skipped  int          `xml:"skipped,attr"`
	Time     string       `xml:"time,attr"`
	Suites   []junitSuite `xml:"testsuite"`
}

type junitSuite struct {
	Name     string      `xml:"name,attr"`
	File     string      `xml:"file,attr,omitempty"`
	Tests    int         `xml:"tests,attr"`
	Failures int         `xml:"failures,attr"`
	Skipped  int         `xml:"skipped,attr"`
	Time     string      `xml:"time,attr"`
	Cases    []junitCase `xml:"testcase"`
}

type junitCase struct {
	Name      string        `xml:"name,attr"`
	Classname string        `xml:"classname,attr"`
	Time      string        `xml:"time,attr"`
	Failure   *junitFailure `xml:"failure,omitempty"`
	Skipped   *struct{}     `xml:"skipped,omitempty"`
}

type junitFailure struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

func secs(d time.Duration) string { return fmt.Sprintf("%.3f", d.Seconds()) }

// JUnit пишет отчёт в формате JUnit XML (понимают GitLab, Jenkins, GitHub Actions).
func JUnit(w io.Writer, results []runner.FileResult, total time.Duration) error {
	out := junitSuites{Time: secs(total)}

	for _, f := range results {
		suite := junitSuite{Name: f.Name, File: f.Path, Time: secs(f.Duration)}

		if f.Err != nil {
			suite.Cases = append(suite.Cases, junitCase{
				Name: "setup", Classname: f.Name, Time: "0",
				Failure: &junitFailure{Message: "file setup failed", Text: f.Err.Error()},
			})
		}

		for _, s := range f.Steps {
			tc := junitCase{Name: s.Name, Classname: f.Name, Time: secs(s.Duration)}
			switch {
			case s.Skipped:
				tc.Skipped = &struct{}{}
			case len(s.Errors) > 0:
				text := fmt.Sprintf("%s %s → %s\n%s", s.Method, s.URL, Outcome(s), strings.Join(s.Errors, "\n"))
				if s.ResponseBody != "" {
					text += "\nresponse: " + truncate(s.ResponseBody, 2000)
				}
				if s.Stderr != "" {
					text += "\nstderr: " + truncate(s.Stderr, 2000)
				}
				tc.Failure = &junitFailure{Message: s.Errors[0], Text: text}
			}
			suite.Cases = append(suite.Cases, tc)
		}

		for _, tc := range suite.Cases {
			suite.Tests++
			if tc.Failure != nil {
				suite.Failures++
			}
			if tc.Skipped != nil {
				suite.Skipped++
			}
		}
		out.Tests += suite.Tests
		out.Failures += suite.Failures
		out.Skipped += suite.Skipped
		out.Suites = append(out.Suites, suite)
	}

	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	if err := enc.Encode(out); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}
