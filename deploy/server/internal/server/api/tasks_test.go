// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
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

// TestListTasks covers R40 and KTD15: every T1 task once, built in; no task of another tier. Since
// M14b no task carries its inputs, which the Guide shows (plan R53).
func TestListTasks(t *testing.T) {
	e := newEnvWith(t, Options{Tasks: catalog(t)})
	viewer := e.token(e.user("viewer", global("viewer")))
	var body struct {
		Items []struct {
			Name     string
			Versions []string
			BuiltIn  bool
		}
		NextCursor *string
	}
	got := e.do(req{method: "GET", path: "/api/tasks", bearer: viewer}).want(http.StatusOK)
	if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 89 || body.NextCursor != nil {
		t.Fatalf("%d tasks, nextCursor %v; want the 89 shipped tasks and no cursor", len(body.Items), body.NextCursor)
	}
	seen := map[string]int{}
	for _, it := range body.Items {
		seen[it.Name]++
		if !it.BuiltIn || !reflect.DeepEqual(it.Versions, []string{"1.0.0"}) {
			t.Errorf("task %s: builtIn %v, versions %v", it.Name, it.BuiltIn, it.Versions)
		}
	}
	for _, name := range []string{"ArtifactDownload", "FileCopy", "PythonRun", "Wait", "ManualApproval", "FileDecrypt"} {
		if seen[name] != 1 {
			t.Errorf("T1 task %s listed %d times", name, seen[name])
		}
	}
	if seen["BuildArtifactDownload"] != 1 || seen["CloudCli"] != 0 {
		t.Error("the shipped T2 task BuildArtifactDownload is missing, or the Cloud task CloudCli is listed")
	}

	if strings.Contains(got.Body.String(), `"inputs"`) {
		t.Error("GET /api/tasks still lists inputs")
	}
}
