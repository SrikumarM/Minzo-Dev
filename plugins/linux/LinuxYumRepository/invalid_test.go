// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// base is a valid new section in the sandbox's repos folder.
var base = map[string]string{"NAME": "epel", "DESCRIPTION": "EPEL", "BASEURL": "https://dl.example.com/epel/9/", "REPOSDIR": "{dir}/repos"}

// prepareRepos makes {dir}/repos with one .repo file in it, and runs the task.
func prepareRepos(t *testing.T, dir string) (string, negtest.Try) {
	if err := os.Mkdir(filepath.Join(dir, "repos"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "repos", "base.repo"), []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, func(checkOnly bool) (bool, []string, error) {
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r)
		return r.Changed, nil, err
	}
}

// Every bad input fails before the folder changes.
func TestInvalid(t *testing.T) {
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name starts with a dash", w("NAME", "-epel"), "input name"},
		{"name starts with a dot", w("NAME", ".epel"), "input name"},
		{"name with a bracket", w("NAME", "a]b"), "input name"},
		{"name with an open bracket", w("NAME", "a[b"), "input name"},
		{"name with an equals sign", w("NAME", "a=b"), "input name"},
		{"name with a space", w("NAME", "a b"), "input name"},
		{"name with a slash", w("NAME", "a/b"), "input name"},
		{"name too long", w("NAME", strings.Repeat("a", 101)), "input name"},
		{"name not ASCII", w("NAME", "épel"), "input name"},
		{"file with a slash", w("FILE", "a/b"), "input file"},
		{"file dot dot", w("FILE", ".."), "input file"},
		{"file dot dot slash", w("FILE", "../x"), "input file"},
		{"file hidden", w("FILE", ".x"), "input file"},
		{"file absolute", w("FILE", "/etc/passwd"), "input file"},
		{"file with a space", w("FILE", "a b"), "input file"},
		{"file too long", w("FILE", strings.Repeat("a", 201)), "input file"},
		{"reposdir relative", w("REPOSDIR", "repos"), "input reposdir"},
		{"reposdir dot", w("REPOSDIR", "."), "input reposdir"},
		{"reposdir dot dot", w("REPOSDIR", ".."), "input reposdir"},
		{"reposdir with a dot dot part", w("REPOSDIR", "{dir}/repos/../repos"), "without .. parts"},
		{"reposdir missing", w("REPOSDIR", "{dir}/nope"), "not an existing folder"},
		{"reposdir a file", w("REPOSDIR", "{dir}/repos/base.repo"), "not an existing folder"},
		{"reposdir with a control character", w("REPOSDIR", "{dir}/re\x1bpos"), "input reposdir"},
		{"description needed", w("DESCRIPTION", ""), "description is required"},
		{"description with a newline", w("DESCRIPTION", "E\n[evil]"), "input description"},
		{"description with a CR", w("DESCRIPTION", "E\rbaseurl=x"), "input description"},
		{"description with an escape", w("DESCRIPTION", "E\x1b[31m"), "input description"},
		{"no url", w("BASEURL", ""), "baseurl, metalink or mirrorlist is required"},
		{"no url, spaces", w("BASEURL", "  "), "baseurl, metalink or mirrorlist is required"},
		{"baseurl not a URL", w("BASEURL", "dl.example.com/epel"), "input baseurl"},
		{"baseurl javascript", w("BASEURL", "javascript:alert(1)"), "input baseurl"},
		{"baseurl without a host", w("BASEURL", "https:///x"), "without a host"},
		{"baseurl with a password", w("BASEURL", "https://u:pw@dl.example.com/"), "must not hold a user name"},
		{"baseurl file relative", w("BASEURL", "file:relative/x"), "absolute path"},
		{"baseurl with a space", w("BASEURL", "https://a.example.com/a b"), "input baseurl"},
		{"baseurl one bad of two", w("BASEURL", "https://a.example.com/\nnope"), "input baseurl"},
		{"metalink not a URL", w("METALINK", "x"), "input metalink"},
		{"mirrorlist ftp without host", w("MIRRORLIST", "ftp://"), "input mirrorlist"},
		{"gpgkey not a URL", w("GPGKEY", "https://k.example.com/a, /etc/key"), "input gpgkey"},
		{"gpgcakey not a URL", w("GPGCAKEY", "key"), "input gpgcakey"},
		{"include relative", w("INCLUDE", "extra.conf"), "input include"},
		{"include dot dot", w("INCLUDE", "/etc/../x"), "input include"},
		{"proxy not a URL", w("PROXY", "proxy:3128"), "input proxy"},
		{"proxy ftp", w("PROXY", "ftp://proxy.example.com"), "input proxy"},
		{"proxy none in another case", w("PROXY", "_NONE_"), "input proxy"},
		{"sslcacert relative", w("SSLCACERT", "ca.pem"), "input sslcacert"},
		{"sslclientcert dot dot", w("SSLCLIENTCERT", "/etc/../c.pem"), "input sslclientcert"},
		{"sslclientkey relative", w("SSLCLIENTKEY", "./c.key"), "input sslclientkey"},
		{"exclude with a space", w("EXCLUDE", "a b"), "input exclude"},
		{"exclude starts with a dash", w("EXCLUDE", "-x"), "input exclude"},
		{"includepkgs with a quote", w("INCLUDEPKGS", "a'b"), "input includepkgs"},
		{"enabled yes", w("ENABLED", "yes"), "input enabled"},
		{"gpgcheck 1", w("GPGCHECK", "1"), "input gpgcheck"},
		{"repoGpgcheck on", w("REPOGPGCHECK", "on"), "input repoGpgcheck"},
		{"sslverify no", w("SSLVERIFY", "no"), "input sslverify"},
		{"diff yes", w("DIFF", "yes"), "input diff"},
		{"cost abc", w("COST", "abc"), "input cost"},
		{"cost negative", w("COST", "-1"), "input cost"},
		{"cost huge", w("COST", "99999999999999999999"), "input cost"},
		{"cost over int32", w("COST", "2147483648"), "input cost"},
		{"cost a fraction", w("COST", "1.5"), "input cost"},
		{"priority 0", w("PRIORITY", "0"), "input priority"},
		{"priority 100", w("PRIORITY", "100"), "input priority"},
		{"deltarpmPercentage 101", w("DELTARPMPERCENTAGE", "101"), "input deltarpmPercentage"},
		{"deltarpmMetadataPercentage -5", w("DELTARPMMETADATAPERCENTAGE", "-5"), "input deltarpmMetadataPercentage"},
		{"retries x", w("RETRIES", "x"), "input retries"},
		{"timeout negative", w("TIMEOUT", "-1"), "input timeout"},
		{"bandwidth a word", w("BANDWIDTH", "fast"), "input bandwidth"},
		{"bandwidth negative", w("BANDWIDTH", "-1M"), "input bandwidth"},
		{"throttle two units", w("THROTTLE", "5M%"), "input throttle"},
		{"metadataExpire a week", w("METADATAEXPIRE", "1w"), "input metadataExpire"},
		{"mirrorlistExpire -2", w("MIRRORLISTEXPIRE", "-2"), "input mirrorlistExpire"},
		{"uiRepoidVars with a dollar", w("UIREPOIDVARS", "$releasever"), "input uiRepoidVars"},
		{"state unknown", w("STATE", "gone"), "input state"},
		{"failovermethod unknown", w("FAILOVERMETHOD", "random"), "input failovermethod"},
		{"httpCaching unknown", w("HTTPCACHING", "some"), "input httpCaching"},
		{"ipResolve unknown", w("IPRESOLVE", "8"), "input ipResolve"},
		{"metadataExpireFilter unknown", w("METADATAEXPIREFILTER", "always"), "input metadataExpireFilter"},
		{"mode not octal", w("MODE", "999"), "input mode"},
		{"mode a word", w("MODE", "rw-r--r--"), "input mode"},
		{"mode symbolic", w("MODE", "u+x"), "input mode"},
		{"mode too big", w("MODE", "17777"), "input mode"},
		{"mode negative", w("MODE", "-644"), "input mode"},
		{"owner missing user", w("OWNER", "no-such-user-xyz"), "does not exist"},
		{"owner negative", w("OWNER", "-1"), "input owner"},
		{"owner huge", w("OWNER", "99999999999"), "input owner"},
		{"group missing group", w("GROUP", "no-such-group-xyz"), "does not exist"},
		{"group negative", w("GROUP", "-5"), "input group"},
		{"password with a newline", w("PASSWORD", "pw\nbaseurl=https://evil.example.com"), "input password"},
		{"password with a CR", w("PASSWORD", "pw\rx"), "input password"},
		{"proxyPassword with a newline", w("PROXYPASSWORD", "pw\n[evil]"), "input proxyPassword"},
		{"username with a newline", w("USERNAME", "u\nx=1"), "input username"},
		{"proxyUsername with a newline", w("PROXYUSERNAME", "u\nx=1"), "input proxyUsername"},
	}
	for _, in := range []string{"NAME", "FILE", "REPOSDIR", "BASEURL", "METALINK", "MIRRORLIST", "GPGKEY", "GPGCAKEY",
		"INCLUDE", "PROXY", "SSLCACERT", "EXCLUDE", "INCLUDEPKGS", "UIREPOIDVARS", "BANDWIDTH", "THROTTLE",
		"METADATAEXPIRE", "MIRRORLISTEXPIRE", "MODE", "OWNER", "GROUP", "COST", "PRIORITY", "ENABLED", "STATE", "IPRESOLVE"} {
		cases = append(cases, negtest.Inject(in, base, "input "+inputName(in))...)
	}
	// Free text may hold shell syntax; only a line break is refused there.
	for _, in := range []string{"DESCRIPTION", "PASSWORD", "PROXYPASSWORD", "USERNAME", "PROXYUSERNAME"} {
		cases = append(cases, negtest.Case{Name: in + " newline", In: w(in, "x\necho INJECTED"), Want: "input " + inputName(in)})
	}
	negtest.Run(t, cases, prepareRepos)
}

// inputName is the task.yaml name of an INPUT_ suffix.
func inputName(env string) string {
	for _, o := range options {
		if task.EnvName(o.input) == env {
			return o.input
		}
	}
	return strings.ToLower(env)
}

// An error about a password never holds the password.
func TestInvalidPasswordNotEchoed(t *testing.T) {
	task.Out = io.Discard
	for _, in := range []string{"PASSWORD", "PROXYPASSWORD"} {
		t.Run(in, func(t *testing.T) {
			dir := t.TempDir()
			for k, v := range base {
				t.Setenv("INPUT_"+k, strings.ReplaceAll(v, "{dir}", dir))
			}
			os.Mkdir(filepath.Join(dir, "repos"), 0o755)
			t.Setenv("INPUT_"+in, "TopSecretValue\nmore")
			err := run(&task.Run{})
			if err == nil || strings.Contains(err.Error(), "TopSecret") {
				t.Errorf("error %v", err)
			}
		})
	}
}
