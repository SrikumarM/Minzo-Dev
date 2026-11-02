// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// TestContainerImageArgv covers R15 and KTD1: the docker command lines of each command, with
// buildAndPush's tags and labels and without its arguments.
func TestContainerImageArgv(t *testing.T) {
	labels := []string{"org.opencontainers.image.revision=abc"}
	for _, c := range []struct {
		in   map[string]string
		host string
		want [][]string
	}{
		{map[string]string{"command": "buildAndPush", "repository": "acme/api", "tags": "1.0\n\nlatest\n", "arguments": "--pull",
			"buildContext": "/w/s"}, "reg.example", [][]string{
			{"docker", "build", "-f", "/w/s/app/Dockerfile", "-t", "reg.example/acme/api:1.0", "-t", "reg.example/acme/api:latest",
				"--label", "org.opencontainers.image.revision=abc", "/w/s"},
			{"docker", "push", "reg.example/acme/api:1.0"},
			{"docker", "push", "reg.example/acme/api:latest"}}},
		{map[string]string{"command": "build", "repository": "acme/api", "tags": "7", "arguments": `--build-arg "V=1 2"`,
			"buildContext": "/w/s/app"}, "", [][]string{
			{"docker", "build", "-f", "/w/s/app/Dockerfile", "-t", "acme/api:7", "--label", "org.opencontainers.image.revision=abc",
				"--build-arg", "V=1 2", "/w/s/app"}}},
		{map[string]string{"command": "push", "repository": "acme/api", "tags": "7", "arguments": "--quiet"}, "reg.example", [][]string{
			{"docker", "push", "--quiet", "reg.example/acme/api:7"}}},
		{map[string]string{"command": "start", "container": "orders-worker", "arguments": "-a"}, "", [][]string{
			{"docker", "start", "-a", "orders-worker"}}},
		{map[string]string{"command": "stop", "container": "orders-worker"}, "", [][]string{{"docker", "stop", "orders-worker"}}},
		{map[string]string{"command": "login"}, "reg.example", nil},
		{map[string]string{"command": "logout"}, "reg.example", nil},
	} {
		got, err := containerImageArgv(c.in, c.host, "/w/s/app/Dockerfile", labels)
		if err != nil || !slices.EqualFunc(got, c.want, slices.Equal) {
			t.Errorf("%s: argv %q, %v\nwant %q", c.in["command"], got, err, c.want)
		}
	}
	if _, err := containerImageArgv(map[string]string{"command": "push", "tags": "7"}, "", "", nil); err == nil ||
		!strings.Contains(err.Error(), "needs input 'repository' when command = push") {
		t.Errorf("push without a repository: %v", err)
	}
}

// TestImageLabels covers R17: the run's data and the base image of the last stage become OCI
// labels, each only when its input is on.
func TestImageLabels(t *testing.T) {
	s := &stepRun{inputs: map[string]string{}, j: &job{vars: variables{}}}
	for k, v := range map[string]string{"Build.Repository.Uri": "https://git.example/acme/orders", "Build.SourceVersion": "abc123",
		"Build.BuildNumber": "20261023.4", "Build.DefinitionName": "orders-ci"} {
		s.j.vars.set(k, v, false)
	}
	df := []byte("FROM golang:1.27 AS build\nRUN go build\nFROM --platform=$BUILDPLATFORM alpine:3.20\nCOPY --from=build /app /app\n")
	want := []string{"org.opencontainers.image.source=https://git.example/acme/orders", "org.opencontainers.image.revision=abc123",
		"org.opencontainers.image.version=20261023.4", "org.opencontainers.image.title=orders-ci",
		"org.opencontainers.image.base.name=alpine:3.20"}
	if got := imageLabels(s, df); !slices.Equal(got, want) {
		t.Fatalf("labels %q\nwant %q", got, want)
	}
	if got := imageLabels(s, []byte("FROM alpine AS base\nfrom base\n")); !slices.Equal(got, want[:4]) {
		t.Fatalf("a last stage built on an earlier one: labels %q", got)
	}
	s.inputs = map[string]string{"addPipelineData": "false", "addBaseImageData": "false"}
	if got := imageLabels(s, df); got != nil {
		t.Fatalf("labels %q with both inputs off", got)
	}
}

// TestComposeArgv covers R16: the global -f and -p go before the subcommand, run gets -T, and
// --abort-on-container-exit comes only when not detached.
func TestComposeArgv(t *testing.T) {
	c := composeCall{bin: []string{"docker", "compose"}, files: []string{"/s/docker-compose.yml", "/s/release.yml"}, project: "orders"}
	global := []string{"docker", "compose", "-f", "/s/docker-compose.yml", "-f", "/s/release.yml", "-p", "orders"}
	for _, x := range []struct {
		in   map[string]string
		want []string
	}{
		{map[string]string{"action": "Build services", "arguments": "--pull"}, []string{"build", "--pull"}},
		{map[string]string{"action": "Push services"}, []string{"push"}},
		{map[string]string{"action": "Run services"}, []string{"up", "--build", "-d"}},
		{map[string]string{"action": "Run services", "detached": "false", "buildImages": "false"}, []string{"up", "--abort-on-container-exit"}},
		{map[string]string{"action": "Run services", "detached": "false", "abortOnContainerExit": "false"}, []string{"up", "--build"}},
		{map[string]string{"action": "Run a specific service", "serviceName": "migrate", "containerName": "m1", "ports": "8080:80\n9090:90",
			"workingDirectory": "/app", "entrypoint": "sh", "containerCommand": "python app.py", "detached": "false", "arguments": "--rm"},
			[]string{"run", "-T", "--name", "m1", "-p", "8080:80", "-p", "9090:90", "-w", "/app", "--entrypoint", "sh", "--rm", "migrate", "python", "app.py"}},
		{map[string]string{"action": "Run a specific service", "serviceName": "migrate"}, []string{"run", "-T", "-d", "migrate"}},
		{map[string]string{"action": "Lock services"}, []string{"config", "--resolve-image-digests", "-o", "/out.yml"}},
		{map[string]string{"action": "Write service image digests"}, []string{"config", "--resolve-image-digests", "-o", "/out.yml"}},
		{map[string]string{"action": "Combine configuration"}, []string{"config", "-o", "/out.yml"}},
		{map[string]string{"action": "Run a Docker Compose command", "dockerComposeCommand": "down --volumes", "arguments": "--timeout 5"},
			[]string{"down", "--volumes", "--timeout", "5"}},
	} {
		sub, err := composeSub(&stepRun{inputs: x.in}, "/out.yml", false)
		if got := c.argv(sub...); err != nil || !slices.Equal(got, append(slices.Clone(global), x.want...)) {
			t.Errorf("%s: argv %q, %v\nwant %q", x.in["action"], got, err, x.want)
		}
	}
	if sub, _ := composeSub(&stepRun{inputs: map[string]string{"action": "combine CONFIGURATION"}}, "/t.json", true); !slices.Equal(sub,
		[]string{"config", "--format", "json", "-o", "/t.json"}) {
		t.Errorf("config as JSON: %q", sub)
	}
	if _, err := composeSub(&stepRun{inputs: map[string]string{"action": "Run a specific service"}}, "", false); err == nil ||
		err.Error() != "task 'ComposeServices' needs input 'serviceName' when action = Run a specific service" {
		t.Errorf("no service name: %v", err)
	}
	c = composeCall{bin: []string{"/opt/docker-compose"}, files: []string{"/s/c.yml"}, project: "p", projectDir: "/base"}
	if got := c.argv("config"); !slices.Equal(got, []string{"/opt/docker-compose", "-f", "/s/c.yml", "-p", "p", "--project-directory", "/base", "config"}) {
		t.Errorf("dockerComposePath argv %q", got)
	}
}

// TestComposeImages covers the images Build services and Push services tag: the built services'
// images, qualified by the registry host when they have none.
func TestComposeImages(t *testing.T) {
	var cc composeConfig
	if err := json.Unmarshal([]byte(`{"name": "orders", "services": {"api": {"build": {"context": "."}}, "db": {"image": "postgres:16"},
		"web": {"image": "acme/web:1", "build": {"context": "web"}}, "job": {"image": "localhost:5000/job", "build": {}}}}`), &cc); err != nil {
		t.Fatal(err)
	}
	built := cc.builtImages()
	over := qualifyImages(built, "reg.example", true)
	want := map[string]string{"api": "reg.example/orders-api", "web": "reg.example/acme/web:1", "job": "localhost:5000/job"}
	if !maps.Equal(built, want) || string(over) != `{"services":{"api":{"image":"reg.example/orders-api"},"web":{"image":"reg.example/acme/web:1"}}}` {
		t.Fatalf("images %q, override %s", built, over)
	}
	if got := []string{imageRepo("reg.example/acme/web:1"), imageRepo("localhost:5000/job")}; !slices.Equal(got, []string{"reg.example/acme/web", "localhost:5000/job"}) {
		t.Fatalf("repositories %q", got)
	}
}

// TestJobDockerConfig covers KTD8: the job's config keeps the host's context, proxies and plugins
// but none of its credential fields, and holds the registry entry until logout removes it.
func TestJobDockerConfig(t *testing.T) {
	host, temp := t.TempDir(), t.TempDir()
	writeTree(t, host, map[string]string{
		"config.json": `{"auths": {"old.example": {"auth": "b2xkOnBhc3M="}}, "credsStore": "secretservice",
			"credHelpers": {"gcr.example": "gcr"}, "currentContext": "remote",
			"proxies": {"default": {"httpProxy": "http://proxy:3128"}}}`,
		"contexts/meta/abc/meta.json": `{"Name": "remote"}`,
		"cli-plugins/docker-buildx":   "plugin",
	})
	dir, err := jobDockerConfig(temp, host)
	if err != nil || dir != filepath.Join(temp, "docker") {
		t.Fatalf("dir %s, %v", dir, err)
	}
	cfg := readDockerConfig(t, dir)
	for _, k := range []string{"auths", "credsStore", "credHelpers"} {
		if _, ok := cfg[k]; ok {
			t.Errorf("the job's config holds %s", k)
		}
	}
	if string(cfg["currentContext"]) != `"remote"` || !strings.Contains(string(cfg["proxies"]), "http://proxy:3128") {
		t.Errorf("context or proxies lost: %s", cfg)
	}
	var plugins []string
	if err := json.Unmarshal(cfg["cliPluginsExtraDirs"], &plugins); err != nil || !slices.Equal(plugins, []string{filepath.Join(host, "cli-plugins")}) {
		t.Errorf("plugin folders %q, %v", plugins, err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "contexts", "meta", "abc", "meta.json")); err != nil || string(b) != `{"Name": "remote"}` {
		t.Errorf("context meta %q, %v", b, err)
	}

	if err := setDockerAuth(dir, "reg.example", "cHVsbGVyOnBhc3M="); err != nil {
		t.Fatal(err)
	}
	if _, err := jobDockerConfig(temp, host); err != nil { // a later step of the job keeps the entry
		t.Fatal(err)
	}
	if got := string(readDockerConfig(t, dir)["auths"]); got != `{"reg.example":{"auth":"cHVsbGVyOnBhc3M="}}` {
		t.Fatalf("auths %s", got)
	}
	if err := setDockerAuth(dir, "reg.example", ""); err != nil {
		t.Fatal(err)
	}
	if got := string(readDockerConfig(t, dir)["auths"]); got != `{}` {
		t.Fatalf("auths after logout %s", got)
	}
}

func readDockerConfig(t *testing.T, dir string) map[string]json.RawMessage {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

// fakeDocker puts a docker script on PATH that saves its arguments and the config.json it sees
// in a file per call under the returned folder, and prints the registry password.
func fakeDocker(t *testing.T) string {
	t.Helper()
	bin, rec := t.TempDir(), t.TempDir()
	script := "#!/bin/sh\nn=$(ls '" + rec + "' | wc -l)\n{ echo \"$*\"; cat \"$DOCKER_CONFIG/config.json\"; } > '" + rec + "'/$((n+10))\necho \"done registry-pass\"\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	return rec
}

// dockerCalls returns each recorded call: its arguments, then the config it saw.
func dockerCalls(t *testing.T, rec string) [][2]string {
	t.Helper()
	entries, err := os.ReadDir(rec)
	if err != nil {
		t.Fatal(err)
	}
	var out [][2]string
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(rec, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		args, cfg, _ := strings.Cut(string(b), "\n")
		out = append(out, [2]string{args, cfg})
	}
	return out
}

func registryMessage(steps ...map[string]any) map[string]any {
	m := fakeMessage(steps...)
	m["connections"] = map[string]protocol.Connection{"reg": {Kind: "registry", URL: "https://reg.example",
		Auth: protocol.ConnectionAuth{Username: "puller", Password: "registry-pass"}}}
	m["variables"] = map[string]string{"System.DefinitionId": "12", "Build.SourceVersion": "abc123"}
	return m
}

func dockerStep(task string, inputs map[string]string, kv ...any) map[string]any {
	return fakeStep(inputs, append([]any{"task", map[string]string{"name": task, "version": "1.0.0"}}, kv...)...)
}

// TestContainerImageJob covers R15, R17 and AE: login writes the registry entry that the build
// and push see, logout removes it, no docker login runs, and the output files hold the docker
// output masked.
func TestContainerImageJob(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake docker is a shell script")
	}
	newFakeTask(t)
	rec := fakeDocker(t)
	work, outs := t.TempDir(), t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"app/Dockerfile": "FROM alpine:3.20\n"})
	f := &fakeReports{}
	req := runInWork(t, f, work, registryMessage(
		dockerStep("ContainerImage", map[string]string{"command": "login", "containerRegistry": "reg"}),
		// No containerRegistry: the login of step 1 is what the build and push see.
		dockerStep("ContainerImage", map[string]string{"repository": "reg.example/acme/api", "tags": "7", "Dockerfile": "**/Dockerfile"}, "name", "img"),
		fakeStep(map[string]string{"sh": "i=0; echo \"$(img.DockerOutput)\" | while read f; do i=$((i+1)); cp \"$f\" '" + outs + "'/$i; done"}),
		dockerStep("ContainerImage", map[string]string{"command": "logout", "containerRegistry": "reg"}),
		// A pickList value matches its option in any letter case, as the compiler accepts it.
		dockerStep("ContainerImage", map[string]string{"command": "Start", "container": "c1"}),
		// A later script step sees the job's docker config.
		fakeStep(map[string]string{"sh": "test \"$DOCKER_CONFIG\" = \"$(DOCKER_CONFIG)\" && test -f \"$DOCKER_CONFIG/config.json\""}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	if req.Result != protocol.Succeeded {
		t.Fatalf("job %s: %q", req.Result, issueTexts(req.Issues))
	}
	calls := dockerCalls(t, rec)
	var args []string
	for _, c := range calls {
		args = append(args, c[0])
	}
	want := []string{"build -f " + filepath.Join(src, "app", "Dockerfile") + " -t reg.example/acme/api:7 --label org.opencontainers.image.revision=abc123 " +
		"--label org.opencontainers.image.base.name=alpine:3.20 " + filepath.Join(src, "app"), "push reg.example/acme/api:7", "start c1"}
	if !slices.Equal(args, want) {
		t.Fatalf("docker calls %q\nwant %q", args, want)
	}
	entry := `"reg.example":{"auth":"cHVsbGVyOnJlZ2lzdHJ5LXBhc3M="}` // base64 of puller:registry-pass
	if !strings.Contains(calls[0][1], entry) || !strings.Contains(calls[1][1], entry) || strings.Contains(calls[2][1], "reg.example") {
		t.Fatalf("configs seen %q", calls)
	}
	for i := 1; i <= 2; i++ {
		if b, err := os.ReadFile(filepath.Join(outs, string(rune('0'+i)))); err != nil || string(b) != "done ***\n" {
			t.Fatalf("output file %d %q, %v", i, b, err)
		}
	}
}

// TestComposeServicesJob covers R16: compose runs in the job's docker config, with the registry
// entry for a Container Registry step and the file arguments in its environment.
func TestComposeServicesJob(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake docker is a shell script")
	}
	rec := fakeDocker(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"deploy/docker-compose.yml": "services: {}\n", "deploy/release.yml": "services: {}\n"})
	f := &fakeReports{}
	req := runInWork(t, f, work, registryMessage(
		dockerStep("ComposeServices", map[string]string{"containerregistrytype": "Container Registry", "dockerRegistryEndpoint": "reg",
			"qualifyImageNames": "false", "dockerComposeFile": "**/docker-compose.yml", "additionalDockerComposeFiles": "release.yml\nmissing.yml",
			"projectName": "Orders.IT", "action": "Run services", "dockerComposeFileArgs": "TAG=7"}),
		dockerStep("ComposeServices", map[string]string{"dockerComposeFile": "nothing.yml", "nopIfNoDockerComposeFile": "true"}),
	))
	if req.Result != protocol.Succeeded {
		t.Fatalf("job %s: %q", req.Result, issueTexts(req.Issues))
	}
	calls := dockerCalls(t, rec)
	d := filepath.Join(src, "deploy")
	want := "compose -f " + filepath.Join(d, "docker-compose.yml") + " -f " + filepath.Join(d, "release.yml") + " -p ordersit up --build -d"
	if len(calls) != 1 || calls[0][0] != want || !strings.Contains(calls[0][1], `"reg.example":{"auth":`) {
		t.Fatalf("docker calls %q\nwant %q", calls, want)
	}
}
