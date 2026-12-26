// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"minzo.dev/minzo/internal/protocol"
)

// DotNetCli@1 (docs/tasks/DotNetCli.md, ADR 0028): dotnet <command> once per project, with the
// feed handling of nuget.go for restore and push.
func init() {
	taskRunners["DotNetCli@1"] = runDotNetCli
}

func runDotNetCli(ctx context.Context, s *stepRun) (string, error) {
	dotnet, err := stepLookPath(s, "dotnet")
	if err != nil {
		return "", fmt.Errorf("%w: run InstallDotNet@1 first", err)
	}
	cmd := pick(inputOr(s, "command", "build"), "build", "push", "pack", "publish", "restore", "run", "test", "custom")
	switch cmd {
	case "push":
		return dotnetPush(s, dotnet)
	case "pack":
		return dotnetPack(s, dotnet)
	case "restore":
		return dotnetRestore(s, dotnet)
	}
	sub := []string{cmd}
	if cmd == "custom" {
		if sub, err = splitArgs(s.inputs["custom"]); err != nil {
			return "", err
		} else if len(sub) == 0 {
			return "", errors.New("the input custom is required when command = custom")
		}
	}
	args, err := splitArgs(s.inputs["arguments"])
	if err != nil {
		return "", err
	}
	var targets []string
	switch {
	case cmd == "publish" && boolInput(s, "publishWebProjects", true):
		if targets, err = webProjects(s.workDir); err == nil && len(targets) == 0 {
			err = errors.New("publishWebProjects found no web project")
		}
	case strings.TrimSpace(s.inputs["projects"]) != "":
		targets, err = findFiles(s, s.inputs["projects"])
	}
	if err != nil {
		return "", err
	}
	results := ""
	if cmd == "test" && boolInput(s, "publishTestResults", true) {
		if results, err = os.MkdirTemp(s.temp, "TestResults-*"); err != nil {
			return "", err
		}
		args = append(args, "--logger", "trx", "--results-directory", results)
	}
	if len(targets) == 0 {
		targets = []string{""} // the project or solution of the working folder
	}
	modify := boolInput(s, "modifyOutputPath", true)
	dir := s.workDir
	if d := s.inputs["workingDirectory"]; d != "" {
		dir = s.underWorkDir(d)
	}
	result, err := runEach(s, targets, func(t string) []string {
		a := args
		if cmd == "publish" {
			a, _ = publishOutput(args, t, modify)
		}
		argv := append([]string{dotnet}, sub...)
		if t != "" {
			if cmd == "run" { // a bare path would be an argument of the program
				argv = append(argv, "--project")
			}
			argv = append(argv, t)
		}
		return append(argv, a...)
	}, dir, s.env, nil)
	if err != nil {
		return "", err
	}
	if results != "" {
		// Failed tests still have results to publish.
		if trx, _ := globFind(results, "**/*.trx", false, true); len(trx) == 0 {
			s.warn("dotnet test wrote no TRX results, so none were published")
		} else if err := s.publishTestResults(ctx, testResults{Format: "VSTest", Files: trx, RunTitle: s.inputs["testRunTitle"]}); err != nil {
			s.warn("the test results were not published: " + err.Error())
		}
	}
	if cmd == "publish" && result == protocol.Succeeded && boolInput(s, "zipAfterPublish", true) {
		// The output folders, one per project with modifyOutputPath.
		var zipDirs []string
		for _, t := range targets {
			if _, out := publishOutput(args, t, modify); out != "" && !slices.Contains(zipDirs, out) {
				zipDirs = append(zipDirs, out)
			}
		}
		// shortcut: only an --output folder of arguments is zipped, not dotnet's default bin/<configuration>/<framework>/publish, read that folder from MSBuild when pipelines rely on it (TD-155)
		if len(zipDirs) == 0 {
			s.warn("zipAfterPublish needs an --output folder in arguments, so the publish output was not zipped")
		}
		for _, d := range zipDirs {
			if !filepath.IsAbs(d) {
				d = filepath.Join(dir, d) // a relative --output is under the folder dotnet ran in
			}
			if err := zipFolder(ctx, d, d+".zip"); err != nil {
				return "", fmt.Errorf("zip %s: %w", d, err)
			}
			if err := os.RemoveAll(d); err != nil {
				return "", err
			}
			s.log("Zipped " + d + " to " + d + ".zip")
		}
	}
	return result, nil
}

// publishOutput returns args with the --output folder of a publish of project moved into a
// folder named after the project when modify is set, and that folder ("" for none).
func publishOutput(args []string, project string, modify bool) ([]string, string) {
	args = slices.Clone(args)
	for i, a := range args {
		val, at := "", -1
		switch {
		case (a == "-o" || a == "--output") && i+1 < len(args):
			val, at = args[i+1], i+1
		case strings.HasPrefix(a, "--output="):
			val, at = strings.TrimPrefix(a, "--output="), i
		default:
			continue
		}
		if modify && project != "" {
			val = filepath.Join(val, strings.TrimSuffix(filepath.Base(project), filepath.Ext(project)))
		}
		if at == i {
			args[at] = "--output=" + val
		} else {
			args[at] = val
		}
		return args, val
	}
	return args, ""
}

// webProjects finds the project files under root of web projects: a web.config file or a wwwroot
// folder beside them, or a web SDK.
func webProjects(root string) ([]string, error) {
	all, err := globFind(root, "**/*.csproj\n**/*.vbproj\n**/*.fsproj", false, false)
	var out []string
	for _, p := range all {
		dir := filepath.Dir(p)
		b, _ := os.ReadFile(p)
		_, cfgErr := os.Stat(filepath.Join(dir, "web.config"))
		if cfgErr == nil || isDir(filepath.Join(dir, "wwwroot")) || bytes.Contains(b, []byte("Microsoft.NET.Sdk.Web")) ||
			bytes.Contains(b, []byte("Microsoft.NET.Sdk.BlazorWebAssembly")) {
			out = append(out, p)
		}
	}
	return out, err
}

// dotnetRestore runs dotnet restore once per project, or once in the working folder without
// projects, with the feeds of restoreFeeds.
func dotnetRestore(s *stepRun, dotnet string) (string, error) {
	targets := []string{""}
	if p := s.inputs["projects"]; strings.TrimSpace(p) != "" {
		var err error
		if targets, err = findFiles(s, p); err != nil {
			return "", err
		}
	}
	cfg, env, cleanup, err := restoreFeeds(s)
	if err != nil {
		return "", err
	}
	defer cleanup()
	var flags []string
	if cfg != "" {
		flags = append(flags, "--configfile", cfg)
	}
	if boolInput(s, "noCache", false) {
		flags = append(flags, "--no-cache")
	}
	if d := s.inputs["restoreDirectory"]; d != "" {
		flags = append(flags, "--packages", s.underWorkDir(d))
	}
	flags = append(flags, dotnetVerbosity(s, "verbosityRestore")...)
	extra, err := splitArgs(s.inputs["restoreArguments"])
	if err != nil {
		return "", err
	}
	flags = append(flags, extra...)
	return runEach(s, targets, func(t string) []string {
		argv := []string{dotnet, "restore"}
		if t != "" {
			argv = append(argv, t)
		}
		return append(argv, flags...)
	}, s.workDir, s.env, env)
}

// dotnetPack runs dotnet pack once per project file of packagesToPack.
func dotnetPack(s *stepRun, dotnet string) (string, error) {
	files, err := findFiles(s, inputOr(s, "packagesToPack", "**/*.csproj"))
	if err != nil {
		return "", err
	}
	for _, f := range files {
		// shortcut: dotnet pack needs a project, so a .nuspec fails here, pack it through -p:NuspecFile with a stub project when a pipeline needs it without Mono (TD-156)
		if strings.EqualFold(filepath.Ext(f), ".nuspec") {
			return "", fmt.Errorf("dotnet pack takes a project file, not %s: pack a .nuspec file with NuGetCli@1", f)
		}
	}
	version, err := packVersion(s, "utc")
	if err != nil {
		return "", err
	}
	var flags []string
	if out := setInput(s, "packDirectory", "$(Build.ArtifactStagingDirectory)"); out != "" {
		flags = append(flags, "--output", s.underWorkDir(out))
	}
	if c := setInput(s, "configuration", "$(BuildConfiguration)"); c != "" {
		flags = append(flags, "--configuration", msbuildEscape(c))
	}
	for _, opt := range [][2]string{{"nobuild", "--no-build"}, {"includesymbols", "--include-symbols"}, {"includesource", "--include-source"}} {
		if boolInput(s, opt[0], false) {
			flags = append(flags, opt[1])
		}
	}
	if version != "" {
		flags = append(flags, "-p:PackageVersion="+msbuildEscape(version))
	}
	for p := range strings.SplitSeq(s.inputs["buildProperties"], ";") {
		if p = strings.TrimSpace(p); p != "" {
			flags = append(flags, "-p:"+p)
		}
	}
	flags = append(flags, dotnetVerbosity(s, "verbosityPack")...)
	return runEach(s, files, func(f string) []string { return slices.Concat([]string{dotnet, "pack", f}, flags) }, s.workDir, s.env, nil)
}

// dotnetPush runs dotnet nuget push once per package. dotnet nuget push has no config file
// option, so it runs in the folder of the NuGet.Config pushSource writes.
func dotnetPush(s *stepRun, dotnet string) (string, error) {
	files, err := findFiles(s, inputOr(s, "packagesToPush", "$(Build.ArtifactStagingDirectory)/*.nupkg"))
	if err != nil {
		return "", err
	}
	feed, err := pushFeed(s)
	if err != nil {
		return "", err
	}
	cfg, env, cleanup, key, err := pushSource(s, feed)
	if err != nil {
		return "", err
	}
	defer cleanup()
	flags := []string{"--source", nugetPushSource, "--api-key", key}
	if ms, err := wholeInput(s, "requestTimeout", 0); err != nil {
		return "", err
	} else if ms > 0 {
		flags = append(flags, "--timeout", fmt.Sprint((min(ms, 600000)+999)/1000))
	}
	return runEach(s, files, func(f string) []string { return slices.Concat([]string{dotnet, "nuget", "push", f}, flags) },
		filepath.Dir(cfg), s.env, env)
}

// dotnetVerbosity is the --verbosity flag of the pickList input name; - leaves it out.
func dotnetVerbosity(s *stepRun, name string) []string {
	v := inputOr(s, name, "Normal")
	if v == "-" {
		return nil
	}
	return []string{"--verbosity", strings.ToLower(v)}
}
