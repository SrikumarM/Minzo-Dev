// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/mask"
	"github.com/batikair/pipelines/internal/protocol"
)

func TestParseLogCmdSetVariable(t *testing.T) {
	c := parseLogCmd("##CI[Task.SetVariable Variable=x;IsOutput=TRUE]1")
	if c.Kind != logCmdOK || c.Name != "task.setvariable" || c.Variable != "x" || !c.IsOutput || c.IsSecret || c.Message != "1" {
		t.Fatalf("parsed %+v", c)
	}
	if c := parseLogCmd("##ci[task.setvariable variable=x;isSecret=yes]v"); c.Kind != logCmdMalformed || !c.IsSecret {
		t.Fatalf("a bad isSecret must be malformed and still secret: %+v", c)
	}
	if c := parseLogCmd("##ci[task.setvariable]v"); c.Kind != logCmdMalformed {
		t.Fatalf("no variable: %+v", c)
	}
}

func TestParseLogCmdLogIssue(t *testing.T) {
	c := parseLogCmd("  ##ci[task.logissue type=error;sourcepath=a.ps1;linenumber=11;code=E1]bad")
	want := logIssue{Type: "error", Message: "bad", SourcePath: "a.ps1", LineNumber: 11, Code: "E1"}
	if c.Kind != logCmdOK || c.Issue != want {
		t.Fatalf("parsed %+v", c)
	}
	for _, line := range []string{
		"##ci[task.logissue]no type",
		"##ci[task.logissue type=info]x",
		"##ci[task.logissue type=error;linenumber=x]x",
	} {
		if c := parseLogCmd(line); c.Kind != logCmdMalformed {
			t.Errorf("%q parsed %+v", line, c)
		}
	}
}

func TestParseLogCmdEscapes(t *testing.T) {
	c := parseLogCmd("##ci[task.setvariable variable=v;issecret=false]a%3Bb%0Dc%0Ad%5De%25f%253B%3b%zz%")
	if c.Kind != logCmdOK || c.Message != "a;b\rc\nd]e%f%3B;%zz%" {
		t.Fatalf("message %q (%+v)", c.Message, c)
	}
	c = parseLogCmd("##ci[task.logissue type=warning;sourcepath=x%3By%5D.ts]m")
	if c.Issue.SourcePath != "x;y].ts" {
		t.Fatalf("property %q", c.Issue.SourcePath)
	}
}

func TestParseLogCmdKinds(t *testing.T) {
	for line, kind := range map[string]logCmdKind{
		"hello":                             logCmdText,
		"echo ##ci[task.setsecret]x":        logCmdText,
		"##ci[build.addbuildtag]x":          logCmdUnsupported,
		"##ci[nope.nope]y":                  logCmdMalformed,
		"##ci[task.setvariable variable=x":  logCmdMalformed,
		"##ci[task.setvariable variable]x":  logCmdMalformed,
		"##ci[task.prependpath] ":           logCmdMalformed,
		"##ci[task.prependpath]/opt/bin":    logCmdOK,
		"##ci[task.setprogress value=40]4":  logCmdOK,
		"\t##[Group]Restore":                logCmdOK,
		"##[nope]x":                         logCmdMalformed,
		"##[warning":                        logCmdMalformed,
		"##ci[task.complete result=Failed]": logCmdOK,
	} {
		if c := parseLogCmd(line); c.Kind != kind {
			t.Errorf("%q: kind %d, want %d (%+v)", line, c.Kind, kind, c)
		}
	}
}

func TestParseLogCmdComplete(t *testing.T) {
	if c := parseLogCmd("##ci[task.complete]done"); c.Kind != logCmdOK || c.Result != protocol.Succeeded {
		t.Fatalf("no result: %+v", c)
	}
	if c := parseLogCmd("##ci[task.complete result=succeededwithissues]"); c.Result != protocol.SucceededWithIssues {
		t.Fatalf("result %q", c.Result)
	}
	if c := parseLogCmd("##ci[task.complete result=Canceled]"); c.Kind != logCmdMalformed {
		t.Fatalf("Canceled: %+v", c)
	}
}

// Covers AE4: the setter line, later lines and the encoded forms all show ***.
func TestProcessLogLineSetSecret(t *testing.T) {
	m := mask.New()
	text, keep, c := processLogLine("##ci[task.setsecret]s3cr3t", false, m, false)
	if !keep || c.Kind != logCmdOK || strings.Contains(text, "s3cr3t") {
		t.Fatalf("setter line %q keep=%v %+v", text, keep, c)
	}
	for _, line := range []string{"token=s3cr3t", base64.StdEncoding.EncodeToString([]byte("s3cr3t"))} {
		if text, _, _ := processLogLine(line, false, m, false); strings.Contains(text, "s3cr3t") || !strings.Contains(text, "***") {
			t.Errorf("%q logged as %q", line, text)
		}
	}
}

// Covers AE18: neither the decoded nor the escaped value appears.
func TestProcessLogLineEscapedSecret(t *testing.T) {
	m := mask.New()
	text, _, c := processLogLine("##ci[task.setvariable variable=pw;isSecret=true]p%3Bw%25d", false, m, false)
	if c.Message != "p;w%d" || strings.Contains(text, "p%3Bw%25d") {
		t.Fatalf("setter line %q, value %q", text, c.Message)
	}
	for _, line := range []string{"pw=p;w%d", "url=" + url.QueryEscape("p;w%d"), "path=" + url.PathEscape("p;w%d")} {
		if text, _, _ := processLogLine(line, false, m, false); strings.Contains(text, "w%") {
			t.Errorf("%q logged as %q", line, text)
		}
	}
}

func TestProcessLogLineIssueMasked(t *testing.T) {
	m := mask.New("tok")
	_, _, c := processLogLine("##ci[task.logissue type=error;sourcepath=tok.ps1;code=tok]bad tok", false, m, false)
	if c.Issue.Message != "bad ***" || c.Issue.SourcePath != "***.ps1" || c.Issue.Code != "***" {
		t.Fatalf("issue %+v", c.Issue)
	}
}

func TestProcessLogLineDebug(t *testing.T) {
	m := mask.New()
	if _, keep, _ := processLogLine("##[debug]cache key", false, m, false); keep {
		t.Fatal("debug line kept without System.Debug")
	}
	if text, keep, _ := processLogLine("##[debug]cache key", false, m, true); !keep || text != "##[debug]cache key" {
		t.Fatalf("debug line %q keep=%v", text, keep)
	}
	if text, keep, c := processLogLine("##[warning]slow", false, m, false); !keep || text != "##[warning]slow" || c.Name != "warning" {
		t.Fatalf("warning line %q keep=%v %+v", text, keep, c)
	}
}

// A malformed task.setvariable masks its value when it asks for a secret or cannot say it does
// not; other malformed lines mask nothing.
func TestProcessLogLineMalformedSecret(t *testing.T) {
	for _, line := range []string{
		"##ci[task.setvariable variable=pw;issecret]hunter2",
		"##ci[task.setvariable variable=pw;issecret=true;bogus]hunter2",
		"##ci[task.setvariable variable=pw;bogus;isSecret=true]hunter2",
		"##ci[task.setvariable\tvariable=pw;issecret=true]hunter2",
		"##ci[ task.setvariable variable=pw;issecret=true]hunter2",
	} {
		m := mask.New()
		text, _, c := processLogLine(line, false, m, false)
		if c.Kind != logCmdMalformed || !c.IsSecret || strings.Contains(text, "hunter2") || m.Mask("hunter2") != "***" {
			t.Errorf("%q: %+v logged as %q", line, c, text)
		}
	}
	m := mask.New()
	for _, line := range []string{
		"##ci[task.setvariable variable=x;bogus]blue",
		"##ci[task.setvariable variable=x;issecret=false;bogus]blue",
		"##ci[task.logissue type=info;issecret=true]blue",
		"##ci[nope.nope issecret=true]blue",
	} {
		if text, _, c := processLogLine(line, false, m, false); c.Kind != logCmdMalformed || text != line {
			t.Errorf("%q: %+v logged as %q", line, c, text)
		}
	}
}
