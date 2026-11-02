// SPDX-License-Identifier: Apache-2.0

//go:build realtools

package executor

// Real-tool run of CodeQualityPrepare@1, CodeQualityAnalyze@1 and CodeQualityPublish@1 against a
// real SonarQube: Prepare downloads the real scanner CLI from binaries.sonarsource.com, Analyze
// runs it on a tiny source folder with the Java in JAVA_HOME, and Publish reads the quality gate.
//   T35_SONAR       URL of a fresh SonarQube whose admin password is still admin
//   T35_SONAR_AUTH  token (default) or password: how the connection authenticates

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// sonarCall POSTs or GETs path of the server with basic auth and decodes JSON into v when set.
func sonarCall(t *testing.T, method, base, user, pass, path string, form url.Values, v any) int {
	t.Helper()
	req, _ := http.NewRequest(method, base+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(user, pass)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if v != nil {
		json.NewDecoder(res.Body).Decode(v)
	}
	return res.StatusCode
}

func TestRealT35CodeQuality(t *testing.T) {
	base := envOrSkip(t, "T35_SONAR")
	need(t, "java")
	deadline := time.Now().Add(6 * time.Minute)
	for {
		var st struct{ Status string }
		if res, err := http.Get(base + "/api/system/status"); err == nil {
			json.NewDecoder(res.Body).Decode(&st)
			res.Body.Close()
		}
		if st.Status == "UP" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("SonarQube is not up: %q", st.Status)
		}
		time.Sleep(5 * time.Second)
	}
	pass := "Rt35-Sonar-Pass-99"
	if c := sonarCall(t, "POST", base, "admin", "admin", "/api/users/change_password",
		url.Values{"login": {"admin"}, "previousPassword": {"admin"}, "password": {pass}}, nil); c != http.StatusNoContent {
		t.Logf("change_password: %d (already changed?)", c)
	}
	var tok struct{ Token string }
	if c := sonarCall(t, "POST", base, "admin", pass, "/api/user_tokens/generate", url.Values{"name": {"rt35-" + time.Now().Format("150405")}}, &tok); c != 200 || tok.Token == "" {
		t.Fatalf("token: %d", c)
	}
	conn := protocol.Connection{Kind: "generic", URL: base, Auth: protocol.ConnectionAuth{Token: tok.Token}}
	secret := tok.Token
	if os.Getenv("T35_SONAR_AUTH") == "password" {
		conn.Auth = protocol.ConnectionAuth{Username: "admin", Password: pass}
		secret = pass
	}
	newFakeTask(t)
	work := t.TempDir()
	writeTree(t, filepath.Join(work, "12", "s"), map[string]string{
		"src/util.py": "def add(a, b):\n    return a + b\n",
		"src/Main.py": "def main():\n    print('hi')\n"})
	f := &fakeReports{}
	dumpOnFail(t, f, 4)
	runInWork(t, f, work, t3conns(fakeMessage(
		step("CodeQualityPrepare", map[string]string{"SonarQube": "sq", "scannerMode": "cli", "configMode": "manual",
			"cliProjectKey": "rt35", "cliProjectName": "RT 35", "cliSources": "src", "extraProperties": "sonar.scm.disabled=true"}),
		step("CodeQualityAnalyze", map[string]string{}),
		step("CodeQualityPublish", map[string]string{"pollingTimeoutSec": "240"}),
		fakeStep(map[string]string{"env": "CODEQUALITY_QUALITYGATESTATUS"}),
	), map[string]protocol.Connection{"sq": conn}))
	for seq := 1; seq <= 4; seq++ {
		t.Logf("---- step %d: %s %q", seq, f.record(seq).Result, issueTexts(f.record(seq).Issues))
		ls := f.stepLines(t, seq)
		if len(ls) > 60 {
			ls = append(ls[:15], ls[len(ls)-40:]...)
		}
		for _, l := range ls {
			t.Log(l)
		}
	}
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	if !hasLine(t, f, 3, "Quality gate of rt35: OK") {
		t.Errorf("publish %q", f.stepOutput(t, 3))
	}
	noSecretInLog(t, f, 4, secret)
}
