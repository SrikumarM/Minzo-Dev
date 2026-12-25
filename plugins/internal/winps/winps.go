// SPDX-License-Identifier: Apache-2.0

// Package winps runs a PowerShell script in Windows PowerShell 5.1 for the Windows tasks that need a
// PowerShell-only module, such as IISAdministration, DnsServer, DhcpServer, Storage, Dism and NetSecurity.
// Parameters go in as JSON in an environment variable, never into the script text, and the result comes
// back as JSON on one marker line, so other output cannot spoil it.
package winps

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"minzo.dev/plugins/internal/task"
)

// DefaultTimeout is how long a script may run when Script.Timeout is not set.
const DefaultTimeout = 10 * time.Minute

// Script is one PowerShell run.
type Script struct {
	// Code is the PowerShell code. It reads its parameters from $params (the JSON params as objects)
	// and sets $result to what it returns: a hashtable or [pscustomobject] of plain values, using
	// Select-Object for the properties it needs, never a raw cmdlet or CIM object (those serialize slowly
	// into huge JSON). Other output and Write-Host go to the step log, WARNING: lines become step warnings.
	// It must not call exit.
	Code string
	// Module, when set, must be installed on the agent; it is imported before Code runs.
	Module string
	// Feature names what to install when Module is missing, such as "Web Server (IIS)", for the error.
	Feature string
	// Timeout stops the run after this long; zero or less means DefaultTimeout.
	Timeout time.Duration
}

// Run runs s with params (any value encoding/json takes, or nil) and decodes the script's $result into
// result (a pointer, or nil to ignore it). Errors are plain text: the script's error message, a missing
// module, or a timeout.
func Run(s Script, params, result any) error {
	if s.Module != "" && !moduleRe.MatchString(s.Module) {
		return fmt.Errorf("the PowerShell module name %q is not valid", s.Module)
	}
	marker, err := newMarker()
	if err != nil {
		return err
	}
	req, err := request(marker, s.Module, params)
	if err != nil {
		return err
	}
	command, err := encodeCommand(wrap(s.Code))
	if err != nil {
		return err
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	stdout, stderr, code, err := launch(ctx, command, []string{requestEnv + "=" + string(req)})
	kind, payload, other := parseOutput(stdout, marker)
	for _, line := range other {
		if w, ok := strings.CutPrefix(line, "WARNING: "); ok {
			task.Warning(w)
		} else {
			task.Log("%s", line)
		}
	}
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("the PowerShell script did not finish within %v", timeout)
	}
	if err != nil {
		return err
	}
	return outcome(s, kind, payload, code, string(stderr), result)
}

// launch runs powershell.exe with the encoded command and extra environment variables; code is its exit code.
// The Windows build sets it; tests replace it.
var launch func(ctx context.Context, command string, env []string) (stdout, stderr []byte, code int, err error)

// requestEnv is the environment variable the wrapper reads the request from.
const requestEnv = "MZ_PS_REQUEST"

// Limits of Windows: an environment variable holds at most 32767 characters, and so does a command line.
const (
	maxRequest = 30000
	maxCommand = 32000
)

var moduleRe = regexp.MustCompile(`^[A-Za-z0-9_]+(\.[A-Za-z0-9_]+)*$`)

// newMarker returns a random prefix for the result line; script output cannot guess it.
func newMarker() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("make the PowerShell result marker: %w", err)
	}
	return "MZPS" + hex.EncodeToString(b), nil
}

// request encodes what the wrapper reads from MZ_PS_REQUEST.
func request(marker, module string, params any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(struct {
		Marker string `json:"marker"`
		Module string `json:"module"`
		Params any    `json:"params"`
	}{marker, module, params})
	if err != nil {
		return nil, fmt.Errorf("encode the PowerShell parameters: %w", err)
	}
	if b.Len() > maxRequest {
		return nil, fmt.Errorf("the PowerShell parameters are too long; they must stay under %d characters as JSON", maxRequest)
	}
	return bytes.TrimSpace(b.Bytes()), nil
}

// wrap puts code inside the wrapper. Only code, which is the task's own constant, is part of the script
// text; the request, module name and marker reach it as data. The result and errors leave as one line each:
// <marker>:result:<json>, <marker>:error:<json string> or <marker>:nomodule:<json string>.
func wrap(code string) string {
	return `[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$InformationPreference = 'SilentlyContinue'
$mzReq = $env:` + requestEnv + ` | ConvertFrom-Json
$env:` + requestEnv + ` = $null
function Write-MzLine($kind, $value) {
  $j = 'null'
  if ($null -ne $value) { $j = ConvertTo-Json -InputObject $value -Depth 10 -Compress }
  [Console]::Out.WriteLine($mzReq.marker + ':' + $kind + ':' + $j)
}
try {
  if ($mzReq.module) {
    if (-not (Get-Module -ListAvailable -Name $mzReq.module)) { Write-MzLine 'nomodule' ([string]$mzReq.module); exit 0 }
    Import-Module -Name $mzReq.module -DisableNameChecking
  }
  $params = $mzReq.params
  $result = $null
  . {
` + code + `
  }
  Write-MzLine 'result' $result
} catch { Write-MzLine 'error' ([string]$_.Exception.Message); exit 1 }`
}

// encodeCommand writes script as -EncodedCommand takes it: base64 of UTF-16LE, which keeps every quote intact.
func encodeCommand(script string) (string, error) {
	u := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	s := base64.StdEncoding.EncodeToString(b)
	if len(s) > maxCommand {
		return "", fmt.Errorf("the PowerShell script is too long for a command line (%d characters encoded, at most %d)", len(s), maxCommand)
	}
	return s, nil
}

// parseOutput splits standard output into the last marker line's kind and JSON payload, and the other lines.
// kind is empty when no marker line was written.
func parseOutput(out []byte, marker string) (kind, payload string, other []string) {
	text := strings.TrimPrefix(string(out), "\ufeff")
	prefix := marker + ":"
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		rest, ok := strings.CutPrefix(line, prefix)
		if !ok {
			if strings.TrimSpace(line) != "" {
				other = append(other, line)
			}
			continue
		}
		k, p, ok := strings.Cut(rest, ":")
		if !ok {
			other = append(other, line)
			continue
		}
		kind, payload = k, p
	}
	return kind, payload, other
}

// outcome turns a finished run into the decoded result or a plain error.
func outcome(s Script, kind, payload string, code int, stderr string, result any) error {
	switch kind {
	case "result":
		if result == nil || strings.TrimSpace(payload) == "" {
			return nil
		}
		if err := json.Unmarshal([]byte(payload), result); err != nil {
			return fmt.Errorf("read the result of the PowerShell script: %w", err)
		}
		return nil
	case "error":
		return errors.New(jsonText(payload, "the PowerShell script failed"))
	case "nomodule":
		install := "install it first"
		if s.Feature != "" {
			install = "install the " + s.Feature + " feature first"
		}
		return fmt.Errorf("the PowerShell module %s is not installed on this agent; %s", s.Module, install)
	case "":
	default:
		return fmt.Errorf("the PowerShell script wrote an unknown result line %q", kind)
	}
	msg := PlainErrors(stderr)
	if code == 0 {
		if msg != "" {
			return fmt.Errorf("the PowerShell script ended without a result: %s", msg)
		}
		return errors.New("the PowerShell script ended without a result; it must not call exit")
	}
	if msg != "" {
		return errors.New(msg)
	}
	return fmt.Errorf("powershell.exe exited with code %d", code)
}

// jsonText decodes a JSON string, or returns def when it is not one or is empty.
func jsonText(payload, def string) string {
	var s string
	if json.Unmarshal([]byte(payload), &s) != nil || strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

var (
	clixmlError  = regexp.MustCompile(`(?s)<S S="Error">(.*?)</S>`)
	clixmlEscape = regexp.MustCompile(`_x([0-9A-Fa-f]{4})_`)
)

// PlainErrors turns PowerShell's standard error into one plain line. A "#< CLIXML" block, which
// powershell.exe writes when it runs without a console, gives its error texts with the XML and the
// _xHHHH_ escapes decoded; text before the block is kept, and the rest of the block (progress records)
// is dropped. Line breaks become spaces.
func PlainErrors(stderr string) string {
	head, block, found := strings.Cut(stderr, "#< CLIXML")
	parts := []string{head}
	if found {
		for _, m := range clixmlError.FindAllStringSubmatch(block, -1) {
			parts = append(parts, decodeEscapes(html.UnescapeString(m[1])))
		}
	}
	var lines []string
	for _, l := range strings.Split(strings.Join(parts, ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, " ")
}

// decodeEscapes decodes the _xHHHH_ escapes of PowerShell's XML, joining UTF-16 surrogate pairs.
func decodeEscapes(s string) string {
	var units []uint16
	var b strings.Builder
	flush := func() {
		b.WriteString(string(utf16.Decode(units)))
		units = units[:0]
	}
	last := 0
	for _, m := range clixmlEscape.FindAllStringSubmatchIndex(s, -1) {
		if m[0] != last {
			flush()
			b.WriteString(s[last:m[0]])
		}
		n, _ := strconv.ParseUint(s[m[2]:m[3]], 16, 16)
		units = append(units, uint16(n))
		last = m[1]
	}
	flush()
	b.WriteString(s[last:])
	return b.String()
}
