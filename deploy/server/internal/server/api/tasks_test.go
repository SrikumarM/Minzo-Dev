// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"minzo.dev/minzo/internal/server/tasks"
)

func catalog(t *testing.T) *tasks.Catalog {
	t.Helper()
	c, err := tasks.Load()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestListTasks covers R40 and KTD15: every T1 task once, built in; no task of another tier. Since
// plan A4 each task carries its inputs, for the YAML editor's completion and task assistant.
func TestListTasks(t *testing.T) {
	e := newEnvWith(t, Options{Tasks: catalog(t)})
	viewer := e.token(e.user("viewer", global("viewer")))
	var body struct {
		Items []struct {
			Name     string
			Versions []string
			BuiltIn  bool
			Inputs   []struct {
				Name     string
				Required bool
			}
		}
		NextCursor *string
	}
	got := e.do(req{method: "GET", path: "/api/tasks", bearer: viewer}).want(http.StatusOK)
	if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 85 || body.NextCursor != nil {
		t.Fatalf("%d tasks, nextCursor %v; want the 85 shipped tasks and no cursor", len(body.Items), body.NextCursor)
	}
	seen := map[string]int{}
	inputs := map[string]int{}
	for _, it := range body.Items {
		seen[it.Name]++
		inputs[it.Name] = len(it.Inputs)
		if !it.BuiltIn || !reflect.DeepEqual(it.Versions, []string{"1.0.0"}) {
			t.Errorf("task %s: builtIn %v, versions %v", it.Name, it.BuiltIn, it.Versions)
		}
	}
	for _, name := range []string{"ArtifactDownload", "FileCopy", "PythonRun", "Wait", "ManualApproval", "FileDecrypt"} {
		if seen[name] != 1 {
			t.Errorf("T1 task %s listed %d times", name, seen[name])
		}
	}
	if seen["BuildArtifactDownload"] != 1 || seen["CloudCli"] != 1 || seen["CloudFileCopy"] != 0 {
		t.Error("a shipped task, BuildArtifactDownload or CloudCli, is missing, or CloudFileCopy, which is not built, is listed")
	}
	// PythonRun takes a script, so its inputs must be served now (plan A4).
	if inputs["PythonRun"] == 0 {
		t.Error("GET /api/tasks serves no inputs for PythonRun")
	}
}
