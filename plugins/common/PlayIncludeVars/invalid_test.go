// SPDX-License-Identifier: Apache-2.0

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

var fixture = map[string]string{"vars.yml": "a: 1\n", "sub/b.yml": "b: 2\n"}

func TestInvalidInputs(t *testing.T) {
	root := string(filepath.Separator)
	cases := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"nothing", map[string]string{}, "input file or the input dir"},
		{"spaces", map[string]string{"file": "   ", "dir": "\t"}, "input file or the input dir"},
		{"newline only", map[string]string{"file": "\n", "dir": "\r\n"}, "input file or the input dir"},
		{"both", map[string]string{"file": "vars.yml", "dir": "sub"}, "file and dir"},
		{"file newline", map[string]string{"file": "vars.yml\nother"}, "input file holds"},
		{"dir newline", map[string]string{"dir": "sub\rx"}, "input dir holds"},
		{"file missing", map[string]string{"file": "nope.yml"}, "input file: "},
		{"file dotdot", map[string]string{"file": "../../../../../../../no-such-file.yml"}, "input file: "},
		{"file injection", map[string]string{"file": "x;echo INJECTED"}, "input file: "},
		{"file subst", map[string]string{"file": "$(echo INJECTED)"}, "input file: "},
		{"file dash", map[string]string{"file": "-rf"}, "input file: "},
		{"file is folder", map[string]string{"file": "sub"}, "is a folder"},
		{"file is dot", map[string]string{"file": "."}, "is a folder"},
		{"file is root", map[string]string{"file": root}, "is a folder"},
		{"dir is file", map[string]string{"dir": "vars.yml"}, "input dir: "},
		{"dir missing", map[string]string{"dir": "no-such-dir"}, "input dir: "},
		{"dir pipe", map[string]string{"dir": "a|b"}, "input dir: "},
		{"depth text", map[string]string{"dir": "sub", "depth": "abc"}, "input depth"},
		{"depth negative", map[string]string{"dir": "sub", "depth": "-1"}, "input depth"},
		{"depth huge", map[string]string{"dir": "sub", "depth": "99999999999999999999"}, "input depth"},
		{"depth over max", map[string]string{"dir": "sub", "depth": "1001"}, "input depth"},
		{"depth float", map[string]string{"dir": "sub", "depth": "1.5"}, "input depth"},
		{"depth with file", map[string]string{"file": "vars.yml", "depth": "2"}, "depth works only with dir"},
		{"match bad", map[string]string{"dir": "sub", "filesMatching": "("}, "input filesMatching"},
		{"match with file", map[string]string{"file": "vars.yml", "filesMatching": "x"}, "filesMatching works only"},
		{"ignore bad", map[string]string{"dir": "sub", "ignoreFiles": "ok\n[x"}, "input ignoreFiles"},
		{"ignore with file", map[string]string{"file": "vars.yml", "ignoreFiles": "x"}, "ignoreFiles works only"},
		{"ext space", map[string]string{"dir": "sub", "extensions": "y ml"}, "input extensions"},
		{"ext injection", map[string]string{"dir": "sub", "extensions": "x;echo INJECTED"}, "input extensions"},
		{"ext dots", map[string]string{"dir": "sub", "extensions": ".."}, "input extensions"},
		{"ext slash", map[string]string{"dir": "sub", "extensions": "../yml"}, "input extensions"},
		{"ext with file", map[string]string{"file": "vars.yml", "extensions": "yml"}, "extensions works only"},
		{"unknown yes", map[string]string{"dir": "sub", "ignoreUnknownExtensions": "yes"}, "input ignoreUnknownExtensions"},
		{"unknown with file", map[string]string{"file": "vars.yml", "ignoreUnknownExtensions": "true"}, "ignoreUnknownExtensions works only"},
		{"name injection", map[string]string{"file": "vars.yml", "name": "x;echo INJECTED"}, "input name"},
		{"name subst", map[string]string{"file": "vars.yml", "name": "$(echo INJECTED)"}, "input name"},
		{"name backtick", map[string]string{"file": "vars.yml", "name": "a`b"}, "input name"},
		{"name quotes", map[string]string{"file": "vars.yml", "name": `a"b'c`}, "input name"},
		{"name pipe", map[string]string{"file": "vars.yml", "name": "a|b"}, "input name"},
		{"name amp", map[string]string{"file": "vars.yml", "name": "a&b"}, "input name"},
		{"name space", map[string]string{"file": "vars.yml", "name": "a b"}, "input name"},
		{"name newline", map[string]string{"file": "vars.yml", "name": "a\nb"}, "input name"},
		{"name bracket", map[string]string{"file": "vars.yml", "name": "a]b"}, "input name"},
		{"name dash", map[string]string{"file": "vars.yml", "name": "-x"}, "input name"},
		{"name digit", map[string]string{"file": "vars.yml", "name": "1x"}, "input name"},
		{"name predefined", map[string]string{"file": "vars.yml", "name": "Agent.Name"}, "input name"},
		{"name changed", map[string]string{"file": "vars.yml", "name": "CHANGED"}, "input name"},
		{"hash unknown", map[string]string{"file": "vars.yml", "hashBehaviour": "deep"}, "input hashBehaviour"},
		{"hash injection", map[string]string{"file": "vars.yml", "hashBehaviour": "merge;echo INJECTED"}, "input hashBehaviour"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := try(t, fixture, c.inputs)
			if r.err == nil || !strings.Contains(r.err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", r.err, c.want)
			}
		})
	}
}

func FuzzInputs(f *testing.F) {
	f.Add("vars.yml", "", "", "", "", "", "", "", "", "a: 1\nb: [x]\n")
	f.Add("", "sub", "2", "^b", "x\n\\.bak", "yml,json", "true", "cfg", "merge", "c: {d: 1}\n")
	f.Add("vars.yml", "sub", "", "", "", "", "", "", "", "")
	f.Add("", "sub", "-1", "(", "[", "y ml", "yes", "x;echo INJECTED", "deep", "a: &x 1\n")
	f.Add("$(echo INJECTED)", "", "abc", "", "", "", "", "a`b", "", "- a\n")
	f.Add("vars.yml", "", "", "", "", "", "", "", "", "changed: 1\nSystem.X: 2\nFoo: 1\nfoo: 2\n")
	f.Fuzz(func(t *testing.T, file, dir, depth, match, ignore, exts, unknown, name, hash, content string) {
		all := file + dir + depth + match + ignore + exts + unknown + name + hash
		if strings.ContainsRune(all, 0) {
			t.Skip("an environment variable cannot hold NUL")
		}
		for _, p := range []string{strings.TrimSpace(file), strings.TrimSpace(dir)} {
			if filepath.IsAbs(p) || filepath.VolumeName(p) != "" || strings.HasPrefix(p, "/") || strings.Contains(p, "..") {
				t.Skip("a path outside the test folder could be the whole disk or a device")
			}
		}
		files := map[string]string{"vars.yml": content, "sub/b.yml": content, "sub/c.json": content}
		r := try(t, files, map[string]string{"file": file, "dir": dir, "depth": depth, "filesMatching": match,
			"ignoreFiles": ignore, "extensions": exts, "ignoreUnknownExtensions": unknown, "name": name, "hashBehaviour": hash})
		// try fails the test when a failed run set a variable or a line could pass for a command.
		if r.err == nil && r.outputs["includedVarFiles"] == "" {
			t.Fatalf("a successful run did not set includedVarFiles:\n%s", r.out)
		}
	})
}
