// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"minzo.dev/minzo/internal/mask"
	"minzo.dev/minzo/internal/protocol"
)

// logCmdKind says what a step's output line is to the logging command parser.
type logCmdKind int

const (
	logCmdText        logCmdKind = iota // not a command: plain output
	logCmdOK                            // a command this agent applies
	logCmdUnsupported                   // a documented command that needs a later milestone
	logCmdMalformed                     // looks like a command but is unknown or cannot be read
)

// logCmd is one parsed `##mz[...]` or `##[...]` line. The parser applies nothing: the executor
// buffers the effects of OK commands and applies them after the step.
type logCmd struct {
	Kind   logCmdKind
	Name   string // area.action lower-cased, or the formatting name for ##[name]
	Format bool   // a ##[name] formatting line
	Reason string // why the line is malformed
	// Props holds the decoded properties, keyed by lower-cased name.
	Props   map[string]string
	Message string // decoded message

	// task.setvariable
	Variable                       string
	IsSecret, IsOutput, IsReadOnly bool
	// task.logissue, its strings already masked by processLogLine
	Issue logIssue
	// task.complete
	Result string
	// task.restart, in seconds
	Delay, PostDelay int

	escaped string // the message as printed, before decoding
}

// logIssue is a task.logissue issue.
type logIssue struct {
	Type       string // error or warning
	Message    string
	SourcePath string
	LineNumber int
	Code       string
}

// logCmdsUnsupported are documented commands that need a later milestone; they warn and do not
// fail the step.
var logCmdsUnsupported = map[string]bool{
	"task.uploadfile": true, "task.addattachment": true, "task.uploadsummary": true,
	"artifact.upload": true, "build.updatebuildnumber": true, "build.addbuildtag": true,
	"build.uploadlog": true,
}

// maxRestartDelay is the longest delay and postDelay of task.restart, in seconds.
const maxRestartDelay = 3600

var logFormatNames = map[string]bool{
	"group": true, "endgroup": true, "section": true, "warning": true, "error": true,
	"debug": true, "command": true,
}

// parseLogCmd parses one output line. Whitespace may precede the prefix, and the prefix, command
// and property names are case-insensitive.
func parseLogCmd(line string) logCmd {
	s := strings.TrimLeftFunc(line, unicode.IsSpace)
	switch {
	case len(s) >= 5 && strings.EqualFold(s[:5], "##mz["):
		return parseCICmd(s[5:])
	case strings.HasPrefix(s, "##["):
		end := strings.IndexByte(s, ']')
		if end < 0 {
			return logCmd{Kind: logCmdMalformed, Format: true, Reason: "the command has no closing ]"}
		}
		c := logCmd{Kind: logCmdOK, Format: true, Name: strings.ToLower(s[3:end]), Message: s[end+1:]}
		if !logFormatNames[c.Name] {
			c.Kind, c.Reason = logCmdMalformed, "unknown formatting command ##["+c.Name+"]"
		}
		return c
	}
	return logCmd{Kind: logCmdText}
}

func parseCICmd(s string) logCmd {
	end := strings.IndexByte(s, ']')
	if end < 0 {
		return logCmd{Kind: logCmdMalformed, Reason: "the command has no closing ]"}
	}
	header, raw := s[:end], s[end+1:]
	name, props, _ := strings.Cut(header, " ")
	c := logCmd{Kind: logCmdOK, Name: strings.ToLower(strings.TrimSpace(name)), Props: map[string]string{},
		Message: decodeLogCmd(raw), escaped: raw}
	var bad string // the first error
	for _, p := range strings.Split(props, ";") {
		if strings.TrimSpace(p) == "" {
			continue
		}
		k, v, ok := strings.Cut(p, "=")
		if !ok && bad == "" {
			bad = "property " + strconv.Quote(strings.TrimSpace(p)) + " has no ="
		}
		// A property without = is kept with an empty value, so a bare isSecret reads as a bad one.
		c.Props[strings.ToLower(strings.TrimSpace(k))] = decodeLogCmd(v)
	}
	if bad != "" && c.Name != "task.setvariable" {
		return c.maybeSecret(header).malformed(bad)
	}
	switch c.Name {
	case "task.setvariable":
		c.Variable = strings.TrimSpace(c.Props["variable"])
		var badSecret string
		c.IsSecret, badSecret = logCmdBool(c.Props, "issecret", "")
		if badSecret != "" {
			c.IsSecret = true
		}
		bad = cmp.Or(bad, badSecret)
		c.IsOutput, bad = logCmdBool(c.Props, "isoutput", bad)
		c.IsReadOnly, bad = logCmdBool(c.Props, "isreadonly", bad)
		switch {
		case bad != "":
			return c.malformed(bad)
		case c.Variable == "":
			return c.malformed("task.setvariable needs a variable property")
		}
	case "task.setsecret", "task.setprogress":
	case "task.logissue":
		c.Issue = logIssue{Type: strings.ToLower(c.Props["type"]), Message: c.Message,
			SourcePath: c.Props["sourcepath"], Code: c.Props["code"]}
		if c.Issue.Type != protocol.IssueError && c.Issue.Type != protocol.IssueWarning {
			return c.malformed("task.logissue type must be error or warning")
		}
		for _, key := range []string{"linenumber", "columnnumber"} {
			if v, ok := c.Props[key]; ok {
				i, err := strconv.Atoi(strings.TrimSpace(v))
				if err != nil || i < 0 {
					return c.malformed("task.logissue " + key + " must be a number")
				}
				if key == "linenumber" { // the column is checked, not kept
					c.Issue.LineNumber = i
				}
			}
		}
	case "task.complete":
		c.Result = protocol.Succeeded
		if v, ok := c.Props["result"]; ok {
			c.Result = ""
			for _, r := range []string{protocol.Succeeded, protocol.SucceededWithIssues, protocol.Failed} {
				if strings.EqualFold(strings.TrimSpace(v), r) {
					c.Result = r
				}
			}
			if c.Result == "" {
				return c.malformed("task.complete result must be Succeeded, SucceededWithIssues or Failed")
			}
		}
	case "task.prependpath":
		if strings.TrimSpace(c.Message) == "" {
			return c.malformed("task.prependpath needs a folder")
		}
	case "task.restart":
		for _, p := range []struct {
			key string
			dst *int
		}{{"delay", &c.Delay}, {"postDelay", &c.PostDelay}} {
			key, dst := p.key, p.dst
			if v, ok := c.Props[strings.ToLower(key)]; ok {
				n, err := strconv.Atoi(strings.TrimSpace(v))
				if err != nil || n < 0 || n > maxRestartDelay {
					return c.malformed(fmt.Sprintf("task.restart %s must be a number of seconds from 0 to %d", key, maxRestartDelay))
				}
				*dst = n
			}
		}
	default:
		if logCmdsUnsupported[c.Name] {
			c.Kind = logCmdUnsupported
			return c
		}
		return c.maybeSecret(header).malformed("unknown command " + c.Name)
	}
	return c
}

// maybeSecret marks c secret when its header mentions task.setvariable and isSecret: a
// task.setvariable too broken to name itself, such as one with a tab after the name or a space
// after the prefix, cannot say that its value is not secret.
func (c logCmd) maybeSecret(header string) logCmd {
	h := strings.ToLower(header)
	c.IsSecret = strings.Contains(h, "task.setvariable") && strings.Contains(h, "issecret")
	return c
}

func (c logCmd) malformed(reason string) logCmd {
	c.Kind, c.Reason = logCmdMalformed, reason
	return c
}

// logCmdBool reads boolean property key, which is true or false and defaults to false. bad keeps
// the first error.
func logCmdBool(props map[string]string, key, bad string) (bool, string) {
	v, ok := props[key]
	if !ok {
		return false, bad
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true":
		return true, bad
	case "false":
		return false, bad
	}
	if bad == "" {
		bad = key + " must be true or false"
	}
	return false, bad
}

// decodeLogCmd decodes the escapes of docs/logging-commands.md in one pass, so %253B stays %3B.
func decodeLogCmd(s string) string { return logCmdUnescaper.Replace(s) }

var logCmdUnescaper = strings.NewReplacer("%3B", ";", "%3b", ";", "%0D", "\r", "%0d", "\r",
	"%0A", "\n", "%0a", "\n", "%5D", "]", "%5d", "]", "%25", "%")

// processLogLine runs one output line through the parser and then the masker. A secret the line
// sets is added to m first, so the line that carries it is masked too, in its decoded and its
// escaped form; that holds for a malformed task.setvariable as well, unless it says isSecret is
// false. cut says the line splitter cut the line. It returns the masked line cut for the log,
// whether to log it (a ##[debug] line is kept only when debug is set), and the command for the
// executor to apply.
func processLogLine(line string, cut bool, m *mask.Masker, debug bool) (text string, keep bool, c logCmd) {
	c = parseLogCmd(line)
	if c.Name == "task.setsecret" || c.IsSecret {
		m.Add(c.Message, c.escaped)
	}
	if c.Kind == logCmdOK && c.Name == "task.logissue" {
		c.Issue.Message, c.Issue.SourcePath, c.Issue.Code = m.Mask(c.Issue.Message), m.Mask(c.Issue.SourcePath), m.Mask(c.Issue.Code)
	}
	if c.Format && c.Kind == logCmdOK && c.Name == "debug" && !debug {
		return "", false, c
	}
	return m.MaskLine(line, cut), true, c
}
