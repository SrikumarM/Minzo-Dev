// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// goodManifest is a valid task.yaml with every input type.
const goodManifest = `id: 7F3C2A64-8C0E-4B8A-9D38-5B8F0D1C2E11
name: HelloPlugin
version: 1.2.3
friendlyName: Hello
description: Says hello.
category: Utility
minimumAgentVersion: 1.0.0
demands: [node]
inputs:
  - {name: text, type: string, required: true, label: Text, helpMarkDown: ignored}
  - {name: body, type: multiLine}
  - {name: strict, type: boolean, default: false}
  - {name: level, type: pickList, options: {low: Low, high: High}, default: low}
  - {name: folder, type: filePath}
  - {name: count, type: int, default: 3}
  - {name: cert, type: secureFile}
  - {name: hook, type: "connection:generic"}
  - {name: repo, type: "connection:git"}
outputs:
  - name: statusCode
execution:
  node: {target: index.js}
  process: {target: bin/hello, platforms: [linux-x64, windows-x64]}
`

type entry struct {
	name, body string
	mode       fs.FileMode
}

// bundleZip zips entries; a nil list gives the good manifest with its two targets.
func bundleZip(t *testing.T, entries ...entry) []byte {
	t.Helper()
	if entries == nil {
		entries = []entry{{"task.yaml", goodManifest, 0}, {"index.js", "1", 0}, {"bin/hello", "x", 0o755}}
	}
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(e.body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withManifest is the good bundle with task.yaml changed by replacing old with new.
func withManifest(t *testing.T, old, new string) []byte {
	t.Helper()
	m := strings.Replace(goodManifest, old, new, 1)
	if m == goodManifest {
		t.Fatalf("%q is not in the manifest", old)
	}
	return bundleZip(t, entry{"task.yaml", m, 0}, entry{"index.js", "1", 0}, entry{"bin/hello", "x", 0o755})
}

func TestReadBundle(t *testing.T) {
	c := load(t)
	p, err := c.ReadBundle(bundleZip(t))
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11" || p.Name != "HelloPlugin" || len(p.Inputs) != 9 || p.Execution["process"].Platforms[1] != "windows-x64" {
		t.Fatalf("manifest %+v", p)
	}
	task := p.Task("abc")
	if task.Major != 1 || task.Version != "1.2.3" || task.Tier != "Plugin" || !task.AllowsPool(false) || task.AllowsPool(true) ||
		task.Plugin.ID != p.ID || task.Plugin.SHA256 != "abc" || task.Plugin.MinAgent != "1.0.0" || task.Demands[0] != "node" {
		t.Fatalf("task %+v", task)
	}
	if lvl := task.Inputs[3]; lvl.Type != "pickList" || strings.Join(lvl.Options, ",") != "high,low" || lvl.Default != "low" {
		t.Errorf("pickList input %+v", lvl)
	}
	if strict := task.Inputs[2]; strict.Default != "false" {
		t.Errorf("a YAML boolean default reads as %q", strict.Default)
	}
}

// TestReadBundleRefusals: every rule of ADR 0029 refuses its bundle with its own message.
func TestReadBundleRefusals(t *testing.T) {
	c := load(t)
	ok := []entry{{"task.yaml", goodManifest, 0}, {"index.js", "1", 0}, {"bin/hello", "x", 0}}
	many := []entry{{"task.yaml", goodManifest, 0}, {"index.js", "1", 0}, {"bin/hello", "x", 0}}
	for i := range 5000 {
		many = append(many, entry{name: "f/" + strconv.Itoa(i)})
	}
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"not a zip", []byte("PK no"), "not a zip file"},
		{"too large", make([]byte, MaxBundleZip+1), "over 100 MiB"},
		{"too many entries", bundleZip(t, many...), "more than 5000 entries"},
		{"manifest over 1 MiB", bundleZip(t, entry{"task.yaml", goodManifest + "#" + strings.Repeat("x", 1<<20), 0}), "task.yaml is over 1 MiB"},
		{"absolute", bundleZip(t, append(ok, entry{name: "/etc/x"})...), "not a plain relative path"},
		{"climbs", bundleZip(t, append(ok, entry{name: "a/../../x"})...), "not a plain relative path"},
		{"backslash", bundleZip(t, append(ok, entry{name: `a\x`})...), "not a plain relative path"},
		{"drive", bundleZip(t, append(ok, entry{name: "c:x"})...), "not a plain relative path"},
		{"symlink", bundleZip(t, append(ok, entry{"link", "index.js", fs.ModeSymlink | 0o777})...), "a link or a special file"},
		{"duplicate", bundleZip(t, append(ok, entry{name: "INDEX.js"})...), "differ only in letter case"},
		{"no manifest", bundleZip(t, entry{name: "index.js"}), "no task.yaml at its root"},
		{"nested manifest", bundleZip(t, entry{name: "x/task.yaml", body: goodManifest}), "no task.yaml at its root"},
		{"unknown field", withManifest(t, "category: Utility", "category: Utility\nicon: x.png"), "field icon not found"},
		{"bad id", withManifest(t, "id: 7F3C2A64-8C0E-4B8A-9D38-5B8F0D1C2E11", "id: 42"), "id must be a UUID"},
		{"bad name", withManifest(t, "name: HelloPlugin", "name: hello-plugin"), "must start with a capital letter"},
		{"built-in name", withManifest(t, "name: HelloPlugin", "name: Filecopy"), "is a built-in task"},
		{"later-tier built-in name", withManifest(t, "name: HelloPlugin", "name: CloudCli"), "is a built-in task"},
		{"no description", withManifest(t, "description: Says hello.", "description: ''"), "friendlyName, description and category are required"},
		{"bad version", withManifest(t, "version: 1.2.3", "version: 1.2"), "must be major.minor.patch"},
		{"major 0", withManifest(t, "version: 1.2.3", "version: 0.1.0"), "a major of 1 or more"},
		{"leading zero", withManifest(t, "version: 1.2.3", "version: 01.2.3"), "must be major.minor.patch"},
		{"bad agent version", withManifest(t, "minimumAgentVersion: 1.0.0", "minimumAgentVersion: latest"), "minimumAgentVersion"},
		{"input type", withManifest(t, "type: multiLine", "type: radio"), `input "body": type "radio"`},
		{"ssh connection", withManifest(t, `type: "connection:generic"`, `type: "connection:ssh"`), "a plugin input takes connection:"},
		{"pickList options", withManifest(t, "options: {low: Low, high: High}, default: low", "default: low"), "a pickList needs options"},
		{"pickList default", withManifest(t, "default: low}", "default: mid}"), `default "mid" is not one of its options`},
		{"boolean default", withManifest(t, "default: false", "default: maybe"), "is not true or false"},
		{"int default", withManifest(t, "default: 3", "default: three"), "is not an integer"},
		{"input clash", withManifest(t, "name: body", "name: TEXT"), "another input has this name"},
		{"output name", withManifest(t, "name: statusCode", "name: 'status code'"), "output"},
		{"native", withManifest(t, "node: {target: index.js}", "native: {}"), "execution.native is for built-in tasks only"},
		{"unknown handler", withManifest(t, "node: {target: index.js}", "python: {target: index.js}"), "execution.python is not a handler"},
		{"no handler", withManifest(t, "  node: {target: index.js}\n  process: {target: bin/hello, platforms: [linux-x64, windows-x64]}\n", ""), "execution needs a handler"},
		{"missing target", withManifest(t, "target: index.js", "target: main.js"), `target "main.js" is not a file of the bundle`},
		{"target outside", withManifest(t, "target: index.js", "target: ../index.js"), "must be a file path relative to the bundle root"},
		{"absolute target", withManifest(t, "target: index.js", "target: /bin/sh"), "must be a file path relative to the bundle root"},
		{"process without platforms", withManifest(t, ", platforms: [linux-x64, windows-x64]", ""), "platforms must list where the file runs"},
		{"bad platform", withManifest(t, "windows-x64]", "windows-arm64]"), `"windows-arm64" is not one of`},
		{"platforms on node", withManifest(t, "target: index.js}", "target: index.js, platforms: [linux-x64]}"), "platforms is for process only"},
	}
	for _, tc := range cases {
		_, err := c.ReadBundle(tc.data)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}

// TestReadBundleExpandedCap: a zip whose files expand past 500 MiB is refused, though the zip is
// small, and its header cannot understate the size.
func TestReadBundleExpandedCap(t *testing.T) {
	if testing.Short() {
		t.Skip("deflates 501 MiB")
	}
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, _ := zw.Create("task.yaml")
	w.Write([]byte(goodManifest))
	w, _ = zw.Create("big")
	chunk := make([]byte, 1<<20)
	for range 501 {
		w.Write(chunk)
	}
	zw.Close()
	if _, err := load(t).ReadBundle(b.Bytes()); err == nil || !strings.Contains(err.Error(), "expands to more than 500 MiB") {
		t.Fatalf("%v", err)
	}
}

// TestZipFolder: the example plugin zips and reads back; a link in the folder is refused.
func TestZipFolder(t *testing.T) {
	data, err := ZipFolder("../../../examples/plugins/webhook-notify")
	if err != nil {
		t.Fatal(err)
	}
	p, err := load(t).ReadBundle(data)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "WebhookNotify" || p.Version != "1.0.0" || p.Execution["node"].Target != "index.js" || p.Inputs[0].Type != "connection:generic" {
		t.Fatalf("example manifest %+v", p)
	}
	// Dot entries are left out of a folder import.
	dot := t.TempDir()
	for name, body := range map[string]string{"task.yaml": goodManifest, "index.js": "1", ".env": "SECRET=1", ".git/config": "x", "lib/.npmrc": "x", "lib/a.js": "1"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dot, name)), 0o755)
		os.WriteFile(filepath.Join(dot, name), []byte(body), 0o644)
	}
	data, err = ZipFolder(dot)
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	slices.Sort(names)
	if strings.Join(names, " ") != "index.js lib/ lib/a.js task.yaml" {
		t.Errorf("folder zip entries %q, want no dot entries", names)
	}
	if runtime.GOOS == "windows" {
		return
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "task.yaml"), []byte(goodManifest), 0o644)
	os.Symlink("/etc/passwd", filepath.Join(dir, "index.js"))
	if _, err := ZipFolder(dir); err == nil || !strings.Contains(err.Error(), "a link or a special file") {
		t.Fatalf("a folder with a link: %v", err)
	}
}
