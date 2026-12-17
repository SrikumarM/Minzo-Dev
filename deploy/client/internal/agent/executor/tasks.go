// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"unicode"

	"minzo.dev/minzo/internal/protocol"
)

// The script and artifact tasks of docs/tasks/ (R9, KTD12; artifacts.go).
func init() {
	taskRunners["CommandLine@1"] = runCommandLine
	taskRunners["BashScript@1"] = runBashScript
	taskRunners["PowerShellScript@1"] = runPowerShellScript
	taskRunners["PythonRun@1"] = runPythonRun
	taskRunners["ArtifactPublish@1"] = runArtifactPublish
	taskRunners["ArtifactDownload@1"] = runArtifactDownload
	taskRunners["SecureFileDownload@1"] = runSecureFileDownload
	taskRunners["FileCopy@1"] = runFileCopy
	taskRunners["FileDelete@1"] = runFileDelete
	taskRunners["FileArchive@1"] = runFileArchive
	taskRunners["FileExtract@1"] = runFileExtract
	taskRunners["PipelineCache@1"] = runPipelineCache
	taskRunners["ConfigTransform@1"] = runConfigTransform
	taskRunners["Docker@1"] = runContainer
	taskRunners["Container@1"] = runContainer      // the previous name, sent by a server older than ADR 0064
	taskRunners["ContainerImage@1"] = runContainer // the original name, sent by a server older than ADR 0053
	taskRunners["ComposeServices@1"] = runComposeServices
	taskRunners["IISSiteDeploy@1"] = runIISSiteDeploy
	taskRunners["IISSiteManage@1"] = runIISSiteManage
	taskRunners["HttpRequest@1"] = runHTTPRequest
	taskRunners["BuildArtifactPublish@1"] = runBuildArtifactPublish
	taskRunners["BuildArtifactDownload@1"] = runBuildArtifactDownload
	taskRunners["FileDecrypt@1"] = runFileDecrypt
	taskRunners["InstallGo@1"] = runInstallGo
	taskRunners["InstallNode@1"] = runInstallNode
	taskRunners["InstallPython@1"] = runInstallPython
	taskRunners["InstallJava@1"] = runInstallJava
	taskRunners["InstallDotNet@1"] = runInstallDotNet
	taskRunners["InstallNuGet@1"] = runInstallNuGet
	taskRunners["InstallTestPlatform@1"] = runInstallTestPlatform
}

func runCommandLine(_ context.Context, s *stepRun) (string, error) {
	dir := workingDir(s, s.sources)
	if runtime.GOOS == "windows" {
		// cmd.exe runs a batch file with LF line ends wrongly around labels and goto.
		text := strings.ReplaceAll(strings.ReplaceAll(s.inputs["script"], "\r\n", "\n"), "\n", "\r\n")
		file, err := writeScript(s, ".cmd", text)
		if err != nil {
			return "", err
		}
		return runScript(s, []string{"cmd.exe"}, dir, s.env, cmdExeLine(file), false)
	}
	bash, err := s.bashPath()
	if err != nil {
		return "", err
	}
	file, err := writeScript(s, ".sh", s.inputs["script"])
	if err != nil {
		return "", err
	}
	return runScript(s, []string{bash, "--noprofile", "--norc", "-e", file}, dir, s.env, "", false)
}

// cmdExeLine is the command line of CommandLine@1 on Windows, built by hand because Go's quoting
// writes \" which cmd.exe does not understand (KTD12).
func cmdExeLine(file string) string {
	return cmdScriptLine(file, "", "")
}

func runBashScript(_ context.Context, s *stepRun) (string, error) {
	env := s.env
	if v := s.inputs["bashEnvValue"]; v != "" {
		env = append(slices.Clip(env), "BASH_ENV="+v) // the last of a name wins
	}
	dir := workingDir(s, s.sources)
	if strings.EqualFold(s.inputs["targetType"], "inline") {
		bash, err := s.bashPath()
		if err != nil {
			return "", err
		}
		file, err := writeScript(s, ".sh", s.inputs["script"])
		if err != nil {
			return "", err
		}
		argv := []string{bash}
		if boolInput(s, "noProfile", true) {
			argv = append(argv, "--noprofile")
		}
		if boolInput(s, "noRc", true) {
			argv = append(argv, "--norc")
		}
		return runScript(s, append(argv, "-eo", "pipefail", filepath.ToSlash(file)), dir, env, "", false)
	}
	file, err := inputPath(s, "filePath")
	if err != nil {
		return "", err
	}
	args, err := splitArgs(s.inputs["arguments"])
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(file)
	if err != nil {
		return "", fmt.Errorf("the script file cannot be read: %w", err)
	}
	if runtime.GOOS != "windows" && fi.Mode()&0o111 != 0 {
		return runScript(s, append([]string{file}, args...), dir, env, "", false)
	}
	if runtime.GOOS != "windows" {
		s.warn(fmt.Sprintf("the script %s is not executable, so it runs with bash", file))
	}
	bash, err := s.bashPath()
	if err != nil {
		return "", err
	}
	return runScript(s, append([]string{bash, filepath.ToSlash(file)}, args...), dir, env, "", false)
}

// psPreferences are the preference inputs of PowerShellScript@1: input, variable and default.
var psPreferences = [][3]string{
	{"errorActionPreference", "ErrorActionPreference", "stop"},
	{"warningPreference", "WarningPreference", "default"},
	{"informationPreference", "InformationPreference", "default"},
	{"verbosePreference", "VerbosePreference", "default"},
	{"debugPreference", "DebugPreference", "default"},
	{"progressPreference", "ProgressPreference", "silentlyContinue"},
}

var psPreferenceValues = map[string]string{"stop": "Stop", "continue": "Continue", "silentlycontinue": "SilentlyContinue"}

func runPowerShellScript(_ context.Context, s *stepRun) (string, error) {
	inline := strings.EqualFold(s.inputs["targetType"], "inline")
	var file string
	if !inline {
		var err error
		if file, err = inputPath(s, "filePath"); err != nil {
			return "", err
		}
	}
	text, err := powerShellWrapper(s.inputs, inline, file)
	if err != nil {
		return "", err
	}
	// The BOM makes Windows PowerShell read the file as UTF-8, not in the ANSI code page.
	wrapper, err := writeScript(s, ".ps1", "\ufeff"+text)
	if err != nil {
		return "", err
	}
	exe := "pwsh"
	if runtime.GOOS == "windows" && !boolInput(s, "pwsh", false) {
		exe = "powershell.exe"
	}
	argv := []string{exe, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Unrestricted", "-Command",
		powerShellCommand(wrapper, boolInput(s, "runScriptInSeparateScope", false), boolInput(s, "ignoreLASTEXITCODE", false))}
	return runScript(s, argv, workingDir(s, s.sources), s.env, "", boolInput(s, "showWarnings", false))
}

// powerShellWrapper is the text of the wrapper file: the preferences, then the inline script or
// a call to file with the arguments.
func powerShellWrapper(in map[string]string, inline bool, file string) (string, error) {
	var b strings.Builder
	for _, p := range psPreferences {
		v := in[p[0]]
		if v == "" {
			v = p[2]
		}
		if strings.EqualFold(v, "default") {
			continue
		}
		pv, ok := psPreferenceValues[strings.ToLower(v)]
		if !ok {
			return "", fmt.Errorf("the input %s is %q: use default, stop, continue or silentlyContinue", p[0], v)
		}
		fmt.Fprintf(&b, "$%s='%s'\n", p[1], pv)
	}
	if inline {
		b.WriteString(in["script"])
	} else {
		b.WriteString(". " + psQuote(file))
		if a := in["arguments"]; a != "" {
			b.WriteString(" " + a)
		}
	}
	b.WriteString("\n")
	return b.String(), nil
}

// powerShellCommand is the -Command text that runs the wrapper file. The $LASTEXITCODE check is
// here, not in the file, because an exit N inside a dot-sourced file reaches the process as 1
// (KTD12).
func powerShellCommand(wrapper string, separateScope, ignoreExitCode bool) string {
	op := "."
	if separateScope {
		op = "&"
	}
	c := "$ErrorActionPreference='Stop'; " + op + " " + psQuote(wrapper)
	if !ignoreExitCode {
		c += `; if (Test-Path -LiteralPath variable:\LASTEXITCODE) { exit $LASTEXITCODE }`
	}
	return c
}

// psQuotes doubles each character PowerShell takes as a single quote: ' and the curly ‘ ’ ‚ ‛.
var psQuotes = strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’", "‚", "‚‚", "‛", "‛‛")

// psQuote is s as a PowerShell single-quoted string.
func psQuote(s string) string { return "'" + psQuotes.Replace(s) + "'" }

func runPythonRun(_ context.Context, s *stepRun) (string, error) {
	py := s.inputs["pythonInterpreter"]
	var err error
	switch {
	case py == "" && s.ctr != nil:
		py, err = stepLookPath(s, "python")
	case py == "":
		py, err = exec.LookPath("python")
	case s.ctr != nil: // a path inside the container
	default:
		if fi, serr := os.Stat(py); serr != nil || fi.IsDir() {
			err = fmt.Errorf("%s is not a file", py)
		}
	}
	if err != nil {
		s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: "No interpreter found: " + err.Error()})
		return protocol.Failed, nil
	}
	var file string
	if strings.EqualFold(s.inputs["scriptSource"], "inline") {
		file, err = writeScript(s, ".py", s.inputs["script"])
	} else {
		file, err = inputPath(s, "scriptPath")
	}
	if err != nil {
		return "", err
	}
	args, err := splitArgs(s.inputs["arguments"])
	if err != nil {
		return "", err
	}
	return runScript(s, append([]string{py, file}, args...), workingDir(s, s.workDir), s.env, "", false)
}

// runScript runs argv to its end and returns its result: Failed on a non-zero exit, or on a line
// on stderr with failOnStderr. With warnings, a stdout line "WARNING: <text>" is also a warning
// issue, which is how PowerShell prints a warning.
func runScript(s *stepRun, argv []string, dir string, env []string, cmdLine string, warnings bool) (string, error) {
	var tap func(string)
	if warnings {
		tap = func(line string) {
			if text, ok := strings.CutPrefix(line, "WARNING: "); ok {
				s.mu.Lock()
				s.fx.issues = append(s.fx.issues, protocol.Issue{Type: protocol.IssueWarning, Message: s.m.Mask(text)})
				s.mu.Unlock()
			}
		}
	}
	return runTapped(s, argv, dir, env, cmdLine, tap)
}

// runTapped is runScript that also hands each stdout line to tap, when tap is set.
func runTapped(s *stepRun, argv []string, dir string, env []string, cmdLine string, tap func(string)) (string, error) {
	return runLines(s, argv, dir, env, cmdLine, s.onLine, tap)
}

// runLines is runTapped that sends each output line to onLine instead of s.onLine.
func runLines(s *stepRun, argv []string, dir string, env []string, cmdLine string, onLine func(string, bool), tap func(string)) (string, error) {
	var stderr atomic.Bool
	onOut := onLine
	if tap != nil {
		onOut = func(line string, cut bool) {
			onLine(line, cut)
			tap(line)
		}
	}
	p, err := s.start(argv, dir, env, onOut, procOpts{cmdLine: cmdLine,
		onStderr: func(line string, cut bool) {
			stderr.Store(true)
			onLine(line, cut)
		}})
	if err != nil {
		return "", err
	}
	r := s.wait(p)
	if r.err == nil && r.signal == "" && !r.stopped {
		s.mu.Lock()
		s.exitCode, s.hasExit = r.exitCode, true
		s.mu.Unlock()
	}
	switch {
	case r.err != nil:
		return "", r.err
	case r.stopped: // the executor ended the attempt and gives the result
	case r.signal != "":
		s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: "the process was ended by the signal " + r.signal})
	case r.exitCode != 0:
		s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: fmt.Sprintf("the process exited with code %d", r.exitCode)})
	case stderr.Load() && !s.isPlugin() && boolInput(s, "failOnStderr", false):
		s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: "the process wrote to stderr and failOnStderr is set"})
	default:
		return protocol.Succeeded, nil
	}
	return protocol.Failed, nil
}

// writeScript writes text to a new file with extension ext in Agent.TempDirectory (R12).
func writeScript(s *stepRun, ext, text string) (string, error) {
	f, err := writeTemp(s.temp, "script-*"+ext, []byte(text))
	if err != nil {
		return "", fmt.Errorf("write the script file: %w", err)
	}
	return f, nil
}

// workingDir is the workingDirectory input, relative to System.DefaultWorkingDirectory, or def when it is empty.
func workingDir(s *stepRun, def string) string {
	if d := s.inputs["workingDirectory"]; d != "" {
		return s.underWorkDir(d)
	}
	return def
}

// inputPath is the file path input name, relative to System.DefaultWorkingDirectory.
func inputPath(s *stepRun, name string) (string, error) {
	p := s.inputs[name]
	if p == "" {
		return "", fmt.Errorf("the input %s is required", name)
	}
	return s.underWorkDir(p), nil
}

// underWorkDir is path p, relative to System.DefaultWorkingDirectory.
func (s *stepRun) underWorkDir(p string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(s.workDir, p)
	}
	return p
}

func boolInput(s *stepRun, name string, def bool) bool {
	switch v := s.inputs[name]; {
	case strings.EqualFold(v, "true"):
		return true
	case strings.EqualFold(v, "false"):
		return false
	}
	return def
}

// splitArgs splits an arguments input into words at white space. A pair of ' or " quotes groups
// its text into the word and is removed; there are no escapes, so Windows paths keep their
// backslashes.
func splitArgs(s string) ([]string, error) {
	var out []string
	var word strings.Builder
	var quote rune
	inWord := false
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case unicode.IsSpace(r):
			if inWord {
				out, inWord = append(out, word.String()), false
				word.Reset()
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("the arguments have an unclosed %c quote", quote)
	}
	if inWord {
		out = append(out, word.String())
	}
	return out, nil
}
