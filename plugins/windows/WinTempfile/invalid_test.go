// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every bad input fails before WinTempfile reads or makes anything: no Create call, and
// neither the work folder nor TEMP changes. The work folder is where a relative path would land.
func TestInvalidInputs(t *testing.T) {
	work, temp := t.TempDir(), t.TempDir()
	t.Chdir(work)
	sep := string(os.PathSeparator)
	with := func(kv ...string) map[string]string {
		m := map[string]string{"state": "file", "path": temp}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"state unknown", with("state", "link"), "the input state"},
		{"state spelled out", with("state", "folder"), "the input state"},
		{"state injection", with("state", "file;echo INJECTED"), "the input state"},
		{"state leading dash", with("state", "-file"), "the input state"},
		{"state two", with("state", "file,directory"), "the input state"},
		{"state newline", with("state", "file\ndirectory"), "the input state"},
		{"path relative", with("path", "sub"), "the input path"},
		{"path relative with a leading dash", with("path", "-sub"), "the input path"},
		{"path relative injection", with("path", "x;echo INJECTED"), "the input path"},
		{"path subshell", with("path", "$(echo INJECTED)"), "the input path"},
		{"path dot", with("path", "."), "the input path"},
		{"path dot dot", with("path", ".."), "the input path"},
		{"path dot dot segment", with("path", temp+sep+".."+sep+"x"), "the input path"},
		{"path device", with("path", temp+sep+"NUL"), "the input path"},
		{"path device path", with("path", `\\.\C:`), "the input path"},
		{"path long prefix", with("path", `\\?\C:\Temp`), "the input path"},
		{"path stream", with("path", temp+":s"), "the input path"},
		{"path newline", with("path", temp+sep+"a\nb"), "the input path"},
		{"path pipe", with("path", temp+sep+"a|b"), "the input path"},
		{"prefix slash", with("prefix", "a/b"), "the input prefix"},
		{"prefix backslash", with("prefix", `..\x`), "the input prefix"},
		{"prefix star", with("prefix", "a*"), "the input prefix"},
		{"prefix newline", with("prefix", "a\nb"), "the input prefix"},
		{"prefix tab", with("prefix", "a\tb"), "the input prefix"},
		{"prefix pipe", with("prefix", "x|echo INJECTED"), "the input prefix"},
		{"prefix quote", with("prefix", `x"`), "the input prefix"},
		{"prefix colon", with("prefix", "x:"), "the input prefix"},
		{"prefix device", with("prefix", "nul."), "the input prefix"},
		{"prefix device con", with("prefix", "CON."), "the input prefix"},
		{"prefix too long", with("prefix", strings.Repeat("p", 250)), "the input prefix"},
		{"suffix slash", with("suffix", "/x"), "the input suffix"},
		{"suffix backslash", with("suffix", `\..`), "the input suffix"},
		{"suffix star", with("suffix", "*"), "the input suffix"},
		{"suffix newline", with("suffix", "a\nb"), "the input suffix"},
		{"suffix trailing dot", with("suffix", ".txt."), "the input suffix"},
		{"suffix only dots", with("suffix", ".."), "the input suffix"},
		{"suffix question mark", with("suffix", "?"), "suffix"},
		{"suffix angle", with("suffix", "<x>"), "suffix"},
		{"suffix ampersand ok but too long", with("suffix", "&"+strings.Repeat("s", 250)), "suffix"},
		// The first bad input is named.
		{"bad state and path", with("state", "x", "path", "rel"), "the input state"},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases,
			checktest.Case{Name: "path drive relative", Inputs: with("path", `C:tmp`), Want: "the input path"},
			checktest.Case{Name: "path rooted without a drive", Inputs: with("path", `\Temp`), Want: "the input path"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		before := checktest.Snapshot(work) + checktest.Snapshot(temp)
		rec := &recorder{temp: temp}
		err := run(r, rec)
		if after := checktest.Snapshot(work) + checktest.Snapshot(temp); after != before {
			rec.creates = append(rec.creates, "files changed:\n"+after)
		}
		return rec.creates, err
	})
}

// FuzzInputs: any inputs either succeed or fail; a failing input check means no Create and no new file.
func FuzzInputs(f *testing.F) {
	temp := f.TempDir()
	f.Add("file", temp, "mz.", ".txt")
	f.Add("directory", "", "", "")
	f.Add("", "", "-x", "")
	f.Add("link", "rel", "a/b", "*")
	f.Add("file;echo INJECTED", "$(echo INJECTED)", "x|y", ".txt.")
	f.Add("`", "..", `\`, " ")
	f.Add("\n", temp+"\n", "nul.", "\t")
	f.Add("file", `\\.\C:`, "CON.", "")
	f.Add("file", temp, "a\x00b", "")
	f.Fuzz(func(t *testing.T, state, path, prefix, suffix string) {
		for _, v := range []string{state, path, prefix, suffix} {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL")
			}
		}
		task.Out = io.Discard
		dir := t.TempDir()
		for k, v := range map[string]string{"state": state, "path": path, "prefix": prefix, "suffix": suffix} {
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
		rec := &recorder{temp: dir}
		_, verr := readInputs(rec)
		// Only ever create inside a test folder: a valid path elsewhere is checked, not used.
		if verr == nil && strings.TrimSpace(path) != "" && filepath.Clean(strings.TrimSpace(path)) != filepath.Clean(temp) {
			rec.createErr = os.ErrPermission
		}
		r := &task.Run{}
		err := run(r, rec)
		if verr != nil && (err == nil || len(rec.creates) > 0 || r.Changed) {
			t.Fatalf("the inputs fail (%v), yet the run gave %v after creates %q", verr, err, rec.creates)
		}
		if err == nil && len(rec.creates) != 1 {
			t.Fatalf("a successful run made %d creates", len(rec.creates))
		}
	})
}
