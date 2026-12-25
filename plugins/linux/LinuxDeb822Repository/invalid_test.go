// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

var valid = map[string]string{"NAME": "Docker CE", "TYPES": "deb", "URIS": "https://download.example.com/linux/debian",
	"SUITES": "trixie", "COMPONENTS": "stable", "SIGNEDBY": "https://download.example.com/gpg", "ARCHITECTURES": "amd64",
	"LANGUAGES": "en", "TARGETS": "Packages", "INCLUDE": "tool", "EXCLUDE": "other", "ENABLED": "true",
	"DATEMAXFUTURE": "60", "INRELEASEPATH": "InRelease", "MODE": "0644", "DIFF": "true"}

func with(kv ...string) map[string]string { return negtest.With(valid, kv...) }

func invalidCases() []negtest.Case {
	cases := []negtest.Case{
		{"name missing", with("NAME", ""), "name is required"},
		{"name spaces", with("NAME", "   "), "name is required"},
		{"name only a newline", with("NAME", "\n"), "name is required"},
		{"name slash", with("NAME", "a/b"), "input name"},
		{"name dot dot", with("NAME", ".."), "input name"},
		{"name traversal", with("NAME", "../../cron.d/x"), "input name"},
		{"name two lines", with("NAME", "a\nTrusted: yes"), "input name"},
		{"name colon", with("NAME", "a: b"), "input name"},
		{"state unknown", with("STATE", "gone"), "input state"},
		{"types rpm", with("TYPES", "rpm"), "input types"},
		{"types upper", with("TYPES", "DEB"), "input types"},
		{"uris missing", with("URIS", ""), "uris is required"},
		{"uris only spaces", with("URIS", "  \n "), "uris is required"},
		{"uris no scheme", with("URIS", "download.example.com"), "input uris"},
		{"uris user info", with("URIS", "https://user:secret@download.example.com/"), "input uris"},
		{"uris bracket", with("URIS", "https://download.example.com/[x]"), "input uris"},
		{"uris dash", with("URIS", "-x"), "input uris"},
		{"suites missing", with("SUITES", ""), "suites is required"},
		{"suites mixed", with("SUITES", "trixie ./", "COMPONENTS", ""), "input suites"},
		{"flat with components", with("SUITES", "./"), "input components"},
		{"components missing", with("COMPONENTS", ""), "input components"},
		{"suites colon", with("SUITES", "trixie:"), "input suites"},
		{"components dash", with("COMPONENTS", "-main"), "input components"},
		{"architectures upper", with("ARCHITECTURES", "AMD64"), "input architectures"},
		{"languages slash", with("LANGUAGES", "en/x"), "input languages"},
		{"targets colon", with("TARGETS", "Packages:"), "input targets"},
		{"include upper", with("INCLUDE", "Tool"), "input include"},
		{"exclude star", with("EXCLUDE", "tool*"), "input exclude"},
		{"inreleasePath two", with("INRELEASEPATH", "a b"), "input inreleasePath"},
		{"inreleasePath dash", with("INRELEASEPATH", "-a"), "input inreleasePath"},
		{"signedBy http", with("SIGNEDBY", "http://download.example.com/gpg"), "input signedBy"},
		{"signedBy ftp", with("SIGNEDBY", "ftp://download.example.com/gpg"), "input signedBy"},
		{"signedBy file URL", with("SIGNEDBY", "file:///etc/passwd"), "input signedBy"},
		{"signedBy hostless", with("SIGNEDBY", "https:///gpg"), "input signedBy"},
		{"signedBy user info", with("SIGNEDBY", "https://u:p@download.example.com/gpg"), "input signedBy"},
		{"signedBy URL with space", with("SIGNEDBY", "https://download.example.com/a b"), "input signedBy"},
		{"signedBy relative path", with("SIGNEDBY", "keyrings/x.gpg"), "input signedBy"},
		{"signedBy root", with("SIGNEDBY", "/"), "input signedBy"},
		{"signedBy dot dot", with("SIGNEDBY", "/etc/../x.gpg"), "input signedBy"},
		{"signedBy path with space", with("SIGNEDBY", "/etc/a b.gpg"), "input signedBy"},
		{"signedBy short id", with("SIGNEDBY", "0123456789ABCDEF"), "input signedBy"},
		{"signedBy word", with("SIGNEDBY", "docker"), "input signedBy"},
		{"signedBy open key", with("SIGNEDBY", "-----BEGIN PGP PUBLIC KEY BLOCK-----\nabc"), "input signedBy"},
		{"signedBy two keys", with("SIGNEDBY", armored+"\n"+armored), "input signedBy"},
		{"enabled yes", with("ENABLED", "yes"), "input enabled"},
		{"trusted 1", with("TRUSTED", "1"), "input trusted"},
		{"pdiffs maybe", with("PDIFFS", "maybe"), "input pdiffs"},
		{"byHash force", with("BYHASH", "force"), "input byHash"},
		{"allowInsecure on", with("ALLOWINSECURE", "on"), "input allowInsecure"},
		{"allowWeak no", with("ALLOWWEAK", "no"), "input allowWeak"},
		{"allowDowngradeToInsecure x", with("ALLOWDOWNGRADETOINSECURE", "x"), "input allowDowngradeToInsecure"},
		{"checkValidUntil x", with("CHECKVALIDUNTIL", "x"), "input checkValidUntil"},
		{"checkDate x", with("CHECKDATE", "x"), "input checkDate"},
		{"dateMaxFuture word", with("DATEMAXFUTURE", "abc"), "input dateMaxFuture"},
		{"dateMaxFuture negative", with("DATEMAXFUTURE", "-1"), "input dateMaxFuture"},
		{"dateMaxFuture huge", with("DATEMAXFUTURE", "99999999999999999999"), "input dateMaxFuture"},
		{"dateMaxFuture big", with("DATEMAXFUTURE", "2147483648"), "input dateMaxFuture"},
		{"mode word", with("MODE", "abc"), "input mode"},
		{"mode not octal", with("MODE", "0899"), "input mode"},
		{"mode negative", with("MODE", "-1"), "input mode"},
		{"mode setuid", with("MODE", "4644"), "input mode"},
		{"diff yes", with("DIFF", "yes"), "input diff"},
	}
	for _, p := range negtest.Injections {
		for in, want := range map[string]string{"NAME": "input name", "URIS": "input uris", "SUITES": "input suites",
			"COMPONENTS": "input components", "ARCHITECTURES": "input architectures", "LANGUAGES": "input languages",
			"TARGETS": "input targets", "INCLUDE": "input include", "EXCLUDE": "input exclude",
			"INRELEASEPATH": "input inreleasePath", "SIGNEDBY": "input signedBy", "MODE": "input mode", "TYPES": "input types"} {
			v := p[1]
			if p[0] == "newline" && in != "NAME" && in != "SIGNEDBY" && in != "MODE" {
				v = "x\n-y" // a new line separates list items: make the second item bad
			}
			cases = append(cases, negtest.Case{in + " " + p[0], with(in, v), want})
		}
		cases = append(cases, negtest.Case{"NAME " + p[0] + " absent", with("NAME", p[1], "STATE", "absent"), "input name"})
		if p[0] != "dash" && p[0] != "double dash" { // a dash inside a URL or a path is fine
			cases = append(cases,
				negtest.Case{"SIGNEDBY URL " + p[0], with("SIGNEDBY", "https://download.example.com/"+p[1]), "input signedBy"},
				negtest.Case{"SIGNEDBY path " + p[0], with("SIGNEDBY", "/etc/apt/"+p[1]), "input signedBy"},
			)
		}
	}
	return cases
}

// Every bad input fails before a key is downloaded or a file is written or removed.
func TestInvalid(t *testing.T) {
	negtest.Run(t, invalidCases(), func(t *testing.T, dir string) (string, negtest.Try) {
		m := newMachine(t)
		m.root = dir
		m.write(t, dest, "Types: deb\n", 0o644)
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, m.sys)
			return r.Changed, m.calls, err
		}
	})
}

func FuzzInputs(f *testing.F) {
	f.Add("Docker CE", "present", "https://download.example.com/linux/debian", "trixie", "stable", "https://download.example.com/gpg", "0644", "false")
	f.Add("local", "present", "file:/srv/repo", "./", "", armored, "", "true")
	f.Add("tools", "absent", "", "", "", "", "", "")
	f.Add("tools", "present", "https://a", "s", "c", "0123456789ABCDEF0123456789ABCDEF01234567,/k.gpg", "600", "false")
	for _, c := range invalidCases() {
		in := c.In
		f.Add(in["NAME"], in["STATE"], in["URIS"], in["SUITES"], in["COMPONENTS"], in["SIGNEDBY"], in["MODE"], "false")
	}
	f.Fuzz(func(t *testing.T, name, state, uris, suites, comps, signedBy, mode, checkOnly string) {
		task.Out = io.Discard
		in := map[string]string{"NAME": name, "STATE": state, "URIS": uris, "SUITES": suites, "COMPONENTS": comps,
			"SIGNEDBY": signedBy, "MODE": mode, "CHECKONLY": checkOnly}
		for k, v := range in {
			if err := os.Setenv("INPUT_"+k, v); err != nil {
				return // the environment cannot hold a NUL byte, so the agent never passes one
			}
		}
		defer func() {
			for k := range in {
				os.Unsetenv("INPUT_" + k)
			}
		}()
		m := newMachine(t)
		co, _, err := task.Bool("checkOnly")
		if err != nil {
			return // task.Main fails before run
		}
		r := &task.Run{CheckOnly: co}
		err = run(r, m.sys)
		// The fake download never fails, so every error comes before it.
		if err != nil && len(m.calls) != 0 {
			t.Fatalf("calls %q after error %v", m.calls, err)
		}
		// A run that succeeds writes a file that parses back to the same fields, without injected ones.
		if err == nil && !co && r.Changed && state != "absent" && task.Input("state") != "absent" {
			text, _ := m.read("/etc/apt/sources.list.d/" + slug(task.Input("name")) + ".sources")
			for _, l := range strings.Split(text, "\n") {
				if l != "" && l[0] != ' ' && !knownField(l) {
					t.Fatalf("unknown field line %q in\n%s", l, text)
				}
			}
		}
	})
}

func knownField(l string) bool {
	for _, f := range []string{"X-Repolib-Name", "Types", "URIs", "Suites", "Components", "Signed-By", "Architectures",
		"Languages", "Targets", "PDiffs", "By-Hash", "Allow-Insecure", "Allow-Weak", "Allow-Downgrade-To-Insecure", "Trusted",
		"Check-Valid-Until", "Check-Date", "Date-Max-Future", "InRelease-Path", "Include", "Exclude", "Enabled"} {
		if strings.HasPrefix(l, f+":") {
			return true
		}
	}
	return false
}
