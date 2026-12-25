// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/protocol"
)

// transformMessage is a job of steps with the variables vars and the secrets secrets.
func transformMessage(vars, secrets map[string]string, steps ...map[string]any) map[string]any {
	msg := fakeMessage(steps...)
	for k, v := range vars {
		msg["variables"].(map[string]string)[k] = v
	}
	for k, v := range secrets {
		msg["secrets"].(map[string]string)[k] = v
	}
	return msg
}

// TestConfigTransformJSON covers R7 and R8: a dotted key and an array item are replaced in place,
// a missing key is not added, a BOM and CRLF stay, Build.BuildId is never substituted, a key
// holding an object warns, and a secret is substituted without reaching the log.
func TestConfigTransformJSON(t *testing.T) {
	work := t.TempDir()
	site := filepath.Join(work, "site")
	in := "\ufeff{\r\n  \"Data\": {\r\n    \"DefaultConnection\": {\r\n      \"ConnectionString\": \"dev\"\r\n    }\r\n  },\r\n" +
		"  \"Port\": 80,\r\n  \"Build\": { \"BuildId\": \"keep\" },\r\n  \"Secret\": \"x\",\r\n  \"Obj\": { \"a\": 1 },\r\n  \"List\": [ \"a\", \"b\" ]\r\n}\r\n"
	want := "\ufeff{\r\n  \"Data\": {\r\n    \"DefaultConnection\": {\r\n      \"ConnectionString\": \"Server=prod;\\\"q\\\"\"\r\n    }\r\n  },\r\n" +
		"  \"Port\": 8080,\r\n  \"Build\": { \"BuildId\": \"keep\" },\r\n  \"Secret\": \"s3cr3t-value\",\r\n  \"Obj\": { \"a\": 1 },\r\n  \"List\": [ \"a\", \"B\" ]\r\n}\r\n"
	writeBytes(t, filepath.Join(site, "appsettings.json"), []byte(in))
	f := &fakeReports{}
	req := runInWork(t, f, work, transformMessage(
		map[string]string{"Data.DefaultConnection.ConnectionString": `Server=prod;"q"`, "Port": "8080", "Missing.Key": "m",
			"List.1": "B", "Obj": "o", "Build.BuildId": "999"},
		map[string]string{"Secret": "s3cr3t-value"},
		fileStep("ConfigTransform", map[string]string{"folderPath": site, "enableXmlTransform": "false", "jsonTargetFiles": "**/appsettings.json"})))
	wantResults(t, f, protocol.Succeeded)
	if got := readFile(t, filepath.Join(site, "appsettings.json")); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	wantIssue(t, f, 1, "Obj")
	if text := stepText(t, f, 1, req); strings.Contains(text, "s3cr3t-value") {
		t.Fatalf("the secret reached the log: %s", text)
	}
}

// TestConfigTransformXML covers R7, R10 and R11 through the task: the default rule pairs
// web.Release.config with web.config, a Replace with no match warns, and appSettings take
// their variables afterwards.
func TestConfigTransformXML(t *testing.T) {
	work := t.TempDir()
	site := filepath.Join(work, "site")
	writeTree(t, site, map[string]string{
		"web.config":         `<configuration><appSettings><add key="A" value="1"/><add key="B" value="2"/></appSettings></configuration>`,
		"web.Release.config": `<configuration ` + xdtDecl + `><appSettings><add key="A" value="r" xdt:Transform="SetAttributes" xdt:Locator="Match(key)"/><add key="zz" xdt:Transform="Replace" xdt:Locator="Match(key)"/></appSettings></configuration>`,
		"sub/app.config":     `<configuration/>`,
	})
	f := &fakeReports{}
	runInWork(t, f, work, transformMessage(map[string]string{"B": "from var"}, nil,
		fileStep("ConfigTransform", map[string]string{"folderPath": site, "xmlTargetFiles": `**\web.config`})))
	wantResults(t, f, protocol.Succeeded)
	if got := readFile(t, filepath.Join(site, "web.config")); got != `<configuration><appSettings><add key="A" value="r"/><add key="B" value="from var"/></appSettings></configuration>` {
		t.Fatalf("%s", got)
	}
	wantIssue(t, f, 1, "found no element")
}

// TestConfigTransformImport covers AE9 through the task.
func TestConfigTransformImport(t *testing.T) {
	work := t.TempDir()
	site := filepath.Join(work, "site")
	writeTree(t, site, map[string]string{
		"web.config":         `<configuration/>`,
		"web.Release.config": `<configuration ` + xdtDecl + `><xdt:Import path="evil.dll"/></configuration>`,
	})
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(fileStep("ConfigTransform", map[string]string{"folderPath": site})))
	wantResults(t, f, protocol.Failed)
	wantIssue(t, f, 1, "xdt:Import")
}

// TestConfigTransformZip covers R9: the default folderPath matches two zips; the one with a
// release transform is written back with its entry order kept, and the other keeps its bytes.
func TestConfigTransformZip(t *testing.T) {
	work := t.TempDir()
	changed, same := filepath.Join(sourcesOf(work), "drop", "site.zip"), filepath.Join(sourcesOf(work), "other.zip")
	writeBytes(t, changed, zipOf(t, "z.txt", "z", "web.config", `<configuration><a/></configuration>`,
		`cfg\web.Release.config`, `<x/>`, "web.Release.config", `<configuration `+xdtDecl+`><a v="1" xdt:Transform="SetAttributes"/></configuration>`))
	writeBytes(t, same, zipOf(t, "web.config", `<configuration/>`, "readme.txt", "r"))
	before := readFile(t, same)
	f := &fakeReports{}
	runInWork(t, f, work, fakeMessage(fileStep("ConfigTransform", nil)))
	wantResults(t, f, protocol.Succeeded)
	if readFile(t, same) != before {
		t.Fatal("the unchanged zip was rewritten")
	}
	b, err := os.ReadFile(changed)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, zf := range zr.File {
		names = append(names, zf.Name)
		if zf.Name == "web.config" {
			rc, _ := zf.Open()
			var body bytes.Buffer
			_, _ = body.ReadFrom(rc)
			rc.Close()
			if body.String() != `<configuration><a v="1"/></configuration>` {
				t.Fatalf("web.config %s", body.String())
			}
		}
	}
	if !slices.Equal(names, []string{"z.txt", "web.config", `cfg\web.Release.config`, "web.Release.config"}) {
		t.Fatalf("entries %q", names)
	}
}

// TestConfigTransformChanged: the first run changes web.config; the second run's transform
// changes it again but the substitution puts back what was there, so the file keeps its time and
// changed is false.
func TestConfigTransformChanged(t *testing.T) {
	work := t.TempDir()
	site := filepath.Join(work, "site")
	cfg := filepath.Join(site, "web.config")
	writeTree(t, site, map[string]string{
		"web.config":         `<configuration><appSettings><add key="B" value="2"/></appSettings></configuration>`,
		"web.Release.config": `<configuration ` + xdtDecl + `><appSettings><add key="B" value="release" xdt:Transform="SetAttributes" xdt:Locator="Match(key)"/></appSettings></configuration>`,
	})
	run := func() string {
		t.Helper()
		f := &fakeReports{}
		req := runInWork(t, f, work, transformMessage(map[string]string{"B": "from var"}, nil,
			namedStep("ConfigTransform", "xf", map[string]string{"folderPath": site, "xmlTargetFiles": `**\web.config`})))
		wantResults(t, f, protocol.Succeeded)
		return outputsOf(t, req)["xf.changed"]
	}
	if got := run(); got != "true" {
		t.Fatalf("first run changed = %q", got)
	}
	want := readFile(t, cfg)
	old := time.Unix(1e9, 0)
	if err := os.Chtimes(cfg, old, old); err != nil {
		t.Fatal(err)
	}
	if got := run(); got != "false" {
		t.Fatalf("second run changed = %q", got)
	}
	if fi, err := os.Stat(cfg); err != nil || !fi.ModTime().Equal(old) || readFile(t, cfg) != want {
		t.Fatalf("web.config was rewritten: %v %v %q", fi, err, readFile(t, cfg))
	}
}
