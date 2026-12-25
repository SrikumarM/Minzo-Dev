// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// noReads makes every read of the machine a recorded call, so a bad input that reaches one shows up.
func noReads(calls *[]string) {
	dynamicFiles, staticFiles, byUUID = []string{"/nonexistent/mountinfo"}, nil, "/nonexistent"
	statfs = func(m string) (*Size, error) {
		*calls = append(*calls, "statfs "+m)
		return &Size{}, nil
	}
	mountList = func(bin string, _ time.Duration) (string, error) {
		*calls = append(*calls, "mount "+bin)
		return "", nil
	}
}

// Every bad input fails with an error naming it before any source is read.
func TestInvalid(t *testing.T) {
	oldD, oldS, oldU, oldF, oldM := dynamicFiles, staticFiles, byUUID, statfs, mountList
	defer func() { dynamicFiles, staticFiles, byUUID, statfs, mountList = oldD, oldS, oldU, oldF, oldM }()
	base := map[string]string{}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"sources unknown", w("SOURCES", "mounted"), "input sources"},
		{"sources relative", w("SOURCES", "etc/fstab"), "input sources"},
		{"sources dot dot", w("SOURCES", "/etc/../etc/fstab"), "input sources"},
		{"sources dot", w("SOURCES", "."), "input sources"},
		{"sources tilde", w("SOURCES", "~/fstab"), "input sources"},
		{"sources upper case", w("SOURCES", "ALL"), "input sources"},
		{"sources one bad of two", w("SOURCES", "static,dyn"), "input sources"},
		{"sources tab inside", w("SOURCES", "/etc/fs\ttab"), "input sources"},
		{"devices escape", w("DEVICES", "/dev/sd\x1b[31m"), "input devices"},
		{"devices tab", w("DEVICES", "/dev/\tsda"), "input devices"},
		{"devices huge", w("DEVICES", strings.Repeat("a", 4097)), "input devices"},
		{"fstypes escape", w("FSTYPES", "ext\x7f"), "input fstypes"},
		{"fstypes bad set", w("FSTYPES", "[z-a]"), "input fstypes"},
		{"mountBinary option", w("MOUNTBINARY", "-v"), "input mountBinary"},
		{"mountBinary relative path", w("MOUNTBINARY", "bin/mount"), "input mountBinary"},
		{"mountBinary dot dot", w("MOUNTBINARY", "/bin/../bin/mount"), "input mountBinary"},
		{"mountBinary with args", w("MOUNTBINARY", "mount -l"), "input mountBinary"},
		{"mountBinary dot dot alone", w("MOUNTBINARY", ".."), "input mountBinary"},
		{"timeout abc", w("TIMEOUT", "abc"), "input timeout"},
		{"timeout -1", w("TIMEOUT", "-1"), "input timeout"},
		{"timeout 1.5", w("TIMEOUT", "1.5"), "input timeout"},
		{"timeout too big", w("TIMEOUT", "86401"), "input timeout"},
		{"timeout huge", w("TIMEOUT", strings.Repeat("9", 25)), "input timeout"},
		{"onTimeout fail", w("ONTIMEOUT", "fail"), "input onTimeout"},
		{"onTimeout two", w("ONTIMEOUT", "warn,ignore"), "input onTimeout"},
		{"includeAggregateMounts yes", w("INCLUDEAGGREGATEMOUNTS", "yes"), "input includeAggregateMounts"},
		{"includeAggregateMounts 1", w("INCLUDEAGGREGATEMOUNTS", "1"), "input includeAggregateMounts"},
	}
	for _, p := range negtest.Injections {
		cases = append(cases, negtest.Case{Name: "sources " + p[0], In: w("SOURCES", p[1]), Want: "input sources"})
		cases = append(cases, negtest.Case{Name: "mountBinary " + p[0], In: w("MOUNTBINARY", p[1]), Want: "input mountBinary"})
		cases = append(cases, negtest.Case{Name: "timeout " + p[0], In: w("TIMEOUT", p[1]), Want: "input timeout"})
		cases = append(cases, negtest.Case{Name: "onTimeout " + p[0], In: w("ONTIMEOUT", p[1]), Want: "input onTimeout"})
		cases = append(cases, negtest.Case{Name: "includeAggregateMounts " + p[0], In: w("INCLUDEAGGREGATEMOUNTS", p[1]), Want: "input includeAggregateMounts"})
		// A pattern is only matched, never run, so shell markers are fine in one; a line break splits it into two.
		if strings.Contains(p[1], "\x00") {
			cases = append(cases, negtest.Case{Name: "devices " + p[0], In: w("DEVICES", p[1]), Want: "input devices"})
		}
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		var calls []string
		noReads(&calls)
		t.Setenv("MZ_TEMP", dir+"/a")
		return dir, func(bool) (bool, []string, error) {
			err := run()
			return false, calls, err
		}
	})
}

// FuzzInputs: any inputs give success or an error, never a panic, and no read or output after a bad input.
func FuzzInputs(f *testing.F) {
	f.Add("", "", "", "", "", "", "")
	f.Add("/dev/sd*", "ext4,xfs", "static", "/usr/bin/mount", "5", "warn", "true")
	f.Add("[!a]", "[", "/etc/fstab", "none", "0", "ignore", "false")
	f.Add("\x1b", "[z-a]", "../x", "-v", "-1", "fail", "yes")
	f.Add("a\nb", "", "all\ndynamic", "mount -l", "86401", "", "1")
	for _, p := range negtest.Injections {
		f.Add(p[1], p[1], p[1], p[1], p[1], p[1], p[1])
	}
	oldD, oldS, oldU, oldF, oldM := dynamicFiles, staticFiles, byUUID, statfs, mountList
	defer func() { dynamicFiles, staticFiles, byUUID, statfs, mountList = oldD, oldS, oldU, oldF, oldM }()
	f.Fuzz(func(t *testing.T, devices, fstypes, sources, mountBinary, timeout, onTimeout, aggregate string) {
		in := map[string]string{"DEVICES": devices, "FSTYPES": fstypes, "SOURCES": sources, "MOUNTBINARY": mountBinary,
			"TIMEOUT": timeout, "ONTIMEOUT": onTimeout, "INCLUDEAGGREGATEMOUNTS": aggregate}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte, so the agent cannot pass one
			}
			t.Setenv("INPUT_"+k, v)
		}
		o, inErr := readInputs()
		for _, s := range o.sources {
			if strings.HasPrefix(s, "/") {
				return // a valid file source would read the host; only the input checks are fuzzed then
			}
		}
		var calls []string
		noReads(&calls)
		t.Setenv("MZ_TEMP", t.TempDir())
		var out strings.Builder
		task.Out = &out
		defer func() { task.Out = io.Discard }()
		err := run()
		if inErr != nil && (err == nil || len(calls) != 0) {
			t.Fatalf("bad input %v: run error %v, calls %q", inErr, err, calls)
		}
		if err != nil && strings.Contains(out.String(), "setvariable") {
			t.Fatalf("a failed run set outputs: %s", out.String())
		}
	})
}
