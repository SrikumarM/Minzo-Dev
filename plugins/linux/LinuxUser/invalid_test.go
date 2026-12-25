// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before useradd, usermod, userdel or chpasswd runs; the fake records every
// command. carol does not exist, so an accepted input would create her.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAME": "carol", "UID": "1500", "GROUP": "web", "GROUPS": "adm", "SHELL": "/bin/bash", "HOME": "/home/carol"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name with a space", w("NAME", "car ol"), "not valid"},
		{"name with a colon", w("NAME", "a:b"), "not valid"},
		{"name with a slash", w("NAME", "../root"), "not valid"},
		{"name too long", w("NAME", strings.Repeat("a", 33)), "not valid"},
		{"uid a word", w("UID", "abc"), "input uid"},
		{"uid a fraction", w("UID", "1.5"), "input uid"},
		{"uid negative", w("UID", "-1"), "input uid"},
		{"uid 25 digits", w("UID", strings.Repeat("9", 25)), "input uid"},
		{"state unknown", w("STATE", "locked"), "input state"},
		{"group with a colon", w("GROUP", "web:adm"), "input group"},
		{"group with a space", w("GROUP", "web adm"), "group web adm does not exist"},
		{"group missing", w("GROUP", "nope"), "group nope does not exist"},
		{"group injection", w("GROUP", "x;echo INJECTED"), "does not exist"},
		{"group like an option", w("GROUP", "-x"), "does not exist"},
		{"groups with a missing one", w("GROUPS", "adm, nope"), "group nope does not exist"},
		{"groups injection", w("GROUPS", "adm,$(echo INJECTED)"), "does not exist"},
		{"groups like an option", w("GROUPS", "--x"), "does not exist"},
		{"shell relative", w("SHELL", "bash"), "input shell"},
		{"shell with dot dot", w("SHELL", "/bin/../tmp/sh"), "input shell"},
		{"shell injection", w("SHELL", "x;echo INJECTED"), "input shell"},
		{"shell like an option", w("SHELL", "-x"), "input shell"},
		{"shell with a newline", w("SHELL", "/bin/sh\nroot"), "input shell"},
		{"shell with a colon", w("SHELL", "/bin/sh:0"), "input shell"},
		{"home relative", w("HOME", "home/carol"), "input home"},
		{"home with dot dot", w("HOME", "/home/../etc"), "input home"},
		{"home like an option", w("HOME", "--x"), "input home"},
		{"comment with a colon", w("COMMENT", "a:0:0"), "input comment"},
		{"comment with a newline", w("COMMENT", "a\nroot::0:0::/:/bin/sh"), "input comment"},
		{"passwordHash with a colon", w("PASSWORDHASH", "$6$a:b"), "input passwordHash"},
		{"passwordHash with a newline", w("PASSWORDHASH", "$6$a\nroot:x"), "input passwordHash"},
	}
	cases = append(cases, []negtest.Case{
		{"uidMin a word", w("UIDMIN", "abc"), "input uidMin"},
		{"uidMin negative", w("UIDMIN", "-1"), "input uidMin"},
		{"uidMax 25 digits", w("UIDMAX", strings.Repeat("9", 25)), "input uidMax"},
		{"uidMax over 32 bits", w("UIDMAX", "4294967296"), "input uidMax"},
		{"uidMin over uidMax", w("UIDMIN", "3000", "UIDMAX", "2000"), "input uidMin"},
		{"sshKeyBits zero", w("SSHKEYBITS", "0"), "input sshKeyBits"},
		{"sshKeyBits huge", w("SSHKEYBITS", "99999"), "input sshKeyBits"},
		{"sshKeyBits rsa too small", w("SSHKEYBITS", "512"), "input sshKeyBits"},
		{"sshKeyBits ecdsa odd size", w("SSHKEYBITS", "300", "SSHKEYTYPE", "ecdsa"), "input sshKeyBits"},
		{"seuser without SELinux", w("SEUSER", "staff_u"), "input seuser"},
		{"sshKeyBits a word", w("SSHKEYBITS", "big"), "input sshKeyBits"},
		{"sshKeyType dsa", w("SSHKEYTYPE", "dsa"), "input sshKeyType"},
		{"sshKeyType injection", w("SSHKEYTYPE", "rsa;echo INJECTED"), "input sshKeyType"},
		{"updatePassword unknown", w("UPDATEPASSWORD", "sometimes"), "input updatePassword"},
		{"expires a word", w("EXPIRES", "tomorrow"), "input expires"},
		{"expires a date", w("EXPIRES", "2027-01-01"), "input expires"},
		{"expires NaN", w("EXPIRES", "NaN"), "input expires"},
		{"expires past 9999", w("EXPIRES", "1e300"), "input expires"},
		{"expires infinite", w("EXPIRES", "Inf"), "input expires"},
		{"expires injection", w("EXPIRES", "1;echo INJECTED"), "input expires"},
		{"sshKeyFile with dot dot", w("SSHKEYFILE", "../../etc/cron.d/x"), "input sshKeyFile"},
		{"sshKeyFile absolute with dot dot", w("SSHKEYFILE", "/home/carol/../../etc/x"), "input sshKeyFile"},
		{"sshKeyFile a folder", w("SSHKEYFILE", "/home/carol/.ssh/"), "input sshKeyFile"},
		{"sshKeyFile with a newline", w("SSHKEYFILE", ".ssh/a\nb"), "input sshKeyFile"},
		{"sshKeyComment with a newline", w("SSHKEYCOMMENT", "a\nssh-rsa AAAA"), "input sshKeyComment"},
		{"sshKeyPassphrase too short", w("SSHKEYPASSPHRASE", "abcd"), "input sshKeyPassphrase"},
		{"sshKeyPassphrase with a newline", w("SSHKEYPASSPHRASE", "abcdef\nghijk"), "input sshKeyPassphrase"},
		{"seuser with a space", w("SEUSER", "staff u"), "input seuser"},
		{"seuser with a colon", w("SEUSER", "staff_u:s0"), "input seuser"},
		{"umask 9", w("UMASK", "099"), "input umask"},
		{"umask two digits", w("UMASK", "27"), "input umask"},
		{"umask five digits", w("UMASK", "00027"), "input umask"},
		{"umask with 0o", w("UMASK", "0o27"), "input umask"},
		{"skeleton relative", w("SKELETON", "etc/skel"), "input skeleton"},
		{"skeleton with dot dot", w("SKELETON", "/etc/../root"), "input skeleton"},
		{"skeleton like an option", w("SKELETON", "-x"), "input skeleton"},
		{"skeleton without a home", w("SKELETON", "/etc/skel", "CREATEHOME", "false"), "input skeleton needs createHome"},
	}...)
	for _, in := range []string{"PASSWORDEXPIREMIN", "PASSWORDEXPIREMAX", "PASSWORDEXPIREWARN", "PASSWORDEXPIREACCOUNTDISABLE"} {
		for _, v := range []string{"abc", "-2", "1.5", strings.Repeat("9", 25), "4294967296"} {
			cases = append(cases, negtest.Case{in + " " + v, w(in, v), "input passwordExpire"})
		}
	}
	cases = append(cases, negtest.Inject("SEUSER", base, "input seuser")...)
	cases = append(cases, negtest.Inject("UMASK", base, "input umask")...)
	cases = append(cases, negtest.Inject("UIDMIN", base, "input uidMin")...)
	for _, b := range []string{"APPENDGROUPS", "CREATEHOME", "SYSTEM", "REMOVEHOME", "MOVEHOME", "FORCE", "NONUNIQUE", "GENERATESSHKEY", "PASSWORDLOCK"} {
		for _, v := range []string{"yes", "1", "maybe"} {
			cases = append(cases, negtest.Case{b + " " + v, w(b, v), "not true or false"})
		}
	}
	cases = append(cases, negtest.Inject("NAME", base, "not valid")...)
	cases = append(cases, negtest.Inject("NAME", negtest.With(base, "STATE", "absent"), "not valid")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		root, f := fakeRoot(t), &fake{}
		return root, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, root, f.run)
			return r.Changed, f.calls, err
		}
	})
}

// FuzzInputs runs the task on any inputs: it never panics, checkOnly makes no call, and a run that fails
// before it changed anything made no call.
func FuzzInputs(f *testing.F) {
	task.Out = io.Discard
	f.Add("carol", "1500", "web", "adm", "/bin/bash", "/home/carol", "", "", "", "", "", "", "", "false")
	f.Add("bob", "", "", "", "", "", hash, "onCreate", "1798761600", "90", "true", "true", ".ssh/key", "false")
	f.Add("bob", "", "", "", "", "/srv/bob", "!"+hash, "always", "-1", "-1", "false", "true", "/srv/keys/bob", "true")
	f.Add("carol", "0", "", "", "", "", "", "", "", "", "true", "true", "", "false")
	for _, p := range negtest.Injections {
		f.Add(p[1], p[1], p[1], p[1], p[1], p[1], p[1], p[1], p[1], p[1], p[1], p[1], p[1], "false")
	}
	f.Add("carol", "-1", "", "", "../x", "home", "a:b", "x", "NaN", "-2", "1", "", "../../etc/x", "true")
	f.Fuzz(func(t *testing.T, name, uid, group, groups, shell, home, hash, update, expires, maxDays, lock, genKey, keyFile, checkOnly string) {
		in := map[string]string{"NAME": name, "UID": uid, "GROUP": group, "GROUPS": groups, "SHELL": shell, "HOME": home,
			"PASSWORDHASH": hash, "UPDATEPASSWORD": update, "EXPIRES": expires, "PASSWORDEXPIREMAX": maxDays,
			"PASSWORDLOCK": lock, "GENERATESSHKEY": genKey, "SSHKEYFILE": keyFile}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // the agent's environment variables cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+k, v)
		}
		root := fakeRoot(t)
		fk := &fake{root: root}
		r := &task.Run{CheckOnly: checkOnly == "true"}
		err := run(r, root, fk.run)
		if r.CheckOnly && len(fk.calls) != 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		if err != nil && !r.Changed && len(fk.calls) != 0 {
			t.Fatalf("error %v after calls %q", err, fk.calls)
		}
	})
}
