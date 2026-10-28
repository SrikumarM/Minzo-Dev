// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/batikair/pipelines/internal/protocol"
)

// testResults asks to publish result files of one format for the current job (batch T2-5).
// MavenBuild, GradleBuild, DotNetCli and TestPlatformRun publish through it as
// TestResultsPublish@1 does.
type testResults struct {
	Format   string   // JUnit, NUnit, VSTest (trx), XUnit or CTest
	Files    []string // absolute paths
	RunTitle string
	Merge    bool // one test run for every file, not one per file
	// Platform and Configuration tag each test run; Attach also publishes the files as an
	// artifact of the run. Callers other than TestResultsPublish@1 and TestPlatformRun@1 leave them.
	Platform, Configuration string
	Attach                  bool
}

// mergeAbove is the file count past which the files are one test run whatever Merge says.
const mergeAbove = 100

// publishTestResults publishes r. A file that does not parse is a warning and is left out; the
// error is a failure to publish.
func (s *stepRun) publishTestResults(ctx context.Context, r testResults) error {
	_, err := s.publishTests(ctx, r)
	return err
}

// publishTests is publishTestResults, returning the totals of every file it read, also when
// publishing failed, so a caller can still fail on failed tests.
func (s *stepRun) publishTests(ctx context.Context, r testResults) (testTally, error) {
	var all testTally
	format, err := testFormat(r.Format)
	if err != nil {
		return all, err
	}
	type file struct {
		path string
		t    testTally
	}
	var read []file
	for _, p := range r.Files {
		t, err := parseTestFile(p, format)
		if err != nil {
			s.warn(fmt.Sprintf("the test result file %s was left out: it does not read as %s: %v", p, format, err))
			continue
		}
		read = append(read, file{p, t})
		all.merge(t)
	}
	if len(read) == 0 {
		return all, nil
	}
	artifact := ""
	if r.Attach {
		paths := make([]string, len(read))
		for i, f := range read {
			paths[i] = f.path
		}
		artifact = fmt.Sprintf("TestResults_%d_%d_%s", s.j.msg.DispatchID, s.step.Seq, reportKey()[:8])
		if err := s.publishFiles(ctx, paths, artifact); err != nil {
			s.warn("the test result files were not attached: " + err.Error())
			artifact = ""
		}
	}
	runs := []file{{t: all}}
	if !r.Merge && len(read) <= mergeAbove {
		runs = read
	}
	for i, f := range runs {
		title := r.RunTitle
		switch {
		case title == "" && f.path != "":
			title = filepath.Base(f.path)
		case title == "":
			title = format + " test results"
		case len(runs) > 1:
			title += "_" + strconv.Itoa(i+1)
		}
		run := &protocol.TestRun{Title: s.m.Mask(cutText(title, protocol.MaxTestName)), Format: format,
			Platform: s.m.Mask(cutText(r.Platform, protocol.MaxTestName)), Configuration: s.m.Mask(cutText(r.Configuration, protocol.MaxTestName)),
			Passed: f.t.passed, Failed: f.t.failed, Skipped: f.t.skipped, DurationMs: f.t.durationMs, Artifact: artifact}
		for _, x := range f.t.failures {
			run.Failures = append(run.Failures, protocol.TestFailure{Name: s.m.Mask(x.Name), Class: s.m.Mask(x.Class),
				Message: s.m.Mask(x.Message), Stack: s.m.Mask(x.Stack), DurationMs: x.DurationMs})
		}
		if err := s.postTestReport(ctx, protocol.TestReport{Run: run}); err != nil {
			return all, err
		}
		s.log(fmt.Sprintf("Published the test run %s: %d passed, %d failed, %d skipped", run.Title, run.Passed, run.Failed, run.Skipped))
	}
	return all, nil
}

// postTestReport sends r under a new key, tried again as an artifact call is (R48). Failed cases
// are dropped from the end until the body fits one report post; the counts keep them.
func (s *stepRun) postTestReport(ctx context.Context, r protocol.TestReport) error {
	r.Key, r.StepSeq = reportKey(), s.step.Seq
	for r.Run != nil && len(r.Run.Failures) > 0 && reportEncodedLen(r) > reportBodyMax {
		r.Run.Failures = r.Run.Failures[:len(r.Run.Failures)-1]
	}
	return s.try(ctx, "Publishing the test results", func(ctx context.Context) error {
		return s.j.cfg.Client.TestResults(ctx, s.j.msg.DispatchID, s.jobToken, r)
	})
}

// reportKey is a new random key of a test report, 26 characters of A-Z and 2-7.
func reportKey() string { return rand.Text() }

// publishFiles publishes copies of files, numbered so two of one name stay apart, as the
// artifact name.
func (s *stepRun) publishFiles(ctx context.Context, files []string, name string) error {
	dir, err := os.MkdirTemp(s.temp, "publish-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for i, p := range files {
		fi, err := os.Stat(p)
		if err != nil {
			return err
		}
		if err := copyFile(ctx, p, filepath.Join(dir, strconv.Itoa(i+1)+"_"+filepath.Base(p)), fi, false); err != nil {
			return err
		}
	}
	_, err = s.publishArtifact(ctx, dir, name, nil, 0)
	return err
}
