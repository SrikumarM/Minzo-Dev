// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/batikair/pipelines/internal/protocol"
)

// MsBuildRun@1 and SolutionBuild@1 share one runner: SolutionBuild also needs a Visual Studio
// install and sets VisualStudioVersion.
func init() {
	taskRunners["MsBuildRun@1"] = runMsBuildRun
	taskRunners["SolutionBuild@1"] = runSolutionBuild
}

func runMsBuildRun(_ context.Context, s *stepRun) (string, error) {
	var exe string
	var err error
	if strings.EqualFold(s.inputs["msbuildLocationMethod"], "location") {
		p := s.inputs["msbuildLocation"]
		if p == "" {
			return "", errors.New("the input msbuildLocation is required when msbuildLocationMethod = location")
		}
		if isDir(p) {
			p = filepath.Join(p, "msbuild")
		}
		if exe, err = exec.LookPath(p); err != nil {
			return "", fmt.Errorf("no MSBuild at %s: %w", s.inputs["msbuildLocation"], err)
		}
	} else if exe, _, err = findMSBuild(s, cmp.Or(s.inputs["msbuildVersion"], "latest"), false); err != nil {
		return "", err
	}
	return buildSolutions(s, exe, "**/*.sln", nil, s.inputs["msbuildArguments"], boolInput(s, "logProjectEvents", false), true)
}

func runSolutionBuild(_ context.Context, s *stepRun) (string, error) {
	exe, vs, err := findMSBuild(s, cmp.Or(s.inputs["vsVersion"], "latest"), true)
	if err != nil {
		return "", err
	}
	props := []string{"/p:VisualStudioVersion=" + cmp.Or(s.inputs["customVersion"], vs)}
	return buildSolutions(s, exe, `**\*.sln`, props, s.inputs["msbuildArgs"], boolInput(s, "logProjectEvents", true),
		boolInput(s, "enableDefaultLogger", true))
}

// findMSBuild returns the MSBuild of version for msbuildArchitecture, falling back with a
// warning to the newest one, and the Visual Studio version it belongs to. withVS refuses an
// MSBuild that came without Visual Studio. Outside Windows it is msbuild on the step's PATH.
func findMSBuild(s *stepRun, version string, withVS bool) (string, string, error) {
	if runtime.GOOS != "windows" {
		if withVS {
			return "", "", errors.New("SolutionBuild@1 needs Visual Studio, which runs on Windows only: use MsBuildRun@1")
		}
		exe, err := stepLookPath(s, "msbuild")
		return exe, "", err
	}
	arch := cmp.Or(s.inputs["msbuildArchitecture"], "x86")
	exe, found := msbuildAt(version, arch)
	if exe == "" && version != "latest" {
		if exe, found = msbuildAt("latest", arch); exe != "" {
			s.warn(fmt.Sprintf("MSBuild %s for %s is not installed, so MSBuild %s is used", version, arch, found))
		}
	}
	switch {
	case exe == "":
		return "", "", fmt.Errorf("no MSBuild for %s is installed: install Visual Studio or its Build Tools", arch)
	case withVS && found == "4.0":
		return "", "", errors.New("no Visual Studio install was found: install Visual Studio or its Build Tools")
	}
	s.log("MSBuild is " + exe)
	return exe, found, nil
}

// msbuildArch is the folder under MSBuild's Bin of each msbuildArchitecture.
var msbuildArch = map[string]string{"x86": "", "x64": "amd64", "arm64": "arm64"}

// msbuildAt returns the MSBuild.exe of version ("latest" for the newest) and arch on a Windows
// agent and the version it belongs to, or "" when it is not installed. 15.0 and later come from
// vswhere; 14.0 and 12.0 from their Build Tools folder, 4.0 from the .NET Framework.
// shortcut: 14.0, 12.0 and 4.0 are found at their default folders, not through the registry, read MSBuildToolsPath when an agent installs them elsewhere (TD-150)
func msbuildAt(version, arch string) (string, string) {
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	sub := msbuildArch[strings.ToLower(arch)]
	if version == "latest" || slices.Contains([]string{"18.0", "17.0", "16.0", "15.0"}, version) {
		if inst, v := vswhere(version); inst != "" {
			for _, dir := range []string{"Current", "15.0"} {
				if p := filepath.Join(inst, "MSBuild", dir, "Bin", sub, "MSBuild.exe"); exists(p) {
					return p, v
				}
			}
		}
	}
	for _, v := range []string{"14.0", "12.0", "4.0"} {
		if version != "latest" && version != v {
			continue
		}
		p := filepath.Join(os.Getenv("ProgramFiles(x86)"), "MSBuild", v, "Bin", sub, "MSBuild.exe")
		if v == "4.0" {
			fw := "Framework64"
			if sub == "" {
				fw = "Framework"
			}
			p = filepath.Join(os.Getenv("windir"), "Microsoft.NET", fw, "v4.0.30319", "MSBuild.exe")
		}
		if exists(p) {
			return p, v
		}
	}
	return "", ""
}

// vswhere returns the newest Visual Studio or Build Tools install with MSBuild of version
// ("latest" for any), and its version as major.0; "" when there is none or no vswhere.
func vswhere(version string) (string, string) {
	pf := os.Getenv("ProgramFiles(x86)")
	if pf == "" {
		return "", ""
	}
	args := []string{"-latest", "-products", "*", "-requires", "Microsoft.Component.MSBuild", "-format", "json"}
	if major, err := strconv.Atoi(strings.TrimSuffix(version, ".0")); err == nil {
		args = append(args, "-version", fmt.Sprintf("[%d.0,%d.0)", major, major+1))
	}
	out, err := exec.Command(filepath.Join(pf, "Microsoft Visual Studio", "Installer", "vswhere.exe"), args...).Output()
	var found []struct {
		InstallationPath    string `json:"installationPath"`
		InstallationVersion string `json:"installationVersion"`
	}
	if err != nil || json.Unmarshal(out, &found) != nil || len(found) == 0 {
		return "", ""
	}
	major, _, _ := strings.Cut(found[0].InstallationVersion, ".")
	return found[0].InstallationPath, major + ".0"
}

// VisualStudioPath is the folder of the newest Visual Studio or Build Tools install with MSBuild,
// for the visualstudio capability; "" when there is none.
func VisualStudioPath() string {
	p, _ := vswhere("latest")
	return p
}

// MSBuildPath is the newest MSBuild for the msbuild capability: on Windows the one MsBuildRun@1
// picks for latest and x86, elsewhere msbuild on PATH; "" when there is none.
func MSBuildPath() string {
	if runtime.GOOS == "windows" {
		p, _ := msbuildAt("latest", "x86")
		return p
	}
	p, _ := exec.LookPath("msbuild")
	return p
}

// buildSolutions builds each file the solution input (def when empty) matches, stopping at the
// first that fails. With issues, MSBuild's errors and warnings become issues of the step.
func buildSolutions(s *stepRun, exe, def string, props []string, extra string, projectEvents, issues bool) (string, error) {
	pattern := cmp.Or(s.inputs["solution"], def)
	files, err := globFind(s.workDir, pattern, false, false)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", fmt.Errorf("no solution or project matches %s", pattern)
	}
	args, err := splitArgs(extra)
	if err != nil {
		return "", err
	}
	runs := [][]string{}
	for _, f := range files {
		if boolInput(s, "clean", false) {
			runs = append(runs, msbuildArgs(s, f, props, args, projectEvents, true))
		}
		runs = append(runs, msbuildArgs(s, f, props, args, projectEvents, false))
	}
	for _, a := range runs {
		result, err := runMSBuild(s, append([]string{exe}, a...), filepath.Dir(a[0]), issues)
		if err != nil || result != protocol.Succeeded {
			return result, err
		}
	}
	return protocol.Succeeded, nil
}

// msbuildArgs is the MSBuild command line, without the program, that builds file, or with clean
// runs its Clean target. Node reuse is off so no MSBuild node outlives the step.
// shortcut: logProjectEvents prints MSBuild's performance summary and issues come from its console lines, add a structured logger when the run page shows project timings (TD-150)
func msbuildArgs(s *stepRun, file string, props, extra []string, projectEvents, clean bool) []string {
	a := append([]string{file, "/nologo", "/nr:false"}, props...)
	if p := s.inputs["platform"]; p != "" {
		a = append(a, "/p:Platform="+p)
	}
	if c := s.inputs["configuration"]; c != "" {
		a = append(a, "/p:Configuration="+c)
	}
	if boolInput(s, "maximumCpuCount", false) {
		a = append(a, "/m")
	}
	if projectEvents {
		a = append(a, "/clp:PerformanceSummary")
	}
	if clean {
		a = append(a, "/t:Clean")
	} else {
		if boolInput(s, "restoreNugetPackages", false) {
			a = append(a, "/restore", "/p:RestorePackagesConfig=true")
		}
		if boolInput(s, "createLogFile", false) {
			a = append(a, "/fl", "/flp:LogFile="+file+".log;Verbosity="+cmp.Or(s.inputs["logFileVerbosity"], "normal"))
		}
	}
	return append(a, extra...)
}

// msbuildLine is MSBuild's canonical error or warning line: origin(line,col): error CODE: text
// [project], where the position, the code and the project are optional.
var msbuildLine = regexp.MustCompile(`^\s*(?:\d+>)?(.*?)(?:\((\d+)[^)]*\))?\s*:\s*(?:[^:]*\s)?(error|warning)(?:\s+([A-Za-z]*\d+))?\s*:\s*(.*?)\s*(?:\[[^\]]*\])?$`)

// msbuildIssue reads line as an MSBuild error or warning.
func msbuildIssue(line string) (protocol.Issue, bool) {
	m := msbuildLine.FindStringSubmatch(line)
	if m == nil {
		return protocol.Issue{}, false
	}
	is := protocol.Issue{Type: protocol.IssueWarning, Code: m[4], Message: m[5], SourcePath: strings.TrimSpace(m[1])}
	if m[3] == "error" {
		is.Type = protocol.IssueError
	}
	is.LineNumber, _ = strconv.Atoi(m[2])
	return is, true
}

// runMSBuild is runCLI that, with issues, also turns MSBuild's error and warning lines into step
// issues, once each.
func runMSBuild(s *stepRun, argv []string, dir string, issues bool) (string, error) {
	if !issues {
		return runCLI(s, argv, dir, s.env)
	}
	s.log("##[command]" + strings.Join(argv, " "))
	var mu sync.Mutex
	seen := map[protocol.Issue]bool{} // by issue: the summary repeats a line without its node prefix
	p, err := s.procs.start(argv, dir, s.env, func(line string, cut bool) {
		s.onLine(line, cut)
		is, ok := msbuildIssue(line)
		if !ok {
			return
		}
		mu.Lock()
		first := !seen[is]
		seen[is] = true
		mu.Unlock()
		if first {
			is.Message = s.m.Mask(is.Message)
			s.addIssue(is)
		}
	}, s.lineLimit)
	if err != nil {
		return "", err
	}
	r := s.wait(p)
	switch {
	case r.err != nil:
		return "", r.err
	case r.stopped: // the executor ended the attempt and gives the result
	case r.signal != "":
		s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: "the process was ended by the signal " + r.signal})
	case r.exitCode != 0:
		s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: fmt.Sprintf("MSBuild exited with code %d", r.exitCode)})
	default:
		return protocol.Succeeded, nil
	}
	return protocol.Failed, nil
}
