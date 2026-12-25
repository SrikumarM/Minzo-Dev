// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/cmdline"
)

// The kinds of shell, by the executable's file name.
const (
	powershell = iota // powershell or pwsh: the script goes in -EncodedCommand
	cmdShell          // cmd: the text goes after /s /c
	otherShell        // any other program: the text follows its name
)

// maxCmdLine is the longest command line cmd.exe reads.
const maxCmdLine = 8191

// scriptHead goes before the script. It is a comment, so a using statement, a param block or a #requires
// line at the top of the script still works; errors give the script's line numbers one higher.
// It also fills the start of the encoded command: cmdrun logs the first 200 characters of the command
// line, and the head keeps the script itself, which may hold a secret the agent masks only in plain
// text, out of them. TestHeadHidesScript checks that.
const scriptHead = "# The WinShell task runs the script of its cmd input, which starts on the next line.\n"

// shell is the read shell inputs.
type shell struct {
	text, executable string
	kind             int
	noProfile        bool
}

// run reads and checks every input, then runs the cmd text once with the shell.
func run(r *task.Run, sys cmdline.System) error {
	c, err := cmdline.Read()
	if err != nil {
		return err
	}
	s, err := readShell()
	if err != nil {
		return err
	}
	if err := c.Check(sys); err != nil {
		return err
	}
	exe, err := sys.LookPath(s.executable)
	if err != nil {
		return fmt.Errorf("the shell %s of the input executable was not found: %v", s.executable, err)
	}
	line, err := s.line(exe)
	if err != nil {
		return err
	}
	var fixErr func(string) string
	if s.kind == powershell {
		task.Log("PowerShell script:")
		for _, l := range strings.Split(s.text, "\n") {
			task.Log("  %s", strings.TrimSuffix(l, "\r"))
		}
		fixErr = clixmlText
	}
	start := time.Now()
	res, runErr := sys.Run(r, c.Cmd(line))
	cmdline.SetOutputs(r, sys, c, res, start, time.Now(), fixErr)
	return runErr
}

// readShell reads and checks cmd, executable and noProfile.
func readShell() (shell, error) {
	s := shell{text: task.Input("cmd"), executable: task.Input("executable")}
	if s.text == "" {
		return s, errors.New("the input cmd is required")
	}
	if strings.ContainsRune(s.text, 0) {
		return s, errors.New("the input cmd holds a NUL character")
	}
	if s.executable == "" {
		s.executable = "powershell.exe"
	}
	exe := s.executable
	switch {
	case strings.ContainsAny(exe, "\"\r\n\x00"):
		return s, errors.New("the input executable holds a quote, a line break or a NUL character")
	case strings.HasPrefix(exe, "-"):
		return s, fmt.Errorf("the input executable is %q, which starts with -", exe)
	case strings.ContainsAny(exe, `\/`):
		if err := cmdline.CheckPath("executable", exe); err != nil {
			return s, err
		}
		if !cmdline.WindowsAbs(exe) {
			return s, fmt.Errorf(`the input executable is %q; give a program name such as cmd, or an absolute path such as C:\Tools\sh.exe`, exe)
		}
	}
	base := strings.ToLower(exe[strings.LastIndexAny(exe, `\/`)+1:])
	switch strings.TrimSuffix(base, ".exe") {
	case "powershell", "pwsh":
		s.kind = powershell
	case "cmd":
		s.kind = cmdShell
	default:
		s.kind = otherShell
	}
	var err error
	if s.noProfile, _, err = task.Bool("noProfile"); err != nil {
		return s, err
	}
	if s.noProfile && s.kind == otherShell {
		return s, fmt.Errorf("the input noProfile is for PowerShell and cmd; the executable %s takes no such switch", exe)
	}
	if s.kind == cmdShell && strings.ContainsAny(s.text, "\r\n") {
		return s, errors.New("the input cmd has several lines, but cmd runs only the first; join them with & or use PowerShell")
	}
	if s.kind == otherShell && strings.ContainsAny(s.text, "\r\n") {
		return s, fmt.Errorf("the input cmd has several lines, but it goes on the command line of %s, which takes one line", exe)
	}
	return s, nil
}

// line is the command line that runs the text with the shell file exe.
func (s shell) line(exe string) (string, error) {
	line := `"` + exe + `"`
	switch s.kind {
	case powershell:
		// -NonInteractive: nobody can answer a prompt on an agent. -OutputFormat Text asks for errors as
		// text rather than the CLIXML an encoded command may get on stderr; clixmlText cleans any that comes.
		line += " -NoLogo -NonInteractive"
		if s.noProfile {
			line += " -NoProfile"
		}
		line += " -OutputFormat Text -EncodedCommand " + encodeCommand(scriptHead+s.text)
		if n := cmdline.LineLen(line); n > cmdline.MaxLine {
			return "", fmt.Errorf("the input cmd is too long: encoded for PowerShell it makes a command line of %d characters, "+
				"and Windows takes at most %d, so about 12000 characters of script; put a longer script in a file", n, cmdline.MaxLine)
		}
	case cmdShell:
		// /s /c "...": cmd takes off the outer quotes and runs the rest as written. /d skips its AutoRun commands.
		if s.noProfile {
			line += " /d"
		}
		line += ` /s /c "` + s.text + `"`
		if n := cmdline.LineLen(line); n > maxCmdLine {
			return "", fmt.Errorf("the input cmd makes a command line of %d characters; cmd reads at most %d", n, maxCmdLine)
		}
	default:
		line += " " + s.text
		if n := cmdline.LineLen(line); n > cmdline.MaxLine {
			return "", fmt.Errorf("the input cmd makes a command line of %d characters; Windows takes at most %d", n, cmdline.MaxLine)
		}
	}
	return line, nil
}

// encodeCommand is script as -EncodedCommand takes it: UTF-16LE in base64.
func encodeCommand(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(u))
	for i, v := range u {
		b[2*i], b[2*i+1] = byte(v), byte(v>>8)
	}
	return base64.StdEncoding.EncodeToString(b)
}
