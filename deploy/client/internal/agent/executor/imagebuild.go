// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// ImageBuild@1 and ImageStructureTest@1 of batch T3-2 (docs/tasks/ImageBuild.md and
// ImageStructureTest.md, ADR 0028). Both log in as ContainerImage@1 does: the registry
// connection's entry goes into the job's docker config, and no docker login runs (docker.go).
func init() {
	taskRunners["ImageBuild@1"] = runImageBuild
	taskRunners["ImageStructureTest@1"] = runImageStructureTest
}

// runImageBuild builds the Dockerfile with BuildKit's buildctl when BUILDKIT_HOST names a
// daemon, else with the docker CLI, and pushes every tag when a registry connection is set.
func runImageBuild(_ context.Context, s *stepRun) (string, error) {
	reg, err := s.connection("dockerRegistryServiceConnection", "registry")
	if err != nil {
		return "", err
	}
	dockerfile := s.underWorkDir(inputOr(s, "Dockerfile", "Dockerfile"))
	if _, err := os.Stat(dockerfile); err != nil {
		return "", fmt.Errorf("the Dockerfile cannot be read: %w", err)
	}
	repo := s.inputs["repository"]
	d, err := newDockerRun(s, s.workDir)
	if err != nil {
		return "", err
	}
	if reg != nil {
		if repo == "" {
			return "", errors.New("the input repository is required when dockerRegistryServiceConnection is set")
		}
		host, err := d.login(reg)
		if err != nil {
			return "", err
		}
		repo = host + "/" + repo
	}
	var images []string
	if repo != "" {
		for _, tag := range lines(inputOr(s, "tags", "$(Build.BuildId)")) {
			images = append(images, repo+":"+tag)
		}
	}
	buildkit := envValue(s.env, "BUILDKIT_HOST") != ""
	if buildkit {
		s.log("Building with the BuildKit daemon at " + envValue(s.env, "BUILDKIT_HOST"))
	}
	for _, argv := range imageBuildArgv(dockerfile, s.underWorkDir(inputOr(s, "buildContext", ".")), images, reg != nil, buildkit) {
		if ok, err := d.run(argv, ""); err != nil || !ok {
			return protocol.Failed, err
		}
	}
	return protocol.Succeeded, nil
}

// imageBuildArgv is the command lines of an ImageBuild: buildctl builds and pushes in one
// command, docker builds and then pushes each image.
func imageBuildArgv(dockerfile, buildContext string, images []string, push, buildkit bool) [][]string {
	if buildkit {
		argv := []string{"buildctl", "build", "--frontend", "dockerfile.v0", "--local", "context=" + buildContext,
			"--local", "dockerfile=" + filepath.Dir(dockerfile), "--opt", "filename=" + filepath.Base(dockerfile)}
		if len(images) > 0 {
			out := `type=image,"name=` + strings.Join(images, ",") + `"`
			if push {
				out += ",push=true"
			}
			argv = append(argv, "--output", out)
		}
		return [][]string{argv}
	}
	argv := []string{"docker", "build", "-f", dockerfile}
	for _, im := range images {
		argv = append(argv, "-t", im)
	}
	out := [][]string{append(argv, buildContext)}
	if push {
		for _, im := range images {
			out = append(out, []string{"docker", "push", im})
		}
	}
	return out
}

// runImageStructureTest pulls the image, runs container-structure-test on it with a JUnit
// report, and publishes the report as a test run.
func runImageStructureTest(ctx context.Context, s *stepRun) (string, error) {
	reg, err := s.connection("dockerRegistryServiceConnection", "registry")
	if err != nil {
		return "", err
	}
	if reg == nil || s.inputs["repository"] == "" {
		return "", errors.New("the inputs dockerRegistryServiceConnection and repository are required")
	}
	config, err := inputPath(s, "configFile")
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(config); err != nil {
		return "", fmt.Errorf("the structure test file cannot be read: %w", err)
	}
	// shortcut: container-structure-test must be on the agent's PATH, install a pinned release into the tool cache when agents without it need the task (TD-176)
	cst, err := stepLookPath(s, "container-structure-test")
	if err != nil {
		return "", err
	}
	d, err := newDockerRun(s, s.workDir)
	if err != nil {
		return "", err
	}
	host, err := d.login(reg)
	if err != nil {
		return "", err
	}
	image := host + "/" + s.inputs["repository"] + ":" + inputOr(s, "tag", "$(Build.BuildId)")
	if ok, err := d.run([]string{"docker", "pull", image}, ""); err != nil || !ok {
		return protocol.Failed, err
	}
	report, err := writeTemp(s.temp, "structure-test-*.xml", nil)
	if err != nil {
		return "", err
	}
	// Failed tests exit non-zero too, so the report, not the exit code, says what failed.
	argv := []string{cst, "test", "--image", image, "--config", config, "--output", "junit", "--test-report", report}
	s.command(argv)
	r, err := s.exec(argv, s.workDir, d.env)
	if err != nil {
		return "", err
	}
	if r.err != nil {
		return "", r.err
	}
	t, err := s.publishTests(ctx, testResults{Format: "JUnit", Files: []string{report}, RunTitle: cmp.Or(s.inputs["testRunTitle"], image)})
	if err != nil {
		s.warn("the test results were not published: " + err.Error())
	}
	switch {
	case t.passed+t.failed+t.skipped == 0:
		return "", fmt.Errorf("container-structure-test ran no test (exit code %d)", r.exitCode)
	case t.failed > 0 && boolInput(s, "failTaskOnFailedTests", false):
		return "", fmt.Errorf("%d of %d structure tests failed", t.failed, t.passed+t.failed+t.skipped)
	}
	return protocol.Succeeded, nil
}
