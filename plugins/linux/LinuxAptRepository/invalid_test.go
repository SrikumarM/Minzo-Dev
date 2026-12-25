// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

var valid = map[string]string{"REPO": repoA, "FILENAME": "tools", "MODE": "0644", "UPDATECACHE": "true",
	"UPDATECACHERETRIES": "3", "UPDATECACHERETRYMAXDELAY": "5", "VALIDATECERTS": "true", "DIFF": "true"}

func with(kv ...string) map[string]string { return negtest.With(valid, kv...) }

func invalidCases() []negtest.Case {
	cases := []negtest.Case{
		{"repo missing", with("REPO", ""), "repo is required"},
		{"repo spaces", with("REPO", "   "), "repo is required"},
		{"repo only a newline", with("REPO", "\n"), "repo is required"},
		{"repo two lines", with("REPO", repoA+"\n"+repoA), "input repo"},
		{"repo tab inside", with("REPO", "deb\thttps://repo.example.com/apt stable main"), "input repo"},
		{"repo only the type", with("REPO", "deb"), "input repo"},
		{"repo no suite", with("REPO", "deb https://repo.example.com/apt"), "input repo"},
		{"repo rpm", with("REPO", "rpm https://repo.example.com/apt stable main"), "input repo"},
		{"repo no component", with("REPO", "deb https://repo.example.com/apt stable"), "input repo"},
		{"repo flat with component", with("REPO", "deb https://repo.example.com/apt ./ main"), "input repo"},
		{"repo no scheme", with("REPO", "deb repo.example.com/apt stable main"), "input repo"},
		{"repo user info", with("REPO", "deb https://user:secret@repo.example.com/apt stable main"), "input repo"},
		{"repo comment", with("REPO", repoA+" # x"), "input repo"},
		{"repo option without value", with("REPO", "deb [arch] https://repo.example.com/apt stable main"), "input repo"},
		{"repo option open", with("REPO", "deb [arch=amd64 https://repo.example.com/apt stable main"), "input repo"},
		{"repo option with quote", with("REPO", `deb [signed-by="/k"] https://repo.example.com/apt stable main`), "input repo"},
		{"repo dash address", with("REPO", "deb -x stable main"), "input repo"},
		{"repo dash suite", with("REPO", "deb https://repo.example.com/apt -stable main"), "input repo"},
		{"repo dash component", with("REPO", "deb https://repo.example.com/apt stable -main"), "input repo"},
		{"repo ppa empty", with("REPO", "ppa:"), "input repo"},
		{"repo ppa upper", with("REPO", "ppa:Owner/tools"), "input repo"},
		{"repo ppa slash", with("REPO", "ppa:owner/a/b"), "input repo"},
		{"repo ppa dot dot", with("REPO", "ppa:../x"), "input repo"},
		{"state unknown", with("STATE", "gone"), "input state"},
		{"filename slash", with("FILENAME", "a/b"), "input filename"},
		{"filename dot dot", with("FILENAME", ".."), "input filename"},
		{"filename traversal", with("FILENAME", "../../cron.d/x"), "input filename"},
		{"filename absolute", with("FILENAME", "/etc/passwd"), "input filename"},
		{"filename hidden", with("FILENAME", ".hidden"), "input filename"},
		{"filename space", with("FILENAME", "my tools"), "input filename"},
		{"filename only .list", with("FILENAME", ".list"), "input filename"},
		{"mode word", with("MODE", "abc"), "input mode"},
		{"mode not octal", with("MODE", "0999"), "input mode"},
		{"mode negative", with("MODE", "-1"), "input mode"},
		{"mode symbolic", with("MODE", "u+rw"), "input mode"},
		{"mode setuid", with("MODE", "4755"), "input mode"},
		{"mode long", with("MODE", "000644"), "input mode"},
		{"updateCache yes", with("UPDATECACHE", "yes"), "input updateCache"},
		{"retries word", with("UPDATECACHERETRIES", "abc"), "input updateCacheRetries"},
		{"retries zero", with("UPDATECACHERETRIES", "0"), "input updateCacheRetries"},
		{"retries negative", with("UPDATECACHERETRIES", "-1"), "input updateCacheRetries"},
		{"retries big", with("UPDATECACHERETRIES", "101"), "input updateCacheRetries"},
		{"retries huge", with("UPDATECACHERETRIES", "99999999999999999999"), "input updateCacheRetries"},
		{"delay negative", with("UPDATECACHERETRYMAXDELAY", "-1"), "input updateCacheRetryMaxDelay"},
		{"delay big", with("UPDATECACHERETRYMAXDELAY", "3601"), "input updateCacheRetryMaxDelay"},
		{"delay word", with("UPDATECACHERETRYMAXDELAY", "1s"), "input updateCacheRetryMaxDelay"},
		{"validateCerts maybe", with("VALIDATECERTS", "maybe"), "input validateCerts"},
		{"codename upper", with("CODENAME", "Noble"), "input codename"},
		{"codename path", with("CODENAME", "../x"), "input codename"},
		{"diff 1", with("DIFF", "1"), "input diff"},
	}
	for _, p := range negtest.Injections {
		cases = append(cases,
			negtest.Case{"REPO " + p[0], with("REPO", p[1]), "input repo"},
			negtest.Case{"REPO " + p[0] + " absent", with("REPO", p[1], "STATE", "absent"), "input repo"},
			negtest.Case{"REPO suite " + p[0], with("REPO", "deb https://repo.example.com/apt "+p[1]+" main"), "input repo"},
			negtest.Case{"REPO component " + p[0], with("REPO", "deb https://repo.example.com/apt stable "+p[1]), "input repo"},
			negtest.Case{"REPO ppa " + p[0], with("REPO", "ppa:owner/"+p[1]), "input repo"},
			negtest.Case{"FILENAME " + p[0], with("FILENAME", p[1]), "input filename"},
			negtest.Case{"CODENAME " + p[0], with("CODENAME", p[1]), "input codename"},
			negtest.Case{"MODE " + p[0], with("MODE", p[1]), "input mode"},
		)
		if p[0] != "dash" && p[0] != "double dash" { // a dash inside an address path is fine
			cases = append(cases, negtest.Case{"REPO address " + p[0], with("REPO", "deb https://repo.example.com/"+p[1]+" stable main"), "input repo"})
		}
	}
	return cases
}

// Every bad input fails before a file is written, a key is downloaded or the cache is updated.
func TestInvalid(t *testing.T) {
	negtest.Run(t, invalidCases(), func(t *testing.T, dir string) (string, negtest.Try) {
		m := newMachine(t)
		m.root = dir
		m.write(t, "/etc/os-release", "ID=ubuntu\nUBUNTU_CODENAME=noble\n")
		m.write(t, "/etc/apt/sources.list", "deb http://archive.example.com/ubuntu noble main\n")
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, m.sys)
			return r.Changed, m.calls, err
		}
	})
}

func FuzzInputs(f *testing.F) {
	f.Add(repoA, "present", "tools", "0644", "3", "", "false")
	f.Add("ppa:owner/tools", "present", "", "", "", "noble", "true")
	f.Add(repoA, "absent", "", "", "", "", "")
	f.Add("deb [arch=amd64] file:/srv/repo ./", "present", "", "600", "1", "", "false")
	for _, c := range invalidCases() {
		in := c.In
		f.Add(in["REPO"], in["STATE"], in["FILENAME"], in["MODE"], in["UPDATECACHERETRIES"], in["CODENAME"], "false")
	}
	f.Fuzz(func(t *testing.T, repo, state, filename, mode, retries, codename, checkOnly string) {
		task.Out = io.Discard
		in := map[string]string{"REPO": repo, "STATE": state, "FILENAME": filename, "MODE": mode,
			"UPDATECACHERETRIES": retries, "UPDATECACHERETRYMAXDELAY": "0", "CODENAME": codename, "CHECKONLY": checkOnly}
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
		// The fakes never fail, so every error comes before the first call.
		if err != nil && len(m.calls) != 0 {
			t.Fatalf("calls %q after error %v", m.calls, err)
		}
		if co && len(m.calls) != 0 {
			t.Fatalf("checkOnly made calls %q", m.calls)
		}
	})
}
