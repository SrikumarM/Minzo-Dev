// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/batikair/pipelines/internal/server/tasks"
)

func catalog(t *testing.T) *tasks.Catalog {
	t.Helper()
	c, err := tasks.Load()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type taskInput struct {
	Name, Type, Default string
	Required            bool
	Options             []string
}

// TestListTasks covers R40 and KTD15: every T1 task once, built in, with its manifest inputs in
// order; no task of another tier.
func TestListTasks(t *testing.T) {
	e := newEnvWith(t, Options{Tasks: catalog(t)})
	viewer := e.token(e.user("viewer", global("viewer")))
	var body struct {
		Items []struct {
			Name     string
			Versions []string
			BuiltIn  bool
			Inputs   []taskInput
		}
		NextCursor *string
	}
	got := e.do(req{method: "GET", path: "/api/tasks", bearer: viewer}).want(http.StatusOK)
	if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 20 || body.NextCursor != nil {
		t.Fatalf("%d tasks, nextCursor %v; want the 20 T1 tasks and no cursor", len(body.Items), body.NextCursor)
	}
	seen := map[string]int{}
	for _, it := range body.Items {
		seen[it.Name]++
		if !it.BuiltIn || !reflect.DeepEqual(it.Versions, []string{"1.0.0"}) {
			t.Errorf("task %s: builtIn %v, versions %v", it.Name, it.BuiltIn, it.Versions)
		}
	}
	for _, name := range []string{"ArtifactDownload", "FileCopy", "PythonRun", "Wait", "ManualApproval"} {
		if seen[name] != 1 {
			t.Errorf("T1 task %s listed %d times", name, seen[name])
		}
	}
	if seen["BuildArtifactDownload"] != 0 {
		t.Error("T2 task BuildArtifactDownload is listed")
	}

	// manifests/PythonRun.yaml
	want := []taskInput{
		{Name: "scriptSource", Type: "pickList", Default: "filePath", Required: true, Options: []string{"filePath", "inline"}},
		{Name: "scriptPath", Type: "filePath"},
		{Name: "script", Type: "multiLine"},
		{Name: "arguments", Type: "string"},
		{Name: "pythonInterpreter", Type: "string"},
		{Name: "workingDirectory", Type: "filePath"},
		{Name: "failOnStderr", Type: "boolean", Default: "false"},
	}
	for _, it := range body.Items {
		if it.Name == "PythonRun" && !reflect.DeepEqual(it.Inputs, want) {
			t.Errorf("PythonRun inputs\n got %+v\nwant %+v", it.Inputs, want)
		}
	}
}
