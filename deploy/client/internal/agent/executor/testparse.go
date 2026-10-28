// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/batikair/pipelines/internal/protocol"
)

// The test result and coverage readers of batch T2-5 (docs/tasks/TestResultsPublish.md,
// CoveragePublish.md). Each streams its file with encoding/xml and keeps the totals and the first
// protocol.MaxTestFailures failed cases, so a large file costs no more memory than its largest case.

// testTally is the totals and the kept failed cases of one test run.
type testTally struct {
	passed, failed, skipped int
	durationMs              int64
	failures                []protocol.TestFailure
}

type outcome int

const (
	testPassed outcome = iota
	testFailed
	testSkipped // every outcome that is neither passed nor failed
)

// add counts one test case; f is kept when it failed and there is room.
// shortcut: only the first protocol.MaxTestFailures failed cases of a run are kept and no passed
// case is named, so the Tests tab has no per-test history; store every case per run when test
// trends or flaky-test detection are asked for (TD-161)
func (t *testTally) add(o outcome, ms int64, f protocol.TestFailure) {
	t.durationMs += max(ms, 0)
	switch o {
	case testPassed:
		t.passed++
	case testFailed:
		t.failed++
		if len(t.failures) < protocol.MaxTestFailures {
			f.DurationMs = max(ms, 0)
			t.failures = append(t.failures, cutFailure(f))
		}
	default:
		t.skipped++
	}
}

// merge adds the totals and failures of o to t.
func (t *testTally) merge(o testTally) {
	t.passed, t.failed, t.skipped, t.durationMs = t.passed+o.passed, t.failed+o.failed, t.skipped+o.skipped, t.durationMs+o.durationMs
	t.failures = append(t.failures, o.failures[:min(len(o.failures), protocol.MaxTestFailures-len(t.failures))]...)
}

func cutFailure(f protocol.TestFailure) protocol.TestFailure {
	return protocol.TestFailure{Name: cutText(f.Name, protocol.MaxTestName), Class: cutText(f.Class, protocol.MaxTestName),
		Message: cutText(strings.TrimSpace(f.Message), protocol.MaxTestMessage), Stack: cutText(strings.TrimSpace(f.Stack), protocol.MaxTestStack),
		DurationMs: f.DurationMs}
}

// cutText is s as valid UTF-8 cut to at most n bytes, at a character boundary.
func cutText(s string, n int) string {
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// testFormat names the format a format input or a testResults.Format names: the input's
// options, case aside, and VSTest for TRX, as the older task calls it.
func testFormat(v string) (string, error) {
	if strings.EqualFold(v, "VSTest") {
		return "TRX", nil
	}
	for _, f := range protocol.TestFormats {
		if strings.EqualFold(f, v) {
			return f, nil
		}
	}
	return "", fmt.Errorf("the test result format %q is not one of %s", v, strings.Join(protocol.TestFormats, ", "))
}

// parseTestFile reads the result file path of format, one of protocol.TestFormats.
func parseTestFile(path, format string) (testTally, error) {
	f, err := os.Open(path)
	if err != nil {
		return testTally{}, err
	}
	defer f.Close()
	var t testTally
	switch format {
	case "JUnit":
		err = eachElement(f, []string{"testsuites", "testsuite"}, map[string]func(*xml.Decoder, *xml.StartElement) error{
			"testcase": func(d *xml.Decoder, se *xml.StartElement) error {
				var c struct {
					Name      string        `xml:"name,attr"`
					Classname string        `xml:"classname,attr"`
					Time      string        `xml:"time,attr"`
					Failure   *junitProblem `xml:"failure"`
					Error     *junitProblem `xml:"error"`
					Skipped   *struct{}     `xml:"skipped"`
				}
				if err := d.DecodeElement(&c, se); err != nil {
					return err
				}
				ms := seconds(c.Time)
				p := c.Failure
				if p == nil {
					p = c.Error
				}
				switch {
				case p != nil:
					msg := p.Message
					if msg == "" {
						msg, _, _ = strings.Cut(strings.TrimSpace(p.Text), "\n")
					}
					t.add(testFailed, ms, protocol.TestFailure{Name: c.Name, Class: c.Classname, Message: msg, Stack: p.Text})
				case c.Skipped != nil:
					t.add(testSkipped, ms, protocol.TestFailure{})
				default:
					t.add(testPassed, ms, protocol.TestFailure{})
				}
				return nil
			}})
	case "NUnit":
		err = eachElement(f, []string{"test-run", "test-results"}, map[string]func(*xml.Decoder, *xml.StartElement) error{
			"test-case": func(d *xml.Decoder, se *xml.StartElement) error {
				var c struct {
					Name      string `xml:"name,attr"`
					ClassName string `xml:"classname,attr"`
					Result    string `xml:"result,attr"`
					Executed  string `xml:"executed,attr"` // NUnit 2
					Duration  string `xml:"duration,attr"` // NUnit 3
					Time      string `xml:"time,attr"`     // NUnit 2
					Message   string `xml:"failure>message"`
					Stack     string `xml:"failure>stack-trace"`
				}
				if err := d.DecodeElement(&c, se); err != nil {
					return err
				}
				o := testSkipped
				switch {
				case strings.EqualFold(c.Executed, "false"):
				case strings.EqualFold(c.Result, "Passed") || strings.EqualFold(c.Result, "Success"):
					o = testPassed
				case strings.EqualFold(c.Result, "Failed") || strings.EqualFold(c.Result, "Failure") || strings.EqualFold(c.Result, "Error"):
					o = testFailed
				}
				t.add(o, seconds(cmp.Or(c.Duration, c.Time)), protocol.TestFailure{Name: c.Name, Class: c.ClassName, Message: c.Message, Stack: c.Stack})
				return nil
			}})
	case "TRX":
		classes := map[string]string{} // test id to class, from TestDefinitions, which may follow Results
		ids := []string{}              // the test id of each kept failure
		err = eachElement(f, []string{"TestRun"}, map[string]func(*xml.Decoder, *xml.StartElement) error{
			"UnitTestResult": func(d *xml.Decoder, se *xml.StartElement) error {
				var r struct {
					TestName string `xml:"testName,attr"`
					TestID   string `xml:"testId,attr"`
					Outcome  string `xml:"outcome,attr"`
					Duration string `xml:"duration,attr"`
					Message  string `xml:"Output>ErrorInfo>Message"`
					Stack    string `xml:"Output>ErrorInfo>StackTrace"`
				}
				if err := d.DecodeElement(&r, se); err != nil {
					return err
				}
				o := testSkipped
				switch strings.ToLower(r.Outcome) {
				case "passed", "passedbutrunaborted":
					o = testPassed
				case "failed", "error", "timeout", "aborted":
					o = testFailed
					if len(t.failures) < protocol.MaxTestFailures {
						ids = append(ids, r.TestID)
					}
				}
				t.add(o, clockMs(r.Duration), protocol.TestFailure{Name: r.TestName, Message: r.Message, Stack: r.Stack})
				return nil
			},
			"UnitTest": func(d *xml.Decoder, se *xml.StartElement) error {
				var u struct {
					ID     string `xml:"id,attr"`
					Method struct {
						Class string `xml:"className,attr"`
					} `xml:"TestMethod"`
				}
				if err := d.DecodeElement(&u, se); err != nil {
					return err
				}
				classes[u.ID] = u.Method.Class
				return nil
			}})
		for i, id := range ids {
			t.failures[i].Class = cutText(classes[id], protocol.MaxTestName)
		}
	case "XUnit":
		err = eachElement(f, []string{"assemblies", "assembly"}, map[string]func(*xml.Decoder, *xml.StartElement) error{
			"test": func(d *xml.Decoder, se *xml.StartElement) error {
				var c struct {
					Name    string `xml:"name,attr"`
					Type    string `xml:"type,attr"`
					Result  string `xml:"result,attr"`
					Time    string `xml:"time,attr"`
					Message string `xml:"failure>message"`
					Stack   string `xml:"failure>stack-trace"`
				}
				if err := d.DecodeElement(&c, se); err != nil {
					return err
				}
				o := testSkipped
				switch strings.ToLower(c.Result) {
				case "pass":
					o = testPassed
				case "fail":
					o = testFailed
				}
				t.add(o, seconds(c.Time), protocol.TestFailure{Name: c.Name, Class: c.Type, Message: c.Message, Stack: c.Stack})
				return nil
			}})
	case "CTest":
		err = eachElement(f, []string{"Site"}, map[string]func(*xml.Decoder, *xml.StartElement) error{
			"Test": func(d *xml.Decoder, se *xml.StartElement) error {
				var c struct {
					Status   string `xml:"Status,attr"`
					Name     string `xml:"Name"`
					Path     string `xml:"Path"`
					Measured []struct {
						Name  string `xml:"name,attr"`
						Value string `xml:"Value"`
					} `xml:"Results>NamedMeasurement"`
					Output string `xml:"Results>Measurement>Value"`
				}
				if err := d.DecodeElement(&c, se); err != nil {
					return err
				}
				if c.Status == "" { // a TestList entry, which only names a test
					return nil
				}
				var ms int64
				msg := "the test failed"
				for _, m := range c.Measured {
					switch m.Name {
					case "Execution Time":
						ms = seconds(m.Value)
					case "Completion Status":
						msg = m.Value
					}
				}
				o := testSkipped
				switch strings.ToLower(c.Status) {
				case "passed":
					o = testPassed
				case "failed":
					o = testFailed
				}
				t.add(o, ms, protocol.TestFailure{Name: c.Name, Class: c.Path, Message: msg, Stack: c.Output})
				return nil
			}})
	default:
		return t, fmt.Errorf("the test result format %q is not one of %s", format, strings.Join(protocol.TestFormats, ", "))
	}
	return t, err
}

type junitProblem struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

// seconds is a decimal count of seconds in milliseconds, 0 when it does not read as one.
func seconds(v string) int64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || f < 0 || f > 1e12 {
		return 0
	}
	return int64(f * 1000)
}

// clockMs is a TRX duration, hh:mm:ss.fffffff, in milliseconds, 0 when it does not read as one.
func clockMs(v string) int64 {
	h, rest, ok1 := strings.Cut(v, ":")
	m, s, ok2 := strings.Cut(rest, ":")
	hours, err1 := strconv.Atoi(h)
	mins, err2 := strconv.Atoi(m)
	if !ok1 || !ok2 || err1 != nil || err2 != nil || hours < 0 || mins < 0 {
		return 0
	}
	return int64(hours)*3_600_000 + int64(mins)*60_000 + seconds(s)
}

// eachElement streams the XML of r. Its root element must be one of roots. Each element named
// a key of fns, at any depth, goes to that function, which decodes it whole, so it is not walked
// into.
func eachElement(r io.Reader, roots []string, fns map[string]func(*xml.Decoder, *xml.StartElement) error) error {
	d := xml.NewDecoder(r)
	// shortcut: any declared encoding is read as UTF-8, so a UTF-16 file fails to parse; decode
	// UTF-16 when a test runner that writes it shows up (TD-158)
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	root := true
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			if root {
				return errors.New("the file holds no XML element")
			}
			return nil
		}
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if root {
			root = false
			if !slices.ContainsFunc(roots, func(r string) bool { return strings.EqualFold(r, se.Name.Local) }) {
				return fmt.Errorf("the root element is <%s>, not <%s>", se.Name.Local, strings.Join(roots, "> or <"))
			}
		}
		if fn := fns[se.Name.Local]; fn != nil {
			if err := fn(d, &se); err != nil {
				return err
			}
		}
	}
}

// coverage is the counts of one or more coverage reports.
type coverage struct {
	format                                                   string
	linesCovered, linesTotal, branchesCovered, branchesTotal int64
}

// parseCoverageFile reads a Cobertura or JaCoCo XML report: the counts on Cobertura's root
// element, or JaCoCo's report-level LINE and BRANCH counters.
func parseCoverageFile(path string) (coverage, error) {
	f, err := os.Open(path)
	if err != nil {
		return coverage{}, err
	}
	defer f.Close()
	d := xml.NewDecoder(f)
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil } // as in eachElement (TD-158)
	var c coverage
	depth := 0
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return c, errors.New("the file holds no Cobertura or JaCoCo report")
		}
		if err != nil {
			return c, err
		}
		switch e := tok.(type) {
		case xml.StartElement:
			depth++
			attr := func(name string) (int64, bool) {
				for _, a := range e.Attr {
					if a.Name.Local == name {
						n, err := strconv.ParseInt(strings.TrimSpace(a.Value), 10, 64)
						return n, err == nil && n >= 0
					}
				}
				return 0, false
			}
			switch {
			case depth == 1 && e.Name.Local == "coverage":
				c.format = "Cobertura"
				var ok [4]bool
				c.linesCovered, ok[0] = attr("lines-covered")
				c.linesTotal, ok[1] = attr("lines-valid")
				c.branchesCovered, ok[2] = attr("branches-covered")
				c.branchesTotal, ok[3] = attr("branches-valid")
				if !ok[0] || !ok[1] {
					return c, errors.New("the Cobertura report has no lines-covered and lines-valid counts")
				}
				return c, nil
			case depth == 1 && e.Name.Local == "report":
				c.format = "JaCoCo"
			case depth == 1:
				return c, fmt.Errorf("the root element is <%s>, not a Cobertura <coverage> or a JaCoCo <report>", e.Name.Local)
			case depth == 2 && e.Name.Local == "counter":
				var typ string
				for _, a := range e.Attr {
					if a.Name.Local == "type" {
						typ = a.Value
					}
				}
				missed, _ := attr("missed")
				covered, _ := attr("covered")
				switch typ {
				case "LINE":
					c.linesCovered, c.linesTotal = covered, covered+missed
				case "BRANCH":
					c.branchesCovered, c.branchesTotal = covered, covered+missed
				}
			}
		case xml.EndElement:
			if depth--; depth == 0 {
				return c, nil
			}
		}
	}
}
