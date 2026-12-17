// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/minzo/internal/protocol"
)

func init() { taskRunners["TestPlatformRun@1"] = runTestPlatformRun }

// testPlatformRunner is the test platform's console runner.
const testPlatformRunner = "vstest.console.exe"

// runTestPlatformRun runs the test assemblies testAssemblyVer2 matches with the test platform's
// console runner, reruns failed tests when asked, and publishes each attempt's TRX file as a test
// run (docs/tasks/TestPlatformRun.md).
func runTestPlatformRun(ctx context.Context, s *stepRun) (string, error) {
	runner, err := s.testPlatform(ctx)
	if err != nil {
		return "", err
	}
	s.log("Test platform runner: " + runner)
	search := s.underWorkDir(inputOr(s, "searchFolder", "$(System.DefaultWorkingDirectory)"))
	files, err := globFind(search, inputOr(s, "testAssemblyVer2", "**\\bin\\**\\*test.dll\n**\\bin\\**\\*tests.dll"), false, true)
	if err != nil {
		return "", err
	}
	distributed := s.shareAssemblies(&files)
	minTests, err := wholeInput(s, "minimumExpectedTests", 1)
	if err != nil {
		return "", err
	}
	if !boolInput(s, "failOnMinTestsNotRun", false) {
		minTests = 0
	}
	if len(files) == 0 {
		if minTests > 0 {
			return "", fmt.Errorf("no test assembly under %s matches testAssemblyVer2, and failOnMinTestsNotRun is set", search)
		}
		s.warn("no test assembly under " + search + " matches testAssemblyVer2 for this agent, so no test ran")
		return protocol.Succeeded, nil
	}
	results := inputOr(s, "resultsFolder", "$(Agent.TempDirectory)/TestResults")
	if !filepath.IsAbs(results) {
		results = filepath.Join(s.temp, results)
	}
	if err := cleanFolder(s, results); err != nil {
		return "", err
	}
	if boolInput(s, "runOnlyImpactedTests", false) {
		s.log("runOnlyImpactedTests: every selected test runs, because the platform keeps no test-to-code mappings yet")
	}
	if boolInput(s, "uiTests", false) {
		s.log("uiTests: UI tests need an agent that runs interactively with auto-logon; this task does not set that up")
	}
	args, err := testPlatformArgs(s, results, distributed)
	if err != nil {
		return "", err
	}
	rerun := boolInput(s, "rerunFailedTests", false)
	maxAttempts, err := wholeInput(s, "rerunMaxAttempts", 3)
	if err != nil {
		return "", err
	}
	filter := s.inputs["testFiltercriteria"]
	var trx [][]string // the TRX files of each attempt
	var first testTally
	failed := 0 // how many tests the attempt runs again
	for attempt := 1; ; attempt++ {
		argv := append(append([]string{runner}, files...), args.before...)
		if filter != "" {
			argv = append(argv, "/TestCaseFilter:"+filter)
		}
		before, _ := filepath.Glob(filepath.Join(results, "*.trx"))
		r, err := s.exec(append(argv, args.after...), s.workDir, s.env)
		if err != nil {
			return "", err
		}
		if r.err != nil {
			return "", r.err
		}
		if r.stopped {
			return protocol.Failed, nil // the executor ended the attempt and gives the result
		}
		after, _ := filepath.Glob(filepath.Join(results, "*.trx"))
		got := slices.DeleteFunc(after, func(p string) bool { return slices.Contains(before, p) })
		var t testTally
		for _, p := range got {
			if pt, err := parseTestFile(p, "TRX"); err == nil {
				t.merge(pt)
			}
		}
		trx = append(trx, got)
		if attempt == 1 {
			first = t
		}
		if r.exitCode == 0 {
			// The runner only warns when no test has a name it was given.
			if t.passed < failed {
				return s.finishTestPlatform(ctx, trx, first, minTests,
					fmt.Errorf("only %d of the %d failed tests ran again", t.passed, failed))
			}
			break
		}
		if t.failed == 0 {
			return s.finishTestPlatform(ctx, trx, first, minTests,
				fmt.Errorf("the test platform runner exited with code %d", r.exitCode))
		}
		why := rerunBlocked(s, t, attempt, maxAttempts)
		if !rerun || why != "" {
			if rerun {
				s.log("The failed tests are not run again: " + why)
			}
			return s.finishTestPlatform(ctx, trx, first, minTests, fmt.Errorf("%d tests failed", t.failed))
		}
		names := make([]string, len(t.failures))
		for i, f := range t.failures {
			names[i] = strings.ReplaceAll(f.Name, ",", `\,`) // a bare comma starts the next name
		}
		failed = len(names)
		// /Tests and /TestCaseFilter cannot be combined.
		// shortcut: /Tests matches every test whose name contains a value, so a rerun can run a
		// passed test whose name holds a failed one's; rerun by fully qualified name through a
		// generated filter when that shows up (TD-162)
		filter = ""
		args.before = append(slices.DeleteFunc(args.before, func(a string) bool { return strings.HasPrefix(a, "/Tests:") }),
			"/Tests:"+strings.Join(names, ","))
		s.log(fmt.Sprintf("Running %d failed tests again, attempt %d of %d", len(names), attempt+1, maxAttempts))
	}
	return s.finishTestPlatform(ctx, trx, first, minTests, nil)
}

// finishTestPlatform publishes the TRX files of each attempt as one test run, then fails the step
// with failure, or when fewer than minTests tests passed or failed in the first attempt.
func (s *stepRun) finishTestPlatform(ctx context.Context, trx [][]string, first testTally, minTests int, failure error) (string, error) {
	if boolInput(s, "donotPublishTestResults", false) {
		s.log("donotPublishTestResults is set, so the results are not published")
	} else {
		for i, files := range trx {
			title := s.inputs["testRunTitle"]
			if i > 0 {
				title = strings.TrimSpace(fmt.Sprintf("%s (attempt %d)", title, i+1))
			}
			err := s.publishTestResults(ctx, testResults{Format: "TRX", Files: files, RunTitle: title, Merge: true,
				Platform: s.inputs["platform"], Configuration: s.inputs["configuration"], Attach: boolInput(s, "publishRunAttachments", true)})
			if err != nil {
				s.warn("the test results were not published: " + err.Error())
			}
		}
	}
	if ran := first.passed + first.failed; ran < minTests {
		failure = errors.Join(failure, fmt.Errorf("%d tests ran, fewer than minimumExpectedTests (%d)", ran, minTests))
	}
	if failure != nil {
		s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: failure.Error()})
		return protocol.Failed, nil
	}
	return protocol.Succeeded, nil
}

// rerunBlocked says why the failures of attempt t are not run again, or "". The rerunType threshold is
// for the first attempt: a later one runs only the tests that failed.
func rerunBlocked(s *stepRun, t testTally, attempt, maxAttempts int) string {
	if attempt >= maxAttempts {
		return fmt.Sprintf("rerunMaxAttempts (%d) is reached", maxAttempts)
	}
	if t.failed > len(t.failures) {
		return fmt.Sprintf("%d tests failed, more than the %d whose names are kept", t.failed, len(t.failures))
	}
	if attempt > 1 {
		return ""
	}
	if strings.EqualFold(s.inputs["rerunType"], "basedOnTestFailureCount") {
		limit, err := strconv.Atoi(inputOr(s, "rerunFailedTestCasesMaxLimit", "5"))
		if err == nil && t.failed > limit {
			return fmt.Sprintf("%d tests failed, more than rerunFailedTestCasesMaxLimit (%d)", t.failed, limit)
		}
		return ""
	}
	limit, err := strconv.ParseFloat(inputOr(s, "rerunFailedThreshold", "30"), 64)
	if all := t.passed + t.failed; err == nil && all > 0 && 100*float64(t.failed)/float64(all) > limit {
		return fmt.Sprintf("%d of %d tests failed, more than rerunFailedThreshold (%g%%)", t.failed, all, limit)
	}
	return ""
}

// platformArgs are the runner's options: before goes after the assemblies, after (the run
// settings parameters behind --) ends the command line.
type platformArgs struct{ before, after []string }

func testPlatformArgs(s *stepRun, results string, distributed bool) (platformArgs, error) {
	a := platformArgs{before: []string{"/logger:trx", "/ResultsDirectory:" + results}}
	if f := s.inputs["runSettingsFile"]; f != "" {
		a.before = append(a.before, "/Settings:"+s.underWorkDir(f))
	}
	if p := s.inputs["pathtoCustomTestAdapters"]; p != "" {
		a.before = append(a.before, "/TestAdapterPath:"+s.underWorkDir(p))
	}
	for _, o := range [][2]string{{"runInParallel", "/Parallel"}, {"runTestsInIsolation", "/InIsolation"}, {"codeCoverageEnabled", "/EnableCodeCoverage"}} {
		if boolInput(s, o[0], false) {
			a.before = append(a.before, o[1])
		}
	}
	if boolInput(s, "diagnosticsEnabled", false) {
		switch strings.ToLower(inputOr(s, "collectDumpOn", "onAbortOnly")) {
		case "always":
			a.before = append(a.before, "/Blame:CollectDump;DumpType=mini;CollectAlways=true")
		case "never":
			a.before = append(a.before, "/Blame")
		default:
			a.before = append(a.before, "/Blame:CollectDump;DumpType=mini")
		}
	}
	if o := s.inputs["otherConsoleOptions"]; o != "" {
		if distributed {
			s.log("otherConsoleOptions is ignored when the tests are split across agents; use a settings file")
		} else {
			words, err := splitArgs(o)
			if err != nil {
				return a, fmt.Errorf("the input otherConsoleOptions: %w", err)
			}
			a.before = append(a.before, words...)
		}
	}
	if o := s.inputs["overrideTestrunParameters"]; o != "" {
		words, err := splitArgs(o)
		if err != nil || len(words)%2 != 0 {
			return a, errors.New("the input overrideTestrunParameters must be pairs of -name value")
		}
		a.after = []string{"--"}
		for i := 0; i < len(words); i += 2 {
			name, ok := strings.CutPrefix(words[i], "-")
			if !ok || name == "" {
				return a, errors.New("the input overrideTestrunParameters must be pairs of -name value")
			}
			a.after = append(a.after, fmt.Sprintf(`TestRunParameters.Parameter(name="%s", value="%s")`, name, words[i+1]))
		}
	}
	return a, nil
}

// shareAssemblies keeps, in a job copied to more than one agent, the assemblies of this copy:
// every System.TotalJobsInPhase-th one from its position. It reports whether it split them.
// shortcut: assemblies are split by position whatever distributionBatchType says, and a matrix
// leg cannot be told from a parallel slot, so a matrix job sets dontDistribute; split by test
// case and by past duration when large suites need even batches (TD-160)
func (s *stepRun) shareAssemblies(files *[]string) bool {
	total, _ := s.j.vars.get("System.TotalJobsInPhase")
	pos, _ := s.j.vars.get("System.JobPositionInPhase")
	n, err1 := strconv.Atoi(total)
	p, err2 := strconv.Atoi(pos)
	if err1 != nil || err2 != nil || n < 2 || p < 1 || p > n || boolInput(s, "dontDistribute", false) {
		return false
	}
	var mine []string
	for i, f := range *files {
		if i%n == p-1 {
			mine = append(mine, f)
		}
	}
	s.log(fmt.Sprintf("This agent runs %d of the %d test assemblies, as copy %d of %d", len(mine), len(*files), p, n))
	*files = mine
	return true
}

// testPlatform finds the console runner: testPlatformLocation, else the copy InstallTestPlatform@1
// installed earlier in the job, else a Visual Studio install that vswhere.exe finds.
func (s *stepRun) testPlatform(ctx context.Context) (string, error) {
	if strings.EqualFold(inputOr(s, "testPlatformLocationMethod", "version"), "location") {
		p, err := inputPath(s, "testPlatformLocation")
		if err != nil {
			return "", err
		}
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			p = filepath.Join(p, testPlatformRunner)
		}
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("the test platform runner at testPlatformLocation cannot be read: %w", err)
		}
		return p, nil
	}
	version := inputOr(s, "testPlatformVersion", "latest")
	tools := strings.EqualFold(version, "toolsInstaller")
	if loc, _ := s.j.vars.get("TestPlatform.Location"); loc != "" && (tools || strings.EqualFold(version, "latest")) {
		if p := filepath.Join(loc, testPlatformRunner); fileExists(p) {
			return p, nil
		}
	}
	if tools {
		return "", errors.New("testPlatformVersion is toolsInstaller, but no InstallTestPlatform@1 step earlier in the job installed the test platform")
	}
	if p := vsTestPlatform(ctx, version); p != "" {
		return p, nil
	}
	return "", fmt.Errorf("no test platform %s found: run InstallTestPlatform@1 earlier in the job, install Visual Studio with its testing tools, or set testPlatformLocationMethod: location and testPlatformLocation", version)
}

// vsTestPlatform asks vswhere.exe for the newest Visual Studio of version (latest, or a major
// such as 17.0) that has the testing tools, and returns its console runner, or "".
func vsTestPlatform(ctx context.Context, version string) string {
	vswhere := filepath.Join(os.Getenv("ProgramFiles(x86)"), "Microsoft Visual Studio", "Installer", "vswhere.exe")
	args := []string{"-latest", "-products", "*", "-requires", "Microsoft.VisualStudio.PackageGroup.TestTools.Core", "-property", "installationPath"}
	if !strings.EqualFold(version, "latest") {
		major, err := strconv.Atoi(strings.Split(version, ".")[0])
		if err != nil {
			return ""
		}
		args = append(args, "-version", fmt.Sprintf("[%d.0,%d.0)", major, major+1))
	}
	out, err := exec.CommandContext(ctx, vswhere, args...).Output()
	if err != nil {
		return ""
	}
	for install := range strings.Lines(string(out)) {
		install = strings.TrimSpace(install)
		for _, rel := range []string{"Common7/IDE/Extensions/TestPlatform", "Common7/IDE/CommonExtensions/Microsoft/TestWindow"} {
			if p := filepath.Join(install, filepath.FromSlash(rel), testPlatformRunner); install != "" && fileExists(p) {
				return p
			}
		}
	}
	return ""
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}
