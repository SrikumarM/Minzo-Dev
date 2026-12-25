// SPDX-License-Identifier: Apache-2.0

// Package iis is what the WinIis tasks share: the checks of IIS names, virtual paths, folders and accounts,
// the connectAs inputs of WinIisWebApplication and WinIisVirtualDirectory, and the check that IIS is installed.
package iis

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"minzo.dev/plugins/windows/internal/check"
)

// NotInstalled is the error on a machine without IIS.
const NotInstalled = "IIS is not installed on this machine: there is no W3SVC service. Install the Web Server (IIS) role " +
	"with IIS Management Scripts and Tools (Install-WindowsFeature Web-Server, Web-Scripting-Tools on a server, or the " +
	"Internet Information Services feature on a client), or run the step on an agent on an IIS server"

const (
	// scriptingTools is what to install when the IISAdministration module is missing.
	scriptingTools = "IIS Management Scripts and Tools (Web-Scripting-Tools on Windows Server, IIS-ManagementScriptingTools on Windows 10 and 11)"
	needsAdmin     = "reading or changing the IIS configuration needs an agent running as administrator, as only administrators may read applicationHost.config"
)

// BadNameChars are refused in site and pool names by WinIisWebsite, WinIisWebsiteInfo and WinIisWebAppPoolInfo:
// those IIS refuses, plus quotes and wildcards, so a name is never read as anything but itself.
const BadNameChars = `\/?;:@&=+$,|"<>*[]'%#`

// CheckName fails when v, the value of input, is not a plain IIS name.
func CheckName(input, v string) error {
	if err := check.Line(input, v); err != nil {
		return err
	}
	if strings.ContainsAny(v, BadNameChars) || strings.HasPrefix(v, "-") || len(v) > 255 {
		return fmt.Errorf(`the input %s is %q; a name has at most 255 characters, does not start with -, and holds none of %s`, input, v, BadNameChars)
	}
	return nil
}

// objectBad are the characters IIS refuses in a site or application pool name, plus % and a backtick.
const objectBad = `\/?;:@&=+$,|"<>*%` + "`"

// ObjectName fails when v, a site or application pool name given in input, is not one IIS takes.
func ObjectName(input, v string) error {
	if err := check.Line(input, v); err != nil {
		return err
	}
	if strings.ContainsAny(v, objectBad) || strings.HasPrefix(v, "-") || utf8.RuneCountInString(v) > 256 || strings.Trim(v, ". ") == "" {
		return fmt.Errorf(`the input %s is %q, which is not a valid IIS name: at most 256 characters, not starting with -, not only dots and spaces, and none of \ / ? ; : @ & = + $ , | " < > * %% or a backtick`, input, v)
	}
	return nil
}

// segmentBad are the characters refused in one part of a virtual path: they break URLs or file names.
const segmentBad = `\?*:|"<>%&+#;$` + "`"

// VirtualPath turns v, a path under a site such as api or /api/v1 given in input, into the IIS form /api/v1.
// One leading and one trailing / are dropped. The site's root is refused: it is the site itself.
func VirtualPath(input, v string) (string, error) {
	if err := check.Line(input, v); err != nil {
		return "", err
	}
	p := strings.TrimSuffix(strings.TrimPrefix(v, "/"), "/")
	if p == "" {
		return "", fmt.Errorf("the input %s is %q; give a path under the site, such as api or api/v1, not the site's root", input, v)
	}
	if utf8.RuneCountInString(p) > 260 {
		return "", fmt.Errorf("the input %s is longer than 260 characters", input)
	}
	for _, seg := range strings.Split(p, "/") {
		bad := ""
		switch {
		case seg == "":
			bad = "it cannot hold an empty part, as in a//b"
		case seg == "." || seg == "..":
			bad = "it cannot hold . or .. parts"
		case strings.ContainsAny(seg, segmentBad):
			bad = `it cannot hold \ ? * : | " < > % & + # ; $ or a backtick`
		case strings.HasPrefix(seg, "-"):
			bad = "a part of it cannot start with -"
		case strings.TrimSpace(seg) != seg:
			bad = "a part of it cannot start or end with a space"
		}
		if bad != "" {
			return "", fmt.Errorf("the input %s is %q; %s", input, v, bad)
		}
	}
	return "/" + p, nil
}

var (
	driveRoot = regexp.MustCompile(`^[A-Za-z]:\\`)
	uncRoot   = regexp.MustCompile(`^\\\\[^\\]+\\[^\\]+`)
	// envRoot is a path starting with an environment variable, as IIS's own %SystemDrive%\inetpub\wwwroot.
	envRoot = regexp.MustCompile(`^%[A-Za-z_][A-Za-z0-9_()]*%\\`)
)

// PhysicalPath checks p, a folder given in input, and returns it with \ separators and no trailing \.
// It takes C:\path, \\server\share\path and %Variable%\path; this check does not depend on the agent's OS.
func PhysicalPath(input, p string) (string, error) {
	bad := func(why string) (string, error) { return "", fmt.Errorf("the input %s is %q; %s", input, p, why) }
	if err := check.Line(input, p); err != nil {
		return "", err
	}
	s := strings.ReplaceAll(p, "/", `\`)
	if strings.HasPrefix(s, `\\.\`) || strings.HasPrefix(s, `\\?\`) {
		return bad(`device paths starting \\.\ or \\?\ are refused`)
	}
	var root string
	switch {
	case driveRoot.MatchString(s):
		root = s[:3]
	case uncRoot.MatchString(s):
		root = uncRoot.FindString(s)
	case envRoot.MatchString(s):
		root = envRoot.FindString(s)
	default:
		return bad(`give an absolute folder, such as C:\inetpub\app, \\server\share\app or %SystemDrive%\inetpub\app`)
	}
	if len(s) > 260 {
		return bad("it is longer than 260 characters")
	}
	if strings.ContainsAny(root[2:], `<>:"|?*`) {
		return bad(`it holds one of < > : " | ? *`)
	}
	for _, seg := range strings.Split(s[len(root):], `\`) {
		switch {
		case seg == "." || seg == "..":
			return bad("it cannot hold . or .. parts")
		case strings.ContainsAny(seg, `<>:"|?*`):
			return bad(`it holds one of < > : " | ? *`)
		case device(seg):
			return bad(seg + " is a device name, such as CON or NUL")
		}
	}
	if len(s) > 3 {
		s = strings.TrimRight(s, `\`)
	}
	return s, nil
}

// device reports a name Windows opens as a device in any folder, also with an extension.
func device(seg string) bool {
	base, _, _ := strings.Cut(strings.ToUpper(seg), ".")
	switch base = strings.TrimRight(base, " "); base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	return len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && '0' <= base[3] && base[3] <= '9'
}

// Local reports a path the agent can test for: not a share, which may need the connectAs account.
func Local(p string) bool { return !strings.HasPrefix(p, `\\`) }

// SamePath compares two folders as Windows does: without case, / as \, and no trailing \.
func SamePath(a, b string) bool {
	norm := func(s string) string {
		s = strings.ReplaceAll(s, "/", `\`)
		if len(s) > 3 {
			s = strings.TrimRight(s, `\`)
		}
		return s
	}
	return a != "" && strings.EqualFold(norm(a), norm(b))
}

var domainRe = regexp.MustCompile(`^(\.|[A-Za-z0-9][A-Za-z0-9.-]{0,254})$`)

// Account checks the username input: user, .\user, DOMAIN\user or user@dns.domain.
func Account(v string) error {
	bad := fmt.Errorf(`the input username is %q; give user, .\user, DOMAIN\user or user@dns.domain`, v)
	if err := check.Line("username", v); err != nil {
		return err
	}
	if strings.HasPrefix(v, "-") {
		return bad
	}
	if d, u, ok := strings.Cut(v, `\`); ok {
		if !domainRe.MatchString(d) || check.Account("username", u, 104) != nil {
			return bad
		}
		return nil
	}
	if u, d, ok := strings.Cut(v, "@"); ok {
		if check.Account("username", u, 104) != nil || !domainRe.MatchString(d) || !strings.Contains(d, ".") {
			return bad
		}
		return nil
	}
	if check.Account("username", v, 104) != nil {
		return bad
	}
	return nil
}

// validPassword checks a password without ever putting it in the error.
func validPassword(p string) error {
	switch {
	case strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return errors.New("the input password holds a new line or another control character")
	case !utf8.ValidString(p):
		return errors.New("the input password is not valid UTF-8 text")
	case utf8.RuneCountInString(p) > 256:
		return errors.New("the input password is longer than 256 characters")
	}
	return nil
}

// ConnectAs is the account IIS uses to reach the content: pass_through when userName is empty.
func ConnectAs(userName string) string {
	if userName == "" {
		return "pass_through"
	}
	return "specific_user"
}
