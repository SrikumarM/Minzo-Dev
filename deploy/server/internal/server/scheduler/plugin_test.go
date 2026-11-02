// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/ytree"
	"github.com/batikair/pipelines/internal/server/compiler"
	"github.com/batikair/pipelines/internal/server/objects"
	"github.com/batikair/pipelines/internal/server/objects/objectstest"
	"github.com/batikair/pipelines/internal/server/plugins"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/tasks"
)

// pluginResolver answers a compile in the fixture's project, with the imported plugin tasks.
type pluginResolver struct{ db store.DB }

func (pluginResolver) Pin(ytree.Repo, string) (string, error) { return "", errors.New("no pins") }
func (pluginResolver) PoolExists(string) bool                 { return true }
func (pluginResolver) EnvironmentExists(string) bool          { return true }
func (r pluginResolver) CheckConnection(name, kind string) error {
	c, err := store.ConnectionByName(ctx, r.db, "platform", name)
	if err == nil && c.Kind != kind {
		err = fmt.Errorf("connection '%s' is a %s connection, not %s", name, c.Kind, kind)
	}
	return err
}
func (r pluginResolver) PluginTask(name string, major int) (*tasks.Task, error) {
	return plugins.Latest(ctx, r.db, name, major)
}

type yamlSource string

func (y yamlSource) ReadFile(ytree.Repo, string, string) ([]byte, error) { return []byte(y), nil }

// rezip is the zip data with task.yaml's text changed by replacing each old with its new.
func rezip(t *testing.T, data []byte, pairs ...string) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, f := range zr.File {
		r, _ := f.Open()
		body, _ := io.ReadAll(r)
		if f.Name == "task.yaml" {
			body = []byte(strings.NewReplacer(pairs...).Replace(string(body)))
		}
		w, _ := zw.Create(f.Name)
		w.Write(body)
	}
	zw.Close()
	return b.Bytes()
}

// TestPluginTaskJobMessage imports the example plugin, compiles a pipeline that uses
// WebhookNotify@1 and checks what the job message pins: the highest 1.x.y, its id, bundle sha256,
// handlers and input types, with the task's defaults applied (ADR 0029).
func TestPluginTaskJobMessage(t *testing.T) {
	f := newFixture(t)
	cat, err := tasks.Load()
	if err != nil {
		t.Fatal(err)
	}
	f.s.o.Tasks = cat
	objs := objectstest.S3(t)
	example, err := plugins.Read("../../../examples/plugins/webhook-notify")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plugins.Import(ctx, f.db, objs, cat, example, 0); err != nil {
		t.Fatal(err)
	}
	v120 := rezip(t, example, "version: 1.0.0", "version: 1.2.0")
	for _, data := range [][]byte{v120, rezip(t, example, "version: 1.0.0", "version: 2.0.0")} {
		if _, err := plugins.Import(ctx, f.db, objs, cat, data, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := plugins.Import(ctx, f.db, objs, cat, v120, 0); !errors.Is(err, plugins.ErrExists) {
		t.Errorf("a second import of 1.2.0: %v, want ErrExists", err)
	}
	other := rezip(t, example, "7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11", "11111111-2222-4333-8444-555555555555", "name: WebhookNotify", "name: WEBHOOKNOTIFY")
	if _, err := plugins.Import(ctx, f.db, objs, cat, other, 0); !errors.Is(err, store.ErrPluginName) {
		t.Errorf("another id under the name: %v, want ErrPluginName", err)
	}
	renamed := rezip(t, example, "version: 1.0.0", "version: 1.3.0", "name: WebhookNotify", "name: ChatNotify")
	if _, err := plugins.Import(ctx, f.db, objs, cat, renamed, 0); !errors.Is(err, store.ErrPluginName) {
		t.Errorf("the id under another name: %v, want ErrPluginName", err)
	}
	row, err := store.PluginTaskByVersion(ctx, f.db, "7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11", "1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(v120)
	r, err := objs.Get(ctx, row.ObjectKey)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := io.ReadAll(r)
	r.Close()
	if row.SHA256 != hex.EncodeToString(sum[:]) || !bytes.Equal(stored, v120) || !strings.HasPrefix(row.ObjectKey, "tasks/") {
		t.Fatalf("row %+v; stored bundle equal: %v", row, bytes.Equal(stored, v120))
	}
	var _ objects.Bytes = objs

	if _, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: "release-chat", Kind: "generic",
		URL: "https://chat.example", Auth: []byte("sealed-auth"), TriggerMode: "webhook", PollIntervalSeconds: 60}); err != nil {
		t.Fatal(err)
	}
	comp, err := compiler.New()
	if err != nil {
		t.Fatal(err)
	}
	compile := func(yaml string) compiler.Result {
		return comp.Compile(compiler.Context{File: "pipeline.yml", Commit: strings.Repeat("a", 40), Ref: "refs/heads/main"},
			yamlSource(yaml), pluginResolver{f.db})
	}
	res := compile(`pool: linux
steps:
  - task: webhooknotify@1
    name: notify
    inputs:
      webhook: release-chat
      message: deployed
      severity: WARNING
`)
	if res.Plan == nil {
		t.Fatalf("compile: %+v", res.Diagnostics)
	}
	if s := res.Plan.Stages[0].Jobs[0].Steps[1]; s.Task != "WebhookNotify" || s.Version != "1.2.0" || s.TaskID != row.ID {
		t.Fatalf("plan step %+v", s)
	}
	for yaml, want := range map[string]string{
		"pool: linux\nsteps:\n  - task: WebhookNotify@3\n":                                                                  "unknown task 'WebhookNotify@3'",
		"pool: linux\nsteps:\n  - task: WebhookNotify@1\n    inputs: {webhook: release-chat, message: x, severity: loud}\n": "input 'severity' must be one of error, info, warning",
		"pool: linux\nsteps:\n  - task: WebhookNotify@1\n    inputs: {message: x}\n":                                        "task 'WebhookNotify@1' needs input 'webhook'",
		"pool: linux\nsteps:\n  - task: WebhookNotify@1\n    inputs: {webhook: nowhere, message: x}\n":                      "input 'webhook'",
		"pool: linux\nsteps:\n  - task: WebhookNotify@1\n    inputs: {webhook: 'release-chat, release-chat', message: x}\n": "input 'webhook' of a plugin task names one connection, not 2",
	} {
		res := compile(yaml)
		if res.Plan != nil || len(res.Diagnostics) == 0 || !strings.Contains(fmt.Sprint(res.Diagnostics), want) {
			t.Errorf("%q: %+v, want %q", yaml, res.Diagnostics, want)
		}
	}

	run := f.newRun(res.Plan)
	f.reconcile(run.ID)
	ds := f.dispatchOf(run.ID, f.jobs(run.ID)[0].ID)
	if len(ds) != 1 {
		t.Fatalf("%d dispatches", len(ds))
	}
	step := f.message(ds[0].ID)["steps"].([]any)[1].(map[string]any) // after the checkout of self
	task := step["task"].(map[string]any)
	got := fmt.Sprint(task["name"], " ", task["version"], " ", task["handler"], " ", task["id"], " ", task["sha256"], " ",
		task["minimumAgentVersion"], " ", task["execution"], " ", task["inputTypes"])
	want := fmt.Sprint("WebhookNotify 1.2.0 node 7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11 ", row.SHA256,
		" 1.0.0 map[node:map[target:index.js]] map[webhook:connection:generic]")
	if got != want {
		t.Errorf("message task %s\nwant %s", got, want)
	}
	if in := step["inputs"].(map[string]any); in["severity"] != "warning" || in["message"] != "deployed" || in["webhook"] != "release-chat" {
		t.Errorf("inputs %v, want the pickList value as its option is declared", in)
	}
	defaults := compile("pool: linux\nsteps:\n  - task: WebhookNotify@1\n    inputs: {webhook: release-chat, message: x}\n")
	run2 := f.newRun(defaults.Plan)
	f.reconcile(run2.ID)
	if in := f.message(f.dispatchOf(run2.ID, f.jobs(run2.ID)[0].ID)[0].ID)["steps"].([]any)[1].(map[string]any)["inputs"].(map[string]any); in["severity"] != "info" {
		t.Errorf("inputs %v, want the severity default applied", in)
	}

	// The version text and numbers must agree (migration 0020).
	if _, err := f.db.Exec(ctx, `INSERT INTO plugin_tasks (task_id, version, major, minor, patch, manifest, object_key, sha256, size)
		VALUES ($1, '1.9.0', 1, 8, 0, '{}', 'tasks/x', $2, 1)`, row.ID, row.SHA256); err == nil || !strings.Contains(err.Error(), "check") {
		t.Errorf("a version that disagrees with its numbers: %v", err)
	}

	// A stored manifest that no longer decodes fails the job instead of every reconcile.
	run3 := f.newRun(res.Plan)
	if _, err := f.db.Exec(ctx, `UPDATE plugin_tasks SET manifest = '"broken"' WHERE task_id = $1 AND version = '1.2.0'`, row.ID); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run3.ID)
	if j := f.jobs(run3.ID)[0]; j.Status != "completed" || j.Result == nil || *j.Result != "Failed" {
		t.Errorf("job of a broken manifest: %s %v %v", j.Status, j.Result, j.Issues)
	}
	var refs string
	f.db.QueryRow(ctx, "SELECT connection_refs::text FROM dispatches WHERE id = $1", ds[0].ID).Scan(&refs)
	if refs != `{"release-chat": "generic"}` {
		t.Errorf("connection_refs %s", refs)
	}
}
