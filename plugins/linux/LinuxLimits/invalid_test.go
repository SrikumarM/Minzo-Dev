// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

var validInputs = map[string]string{"DOMAIN": "app", "LIMITTYPE": "both", "ITEM": "nofile", "VALUE": "4096"}

// prepare writes a limits file that already needs a change, so a bad input that slipped through would show.
func prepare(t *testing.T, dir string) {
	t.Helper()
	d := filepath.Join(dir, "etc", "security", "limits.d")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "90-minzo.conf"), []byte("app - nofile 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "etc", "security", "limits.conf"), []byte("# x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Every bad input fails before the file changes; the sandbox must stay as it was.
func TestInvalid(t *testing.T) {
	w := func(kv ...string) map[string]string { return negtest.With(validInputs, kv...) }
	cases := []negtest.Case{
		{"domain missing", w("DOMAIN", ""), "domain is required"},
		{"domain spaces", w("DOMAIN", "   "), "domain is required"},
		{"domain only a newline", w("DOMAIN", "\n"), "domain is required"},
		{"domain with a space", w("DOMAIN", "a b"), "input domain"},
		{"domain with a tab", w("DOMAIN", "a\tb"), "input domain"},
		{"domain with a hash", w("DOMAIN", "a#b"), "input domain"},
		{"domain only @", w("DOMAIN", "@"), "input domain"},
		{"domain only a colon", w("DOMAIN", ":"), "input domain"},
		{"domain @ colon", w("DOMAIN", "@:"), "input domain"},
		{"domain range backwards", w("DOMAIN", "2000:1000"), "first id is above"},
		{"domain range too big", w("DOMAIN", "1:99999999999"), "input domain"},
		{"domain range over 32 bits", w("DOMAIN", "4294967296:"), "over 4294967295"},
		{"domain range with a sign", w("DOMAIN", "-1:5"), "input domain"},
		{"domain two colons", w("DOMAIN", "1:2:3"), "input domain"},
		{"domain two stars", w("DOMAIN", "**"), "input domain"},
		{"domain percent", w("DOMAIN", "%admins"), "input domain"},
		{"domain too long", w("DOMAIN", strings.Repeat("a", 40)), "input domain"},
		{"domain a path", w("DOMAIN", "../etc"), "input domain"},
		{"limitType missing", w("LIMITTYPE", ""), "limitType is required"},
		{"limitType spaces", w("LIMITTYPE", "  "), "limitType is required"},
		{"limitType dash", w("LIMITTYPE", "-"), "input limitType"},
		{"limitType unknown", w("LIMITTYPE", "medium"), "input limitType"},
		{"item missing", w("ITEM", ""), "item is required"},
		{"item unknown", w("ITEM", "nofiles"), "input item"},
		{"item nonewprivs", w("ITEM", "nonewprivs"), "input item"},
		{"value missing", w("VALUE", ""), "value is required"},
		{"value spaces", w("VALUE", "  "), "value is required"},
		{"value only a newline", w("VALUE", "\n"), "value is required"},
		{"value abc", w("VALUE", "abc"), "input value"},
		{"value minus one", w("VALUE", "-1"), "input value"},
		{"value negative", w("VALUE", "-5"), "input value"},
		{"value plus", w("VALUE", "+5"), "input value"},
		{"value decimal", w("VALUE", "1.5"), "input value"},
		{"value huge", w("VALUE", "99999999999999999999999"), "input value"},
		{"value hex", w("VALUE", "0x10"), "input value"},
		{"value two words", w("VALUE", "10 20"), "input value"},
		{"value with a comment", w("VALUE", "10#x"), "input value"},
		{"nice too low", w("ITEM", "nice", "VALUE", "-21"), "-20 to 19"},
		{"nice too high", w("ITEM", "nice", "VALUE", "20"), "-20 to 19"},
		{"nice unlimited", w("ITEM", "nice", "VALUE", "unlimited"), "-20 to 19"},
		{"priority plus", w("ITEM", "priority", "VALUE", "+1"), "-20 to 19"},
		{"priority leading zero", w("ITEM", "priority", "VALUE", "-05"), "-20 to 19"},
		{"bad value with absent", w("STATE", "absent", "VALUE", "abc"), "input value"},
		{"state unknown", w("STATE", "gone"), "input state"},
		{"file relative", w("FILE", "limits.conf"), "input file"},
		{"file dot", w("FILE", "."), "input file"},
		{"file dot dot", w("FILE", ".."), "input file"},
		{"file root", w("FILE", "/"), "input file"},
		{"file passwd", w("FILE", "/etc/passwd"), "input file"},
		{"file out through dot dot", w("FILE", "/etc/security/limits.d/../../passwd"), "input file"},
		{"file dot dot back in", w("FILE", "/etc/security/limits.d/../limits.d/x.conf"), "input file"},
		{"file a sub folder", w("FILE", "/etc/security/limits.d/sub/x.conf"), "input file"},
		{"file not .conf", w("FILE", "/etc/security/limits.d/x.txt"), "input file"},
		{"file only .conf", w("FILE", "/etc/security/limits.d/.conf"), "input file"},
		{"file hidden", w("FILE", "/etc/security/limits.d/.x.conf"), "input file"},
		{"file starts with a dash", w("FILE", "/etc/security/limits.d/-x.conf"), "input file"},
		{"file the folder", w("FILE", "/etc/security/limits.d"), "input file"},
		{"file the folder with a slash", w("FILE", "/etc/security/limits.d/"), "input file"},
		{"file double slash", w("FILE", "/etc/security/limits.d//x.conf"), "input file"},
		{"file backslash", w("FILE", `\etc\security\limits.conf`), "input file"},
		{"file limits.conf in another place", w("FILE", "/tmp/etc/security/limits.conf"), "input file"},
		{"file with a space", w("FILE", "/etc/security/limits.d/a b.conf"), "input file"},
		{"file the sandbox", w("FILE", "{dir}/etc/security/limits.conf"), "input file"},
	}
	for env, name := range map[string]string{"DOMAIN": "domain", "VALUE": "value", "FILE": "file",
		"ITEM": "item", "LIMITTYPE": "limitType", "STATE": "state"} {
		cases = append(cases, negtest.Inject(env, validInputs, "input "+name)...)
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		prepare(t, dir)
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, dir, true)
			return r.Changed, nil, err
		}
	})
}
