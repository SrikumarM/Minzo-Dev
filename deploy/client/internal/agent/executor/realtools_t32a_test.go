// SPDX-License-Identifier: Apache-2.0

//go:build realtools

package executor

// Real-tool runs of batch T3-2 part A: real downloads for the docker, Helm, kubectl and Ruby
// installers, and ImageBuild and ImageStructureTest against a real docker engine, a real
// buildkitd and a real registry:2 with a password. The services come from the environment:
//   T32_REG_DAEMON  the registry as the docker engine reaches it, such as localhost:5032
//   T32_REG_NET     the same registry as this container and buildkitd reach it
//   T32_REG_PASS    the password of its user rt32
//   T32_BUILDKIT    BUILDKIT_HOST of the buildkitd, which may push to T32_REG_NET over HTTP

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

func TestRealT32AInstallDocker(t *testing.T) {
	first, second, work := installTwice(t, map[string]string{"dockerVersion": "27.3.1"}, "InstallDocker", "docker --version")
	// The site publishes no checksum, so the install says so.
	if !issueWith(first, 1, "no checksum is published") || issueWith(second, 1, "no checksum") {
		t.Errorf("issues %v / %v", first.record(1).Issues, second.record(1).Issues)
	}
	if !hasLine(t, second, 2, "Docker version 27.3.1") {
		t.Errorf("docker --version %q", second.stepOutput(t, 2))
	}
	t.Log(markers(t, filepath.Join(work, "_tool", "docker", "27.3.1")))
}

// TestRealT32AInstallDockerLatest: the default, latest, is the newest release in the stable
// folder listing of download.docker.com, and that client installs and runs.
func TestRealT32AInstallDockerLatest(t *testing.T) {
	first, second, _ := installTwice(t, map[string]string{}, "InstallDocker", "docker --version")
	if !hasLine(t, first, 1, "The latest release is ") || issueWith(first, 1, "older than 20.10") {
		t.Errorf("first run %q %q", first.stepOutput(t, 1), issueTexts(first.record(1).Issues))
	}
	if !hasLine(t, second, 2, "Docker version ") {
		t.Errorf("docker --version %q", second.stepOutput(t, 2))
	}
	t.Logf("%q / %q", first.stepOutput(t, 1), second.stepOutput(t, 2))
}

func TestRealT32AInstallHelm(t *testing.T) {
	first, second, work := installTwice(t, map[string]string{}, "InstallHelm", "helm version --short")
	if !hasLine(t, first, 1, "The download matches its published sha256") || !hasLine(t, first, 1, "The latest release is v") {
		t.Errorf("first run %q", first.stepOutput(t, 1))
	}
	if !hasLine(t, second, 2, "v") {
		t.Errorf("helm version %q", second.stepOutput(t, 2))
	}
	m, _ := filepath.Glob(filepath.Join(work, "_tool", "helm", "*", "*.complete"))
	t.Log(m)
	// A pinned older release, given with its v.
	_, pinned, _ := installTwice(t, map[string]string{"helmVersionToInstall": "v3.16.2"}, "InstallHelm", "helm version --short")
	if !hasLine(t, pinned, 2, "v3.16.2") {
		t.Errorf("helm version %q", pinned.stepOutput(t, 2))
	}
}

func TestRealT32AInstallKubectl(t *testing.T) {
	first, second, work := installTwice(t, map[string]string{"kubectlVersion": "latest"}, "InstallKubectl", "kubectl version --client")
	if !hasLine(t, first, 1, "The download matches its published sha256") {
		t.Errorf("no checksum line: %q", first.stepOutput(t, 1))
	}
	if !hasLine(t, second, 2, "Client Version: v1.") {
		t.Errorf("kubectl version %q", second.stepOutput(t, 2))
	}
	m, _ := filepath.Glob(filepath.Join(work, "_tool", "kubectl", "*", "*.complete"))
	t.Log(m)
}

// TestRealT32AInstallRuby builds a real Ruby from its source release, then takes it from the cache.
func TestRealT32AInstallRuby(t *testing.T) {
	first, second, work := installTwice(t, map[string]string{"versionSpec": "3.4"}, "InstallRuby",
		`ruby -e 'require "openssl"; require "psych"; require "zlib"; puts "ruby #{RUBY_VERSION} #{OpenSSL::OPENSSL_VERSION}"' && gem --version && which ruby`)
	if !hasLine(t, first, 1, "The download matches its published sha256") || !hasLine(t, first, 1, "building it from source") {
		t.Errorf("first run %q", first.stepOutput(t, 1))
	}
	if !hasLine(t, second, 2, "ruby 3.4.") || !hasLine(t, second, 2, filepath.Join(work, "_tool", "Ruby")) {
		t.Errorf("ruby %q", second.stepOutput(t, 2))
	}
	m, _ := filepath.Glob(filepath.Join(work, "_tool", "Ruby", "*", "*.complete"))
	t.Log(m)
}

// registryTags is the tag list of repo in the registry at T32_REG_NET.
func registryTags(t *testing.T, pass, repo string) string {
	t.Helper()
	out, _ := exec.Command("curl", "-sS", "-u", "rt32:"+pass, "http://"+envOrSkip(t, "T32_REG_NET")+"/v2/"+repo+"/tags/list").CombinedOutput()
	return string(out)
}

const structurePass = `schemaVersion: 2.0.0
commandTests:
  - name: built file
    command: cat
    args: [/built.txt]
    expectedOutput: [built]
fileExistenceTests:
  - name: built.txt
    path: /built.txt
    shouldExist: true
metadataTest:
  user: "1000"
`

const structureFail = `schemaVersion: 2.0.0
fileExistenceTests:
  - name: built.txt
    path: /built.txt
    shouldExist: true
  - name: no shell history
    path: /etc/missing.conf
    shouldExist: true
`

// TestRealT32AImageBuild builds with the docker CLI and pushes to a registry with a password,
// tests the pushed image with container-structure-test, builds and pushes with buildctl through
// buildkitd, and fails a push with a wrong password.
func TestRealT32AImageBuild(t *testing.T) {
	daemonReg, netReg := envOrSkip(t, "T32_REG_DAEMON"), envOrSkip(t, "T32_REG_NET")
	pass, bk := envOrSkip(t, "T32_REG_PASS"), envOrSkip(t, "T32_BUILDKIT")
	need(t, "docker")
	need(t, "buildctl")
	need(t, "container-structure-test")
	if out, err := exec.Command("docker", "version").CombinedOutput(); err != nil {
		t.Skipf("no docker engine: %v\n%s", err, out)
	}
	newFakeTask(t)
	work := t.TempDir()
	rt := fmt.Sprintf("acme/rt%d", time.Now().UnixNano())
	t.Cleanup(func() {
		exec.Command("docker", "rmi", daemonReg+"/"+rt+":1", daemonReg+"/"+rt+":latest", daemonReg+"/"+rt+"-bad:99").Run()
	})
	writeTree(t, filepath.Join(work, "12", "s"), map[string]string{
		"app/Dockerfile": "FROM alpine:3.20\nRUN echo built > /built.txt\nUSER 1000\n",
		"st/pass.yaml":   structurePass, "st/fail.yaml": structureFail})
	reg := func(url, password string) protocol.Connection {
		return protocol.Connection{Kind: "registry", URL: url, Auth: protocol.ConnectionAuth{Username: "rt32", Password: password}}
	}
	ist := func(config, failTask string) map[string]any {
		return step("ImageStructureTest", map[string]string{"dockerRegistryServiceConnection": "reg", "repository": rt, "tag": "1",
			"configFile": config, "testRunTitle": "rt " + config, "failTaskOnFailedTests": failTask}, "condition", "always()")
	}
	f := &fakeReports{}
	dumpOnFail(t, f, 6)
	runInWork(t, f, work, t3conns(fakeMessage(
		step("ImageBuild", map[string]string{"dockerRegistryServiceConnection": "reg", "repository": rt, "tags": "1\nlatest",
			"Dockerfile": "app/Dockerfile", "buildContext": "app"}),
		ist("st/pass.yaml", "true"),
		ist("st/fail.yaml", "false"),
		ist("st/fail.yaml", "true"),
		step("ImageBuild", map[string]string{"dockerRegistryServiceConnection": "bkreg", "repository": rt + "-bk", "tags": "2",
			"Dockerfile": "app/Dockerfile", "buildContext": "app"}, "condition", "always()", "env", map[string]string{"BUILDKIT_HOST": bk}),
		step("ImageBuild", map[string]string{"dockerRegistryServiceConnection": "badreg", "repository": rt + "-bad",
			"Dockerfile": "app/Dockerfile", "buildContext": "app"}, "condition", "always()"),
	), map[string]protocol.Connection{"reg": reg(daemonReg, pass), "bkreg": reg(netReg, pass), "badreg": reg(daemonReg, "wrong-pass")}))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Succeeded, protocol.Failed)
	noSecretInLog(t, f, 6, pass)

	if tags := registryTags(t, pass, rt); !strings.Contains(tags, `"1"`) || !strings.Contains(tags, `"latest"`) {
		t.Errorf("docker push: tags %s", tags)
	}
	if tags := registryTags(t, pass, rt+"-bk"); !strings.Contains(tags, `"2"`) {
		t.Errorf("buildctl push: tags %s", tags)
	}
	if tags := registryTags(t, pass, rt+"-bad"); strings.Contains(tags, `"99"`) {
		t.Errorf("a push with a wrong password landed: %s", tags)
	}
	runs := f.testReports()
	for i, r := range runs {
		t.Logf("test run %d: %+v", i, *r.Run)
	}
	if len(runs) != 3 || runs[0].Run.Passed != 3 || runs[0].Run.Failed != 0 || runs[1].Run.Passed != 1 || runs[1].Run.Failed != 1 {
		t.Errorf("%d test runs", len(runs))
	}
	if !issueWith(f, 4, "1 of 2 structure tests failed") {
		t.Errorf("step 4 issues %v", f.record(4).Issues)
	}
	commandLine(t, f, 5, "buildctl build")
}
