// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

func init() {
	taskRunners["MavenBuild@1"] = runMavenBuild
}

// runMavenBuild runs mvn -f <POM> <options> <goals> and publishes the JUnit results.
func runMavenBuild(ctx context.Context, s *stepRun) (string, error) {
	pom := s.underWorkDir(cmp.Or(s.inputs["mavenPOMFile"], "pom.xml"))
	if _, err := os.Stat(pom); err != nil {
		return "", fmt.Errorf("the POM file cannot be read: %w", err)
	}
	mvn, env, err := mavenTool(s)
	if err != nil {
		return "", err
	}
	if env, err = javaEnv(s, env); err != nil {
		return "", err
	}
	env = append(env, "MAVEN_OPTS="+cmp.Or(s.inputs["mavenOptions"], "-Xmx1024m"))
	argv, err := mavenArgs(s, mvn, pom)
	if err != nil {
		return "", err
	}
	result, err := runCLI(s, argv, s.workDir, env)
	if err != nil {
		return "", err
	}
	if err := publishJUnit(ctx, s, "**/surefire-reports/TEST-*.xml"); err != nil {
		return "", err
	}
	if result == protocol.Succeeded && jacoco(s) && boolInput(s, "codeCoverageFailIfEmpty", false) {
		if found, err := globFind(filepath.Dir(pom), "**/jacoco.exec", false, false); err != nil || len(found) == 0 {
			s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: "the build wrote no JaCoCo coverage data (jacoco.exec) and codeCoverageFailIfEmpty is set"})
			return protocol.Failed, nil
		}
	}
	return result, nil
}

func jacoco(s *stepRun) bool { return strings.EqualFold(s.inputs["codeCoverageToolOption"], "JaCoCo") }

// mavenTool is mvn on the step's PATH, or under mavenDirectory with mavenVersionOption = Path,
// and the step's environment with M2_HOME when mavenSetM2Home asks for it.
func mavenTool(s *stepRun) (string, []string, error) {
	env := slices.Clip(s.env)
	if !strings.EqualFold(s.inputs["mavenVersionOption"], "Path") {
		mvn, err := stepLookPath(s, "mvn")
		return mvn, env, err
	}
	dir := s.inputs["mavenDirectory"]
	if dir == "" {
		return "", nil, errors.New("the input mavenDirectory is required when mavenVersionOption = Path")
	}
	mvn, err := exec.LookPath(filepath.Join(dir, "bin", "mvn"))
	if err != nil {
		return "", nil, fmt.Errorf("no Maven in %s: %w", dir, err)
	}
	if boolInput(s, "mavenSetM2Home", false) {
		env = append(env, "M2_HOME="+dir)
	}
	return mvn, env, nil
}

// mavenArgs is the Maven command line. Coverage and analysis run as plugin goals around the
// user's goals rather than by editing the POM.
// shortcut: JaCoCo, Checkstyle, PMD and SpotBugs run by goal with their default settings and their reports stay on the agent, add POM edits and report publishing when a code-analysis store exists (TD-151)
func mavenArgs(s *stepRun, mvn, pom string) ([]string, error) {
	opts, err := splitArgs(s.inputs["options"])
	if err != nil {
		return nil, err
	}
	argv := append([]string{mvn, "-f", pom}, opts...)
	spotBugs := boolInput(s, "spotBugsRunAnalysis", false)
	goal := pick(cmp.Or(s.inputs["spotBugsGoal"], "spotbugs"), "spotbugs", "check")
	if spotBugs && goal == "check" && !boolInput(s, "failWhenBugsFound", true) {
		argv = append(argv, "-Dspotbugs.failOnError=false")
	}
	if jacoco(s) {
		argv = append(argv, "org.jacoco:jacoco-maven-plugin:prepare-agent")
	}
	argv = append(argv, strings.Fields(cmp.Or(s.inputs["goals"], "package"))...)
	if jacoco(s) {
		argv = append(argv, "org.jacoco:jacoco-maven-plugin:report")
	}
	if boolInput(s, "checkStyleRunAnalysis", false) {
		argv = append(argv, "checkstyle:checkstyle")
	}
	if boolInput(s, "pmdRunAnalysis", false) {
		argv = append(argv, "pmd:pmd")
	}
	if spotBugs {
		argv = append(argv, "com.github.spotbugs:spotbugs-maven-plugin:"+cmp.Or(s.inputs["spotBugsVersion"], "4.5.3.0")+":"+goal)
	}
	return argv, nil
}

// javaEnv adds JAVA_HOME to env from the javaHomeOption inputs that MavenBuild@1 and
// GradleBuild@1 share. jdkVersionOption 1.17 reads JAVA_HOME_17_X64, the variable
// InstallJava@1 and agent admins set; default keeps the agent's JAVA_HOME.
func javaEnv(s *stepRun, env []string) ([]string, error) {
	home := s.inputs["jdkDirectory"]
	if strings.EqualFold(s.inputs["javaHomeOption"], "Path") {
		if home == "" {
			return nil, errors.New("the input jdkDirectory is required when javaHomeOption = Path")
		}
	} else {
		v := cmp.Or(s.inputs["jdkVersionOption"], "default")
		if strings.EqualFold(v, "default") {
			return env, nil
		}
		named := fmt.Sprintf("JAVA_HOME_%s_%s", strings.TrimPrefix(v, "1."), strings.ToUpper(cmp.Or(s.inputs["jdkArchitectureOption"], "x64")))
		if home = envValue(s.env, named); home == "" {
			return nil, fmt.Errorf("the agent has no JDK %s: set the variable %s on the agent, or run InstallJava@1 first", v, named)
		}
	}
	if !isDir(home) {
		return nil, fmt.Errorf("the JDK folder %s does not exist", home)
	}
	s.log("JAVA_HOME is " + home)
	return append(env, "JAVA_HOME="+home), nil
}

// publishJUnit publishes the JUnit files that testResultsFiles (def when empty) matches under
// System.DefaultWorkingDirectory, as one run. No match, and a publish that fails, are warnings. A
// matched broken link is skipped, or fails the step when allowBrokenSymlinks is false.
func publishJUnit(ctx context.Context, s *stepRun, def string) error {
	if !boolInput(s, "publishJUnitResults", true) {
		return nil
	}
	pattern := cmp.Or(s.inputs["testResultsFiles"], def)
	found, err := globFind(s.workDir, pattern, false, false)
	if err != nil {
		return err
	}
	var files []string
	for _, f := range found {
		if _, err := os.Stat(f); err != nil {
			if !boolInput(s, "allowBrokenSymlinks", true) {
				return fmt.Errorf("the test result file %s cannot be read: %w", f, err)
			}
			continue
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		s.warn("no test result files match " + pattern)
		return nil
	}
	// A publish the server refuses is a warning, as in DotNetCli: the build result stands.
	if err := s.publishTestResults(ctx, testResults{Format: "JUnit", Files: files, RunTitle: s.inputs["testRunTitle"], Merge: true}); err != nil {
		s.warn("the test results were not published: " + err.Error())
	}
	return nil
}
