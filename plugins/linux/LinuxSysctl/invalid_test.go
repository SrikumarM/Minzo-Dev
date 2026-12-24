// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// sandbox is a machine in dir whose valid base inputs would change both the running value and the file.
func sandbox(t *testing.T, dir string) machine {
	m := machine{root: dir, isRoot: func() bool { return true }}
	for _, p := range []string{"/proc/sys/net/ipv4/conf/all", "/etc/sysctl.d"} {
		if err := os.MkdirAll(m.real(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(m.real(fwd), []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Windows updates a folder's time a moment after a child is made; fix the times so a snapshot is stable.
	at := time.Unix(1_700_000_000, 0)
	for _, p := range []string{"/proc", "/proc/sys", "/proc/sys/net", "/proc/sys/net/ipv4", "/proc/sys/net/ipv4/conf", "/proc/sys/net/ipv4/conf/all", "/etc", "/etc/sysctl.d"} {
		if err := os.Chtimes(m.real(p), at, at); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

// Every bad input fails before the running value or any file changes.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAME": "net.ipv4.ip_forward", "VALUE": "1"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name upper case", w("NAME", "NET.ipv4.ip_forward"), "input name"},
		{"name with a space", w("NAME", "net.ipv4 .ip_forward"), "input name"},
		{"name leading dot", w("NAME", ".net.ipv4"), "input name"},
		{"name leading slash", w("NAME", "/proc/sys/net/ipv4/ip_forward"), "input name"},
		{"name dot dot path", w("NAME", "net/../../../etc/passwd"), "input name"},
		{"name dot dot dotted", w("NAME", "net.ipv4.."), "input name"},
		{"name empty part", w("NAME", "net..ipv4"), "input name"},
		{"name trailing dot", w("NAME", "net.ipv4."), "input name"},
		{"name too long", w("NAME", "a"+strings.Repeat(".b", 200)), "input name"},
		{"name a group", w("NAME", "net.ipv4.conf"), "group of kernel parameters"},
		{"name unknown", w("NAME", "net.ipv4.nope"), "does not exist"},
		{"name glob", w("NAME", "net.ipv4.*"), "input name"},
		{"value missing", w("VALUE", ""), "value is required"},
		{"value spaces", w("VALUE", "  \t "), "value is required"},
		{"value only a newline", w("VALUE", "\n"), "value is required"},
		{"value with a newline", w("VALUE", "1\nkernel.panic = 1"), "input value"},
		{"value with a CR", w("VALUE", "1\r2"), "input value"},
		{"value with an escape", w("VALUE", "1\x1b[2J"), "input value"},
		{"value too long", w("VALUE", strings.Repeat("1", 5000)), "input value"},
		{"value with absent", w("STATE", "absent"), "value is not used"},
		{"state unknown", w("STATE", "on"), "input state"},
		{"state number", w("STATE", "1"), "input state"},
		{"apply yes", w("APPLY", "yes"), "input apply"},
		{"apply 1", w("APPLY", "1"), "input apply"},
		{"file relative", w("SYSCTLFILE", "99-minzo.conf"), "input sysctlFile"},
		{"file dot dot", w("SYSCTLFILE", "/etc/sysctl.d/../passwd"), "input sysctlFile"},
		{"file dot dot back in", w("SYSCTLFILE", "/etc/sysctl.d/../sysctl.d/x.conf"), "input sysctlFile"},
		{"file double slash", w("SYSCTLFILE", "/etc//sysctl.d/x.conf"), "input sysctlFile"},
		{"file the folder", w("SYSCTLFILE", "/etc/sysctl.d"), "input sysctlFile"},
		{"file the folder with slash", w("SYSCTLFILE", "/etc/sysctl.d/"), "input sysctlFile"},
		{"file the root", w("SYSCTLFILE", "/"), "input sysctlFile"},
		{"file elsewhere", w("SYSCTLFILE", "/etc/passwd"), "input sysctlFile"},
		{"file not .conf", w("SYSCTLFILE", "/etc/sysctl.d/99-minzo"), "input sysctlFile"},
		{"file hidden", w("SYSCTLFILE", "/etc/sysctl.d/.x.conf"), "input sysctlFile"},
		{"file only .conf", w("SYSCTLFILE", "/etc/sysctl.d/.conf"), "input sysctlFile"},
		{"file in a subfolder", w("SYSCTLFILE", "/etc/sysctl.d/a/x.conf"), "input sysctlFile"},
		{"file run folder", w("SYSCTLFILE", "/run/sysctl.d/x.conf"), "input sysctlFile"},
		{"file windows path", w("SYSCTLFILE", `C:\etc\sysctl.d\x.conf`), "input sysctlFile"},
		{"file backslash", w("SYSCTLFILE", `/etc/sysctl.d/a\b.conf`), "input sysctlFile"},
		{"file dash", w("SYSCTLFILE", "/etc/sysctl.d/-x.conf"), "input sysctlFile"},
	}
	cases = append(cases, negtest.Inject("NAME", base, "input name")...)
	cases = append(cases, negtest.Inject("SYSCTLFILE", base, "input sysctlFile")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		m := sandbox(t, dir)
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, m)
			return r.Changed, nil, err
		}
	})
}

// A value is never run, only written: shell syntax in it stays literal text.
func TestValueIsLiteral(t *testing.T) {
	task.Out = io.Discard
	for _, p := range negtest.Injections {
		if strings.ContainsAny(p[1], "\n\x00") {
			continue // refused above
		}
		t.Run(p[0], func(t *testing.T) {
			setInputs(t, map[string]string{"NAME": "net.ipv4.ip_forward", "VALUE": p[1]})
			m := sandbox(t, t.TempDir())
			if err := run(&task.Run{}, m); err != nil {
				t.Fatal(err)
			}
			if got := read(t, m, fwd); got != p[1] {
				t.Errorf("running value %q, want %q", got, p[1])
			}
		})
	}
}

// FuzzInputs: any inputs either fail before a change or succeed; a failed run never changes the machine.
func FuzzInputs(f *testing.F) {
	f.Add("net.ipv4.ip_forward", "1", "present", "", "")
	f.Add("net/ipv4/ip_forward", "0", "", "/etc/sysctl.conf", "false")
	f.Add("net.ipv4.ip_forward", "", "absent", "", "true")
	f.Add("net/../../etc/passwd", "1", "present", "", "")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "on", "/etc/sysctl.d/../x.conf", "yes")
	f.Add("-net.ipv4", "1\n2", "present", "relative.conf", "")
	f.Add("net.ipv4.conf", "`x`", "absent", "/etc/sysctl.d/.conf", "1")
	f.Fuzz(func(t *testing.T, name, value, state, file, apply string) {
		task.Out = io.Discard
		for _, v := range []string{name, value, state, file, apply} {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, map[string]string{"NAME": name, "VALUE": value, "STATE": state, "SYSCTLFILE": file, "APPLY": apply})
		dir := t.TempDir()
		m := sandbox(t, dir)
		before := negtest.Snapshot(t, dir)
		r := &task.Run{}
		if err := run(r, m); err != nil {
			if after := negtest.Snapshot(t, dir); after != before {
				t.Fatalf("failed with %v but changed the machine", err)
			}
		}
	})
}
