// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// CodeQualityPrepare@1, CodeQualityAnalyze@1 and CodeQualityPublish@1 (docs/tasks/CodeQuality*.md,
// ADR 0028). Prepare checks the SonarQube server of a generic connection and keeps the settings
// for the later steps of the job (job.quality); the scanners read them from the
// SONARQUBE_SCANNER_PARAMS environment variable, the token too, so it never reaches a command
// line. Publish reads the report-task.txt each analysis wrote and asks the server for the gate.
func init() {
	taskRunners["CodeQualityPrepare@1"] = runCodeQualityPrepare
	taskRunners["CodeQualityAnalyze@1"] = runCodeQualityAnalyze
	taskRunners["CodeQualityPublish@1"] = runCodeQualityPublish
}

// The scanner download sites and the bundled versions; tests point the sites elsewhere.
var (
	sonarCLIDownloads    = "https://binaries.sonarsource.com/Distribution/sonar-scanner-cli"
	sonarDotnetDownloads = "https://github.com/SonarSource/sonar-scanner-msbuild/releases/download"
	sonarCLIVersion      = "8.1.0.6389"
	sonarDotnetVersion   = "11.2.1.137242"
	// sonarDotnetSHA256 are the sha256 digests of the .NET scanner's -net.zip by version, as the
	// release page lists them: the release publishes no checksum file.
	// shortcut: only the bundled .NET scanner version is verified, another msBuildVersion is a
	// warning; read the digest from the release's API when a pinned list is not enough (TD-196)
	sonarDotnetSHA256 = map[string]string{"11.2.1.137242": "673686a76b79e06c6f297ee1d56d0bb47d3d8c5e7b3fed9113d9426edd464718"}
	// codeQualityPoll is the wait between two questions to the server about an analysis.
	codeQualityPoll = 2 * time.Second
)

// codeQualityState is what CodeQualityPrepare@1 keeps for the later code-quality steps.
type codeQualityState struct {
	mode    string // dotnet, cli or other
	url     string // the server, without a trailing slash
	auth    protocol.ConnectionAuth
	params  string   // SONARQUBE_SCANNER_PARAMS: the scanner properties as a JSON object
	scanner string   // cli: the scanner's home folder; dotnet: SonarScanner.MSBuild.dll
	config  string   // cli with configMode file: the properties file
	dir     string   // dotnet: the folder begin ran in, where end must run
	reports []string // the report-task.txt files the job's analyses write, of every Prepare step
}

// scannerEnv is env with the settings for a scanner process.
func (q *codeQualityState) scannerEnv(env []string) []string {
	env = append(slices.Clip(env), "SONARQUBE_SCANNER_PARAMS="+q.params)
	if q.auth.Token != "" {
		env = append(env, "SONAR_TOKEN="+q.auth.Token)
	}
	return env
}

// authHeader is Basic auth for the server's web API: a token as the user with no password, which
// every SonarQube version takes, or the user name and password.
func (q *codeQualityState) authHeader() http.Header {
	cred := q.auth.Username + ":" + q.auth.Password
	if q.auth.Token != "" {
		cred = q.auth.Token + ":"
	}
	return http.Header{"Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte(cred))}}
}

// api GETs path of the server's web API into v. gitHostClient drops the credentials on a
// redirect that changes the scheme or leaves the host.
func (q *codeQualityState) api(ctx context.Context, s *stepRun, path string, v any) error {
	return getJSON(ctx, s, q.url+path, fetchOpts{header: q.authHeader(), timeout: time.Minute, client: gitHostClient}, v)
}

func runCodeQualityPrepare(ctx context.Context, s *stepRun) (string, error) {
	c, err := s.connection("SonarQube", "generic")
	if err == nil && c == nil {
		err = errors.New("the input SonarQube is required")
	}
	if err != nil {
		return "", err
	}
	if _, err := url.ParseRequestURI(c.URL); err != nil || !strings.HasPrefix(c.URL, "http") {
		return "", fmt.Errorf("generic connection '%s' has the URL %q, not the http(s) URL of a SonarQube server", s.inputs["SonarQube"], c.URL)
	}
	mode := strings.ToLower(inputOr(s, "scannerMode", "dotnet"))
	if mode != "dotnet" && mode != "cli" && mode != "other" {
		return "", fmt.Errorf("the input scannerMode is %q: use dotnet, cli or other", mode)
	}
	q := &codeQualityState{mode: mode, url: strings.TrimSuffix(c.URL, "/"), auth: c.Auth}
	if c.Auth.Token != "" || c.Auth.Username != "" {
		s.m.Add(strings.TrimPrefix(q.authHeader().Get("Authorization"), "Basic "))
	}
	var valid struct {
		Valid bool `json:"valid"`
	}
	err = q.api(ctx, s, "/api/authentication/validate", &valid)
	var se *statusError
	if errors.As(err, &se) && (se.code == http.StatusUnauthorized || se.code == http.StatusForbidden) || err == nil && !valid.Valid {
		return "", fmt.Errorf("the SonarQube server at %s refused the credentials of connection '%s'", q.url, s.inputs["SonarQube"])
	}
	if err != nil {
		return "", fmt.Errorf("the SonarQube server does not answer: %w", err)
	}
	s.log("The SonarQube server at " + q.url + " accepted the credentials")

	reports, err := os.MkdirTemp(s.temp, "sonar-*")
	if err != nil {
		return "", err
	}
	report := filepath.Join(reports, "report-task.txt")
	props := map[string]string{"sonar.host.url": q.url, "sonar.scanner.metadataFilePath": report}
	switch {
	case c.Auth.Token != "":
		props["sonar.token"] = c.Auth.Token
	case c.Auth.Username != "":
		props["sonar.login"], props["sonar.password"] = c.Auth.Username, c.Auth.Password
	}
	// SONARQUBE_SCANNER_PARAMS holds the secrets JSON-escaped, which the plain mask misses.
	for _, v := range []string{c.Auth.Token, c.Auth.Password} {
		if j, _ := json.Marshal(v); v != "" && string(j[1:len(j)-1]) != v {
			s.m.Add(string(j[1 : len(j)-1]))
		}
	}
	if mode == "cli" {
		if strings.EqualFold(inputOr(s, "configMode", "file"), "manual") {
			if s.inputs["cliProjectKey"] == "" {
				return "", errors.New("the input cliProjectKey is required when configMode = manual")
			}
			props["sonar.projectKey"] = s.inputs["cliProjectKey"]
			props["sonar.projectName"] = s.inputs["cliProjectName"]
			props["sonar.projectVersion"] = inputOr(s, "cliProjectVersion", "1.0")
			props["sonar.sources"] = inputOr(s, "cliSources", ".")
		} else {
			q.config = s.underWorkDir(inputOr(s, "configFile", "sonar-project.properties"))
		}
	}
	for l := range strings.Lines(s.inputs["extraProperties"]) {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return "", fmt.Errorf("the line %q of extraProperties is not key=value", l)
		}
		props[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	for k, v := range props {
		if v == "" {
			delete(props, k) // cliProjectName left out
		}
	}
	b, err := json.Marshal(props)
	if err != nil {
		return "", err
	}
	q.params = string(b)

	switch mode {
	case "cli":
		if q.scanner, err = installSonarCLI(ctx, s); err != nil {
			return "", err
		}
	case "dotnet":
		key := s.inputs["projectKey"]
		if key == "" {
			return "", errors.New("the input projectKey is required when scannerMode = dotnet")
		}
		dotnet, err := stepLookPath(s, "dotnet")
		if err != nil {
			return "", fmt.Errorf("the .NET scanner runs on dotnet: %w", err)
		}
		if q.scanner, err = installSonarDotnet(ctx, s); err != nil {
			return "", err
		}
		argv := []string{dotnet, q.scanner, "begin", "/k:" + key}
		if n := s.inputs["projectName"]; n != "" {
			argv = append(argv, "/n:"+n)
		}
		argv = append(argv, "/v:"+inputOr(s, "projectVersion", "1.0"))
		q.dir = s.workDir
		// The scanner writes here when it does not take sonar.scanner.metadataFilePath.
		fallback := filepath.Join(q.dir, ".sonarqube", "out", ".sonar", "report-task.txt")
		if r, err := runCLI(s, argv, q.dir, q.scannerEnv(s.env)); err != nil || r != protocol.Succeeded {
			return r, err
		}
		q.reports = append(q.reports, fallback)
	case "other":
		// The Maven and Gradle scanner plugins read the settings from the environment.
		s.setJobEnv("SONARQUBE_SCANNER_PARAMS", q.params)
		if c.Auth.Token != "" {
			s.setJobEnv("SONAR_TOKEN", c.Auth.Token)
		}
		s.log("Set SONARQUBE_SCANNER_PARAMS for the Maven or Gradle analysis of the later steps")
	}
	q.reports = append(q.reports, report)
	s.j.endsMu.Lock()
	if old := s.j.quality; old != nil {
		// Two dotnet steps in one folder share the scanner's own report file.
		for _, r := range old.reports {
			if !slices.Contains(q.reports, r) {
				q.reports = append(q.reports, r)
			}
		}
	}
	s.j.quality = q
	s.j.endsMu.Unlock()
	return protocol.Succeeded, nil
}

// codeQuality is the state of the job's last CodeQualityPrepare@1, or an error naming task.
func codeQuality(s *stepRun, task string) (*codeQualityState, error) {
	s.j.endsMu.Lock()
	defer s.j.endsMu.Unlock()
	if s.j.quality == nil {
		return nil, fmt.Errorf("%s needs a CodeQualityPrepare@1 step earlier in the job", task)
	}
	return s.j.quality, nil
}

// scannerVersion is the version in input name, or def.
func scannerVersion(s *stepRun, name, def string) (string, error) {
	v := strings.TrimSpace(inputOr(s, name, def))
	if !releaseChars.MatchString(v) {
		return "", fmt.Errorf("the input %s is %q, which is not a scanner version such as %s", name, v, def)
	}
	return v, nil
}

// installSonarCLI puts the standalone scanner of cliVersion in the tool cache and returns its
// home folder. It is the zip without a Java runtime: CodeQualityAnalyze@1 picks the Java.
func installSonarCLI(ctx context.Context, s *stepRun) (string, error) {
	v, err := scannerVersion(s, "cliVersion", sonarCLIVersion)
	if err != nil {
		return "", err
	}
	dir := s.cachedTool("sonar-scanner", v, "any")
	if dir == "" {
		u := fmt.Sprintf("%s/sonar-scanner-cli-%s.zip", sonarCLIDownloads, v)
		if dir, err = s.cacheTool("sonar-scanner", v, "any", func(dir string) error {
			return downloadInto(ctx, s, u, ".zip", fetchOpts{}, dir, func(file string) error {
				return verifySHA256(ctx, s, file, u+".sha256", "")
			})
		}); err != nil {
			return "", fmt.Errorf("the SonarQube scanner %s could not be installed: %w", v, err)
		}
	}
	return homeFolder(dir), nil
}

// installSonarDotnet puts the .NET scanner of msBuildVersion in the tool cache and returns its
// SonarScanner.MSBuild.dll: the build for .NET, which dotnet runs on Linux, macOS and Windows.
func installSonarDotnet(ctx context.Context, s *stepRun) (string, error) {
	v, err := scannerVersion(s, "msBuildVersion", sonarDotnetVersion)
	if err != nil {
		return "", err
	}
	dir := s.cachedTool("sonar-scanner-dotnet", v, "any")
	if dir == "" {
		u := fmt.Sprintf("%s/%s/sonar-scanner-%s-net.zip", sonarDotnetDownloads, v, v)
		if dir, err = s.cacheTool("sonar-scanner-dotnet", v, "any", func(dir string) error {
			return downloadInto(ctx, s, u, ".zip", fetchOpts{}, dir, func(file string) error {
				want, ok := sonarDotnetSHA256[v]
				if !ok {
					s.warn("the .NET scanner " + v + " is not the bundled " + sonarDotnetVersion + ", whose checksum the agent knows, so the download was not verified")
					return nil
				}
				return checkHash(file, sha256.New(), want)
			})
		}); err != nil {
			return "", fmt.Errorf("the SonarQube .NET scanner %s could not be installed: %w", v, err)
		}
	}
	dll := filepath.Join(homeFolder(dir), "SonarScanner.MSBuild.dll")
	if _, err := os.Stat(dll); err != nil {
		return "", fmt.Errorf("the SonarQube .NET scanner %s holds no SonarScanner.MSBuild.dll", v)
	}
	return dll, nil
}

// javaHome is the Java of jdkversion: the JAVA_HOME_<version>_X64 variable or environment
// variable it names, else JAVA_HOME.
func javaHome(s *stepRun) string {
	name := inputOr(s, "jdkversion", "JAVA_HOME_17_X64")
	if h := envValue(s.env, name); h != "" {
		return h
	}
	return envValue(s.env, "JAVA_HOME")
}

func runCodeQualityAnalyze(_ context.Context, s *stepRun) (string, error) {
	q, err := codeQuality(s, "CodeQualityAnalyze@1")
	if err != nil {
		return "", err
	}
	home := javaHome(s)
	env := q.scannerEnv(s.env)
	if home != "" {
		env = append(env, "JAVA_HOME="+home)
	}
	switch q.mode {
	case "cli":
		var java string
		if home != "" {
			// With a folder in the name, LookPath checks that file, adding PATHEXT on Windows.
			java, err = exec.LookPath(filepath.Join(home, "bin", "java"))
		} else {
			java, err = stepLookPath(s, "java")
		}
		if err != nil {
			return "", fmt.Errorf("no usable Java for jdkversion %s: %w", inputOr(s, "jdkversion", "JAVA_HOME_17_X64"), err)
		}
		jars, _ := filepath.Glob(filepath.Join(q.scanner, "lib", "sonar-scanner-cli-*.jar"))
		if len(jars) != 1 {
			return "", fmt.Errorf("the scanner in %s holds no single lib/sonar-scanner-cli-*.jar", q.scanner)
		}
		opts, err := splitArgs(envValue(s.env, "SONAR_SCANNER_OPTS"))
		if err != nil {
			return "", fmt.Errorf("SONAR_SCANNER_OPTS: %w", err)
		}
		// What the scanner's own start script runs.
		argv := append(append([]string{java, "-Djava.awt.headless=true"}, opts...), "-classpath", jars[0],
			"-Dscanner.home="+q.scanner, "-Dproject.home="+s.workDir, "org.sonarsource.scanner.cli.Main")
		if q.config != "" {
			argv = append(argv, "-Dproject.settings="+q.config) // as sonar-scanner -Dproject.settings=<file>
		}
		return runCLI(s, argv, s.workDir, env)
	case "dotnet":
		dotnet, err := stepLookPath(s, "dotnet")
		if err != nil {
			return "", err
		}
		return runCLI(s, []string{dotnet, q.scanner, "end"}, q.dir, env)
	}
	return "", errors.New("CodeQualityPrepare@1 ran with scannerMode other, which leaves the analysis to the Maven or Gradle step")
}

// ceTask is the answer of api/ce/task.
type ceTask struct {
	Task struct {
		Status       string `json:"status"`
		AnalysisID   string `json:"analysisId"`
		ErrorMessage string `json:"errorMessage"`
	} `json:"task"`
}

// gateStatus is the answer of api/qualitygates/project_status.
type gateStatus struct {
	ProjectStatus struct {
		Status     string `json:"status"`
		Conditions []struct {
			Status         string `json:"status"`
			MetricKey      string `json:"metricKey"`
			Comparator     string `json:"comparator"`
			ErrorThreshold string `json:"errorThreshold"`
			ActualValue    string `json:"actualValue"`
		} `json:"conditions"`
	} `json:"projectStatus"`
}

// gateRank orders gate statuses from best to worst.
var gateRank = map[string]int{"NONE": 0, "OK": 1, "WARN": 2, "ERROR": 3}

// runCodeQualityPublish waits for the server to process each analysis of the job, then logs its
// quality gate. A failed gate is a warning, and CodeQuality.QualityGateStatus holds the worst
// status for later steps.
// shortcut: the gate goes to the log, a warning and a variable, as the run page has no summary
// section or run properties yet; publish it there when the run page shows task summaries (TD-197)
func runCodeQualityPublish(ctx context.Context, s *stepRun) (string, error) {
	q, err := codeQuality(s, "CodeQualityPublish@1")
	if err != nil {
		return "", err
	}
	secs, err := strconv.Atoi(strings.TrimSpace(inputOr(s, "pollingTimeoutSec", "300")))
	if err != nil || secs <= 0 {
		return "", fmt.Errorf("the input pollingTimeoutSec is %q, not a number of seconds", s.inputs["pollingTimeoutSec"])
	}
	deadline := time.Now().Add(time.Duration(secs) * time.Second)
	worst, result, found := "", protocol.Succeeded, 0
	for _, p := range q.reports {
		rep, err := readReportTask(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		found++
		project := rep["projectKey"]
		var task ceTask
		for {
			if err := q.api(ctx, s, "/api/ce/task?id="+url.QueryEscape(rep["ceTaskId"]), &task); err != nil {
				return "", fmt.Errorf("read the server task of the analysis of %s: %w", project, err)
			}
			st := task.Task.Status
			if st != "PENDING" && st != "IN_PROGRESS" {
				break
			}
			if time.Now().Add(codeQualityPoll).After(deadline) {
				return "", fmt.Errorf("the server did not process the analysis of %s within pollingTimeoutSec %d seconds", project, secs)
			}
			s.log(fmt.Sprintf("The analysis of %s is %s on the server, waiting", project, st))
			if err := sleepCtx(ctx, codeQualityPoll); err != nil {
				return "", err
			}
		}
		if task.Task.Status != "SUCCESS" {
			return "", fmt.Errorf("the server's processing of the analysis of %s ended %s: %s", project, task.Task.Status, task.Task.ErrorMessage)
		}
		var g gateStatus
		if err := q.api(ctx, s, "/api/qualitygates/project_status?analysisId="+url.QueryEscape(task.Task.AnalysisID), &g); err != nil {
			return "", fmt.Errorf("read the quality gate of %s: %w", project, err)
		}
		st := g.ProjectStatus.Status
		s.log(fmt.Sprintf("Quality gate of %s: %s %s", project, st, rep["dashboardUrl"]))
		for _, c := range g.ProjectStatus.Conditions {
			s.log(fmt.Sprintf("  %s %s: %s, error when %s %s", c.Status, c.MetricKey, c.ActualValue, c.Comparator, c.ErrorThreshold))
		}
		if st == "ERROR" {
			s.warn("the quality gate of " + project + " failed")
			result = protocol.SucceededWithIssues
		}
		if worst == "" || gateRank[st] > gateRank[worst] {
			worst = st
		}
	}
	if found == 0 {
		return "", errors.New("no analysis of this job wrote a report-task.txt: run CodeQualityAnalyze@1, or the Maven or Gradle analysis, first")
	}
	s.setVariable("CodeQuality.QualityGateStatus", worst)
	return result, nil
}

// readReportTask reads the key=value lines of a scanner's report-task.txt.
func readReportTask(p string) (map[string]string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	rep := map[string]string{}
	for l := range strings.Lines(string(b)) {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			rep[k] = v
		}
	}
	if rep["ceTaskId"] == "" {
		return nil, fmt.Errorf("%s names no ceTaskId", p)
	}
	return rep, nil
}
