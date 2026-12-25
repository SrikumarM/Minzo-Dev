// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every bad input fails before the store is read, so the fake records no call, and no
// result file is written.
func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	tp := strings.Repeat("ab", 20)
	cases := []checktest.Case{
		{"thumbprint short", map[string]string{"thumbprint": "abcd"}, "the input thumbprint"},
		{"thumbprint long", map[string]string{"thumbprint": tp + "00"}, "the input thumbprint"},
		{"thumbprint odd", map[string]string{"thumbprint": tp + "0"}, "the input thumbprint"},
		{"thumbprint not hex", map[string]string{"thumbprint": strings.Repeat("zz", 20)}, "the input thumbprint"},
		{"thumbprint sha256", map[string]string{"thumbprint": strings.Repeat("ab", 32)}, "the input thumbprint"},
		{"thumbprint new line", map[string]string{"thumbprint": tp[:20] + "\n" + tp[20:]}, "the input thumbprint"},
		{"thumbprint wildcard", map[string]string{"thumbprint": "*"}, "the input thumbprint"},
		{"thumbprint leading dash", map[string]string{"thumbprint": "-" + tp}, "the input thumbprint"},
		{"storeLocation unknown", map[string]string{"storeLocation": "Service"}, "the input storeLocation"},
		{"storeLocation injection", map[string]string{"storeLocation": "LocalMachine;echo INJECTED"}, "the input storeLocation"},
		{"storeName new line", map[string]string{"storeName": "My\nRoot"}, "the input storeName"},
		{"storeName tab", map[string]string{"storeName": "My\tx"}, "the input storeName"},
		{"storeName backslash", map[string]string{"storeName": `W3SVC\My`}, "the input storeName"},
		{"storeName dot dot", map[string]string{"storeName": `..\Root`}, "the input storeName"},
		{"storeName slash", map[string]string{"storeName": "a/b"}, "the input storeName"},
		{"storeName too long", map[string]string{"storeName": strings.Repeat("s", 129)}, "the input storeName"},
		// The first bad input is named.
		{"bad thumbprint and store", map[string]string{"thumbprint": "x", "storeName": "a\nb"}, "the input thumbprint"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "thumbprint " + p, Inputs: map[string]string{"thumbprint": p}, Want: "the input thumbprint"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{}
		err := run(f)
		if left, _ := os.ReadDir(temp); len(left) > 0 {
			f.calls = append(f.calls, "a result file was written")
		}
		return f.calls, err
	})
}

// TestInjectionIsData: a store name holding a payload is passed to Windows as a name only.
func TestInjectionIsData(t *testing.T) {
	for _, p := range checktest.Injections {
		if strings.ContainsAny(p, `\/`) {
			continue
		}
		f := &fake{}
		if _, _, _, err := runWith(t, f, map[string]string{"storeName": p}); err != nil || f.calls[0] != `Read LocalMachine\`+p {
			t.Errorf("%q: %v %q", p, err, f.calls)
		}
	}
}

// FuzzInputs: any inputs either list or fail before reading the store; never a panic.
func FuzzInputs(f *testing.F) {
	tp := strings.Repeat("AB", 20)
	f.Add(tp, "LocalMachine", "My")
	f.Add("", "CurrentUser", "Root")
	f.Add("", "", "")
	f.Add("ab cd", "Service", `W3SVC\My`)
	f.Add("x';Write-Output INJECTED;'", "$(Write-Output INJECTED)", "My\nRoot")
	f.Add("\u200e"+tp, "localmachine", strings.Repeat("s", 129))
	f.Fuzz(func(t *testing.T, thumbprint, location, store string) {
		if strings.ContainsRune(thumbprint+location+store, 0) {
			t.Skip("an environment variable cannot hold NUL")
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		t.Setenv("INPUT_THUMBPRINT", thumbprint)
		t.Setenv("INPUT_STORELOCATION", location)
		t.Setenv("INPUT_STORENAME", store)
		_, verr := readInputs()
		fk := &fake{}
		err := run(fk)
		if verr != nil && (err == nil || len(fk.calls) > 0) {
			t.Fatalf("the inputs fail (%v), yet the run gave %v after calls %q", verr, err, fk.calls)
		}
		if verr == nil && err != nil {
			t.Fatalf("valid inputs, yet the run failed: %v", err)
		}
	})
}
