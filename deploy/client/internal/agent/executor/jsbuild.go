// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// The JavaScript task runners of batch T3-1 (docs/tasks/GruntRun.md and GulpRun.md).
// shortcut: no Istanbul coverage, so enableCodeCoverage: true is a compile error, add an nyc run when a pipeline needs coverage from these tasks (TD-165)
func init() {
	taskRunners["GruntRun@1"] = runGruntRun
	taskRunners["GulpRun@1"] = runGulpRun
}

// runGruntRun runs node <gruntCli> --gruntfile <gruntFile> <targets> <arguments>.
func runGruntRun(ctx context.Context, s *stepRun) (string, error) {
	file, dir := jsTaskFile(s, "gruntFile", "gruntfile.js")
	cli := cmp.Or(s.inputs["gruntCli"], "node_modules/grunt-cli/bin/grunt")
	if !filepath.IsAbs(cli) {
		cli = filepath.Join(dir, cli)
	}
	if !fileExists(cli) {
		return "", fmt.Errorf("grunt-cli is not installed at %s: install it with npm first", cli)
	}
	node, err := stepLookPath(s, "node")
	if err != nil {
		return "", err
	}
	return runJSTask(ctx, s, []string{node, cli, "--gruntfile", file}, dir)
}

// runGulpRun runs gulp --gulpfile <gulpFile> <targets> <arguments>, with node and gulpjs, or
// node_modules/gulp/bin/gulp.js when gulpjs is empty, or else gulp from the PATH.
func runGulpRun(ctx context.Context, s *stepRun) (string, error) {
	file, dir := jsTaskFile(s, "gulpFile", "gulpfile.js")
	js := cmp.Or(s.inputs["gulpjs"], "node_modules/gulp/bin/gulp.js")
	if !filepath.IsAbs(js) {
		js = filepath.Join(dir, js)
	}
	var argv []string
	if fileExists(js) {
		node, err := stepLookPath(s, "node")
		if err != nil {
			return "", err
		}
		argv = []string{node, js}
	} else {
		gulp, err := stepLookPath(s, "gulp")
		if err != nil {
			return "", fmt.Errorf("gulp is not installed: no %s, and %w", js, err)
		}
		argv = []string{gulp}
	}
	return runJSTask(ctx, s, append(argv, "--gulpfile", file), dir)
}

// jsTaskFile is the task file input name (def when empty) under System.DefaultWorkingDirectory,
// and the workingDirectory input, or else the file's folder.
func jsTaskFile(s *stepRun, name, def string) (file, dir string) {
	file = s.underWorkDir(cmp.Or(s.inputs[name], def))
	dir = filepath.Dir(file)
	if d := s.inputs["workingDirectory"]; d != "" {
		dir = s.underWorkDir(d)
	}
	return file, dir
}

// runJSTask adds targets and arguments to argv, runs it in dir, and publishes the JUnit results
// when publishJUnitResults is true.
func runJSTask(ctx context.Context, s *stepRun, argv []string, dir string) (string, error) {
	args, err := splitArgs(s.inputs["arguments"])
	if err != nil {
		return "", err
	}
	argv = append(append(argv, strings.Fields(s.inputs["targets"])...), args...)
	result, err := runCLI(s, argv, dir, s.env)
	if err != nil || !boolInput(s, "publishJUnitResults", false) {
		return result, err
	}
	return result, publishJUnit(ctx, s, "**/TEST-*.xml")
}
