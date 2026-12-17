// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"minzo.dev/minzo/internal/protocol"
)

// The fake agent API keeps the test reports it was sent per fakeReports, outside the struct the
// frozen harness declares.
var (
	testReportsMu sync.Mutex
	testReportsOf = map[*fakeReports][]protocol.TestReport{}
)

func (f *fakeReports) TestResults(_ context.Context, _ int64, _ string, r protocol.TestReport) error {
	return f.call("tests", r, func() {
		testReportsMu.Lock()
		defer testReportsMu.Unlock()
		testReportsOf[f] = append(testReportsOf[f], r)
	})
}

func (f *fakeReports) testReports() []protocol.TestReport {
	testReportsMu.Lock()
	defer testReportsMu.Unlock()
	return testReportsOf[f]
}

const junitSample = `<?xml version="1.0" encoding="UTF-8"?>
<testsuites>
  <testsuite name="calc.CalcTest" tests="4" failures="1" errors="1" skipped="1" time="0.35">
    <testcase name="adds" classname="calc.CalcTest" time="0.1"/>
    <testcase name="divides" classname="calc.CalcTest" time="0.2">
      <failure message="expected 2 but was 3" type="AssertionError">java.lang.AssertionError: expected 2 but was 3
	at calc.CalcTest.divides(CalcTest.java:12)</failure>
    </testcase>
    <testcase name="overflows" classname="calc.CalcTest" time="0.05"><error type="java.lang.ArithmeticException">java.lang.ArithmeticException: overflow
	at calc.Calc.add(Calc.java:5)</error></testcase>
    <testcase name="later" classname="calc.CalcTest"><skipped/></testcase>
  </testsuite>
</testsuites>`

const nunit3Sample = `<?xml version="1.0" encoding="utf-8" standalone="no"?>
<test-run id="2" testcasecount="3" result="Failed" total="3" passed="1" failed="1" skipped="1">
  <test-suite type="Assembly" name="Calc.Tests.dll">
    <test-suite type="TestFixture" name="CalcTests" fullname="Calc.Tests.CalcTests" classname="Calc.Tests.CalcTests">
      <test-case id="1" name="Adds" fullname="Calc.Tests.CalcTests.Adds" classname="Calc.Tests.CalcTests" result="Passed" duration="0.012"/>
      <test-case id="2" name="Divides" fullname="Calc.Tests.CalcTests.Divides" classname="Calc.Tests.CalcTests" result="Failed" duration="0.020">
        <failure><message><![CDATA[Expected: 2 But was: 3]]></message><stack-trace><![CDATA[at Calc.Tests.CalcTests.Divides() in CalcTests.cs:line 14]]></stack-trace></failure>
      </test-case>
      <test-case id="3" name="Later" classname="Calc.Tests.CalcTests" result="Skipped" label="Ignored" duration="0"><reason><message>later</message></reason></test-case>
    </test-suite>
  </test-suite>
</test-run>`

const nunit2Sample = `<?xml version="1.0" encoding="utf-8"?>
<test-results name="Calc.Tests.dll" total="2" errors="0" failures="1" not-run="1">
  <test-suite type="Assembly" name="Calc.Tests.dll" executed="True" result="Failure">
    <results>
      <test-case name="Calc.Tests.CalcTests.Adds" executed="True" result="Success" success="True" time="0.010" asserts="1"/>
      <test-case name="Calc.Tests.CalcTests.Divides" executed="True" result="Failure" success="False" time="0.020"><failure><message><![CDATA[Expected 2]]></message><stack-trace><![CDATA[at Divides()]]></stack-trace></failure></test-case>
      <test-case name="Calc.Tests.CalcTests.Later" executed="False" result="Ignored"><reason><message>later</message></reason></test-case>
    </results>
  </test-suite>
</test-results>`

const trxSample = `<?xml version="1.0" encoding="utf-8"?>
<TestRun id="1" name="run" xmlns="http://microsoft.com/schemas/VisualStudio/TeamTest/2010">
  <Results>
    <UnitTestResult executionId="e1" testId="t1" testName="Adds" computerName="b" duration="00:00:00.0120000" outcome="Passed"/>
    <UnitTestResult executionId="e2" testId="t2" testName="Divides" duration="00:00:01.5000000" outcome="Failed">
      <Output><ErrorInfo><Message>Assert.AreEqual failed. Expected:&lt;2&gt;. Actual:&lt;3&gt;.</Message><StackTrace>   at Calc.Tests.CalcTests.Divides() in CalcTests.cs:line 14</StackTrace></ErrorInfo></Output>
    </UnitTestResult>
    <UnitTestResult executionId="e3" testId="t3" testName="Later" outcome="NotExecuted"/>
  </Results>
  <TestDefinitions>
    <UnitTest name="Adds" id="t1"><TestMethod codeBase="c" className="Calc.Tests.CalcTests" name="Adds"/></UnitTest>
    <UnitTest name="Divides" id="t2"><TestMethod codeBase="c" className="Calc.Tests.CalcTests" name="Divides"/></UnitTest>
  </TestDefinitions>
</TestRun>`

const xunitSample = `<?xml version="1.0" encoding="utf-8"?>
<assemblies>
  <assembly name="Calc.Tests.dll" total="3" passed="1" failed="1" skipped="1">
    <collection name="Test collection" total="3">
      <test name="Calc.Tests.CalcTests.Adds" type="Calc.Tests.CalcTests" method="Adds" time="0.0100000" result="Pass"/>
      <test name="Calc.Tests.CalcTests.Divides" type="Calc.Tests.CalcTests" method="Divides" time="0.0200000" result="Fail"><failure exception-type="Xunit.Sdk.EqualException"><message><![CDATA[Assert.Equal() Failure]]></message><stack-trace><![CDATA[at Divides()]]></stack-trace></failure></test>
      <test name="Calc.Tests.CalcTests.Later" type="Calc.Tests.CalcTests" method="Later" time="0" result="Skip"><reason><![CDATA[later]]></reason></test>
    </collection>
  </assembly>
</assemblies>`

const ctestSample = `<?xml version="1.0" encoding="UTF-8"?>
<Site BuildName="Linux" Name="b">
  <Testing>
    <TestList><Test>./tests/adds</Test><Test>./tests/divides</Test><Test>./tests/later</Test></TestList>
    <Test Status="passed"><Name>adds</Name><Path>./tests</Path><Results><NamedMeasurement type="numeric/double" name="Execution Time"><Value>0.01</Value></NamedMeasurement></Results></Test>
    <Test Status="failed"><Name>divides</Name><Path>./tests</Path><Results><NamedMeasurement type="numeric/double" name="Execution Time"><Value>0.02</Value></NamedMeasurement><NamedMeasurement type="text/string" name="Completion Status"><Value>Failed</Value></NamedMeasurement><Measurement><Value>expected 2, got 3</Value></Measurement></Results></Test>
    <Test Status="notrun"><Name>later</Name><Path>./tests</Path><Results/></Test>
  </Testing>
</Site>`

const coberturaSample = `<?xml version="1.0"?>
<!DOCTYPE coverage SYSTEM "http://cobertura.sourceforge.net/xml/coverage-04.dtd">
<coverage line-rate="0.8" branch-rate="0.5" lines-covered="80" lines-valid="100" branches-covered="5" branches-valid="10" version="1.9" timestamp="1"><sources><source>/src</source></sources><packages/></coverage>`

const jacocoSample = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><!DOCTYPE report PUBLIC "-//JACOCO//DTD Report 1.1//EN" "report.dtd"><report name="orders"><sessioninfo id="s" start="1" dump="2"/><package name="com/x"><class name="com/x/A"><counter type="LINE" missed="99" covered="1"/></class><counter type="LINE" missed="99" covered="1"/></package><counter type="INSTRUCTION" missed="10" covered="90"/><counter type="BRANCH" missed="2" covered="6"/><counter type="LINE" missed="3" covered="27"/></report>`

func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestParseTestFiles reads a small real sample of each format: one passed, one failed and one
// skipped case, with the failed case's message, stack and class.
func TestParseTestFiles(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		format, body                string
		failed, skipped             int
		name, class, message, stack string
		ms                          int64
	}{
		{"JUnit", junitSample, 2, 1, "divides", "calc.CalcTest", "expected 2 but was 3", "at calc.CalcTest.divides", 350},
		{"NUnit", nunit3Sample, 1, 1, "Divides", "Calc.Tests.CalcTests", "Expected: 2 But was: 3", "CalcTests.cs:line 14", 32},
		{"NUnit", nunit2Sample, 1, 1, "Calc.Tests.CalcTests.Divides", "", "Expected 2", "at Divides()", 30},
		{"TRX", trxSample, 1, 1, "Divides", "Calc.Tests.CalcTests", "Expected:<2>. Actual:<3>.", "CalcTests.cs:line 14", 1512},
		{"XUnit", xunitSample, 1, 1, "Calc.Tests.CalcTests.Divides", "Calc.Tests.CalcTests", "Assert.Equal() Failure", "at Divides()", 30},
		{"CTest", ctestSample, 1, 1, "divides", "./tests", "Failed", "expected 2, got 3", 30},
	} {
		got, err := parseTestFile(writeFile(t, dir, c.format+".xml", c.body), c.format)
		if err != nil {
			t.Fatalf("%s: %v", c.format, err)
		}
		if got.passed != 1 || got.failed != c.failed || got.skipped != c.skipped || got.durationMs != c.ms || len(got.failures) != c.failed {
			t.Fatalf("%s: %+v", c.format, got)
		}
		f := got.failures[0]
		if f.Name != c.name || f.Class != c.class || !strings.Contains(f.Message, c.message) || !strings.Contains(f.Stack, c.stack) {
			t.Errorf("%s: failure %+v", c.format, f)
		}
	}
	// JUnit: an error without a message attribute takes the first line of its text.
	got, _ := parseTestFile(filepath.Join(dir, "JUnit.xml"), "JUnit")
	if got.failures[1].Message != "java.lang.ArithmeticException: overflow" {
		t.Errorf("error message %q", got.failures[1].Message)
	}
	// The wrong format, or a file that is not XML, is an error.
	if _, err := parseTestFile(filepath.Join(dir, "TRX.xml"), "JUnit"); err == nil || !strings.Contains(err.Error(), "<TestRun>") {
		t.Errorf("TRX read as JUnit: %v", err)
	}
	if _, err := parseTestFile(writeFile(t, dir, "bad.xml", "<testsuite><testcase"), "JUnit"); err == nil {
		t.Error("a cut file parsed")
	}
	if _, err := testFormat("vstest"); err != nil {
		t.Error(err)
	}
}

// TestParseTestFileCaps keeps the first protocol.MaxTestFailures failed cases, counts the rest, and
// cuts long texts at a character boundary.
func TestParseTestFileCaps(t *testing.T) {
	var b strings.Builder
	b.WriteString("<testsuite>")
	long := strings.Repeat("é", protocol.MaxTestMessage)
	for range protocol.MaxTestFailures + 5 {
		b.WriteString(`<testcase name="x"><failure message="` + long + `">s</failure></testcase>`)
	}
	b.WriteString("</testsuite>")
	got, err := parseTestFile(writeFile(t, t.TempDir(), "big.xml", b.String()), "JUnit")
	if err != nil {
		t.Fatal(err)
	}
	if got.failed != protocol.MaxTestFailures+5 || len(got.failures) != protocol.MaxTestFailures {
		t.Fatalf("failed %d, kept %d", got.failed, len(got.failures))
	}
	if m := got.failures[0].Message; len(m) > protocol.MaxTestMessage || !strings.HasSuffix(m, "é") {
		t.Fatalf("message of %d bytes", len(m))
	}
}

func TestParseCoverageFiles(t *testing.T) {
	dir := t.TempDir()
	c, err := parseCoverageFile(writeFile(t, dir, "coverage.cobertura.xml", coberturaSample))
	if err != nil || c != (coverage{"Cobertura", 80, 100, 5, 10}) {
		t.Fatalf("cobertura %+v %v", c, err)
	}
	c, err = parseCoverageFile(writeFile(t, dir, "jacoco.xml", jacocoSample))
	if err != nil || c != (coverage{"JaCoCo", 27, 30, 6, 8}) {
		t.Fatalf("jacoco %+v %v", c, err)
	}
	if _, err := parseCoverageFile(writeFile(t, dir, "junit.xml", junitSample)); err == nil {
		t.Error("a JUnit file read as coverage")
	}
}

func testResultsStep(inputs map[string]string) map[string]any {
	return fakeStep(inputs, "task", map[string]string{"name": "TestResultsPublish", "version": "1.0.0"}, "displayName", "tests")
}

// TestTestResultsPublish publishes one test run per file, then merged, attaches the files, fails on
// failed tests only when asked, and warns or fails on a missing file.
func TestTestResultsPublish(t *testing.T) {
	work := t.TempDir()
	dir := filepath.Join(work, "results")
	writeFile(t, dir, "a/TEST-calc.xml", junitSample)
	writeFile(t, dir, "b/TEST-other.xml", strings.ReplaceAll(junitSample, "calc.", "other."))
	writeFile(t, dir, "b/TEST-broken.xml", "not xml")

	f := newArtifactReports(t)
	runInWork(t, f, work, fakeMessage(testResultsStep(map[string]string{"searchFolder": dir, "buildConfiguration": "Release"})))
	wantResults(t, f, protocol.Succeeded)
	reps := f.testReports()
	if len(reps) != 2 || reps[0].StepSeq != 1 || reps[0].Key == reps[1].Key || reps[0].Run.Title != "TEST-calc.xml" {
		t.Fatalf("reports %+v", reps)
	}
	r := reps[0].Run
	if r.Format != "JUnit" || r.Passed != 1 || r.Failed != 2 || r.Skipped != 1 || r.Configuration != "Release" || len(r.Failures) != 2 || r.Artifact == "" {
		t.Fatalf("run %+v", r)
	}
	if a, by, _ := f.committed(t, r.Artifact); by != 7 || a.Size == 0 {
		t.Fatalf("attachment %+v by %d", a, by)
	}
	wantIssue(t, f, 1, "TEST-broken.xml was left out")

	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(testResultsStep(map[string]string{"searchFolder": dir, "mergeTestResults": "true",
		"testRunTitle": "unit", "failTaskOnFailedTests": "true", "publishRunAttachments": "false"})))
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "4 tests failed")
	if reps := f.testReports(); len(reps) != 1 || reps[0].Run.Title != "unit" || reps[0].Run.Passed != 2 || reps[0].Run.Artifact != "" {
		t.Fatalf("merged %+v", reps)
	}

	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(testResultsStep(map[string]string{"searchFolder": dir, "testResultsFiles": "**/none.xml"}),
		testResultsStep(map[string]string{"searchFolder": dir, "testResultsFiles": "**/none.xml", "failTaskOnMissingResultsFile": "true"})))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	wantIssue(t, f, 1, "nothing was published")
}

// TestTestResultsPublishFailure: a refused report is a warning, or a failure with
// failTaskOnFailureToPublishResults.
func TestTestResultsPublishFailure(t *testing.T) {
	work := t.TempDir()
	writeFile(t, work, "TEST-calc.xml", junitSample)
	in := map[string]string{"searchFolder": work, "publishRunAttachments": "false"}
	strict := map[string]string{"searchFolder": work, "publishRunAttachments": "false", "failTaskOnFailureToPublishResults": "true"}
	f := &fakeReports{answer: func(kind string, _ int) (error, bool) {
		if kind == "tests" {
			return statusErr(http.StatusRequestEntityTooLarge), false
		}
		return nil, true
	}}
	runInWork(t, f, work, fakeMessage(testResultsStep(in), testResultsStep(strict)))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	wantIssue(t, f, 1, "were not published")
}

// TestPostTestReportFits drops failed cases from the end until the body fits a report post.
func TestPostTestReportFits(t *testing.T) {
	work := t.TempDir()
	var b strings.Builder
	b.WriteString("<testsuite>")
	for range protocol.MaxTestFailures {
		// a quote takes two bytes in JSON, so 50 cut cases no longer fit one post
		b.WriteString(`<testcase name="x"><failure message="` + strings.Repeat("&quot;", protocol.MaxTestMessage) + `">` +
			strings.Repeat(`"`, protocol.MaxTestStack+100) + `</failure></testcase>`)
	}
	b.WriteString("</testsuite>")
	writeFile(t, work, "TEST-big.xml", b.String())
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(testResultsStep(map[string]string{"searchFolder": work, "publishRunAttachments": "false"})))
	wantResults(t, f, protocol.Succeeded)
	r := f.testReports()[0].Run
	if r.Failed != protocol.MaxTestFailures || len(r.Failures) == 0 || len(r.Failures) == protocol.MaxTestFailures || f.maxBody > reportBodyMax {
		t.Fatalf("failed %d, sent %d, body %d", r.Failed, len(r.Failures), f.maxBody)
	}
}

func coverageStep(inputs map[string]string) map[string]any {
	return fakeStep(inputs, "task", map[string]string{"name": "CoveragePublish", "version": "1.0.0"}, "displayName", "coverage")
}

func TestCoveragePublish(t *testing.T) {
	work := t.TempDir()
	writeFile(t, work, "a/coverage.cobertura.xml", coberturaSample)
	writeFile(t, work, "b/jacoco.xml", jacocoSample)
	writeFile(t, work, "c/broken.xml", "<coverage")
	f := newArtifactReports(t)
	runInWork(t, f, work, fakeMessage(coverageStep(map[string]string{"summaryFileLocation": filepath.Join(work, "**", "*.xml")})))
	wantResults(t, f, protocol.Succeeded)
	reps := f.testReports()
	if len(reps) != 1 || reps[0].Coverage == nil {
		t.Fatalf("reports %+v", reps)
	}
	c := *reps[0].Coverage
	if c.Format != "Cobertura + JaCoCo" || c.Files != 2 || c.LinesCovered != 107 || c.LinesTotal != 130 || c.BranchesCovered != 11 || c.BranchesTotal != 18 {
		t.Fatalf("summary %+v", c)
	}
	if a, by, _ := f.committed(t, c.Artifact); by != 7 || a.Size == 0 {
		t.Fatalf("report artifact %+v by %d", a, by)
	}
	wantIssue(t, f, 1, "broken.xml was left out")

	f = &fakeReports{}
	runInWork(t, f, work, fakeMessage(coverageStep(map[string]string{"summaryFileLocation": "none/*.xml"}),
		coverageStep(map[string]string{"summaryFileLocation": "none/*.xml", "failIfCoverageEmpty": "true"})))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	if len(f.testReports()) != 0 {
		t.Fatal("an empty summary was sent")
	}
}

func platformStep(inputs map[string]string, kv ...any) map[string]any {
	return fakeStep(inputs, append([]any{"task", map[string]string{"name": "TestPlatformRun", "version": "1.0.0"}, "displayName", "vstest"}, kv...)...)
}

// fakeRunner writes a shell script that stands in for the console runner: it records its
// arguments, writes the TRX file named by the attempt count into /ResultsDirectory and exits with
// the code that file's line of codes gives.
func fakeRunner(t *testing.T, dir string, trx []string, codes string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake runner is a shell script")
	}
	for i, body := range trx {
		writeFile(t, dir, "attempt"+string(rune('1'+i))+".trx", body)
	}
	return writeFile(t, dir, "vstest.console.exe", `#!/bin/sh
n=$(( $(cat "`+dir+`/count" 2>/dev/null || echo 0) + 1 ))
echo $n > "`+dir+`/count"
echo "$@" >> "`+dir+`/args"
for a in "$@"; do case "$a" in /ResultsDirectory:*) out="${a#/ResultsDirectory:}";; esac; done
cp "`+dir+`/attempt$n.trx" "$out/run$n.trx"
exit $(echo "`+codes+`" | cut -d' ' -f$n)
`)
}

func chmodX(t *testing.T, p string) {
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestTestPlatformRun runs the assemblies with the runner at testPlatformLocation, reruns the
// failed test once, and publishes each attempt as a test run.
func TestTestPlatformRun(t *testing.T) {
	work := t.TempDir()
	tools := t.TempDir()
	passed := strings.ReplaceAll(strings.ReplaceAll(trxSample, `outcome="Failed"`, `outcome="Passed"`), "Divides", "Divides")
	runner := fakeRunner(t, tools, []string{trxSample, passed}, "1 0")
	chmodX(t, runner)
	writeFile(t, work, "src/bin/Release/Calc.Tests.dll", "dll")
	writeFile(t, work, "src/obj/Calc.Tests.dll", "dll")
	f := newArtifactReports(t)
	runInWork(t, f, work, fakeMessage(platformStep(map[string]string{"testPlatformLocationMethod": "location", "testPlatformLocation": tools,
		"searchFolder": work, "testAssemblyVer2": "**/bin/**/*Tests.dll", "rerunFailedTests": "true", "rerunMaxAttempts": "2", "rerunFailedThreshold": "60",
		"testFiltercriteria": "Priority=1", "codeCoverageEnabled": "true", "testRunTitle": "unit", "overrideTestrunParameters": "-env qa",
		"failOnMinTestsNotRun": "true", "minimumExpectedTests": "2"})))
	wantResults(t, f, protocol.Succeeded)
	args, _ := os.ReadFile(filepath.Join(tools, "args"))
	lines := strings.Split(strings.TrimSpace(string(args)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "/TestCaseFilter:Priority=1") || !strings.Contains(lines[0], "/EnableCodeCoverage") ||
		strings.Contains(lines[0], filepath.Join("obj", "Calc")) || !strings.HasSuffix(lines[0], `-- TestRunParameters.Parameter(name="env", value="qa")`) ||
		!strings.Contains(lines[1], "/Tests:Divides") || strings.Contains(lines[1], "TestCaseFilter") {
		t.Fatalf("runner arguments %q", lines)
	}
	reps := f.testReports()
	if len(reps) != 2 || reps[0].Run.Title != "unit" || reps[0].Run.Failed != 1 || reps[1].Run.Title != "unit (attempt 2)" || reps[1].Run.Failed != 0 {
		t.Fatalf("reports %+v", reps)
	}
}

// TestTestPlatformRerun: the threshold judges the first attempt only, and a rerun that ran none of the
// failed tests does not pass the step.
func TestTestPlatformRerun(t *testing.T) {
	passed := strings.ReplaceAll(trxSample, `outcome="Failed"`, `outcome="Passed"`)
	none := `<?xml version="1.0"?><TestRun xmlns="http://microsoft.com/schemas/VisualStudio/TeamTest/2010"><Results></Results></TestRun>`
	for _, c := range []struct {
		name   string
		trx    []string
		codes  string
		result string
		runs   int
	}{
		{"passes at the third attempt", []string{trxSample, trxSample, passed}, "1 1 0", protocol.Succeeded, 3},
		{"no test ran again", []string{trxSample, none}, "1 0", protocol.Failed, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			work, tools := t.TempDir(), t.TempDir()
			chmodX(t, fakeRunner(t, tools, c.trx, c.codes))
			writeFile(t, work, "bin/A.Tests.dll", "dll")
			f := newArtifactReports(t)
			runInWork(t, f, work, fakeMessage(platformStep(map[string]string{"testPlatformLocationMethod": "location", "testPlatformLocation": tools,
				"searchFolder": work, "testAssemblyVer2": "**/*.Tests.dll", "publishRunAttachments": "false", "rerunFailedTests": "true", "rerunFailedThreshold": "60"})))
			wantResults(t, f, c.result)
			if args, _ := os.ReadFile(filepath.Join(tools, "args")); strings.Count(string(args), "\n") != c.runs {
				t.Fatalf("want %d runs:\n%s", c.runs, args)
			}
		})
	}
}

// TestTestPlatformRunFails: a test that still fails fails the step, and so do too few tests, and a
// missing runner names the ways to get one.
func TestTestPlatformRunFails(t *testing.T) {
	work := t.TempDir()
	tools := t.TempDir()
	chmodX(t, fakeRunner(t, tools, []string{trxSample}, "1"))
	writeFile(t, work, "bin/A.Tests.dll", "dll")
	f := &fakeReports{}
	in := map[string]string{"testPlatformLocationMethod": "location", "testPlatformLocation": filepath.Join(tools, "vstest.console.exe"),
		"searchFolder": work, "testAssemblyVer2": "**/*.Tests.dll", "publishRunAttachments": "false", "failOnMinTestsNotRun": "true",
		"minimumExpectedTests": "5"}
	runInWork(t, f, work, fakeMessage(platformStep(in), platformStep(map[string]string{"testPlatformVersion": "toolsInstaller"}, "condition", "always()")))
	wantResults(t, f, protocol.Failed, protocol.Failed)
	wantIssue(t, f, 1, "1 tests failed")
	wantIssue(t, f, 1, "fewer than minimumExpectedTests (5)")
	wantIssue(t, f, 2, "no InstallTestPlatform@1 step")
}

// TestShareAssemblies splits the assemblies across the copies of a parallel job.
func TestShareAssemblies(t *testing.T) {
	newFakeTask(t)
	work := t.TempDir()
	tools := t.TempDir()
	chmodX(t, fakeRunner(t, tools, []string{strings.ReplaceAll(trxSample, `outcome="Failed"`, `outcome="Passed"`)}, "0"))
	for _, n := range []string{"A", "B", "C"} {
		writeFile(t, work, "bin/"+n+".Tests.dll", "dll")
	}
	msg := fakeMessage(platformStep(map[string]string{"testPlatformLocationMethod": "location", "testPlatformLocation": tools,
		"searchFolder": work, "testAssemblyVer2": "**/*.Tests.dll", "publishRunAttachments": "false"}))
	vars := msg["variables"].(map[string]string)
	vars["System.JobPositionInPhase"], vars["System.TotalJobsInPhase"] = "2", "2"
	f := &fakeReports{}
	runInWork(t, f, work, msg)
	wantResults(t, f, protocol.Succeeded)
	args, _ := os.ReadFile(filepath.Join(tools, "args"))
	if !strings.Contains(string(args), "B.Tests.dll") || strings.Contains(string(args), "A.Tests.dll") || strings.Contains(string(args), "C.Tests.dll") {
		t.Fatalf("copy 2 of 2 ran %q", args)
	}
}
