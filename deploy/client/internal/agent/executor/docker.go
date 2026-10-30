// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/batikair/pipelines/internal/protocol"
)

// ContainerImage@1 and ComposeServices@1 drive the docker and docker compose CLIs (R15 to R17).
// Every command line comes from a pure builder (KTD1), and every command runs with the job's own
// docker config (KTD8).

// runContainerImage runs one ContainerImage command and sets DockerOutput to its output files.
func runContainerImage(_ context.Context, s *stepRun) (string, error) {
	reg, err := s.connection("containerRegistry", "registry")
	if err != nil {
		return "", err
	}
	d, err := newDockerRun(s, s.workDir)
	if err != nil {
		return "", err
	}
	in := maps.Clone(s.inputs)
	in["command"] = pick(inputOr(s, "command", "buildAndPush"), "buildAndPush", "build", "push", "login", "logout", "start", "stop")
	in["tags"] = inputOr(s, "tags", "$(Build.BuildId)")
	host := ""
	switch {
	case reg != nil && in["command"] == "logout":
		host = registryHost(reg.URL)
		err = setDockerAuth(d.config, registryKey(host), "") // logout removes the entry
	case reg != nil:
		host, err = d.login(reg)
	}
	if err != nil {
		return "", err
	}
	var dockerfile string
	var labels []string
	switch in["command"] {
	case "login", "logout":
		if reg == nil {
			return "", fmt.Errorf("task 'ContainerImage' needs input 'containerRegistry' when command = %s", in["command"])
		}
		if in["command"] == "login" {
			s.log(fmt.Sprintf("the login to %s is written to the job's docker config for the later steps", host))
		} else {
			s.log(fmt.Sprintf("the login to %s is removed from the job's docker config", host))
		}
		return protocol.Succeeded, nil
	case "build", "buildAndPush":
		pat := inputOr(s, "Dockerfile", "**/Dockerfile")
		found, err := globFind(s.workDir, pat, false, false)
		if err != nil {
			return "", err
		}
		if len(found) == 0 {
			return "", fmt.Errorf("no file matches the 'Dockerfile' pattern '%s'", pat)
		}
		dockerfile = found[0]
		body, err := os.ReadFile(dockerfile)
		if err != nil {
			return "", err
		}
		labels = imageLabels(s, body)
		if c := s.inputs["buildContext"]; c == "" || c == "**" {
			in["buildContext"] = filepath.Dir(dockerfile)
		} else {
			in["buildContext"] = s.underWorkDir(c)
		}
	}
	cmds, err := containerImageArgv(in, host, dockerfile, labels)
	if err != nil {
		return "", err
	}
	return d.runAll(cmds, "DockerOutput")
}

// containerImageArgv is the docker command lines of a ContainerImage command, from its inputs
// with the defaults and buildContext filled in: host is the registry connection's host, "" for
// none, dockerfile the matched Dockerfile and labels its OCI labels. login and logout run no
// command: they write and remove the registry entry of the job's config (KTD8).
func containerImageArgv(in map[string]string, host, dockerfile string, labels []string) ([][]string, error) {
	args, err := splitArgs(in["arguments"])
	if err != nil {
		return nil, err
	}
	cmd := in["command"]
	var images []string
	if repo := in["repository"]; repo != "" {
		if host != "" {
			repo = host + "/" + repo
		}
		for _, tag := range lines(in["tags"]) {
			images = append(images, repo+":"+tag)
		}
		if len(images) == 0 {
			images = []string{repo}
		}
	} else if cmd == "push" || cmd == "buildAndPush" {
		return nil, fmt.Errorf("task 'ContainerImage' needs input 'repository' when command = %s", cmd)
	}
	pushes := func(args []string) [][]string {
		var out [][]string
		for _, im := range images {
			out = append(out, append(append([]string{"docker", "push"}, args...), im))
		}
		return out
	}
	var out [][]string
	switch cmd {
	case "login", "logout":
	case "build", "buildAndPush":
		argv := []string{"docker", "build", "-f", dockerfile}
		for _, im := range images {
			argv = append(argv, "-t", im)
		}
		for _, l := range labels {
			argv = append(argv, "--label", l)
		}
		if cmd == "build" { // buildAndPush ignores arguments
			argv = append(argv, args...)
		}
		out = append(out, append(argv, in["buildContext"]))
		if cmd == "buildAndPush" {
			out = append(out, pushes(nil)...)
		}
	case "push":
		out = pushes(args)
	case "start", "stop":
		c := in["container"]
		if c == "" {
			return nil, fmt.Errorf("task 'ContainerImage' needs input 'container' when command = %s", cmd)
		}
		out = append(out, append(append([]string{"docker", cmd}, args...), c))
	default:
		return nil, fmt.Errorf("task 'ContainerImage' has an unknown command '%s'", cmd)
	}
	return out, nil
}

// ociLabels are the OCI label keys addPipelineData sets, with the variable each takes (R17).
var ociLabels = [][2]string{
	{"org.opencontainers.image.source", "Build.Repository.Uri"},
	{"org.opencontainers.image.revision", "Build.SourceVersion"},
	{"org.opencontainers.image.version", "Build.BuildNumber"},
	{"org.opencontainers.image.title", "Build.DefinitionName"},
}

// imageLabels are the OCI labels of a build of dockerfile: the run's repository, commit, build
// number and pipeline name with addPipelineData, and the last stage's base image with
// addBaseImageData (R17).
func imageLabels(s *stepRun, dockerfile []byte) []string {
	var out []string
	if boolInput(s, "addPipelineData", true) {
		for _, l := range ociLabels {
			if v, _ := s.j.vars.get(l[1]); v != "" {
				out = append(out, l[0]+"="+v)
			}
		}
	}
	if boolInput(s, "addBaseImageData", true) {
		if b := baseImage(dockerfile); b != "" {
			out = append(out, "org.opencontainers.image.base.name="+b)
		}
	}
	return out
}

// baseImage is the image the Dockerfile's last FROM names, "" when that is an earlier stage,
// scratch or a build argument. Its digest is not labelled: the base image may not be pulled
// before the build.
func baseImage(dockerfile []byte) string {
	stages := map[string]bool{}
	base := ""
	for _, l := range strings.Split(string(dockerfile), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || !strings.EqualFold(f[0], "FROM") {
			continue
		}
		f = slices.DeleteFunc(f[1:], func(w string) bool { return strings.HasPrefix(w, "--") })
		if len(f) == 0 {
			continue
		}
		base = f[0]
		if stages[strings.ToLower(base)] || strings.EqualFold(base, "scratch") || strings.Contains(base, "$") {
			base = ""
		}
		if len(f) >= 3 && strings.EqualFold(f[1], "AS") {
			stages[strings.ToLower(f[2])] = true
		}
	}
	return base
}

// runComposeServices runs one ComposeServices action and sets DockerComposeOutput to its output
// files (R16).
func runComposeServices(ctx context.Context, s *stepRun) (string, error) {
	pat := inputOr(s, "dockerComposeFile", "**/docker-compose.yml")
	found, err := globFind(s.workDir, pat, false, false)
	if err != nil {
		return "", err
	}
	if len(found) == 0 {
		if boolInput(s, "nopIfNoDockerComposeFile", false) {
			s.log(fmt.Sprintf("no file matches the 'dockerComposeFile' pattern '%s', so the step does nothing", pat))
			return protocol.Succeeded, nil
		}
		return "", fmt.Errorf("no file matches the 'dockerComposeFile' pattern '%s'", pat)
	}
	files := found[:1]
	for _, f := range lines(s.inputs["additionalDockerComposeFiles"]) {
		if !filepath.IsAbs(f) {
			f = filepath.Join(filepath.Dir(found[0]), f)
		}
		if _, err := os.Stat(f); err == nil {
			files = append(files, f)
		} else if boolInput(s, "requireAdditionalDockerComposeFiles", false) {
			return "", fmt.Errorf("the additional compose file '%s' does not exist", f)
		} else {
			s.log(fmt.Sprintf("the additional compose file %s does not exist, so it is skipped", f))
		}
	}
	var reg *protocol.Connection
	if strings.EqualFold(s.inputs["containerregistrytype"], "Container Registry") {
		if reg, err = s.connection("dockerRegistryEndpoint", "registry"); err != nil {
			return "", err
		}
	}
	dockerHost, err := s.connection("dockerHostEndpoint", "generic")
	if err != nil {
		return "", err
	}
	d, err := newDockerRun(s, s.underWorkDir(inputOr(s, "currentWorkingDirectory", "$(System.DefaultWorkingDirectory)")))
	if err != nil {
		return "", err
	}
	if dockerHost != nil {
		d.env = append(d.env, "DOCKER_HOST="+dockerHost.URL)
	}
	for _, l := range lines(s.inputs["dockerComposeFileArgs"]) {
		if !strings.Contains(l, "=") {
			return "", errors.New("each line of 'dockerComposeFileArgs' must be NAME=value")
		}
		d.env = append(d.env, l)
	}
	host := ""
	if reg != nil {
		if host, err = d.login(reg); err != nil {
			return "", err
		}
	}
	c := composeCall{bin: []string{"docker", "compose"}, files: files,
		project: projectName(inputOr(s, "projectName", "$(Build.Repository.Name)")), projectDir: s.inputs["baseResolveDirectory"]}
	if p := s.inputs["dockerComposePath"]; p != "" {
		c.bin = []string{p}
	}
	if c.projectDir != "" {
		c.projectDir = s.underWorkDir(c.projectDir)
	}
	return composeAction(ctx, s, d, c, host)
}

// composeAction runs the action of a ComposeServices step: its compose call, with the image
// tags of Build services and Push services, and the build sections dropped from a written
// file with removeBuildOptions. host is the registry connection's host, "" for none.
func composeAction(ctx context.Context, s *stepRun, d *dockerRun, c composeCall, host string) (string, error) {
	action := composeActionOf(s)
	tagged := action == "Build services" || action == "Push services"
	var tags []string
	if tagged {
		tags = composeTags(ctx, s)
	}
	written := action == "Lock services" || action == "Combine configuration"
	strip := written && boolInput(s, "removeBuildOptions", false)
	var built map[string]string
	if host != "" && boolInput(s, "qualifyImageNames", true) || len(tags) > 0 {
		cfg, err := d.composeConfig(c)
		if err != nil {
			return "", err
		}
		if cfg == nil {
			return protocol.Failed, nil
		}
		built = cfg.builtImages()
		if over := qualifyImages(built, host, boolInput(s, "qualifyImageNames", true)); over != nil {
			f, err := writeTemp(s.temp, "compose-qualified-*.yml", over)
			if err != nil {
				return "", err
			}
			c.files = append(c.files, f)
		}
	}
	out := ""
	switch action {
	case "Lock services", "Combine configuration":
		out = s.underWorkDir(inputOr(s, "outputDockerComposeFile", "$(Build.StagingDirectory)/docker-compose.yml"))
	case "Write service image digests":
		out = s.underWorkDir(inputOr(s, "imageDigestComposeFile", "$(Build.StagingDirectory)/docker-compose.images.yml"))
	}
	final := out
	if strip {
		f, err := writeTemp(s.temp, "compose-config-*.json", nil)
		if err != nil {
			return "", err
		}
		out = f
	}
	sub, err := composeSub(s, out, strip)
	if err != nil {
		return "", err
	}
	cmds := [][]string{c.argv(sub...)}
	if tagged {
		for _, svc := range slices.Sorted(maps.Keys(built)) {
			img := built[svc]
			for _, tag := range tags {
				if action == "Build services" {
					cmds = append(cmds, []string{"docker", "tag", img, imageRepo(img) + ":" + tag})
				} else {
					cmds = append(cmds, []string{"docker", "push", imageRepo(img) + ":" + tag})
				}
			}
		}
	}
	res, err := d.runAll(cmds, "DockerComposeOutput")
	if res != protocol.Succeeded || err != nil || !strip {
		return res, err
	}
	if err := stripBuild(out, final); err != nil {
		return "", err
	}
	return res, nil
}

// composeCall is the global part of a compose command line (R16).
type composeCall struct {
	bin        []string // docker compose, or the dockerComposePath executable
	files      []string // the main compose file, then the additional ones
	project    string
	projectDir string // baseResolveDirectory
}

// argv is the compose command line of the subcommand sub: the global -f, -p and
// --project-directory go before it.
func (c composeCall) argv(sub ...string) []string {
	argv := slices.Clone(c.bin)
	for _, f := range c.files {
		argv = append(argv, "-f", f)
	}
	if c.project != "" {
		argv = append(argv, "-p", c.project)
	}
	if c.projectDir != "" {
		argv = append(argv, "--project-directory", c.projectDir)
	}
	return append(argv, sub...)
}

// composeSub is the compose subcommand of the step's action, with its options. out is the file
// Lock services, Write service image digests and Combine configuration write, asJSON writes it as
// JSON. arguments go before the service name of Run a specific service.
func composeSub(s *stepRun, out string, asJSON bool) ([]string, error) {
	args, err := splitArgs(s.inputs["arguments"])
	if err != nil {
		return nil, err
	}
	need := func(name string) (string, error) {
		if v := s.inputs[name]; v != "" {
			return v, nil
		}
		return "", fmt.Errorf("task 'ComposeServices' needs input '%s' when action = %s", name, composeActionOf(s))
	}
	config := func(digests bool) []string {
		sub := []string{"config"}
		if digests {
			sub = append(sub, "--resolve-image-digests")
		}
		if asJSON {
			sub = append(sub, "--format", "json")
		}
		return append(sub, "-o", out)
	}
	detached := boolInput(s, "detached", true)
	switch action := composeActionOf(s); action {
	case "Build services":
		return append([]string{"build"}, args...), nil
	case "Push services":
		return append([]string{"push"}, args...), nil
	case "Run services":
		sub := []string{"up"}
		if boolInput(s, "buildImages", true) {
			sub = append(sub, "--build")
		}
		if detached {
			sub = append(sub, "-d")
		} else if boolInput(s, "abortOnContainerExit", true) {
			sub = append(sub, "--abort-on-container-exit")
		}
		return append(sub, args...), nil
	case "Run a specific service":
		svc, err := need("serviceName")
		if err != nil {
			return nil, err
		}
		sub := []string{"run", "-T"}
		if detached {
			sub = append(sub, "-d")
		}
		if v := s.inputs["containerName"]; v != "" {
			sub = append(sub, "--name", v)
		}
		for _, p := range lines(s.inputs["ports"]) {
			sub = append(sub, "-p", p)
		}
		if v := s.inputs["workingDirectory"]; v != "" {
			sub = append(sub, "-w", v)
		}
		if v := s.inputs["entrypoint"]; v != "" {
			sub = append(sub, "--entrypoint", v)
		}
		cmd, err := splitArgs(s.inputs["containerCommand"])
		if err != nil {
			return nil, err
		}
		return append(append(append(sub, args...), svc), cmd...), nil
	case "Lock services", "Write service image digests":
		return config(true), nil
	case "Combine configuration":
		return config(false), nil
	case "Run a Docker Compose command":
		v, err := need("dockerComposeCommand")
		if err != nil {
			return nil, err
		}
		sub, err := splitArgs(v)
		if err != nil {
			return nil, err
		}
		return append(sub, args...), nil
	default:
		return nil, fmt.Errorf("task 'ComposeServices' has an unknown action '%s'", action)
	}
}

// composeActionOf is the step's action, or the manifest default.
func composeActionOf(s *stepRun) string {
	return pick(cmp.Or(s.inputs["action"], "Run a Docker Compose command"), "Build services", "Push services", "Run services",
		"Run a specific service", "Lock services", "Write service image digests", "Combine configuration", "Run a Docker Compose command")
}

// composeTags are the extra tags of Build services and Push services: additionalImageTags, the
// git tags of the commit with includeSourceTags, and latest with includeLatestTag.
func composeTags(ctx context.Context, s *stepRun) []string {
	tags := lines(s.inputs["additionalImageTags"])
	if boolInput(s, "includeSourceTags", false) {
		b, err := exec.CommandContext(ctx, "git", "-C", s.sources, "tag", "--points-at", "HEAD").Output()
		if err != nil {
			s.warn("the git tags of the commit could not be read: " + err.Error())
		}
		tags = append(tags, lines(string(b))...)
	}
	if boolInput(s, "includeLatestTag", false) {
		tags = append(tags, "latest")
	}
	return tags
}

// composeConfig is the part of a compose configuration the task reads.
type composeConfig struct {
	Name     string `json:"name"`
	Services map[string]struct {
		Image string          `json:"image"`
		Build json.RawMessage `json:"build"`
	} `json:"services"`
}

// builtImages are the images of the services the configuration builds, by service name: the
// service's image, or compose's <project>-<service>.
func (cc composeConfig) builtImages() map[string]string {
	out := map[string]string{}
	for name, svc := range cc.Services {
		if svc.Build == nil {
			continue
		}
		if out[name] = svc.Image; svc.Image == "" {
			out[name] = cc.Name + "-" + name
		}
	}
	return out
}

// qualifyImages prefixes, with qualify, each built image without a registry host by host, in
// built, and returns a compose file that names them; nil when it changes nothing.
func qualifyImages(built map[string]string, host string, qualify bool) []byte {
	if host == "" || !qualify {
		return nil
	}
	over := map[string]map[string]string{}
	for svc, img := range built {
		first, _, ok := strings.Cut(img, "/")
		if ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
			continue
		}
		built[svc] = host + "/" + img
		over[svc] = map[string]string{"image": built[svc]}
	}
	if len(over) == 0 {
		return nil
	}
	b, _ := json.Marshal(map[string]any{"services": over}) // JSON is YAML, so compose reads it
	return b
}

// imageRepo is image without its tag.
func imageRepo(image string) string {
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		return image[:i]
	}
	return image
}

// stripBuild writes the JSON compose file src to dst without its services' build sections
// (removeBuildOptions).
func stripBuild(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		return fmt.Errorf("the compose configuration cannot be read: %w", err)
	}
	if svcs, ok := cfg["services"].(map[string]any); ok {
		for _, svc := range svcs {
			if m, ok := svc.(map[string]any); ok {
				delete(m, "build")
			}
		}
	}
	b, err = json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(dst, append(b, '\n'), 0o644)
}

// projectName is name as a compose project name: lower case, keeping only letters, digits, _
// and -, as compose itself normalizes a name it derives.
func projectName(name string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return -1
	}, strings.ToLower(name))
}

// dockerRun runs the docker commands of one step in dir with the job's docker config. Each
// command's output goes to the step's log and, masked, to an output file (R17).
type dockerRun struct {
	s      *stepRun
	dir    string
	env    []string
	config string   // the job's DOCKER_CONFIG folder
	outs   []string // the output files, in the order made
}

func newDockerRun(s *stepRun, dir string) (*dockerRun, error) {
	cfg, err := jobDockerConfig(s.temp, agentDockerConfig())
	if err != nil {
		return nil, err
	}
	// The later steps of the job, scripts included, use the job's config and its logins too. A
	// variable never reaches a DOCKER_ environment variable, so the job's env carries it.
	s.setVariable("DOCKER_CONFIG", cfg)
	s.setJobEnv("DOCKER_CONFIG", cfg)
	env := slices.Clip(s.env)
	if s.ctr == nil { // in a container the docker CLI is the container's, and the step's env is its own
		env = agentDockerEnv(env)
	}
	// The last of a name wins, so this replaces any DOCKER_CONFIG of the agent or the step.
	return &dockerRun{s: s, dir: dir, env: append(env, "DOCKER_CONFIG="+cfg), config: cfg}, nil
}

// agentDockerEnv is env with the agent's own DOCKER_ variables, or their absence, in place of any
// a step's env: or an earlier task set, so none points the agent's docker CLI at another daemon.
func agentDockerEnv(env []string) []string {
	docker := func(kv string) bool { return strings.HasPrefix(strings.ToUpper(kv), "DOCKER_") }
	out := slices.DeleteFunc(slices.Clone(env), docker)
	for _, kv := range os.Environ() {
		if docker(kv) {
			out = append(out, kv)
		}
	}
	return out
}

// runAll runs cmds in order until one fails, and sets the output variable name to the output
// files: a command starts a new file unless it repeats the docker subcommand of the one before,
// so the pushes of buildAndPush share one.
func (d *dockerRun) runAll(cmds [][]string, name string) (string, error) {
	var err error
	ok := true
	for i, argv := range cmds {
		if i == 0 || subcommand(argv) != subcommand(cmds[i-1]) {
			var f string
			if f, err = writeTemp(d.s.temp, "docker-output-*.txt", nil); err != nil {
				break
			}
			d.outs = append(d.outs, f)
		}
		if ok, err = d.run(argv, d.outs[len(d.outs)-1]); !ok || err != nil {
			break
		}
	}
	if len(d.outs) > 0 {
		d.s.setOutput(name, strings.Join(d.outs, "\n"))
	}
	switch {
	case err != nil:
		return "", err
	case !ok:
		return protocol.Failed, nil
	}
	return protocol.Succeeded, nil
}

// subcommand is the first word of argv after the executable and compose's global options.
func subcommand(argv []string) string {
	for i := 1; i < len(argv); i++ {
		switch a := argv[i]; {
		case a == "compose":
		case a == "-f" || a == "-p" || a == "--project-directory":
			i++
		default:
			return a
		}
	}
	return ""
}

// run runs argv, its output lines going to the step's log and, masked, appended to the file
// out; "" sends them only to the log. It reports false, with an issue, when argv fails.
func (d *dockerRun) run(argv []string, out string) (bool, error) {
	var mu sync.Mutex
	var f *os.File
	var werr error
	if out != "" {
		var err error
		if f, err = os.OpenFile(out, os.O_APPEND|os.O_WRONLY, 0); err != nil {
			return false, err
		}
		defer f.Close()
	}
	// The step's PATH, so the docker an earlier InstallDocker@1 step put there runs.
	if p, err := stepLookPath(d.s, argv[0]); err == nil && !strings.ContainsAny(argv[0], `/\`) {
		argv = append([]string{p}, argv[1:]...)
	}
	d.s.command(argv)
	p, err := d.s.start(argv, d.dir, d.env, func(line string, cut bool) {
		d.s.onLine(line, cut)
		if f == nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if _, err := io.WriteString(f, d.s.m.MaskLine(line, cut)+"\n"); err != nil && werr == nil {
			werr = err
		}
	}, procOpts{})
	if err != nil {
		return false, err
	}
	r := d.s.wait(p)
	mu.Lock()
	defer mu.Unlock()
	switch {
	case r.err != nil:
		return false, r.err
	case werr != nil:
		return false, fmt.Errorf("write the docker output file: %w", werr)
	case r.stopped: // the executor ended the attempt and gives the result
	case r.signal != "":
		d.s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: "the process was ended by the signal " + r.signal})
	case r.exitCode != 0:
		d.s.addIssue(protocol.Issue{Type: protocol.IssueError, Message: fmt.Sprintf("'%s' exited with code %d", argv[0]+" "+subcommand(argv), r.exitCode)})
	default:
		return true, nil
	}
	return false, nil
}

// composeConfig runs compose config and reads the merged configuration; nil, with an issue, when
// compose fails.
func (d *dockerRun) composeConfig(c composeCall) (*composeConfig, error) {
	f, err := writeTemp(d.s.temp, "compose-config-*.json", nil)
	if err != nil {
		return nil, err
	}
	if ok, err := d.run(c.argv("config", "--format", "json", "-o", f), ""); !ok || err != nil {
		return nil, err
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return nil, err
	}
	var cfg composeConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("the compose configuration cannot be read: %w", err)
	}
	return &cfg, nil
}

// agentDockerConfig is the agent account's docker config folder.
func agentDockerConfig() string {
	host := os.Getenv("DOCKER_CONFIG")
	if home, err := os.UserHomeDir(); host == "" && err == nil {
		host = filepath.Join(home, ".docker")
	}
	return host
}

// jobDockerConfig returns the job's docker config folder, <Agent.TempDirectory>/docker, made
// on its first use from the agent account's config in host (KTD8). Its config.json keeps the
// host's settings, such as currentContext and proxies, without auths, credsStore and
// credHelpers, so no credential helper sees a login and no host login reaches the job. The
// host's contexts are copied in, and its cli-plugins folder is added to cliPluginsExtraDirs.
// The agent empties the temp folder at the job's end, and with it every login (R15).
func jobDockerConfig(temp, host string) (string, error) {
	dir := filepath.Join(temp, "docker")
	file := filepath.Join(dir, "config.json")
	if _, err := os.Stat(file); err == nil {
		return dir, nil
	}
	cfg := map[string]json.RawMessage{}
	if host != "" {
		b, err := os.ReadFile(filepath.Join(host, "config.json"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("read the agent's docker config: %w", err)
		}
		if err == nil {
			if err := json.Unmarshal(b, &cfg); err != nil {
				return "", fmt.Errorf("the agent's docker config %s cannot be read: %w", filepath.Join(host, "config.json"), err)
			}
		}
	}
	delete(cfg, "auths")
	delete(cfg, "credsStore")
	delete(cfg, "credHelpers")
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if host != "" {
		plugins := filepath.Join(host, "cli-plugins")
		if fi, err := os.Stat(plugins); err == nil && fi.IsDir() {
			var dirs []string
			if raw, ok := cfg["cliPluginsExtraDirs"]; ok {
				if err := json.Unmarshal(raw, &dirs); err != nil {
					return "", fmt.Errorf("the agent's docker config has a cliPluginsExtraDirs that is not a list: %w", err)
				}
			}
			cfg["cliPluginsExtraDirs"], _ = json.Marshal(append(dirs, plugins))
		}
		if fi, err := os.Stat(filepath.Join(host, "contexts")); err == nil && fi.IsDir() {
			if err := os.CopyFS(filepath.Join(dir, "contexts"), os.DirFS(filepath.Join(host, "contexts"))); err != nil {
				return "", fmt.Errorf("copy the agent's docker contexts: %w", err)
			}
		}
	}
	return dir, writeDockerConfig(file, cfg)
}

// login writes reg's login into the job's docker config and returns its registry host.
func (d *dockerRun) login(reg *protocol.Connection) (string, error) {
	host := registryHost(reg.URL)
	return host, setDockerAuth(d.config, registryKey(host), registryAuth(reg))
}

// setDockerAuth writes the registry entry key with the base64 user:password auth into the job's
// docker config dir, or removes it when auth is "". This is the whole login and logout: no
// docker login runs (KTD8).
func setDockerAuth(dir, key, auth string) error {
	file := filepath.Join(dir, "config.json")
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	auths := map[string]json.RawMessage{}
	if raw, ok := cfg["auths"]; ok {
		if err := json.Unmarshal(raw, &auths); err != nil {
			return err
		}
	}
	if auth == "" {
		delete(auths, key)
	} else {
		auths[key], _ = json.Marshal(map[string]string{"auth": auth})
	}
	cfg["auths"], _ = json.Marshal(auths)
	return writeDockerConfig(file, cfg)
}

func writeDockerConfig(file string, cfg map[string]json.RawMessage) error {
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(file, b, 0o600)
}

// registryAuth is the auths value of a registry connection: base64 of username:password. A
// registry connection always has both; the server refuses one without them.
func registryAuth(c *protocol.Connection) string {
	return base64.StdEncoding.EncodeToString([]byte(c.Auth.Username + ":" + c.Auth.Password))
}

// registryHost is the host, with any port, of a registry connection's URL, which may omit the
// scheme.
func registryHost(raw string) string {
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	if u, err := url.Parse(raw); err == nil {
		return u.Host
	}
	return raw
}

// registryKey is the auths key the docker CLI looks up for host: the host itself, except for the
// default registry, which the CLI looks up by its index address.
func registryKey(host string) string {
	switch host {
	case "docker.io", "index.docker.io", "registry-1.docker.io":
		return "https://index.docker.io/v1/"
	}
	return host
}

// writeTemp writes b to a new file in dir named by pattern and returns its path.
func writeTemp(dir, pattern string, b []byte) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return f.Name(), err
}

// lines are the trimmed, non-empty lines of a multiLine input.
func lines(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
