// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/version"
	"minzo.dev/minzo/sdk"
)

// Plugin tasks (ADR 0029, docs/plugin-sdk.md). A task step whose task has an id runs one handler
// of the task's bundle: the agent keeps the bundle zip in _work/_tasks/<name>_<id>/<version>.zip,
// checks it against the sha256 of the job message on every use, extracts it for the step under the
// job's temp folder, and starts the handler's target with the environment contract. The SDKs come
// from the agent, under _work/_tasks/_sdk/<agent version>.

// bundleClient downloads plugin task bundles; the agent's Client is one.
type bundleClient interface {
	TaskBundle(ctx context.Context, id, version string, w io.Writer) error
}

// The message's name, id and version become folder names, so they are checked first.
var (
	pluginName    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}$`)
	pluginID      = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	pluginVersion = regexp.MustCompile(`^[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}$`)
	pluginSHA     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	macroRef      = regexp.MustCompile(`\$\(([^()]+)\)`)
)

// gitAPIKinds are the connection kinds a connection:git input takes: git hosts with an API, as the
// compiler checks (gitprovider.InputTakes); the agent checks again, since a $(macro) may name
// another connection the job received.
var gitAPIKinds = []string{"github", "gitlab", "ms-git-repos"}

// isPlugin says whether s runs a plugin task, whose inputs are the task's own: a plugin input
// named failOnStderr does not change the result rule.
func (s *stepRun) isPlugin() bool { return s.step != nil && s.step.Task.ID != "" }

func runPlugin(ctx context.Context, s *stepRun) (string, error) {
	t := s.step.Task
	if err := checkAgentVersion(t, version.Version); err != nil {
		return "", err
	}
	handler, h, err := pickHandler(t, runtime.GOOS, runtime.GOARCH, func(exe string) bool {
		if s.ctr != nil { // a handler of a step in a container runs inside it
			_, err := stepLookPath(s, exe)
			return err == nil
		}
		_, err := exec.LookPath(exe)
		return err == nil
	})
	if err != nil {
		return "", err
	}
	dir, err := s.pluginBundle(ctx)
	if err != nil {
		return "", err
	}
	env, err := s.pluginEnv(ctx, dir)
	if err != nil {
		return "", err
	}
	target := filepath.Join(dir, filepath.FromSlash(h.Target))
	var argv []string
	switch handler {
	case "process":
		if runtime.GOOS == "windows" {
			if fi, err := os.Stat(target + ".exe"); err == nil && fi.Mode().IsRegular() && filepath.Ext(target) == "" {
				target += ".exe"
			}
		} else if fi, err := os.Stat(target); err == nil {
			// A bundle zipped on Windows carries no execute bits.
			if err := os.Chmod(target, fi.Mode().Perm()|0o111); err != nil {
				return "", err
			}
		}
		argv = []string{target}
	case "node":
		// shortcut: the node handler is pinned to the Node 24 LTS line, move it to the next LTS line before April 2028 (TD-05)
		bin, err := nodeBin(ctx, s, "24.x", nodeMirror, toolArch(), fetchOpts{}, false, true)
		if err != nil {
			return "", fmt.Errorf("the node handler needs Node.js 24, verified from nodejs.org, which the tool cache lacks and the agent could not download (%v); add an InstallNode@1 step with version 24.x and the default mirror before this step, or fill the agent's tool cache", err)
		}
		exe := filepath.Join(bin, "node")
		if runtime.GOOS == "windows" {
			exe += ".exe"
		}
		argv = []string{exe, target}
	default: // pwsh and powershell
		exe := "pwsh"
		if handler == "powershell" {
			exe = "powershell.exe"
		}
		argv = []string{exe, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Unrestricted", "-File", target}
	}
	s.log(fmt.Sprintf("Running %s %s with its %s handler", t.Name, t.Version, handler))
	result, err := runScript(s, argv, s.workDir, env, "", false)
	if err == nil && result == protocol.Failed {
		// A non-zero exit fails the step whatever result the task set with task.complete.
		s.mu.Lock()
		s.fx.result = ""
		s.mu.Unlock()
	}
	return result, err
}

// checkAgentVersion fails a task whose minimumAgentVersion is newer than agent; a dev agent runs
// every task.
func checkAgentVersion(t protocol.StepTask, agent string) error {
	if t.MinimumAgentVersion == "" || agent == "dev" {
		return nil
	}
	want, _, okWant := parseSemver(t.MinimumAgentVersion)
	have, _, okHave := parseSemver(agent)
	if okWant && okHave && have.compare(want) < 0 {
		return fmt.Errorf("task %s needs agent %s or later; this agent is %s", t.Name, t.MinimumAgentVersion, agent)
	}
	return nil
}

// pickHandler picks the handler of t to run on goos and goarch, in the fixed order of ADR 0029:
// process when its platforms list this agent, then node, then pwsh when has finds it, then
// powershell on Windows.
func pickHandler(t protocol.StepTask, goos, goarch string, has func(exe string) bool) (string, protocol.TaskHandler, error) {
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[goarch]
	platform := goos + "-" + arch
	for _, name := range []string{"process", "node", "pwsh", "powershell"} {
		h, ok := t.Execution[name]
		switch {
		case !ok:
		case name == "process" && !slices.Contains(h.Platforms, platform):
		case name == "pwsh" && !has("pwsh"):
		case name == "powershell" && goos != "windows":
		default:
			return name, h, nil
		}
	}
	return "", protocol.TaskHandler{}, fmt.Errorf("task %s has no handler this agent can run: it lists %s, and this agent is %s (pwsh only when it is on PATH, powershell only on Windows)",
		t.Name, strings.Join(slices.Sorted(maps.Keys(t.Execution)), ", "), platform)
}

// pluginBundle returns a new folder under the job's temp folder, which the job removes at its end,
// holding the step's bundle. The zip is cached at _work/_tasks/<name>_<id>/<version>.zip and
// checked against the pinned sha256 on every use, so neither an earlier job nor a server that
// serves other content under the same version can change what runs; a zip that does not match is
// downloaded again. Extracted files are never shared between steps or jobs.
func (s *stepRun) pluginBundle(ctx context.Context) (string, error) {
	t := s.step.Task
	if !pluginName.MatchString(t.Name) || !pluginID.MatchString(t.ID) || !pluginVersion.MatchString(t.Version) || !pluginSHA.MatchString(t.SHA256) {
		return "", fmt.Errorf("the job message names plugin task %q, id %q, version %q, sha256 %q, which are not a valid name, id, version and sha256", t.Name, t.ID, t.Version, t.SHA256)
	}
	// shortcut: cached bundle zips and SDKs are never pruned, remove versions unused for 30 days if agent disks fill (TD-219)
	cached := filepath.Join(s.j.cfg.Work, "_tasks", t.Name+"_"+t.ID, t.Version+".zip")
	switch err := checkHash(cached, sha256.New(), t.SHA256); {
	case err == nil:
	case errors.Is(err, fs.ErrNotExist):
		if err := s.downloadBundle(ctx, cached); err != nil {
			return "", err
		}
	default:
		s.warn(fmt.Sprintf("the cached bundle of task %s %s no longer matches its sha256 (%v); downloading it again", t.Name, t.Version, err))
		if err := s.downloadBundle(ctx, cached); err != nil {
			return "", err
		}
	}
	dir, err := os.MkdirTemp(s.temp, "task-"+t.Name+"-")
	if err != nil {
		return "", err
	}
	if err := unpack(ctx, s, cached, dir); err != nil {
		return "", err
	}
	return dir, nil
}

// downloadBundle downloads the step's bundle, checks it against the pinned sha256 and puts it at
// cached; a bundle that does not match is not kept.
func (s *stepRun) downloadBundle(ctx context.Context, cached string) error {
	t := s.step.Task
	bc, ok := s.j.cfg.Client.(bundleClient)
	if !ok {
		return errors.New("this agent's client cannot download task bundles")
	}
	if err := os.MkdirAll(filepath.Dir(cached), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(cached), "download-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	err = s.try(ctx, "Downloading the task bundle", func(ctx context.Context) error {
		if err := f.Truncate(0); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		return bc.TaskBundle(ctx, t.ID, t.Version, f)
	})
	if err != nil {
		return fmt.Errorf("download task %s %s: %w", t.Name, t.Version, err)
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := checkHash(f.Name(), sha256.New(), t.SHA256); err != nil {
		return fmt.Errorf("task %s %s: the bundle does not match the sha256 the server pinned: %w", t.Name, t.Version, err)
	}
	if err := os.Rename(f.Name(), cached); err != nil {
		return err
	}
	s.log(fmt.Sprintf("Cached task %s %s at %s", t.Name, t.Version, cached))
	return nil
}

// pluginEnv is the step's environment with the contract of docs/plugin-sdk.md added: the inputs,
// the variables, the secrets the step's env: maps, the connections and secure files its inputs
// name, the folders, and the SDKs on NODE_PATH and PSModulePath.
func (s *stepRun) pluginEnv(ctx context.Context, dir string) ([]string, error) {
	t := s.step.Task
	// A contract name comes only from this step: one inherited from a variable such as input.groups,
	// or from the agent's own environment, would stand in for an input the step left out.
	env := slices.DeleteFunc(slices.Clone(s.env), func(kv string) bool {
		k, _, _ := strings.Cut(strings.ToUpper(kv), "=")
		return slices.ContainsFunc([]string{"INPUT_", "MZ_VAR_", "MZ_SECRET_", "MZ_CONNECTION_"}, func(p string) bool { return strings.HasPrefix(k, p) })
	})
	add := func(k, v string) { env = append(env, k+"="+v) } // a later entry wins when the process starts
	ci := func(k, v string) { add("MZ_"+k, v) }
	inputs := maps.Clone(s.inputs)
	for _, name := range slices.Sorted(maps.Keys(t.InputTypes)) {
		typ, value := t.InputTypes[name], inputs[name]
		kind, isConn := strings.CutPrefix(typ, "connection:")
		switch {
		case value == "":
		case typ == "secureFile":
			p, err := downloadSecureFile(ctx, s, value)
			if err != nil {
				return nil, err
			}
			inputs[name] = p
		case isConn:
			c, ok := s.j.msg.Connections[value]
			if !ok || kind == "git" && !slices.Contains(gitAPIKinds, c.Kind) || kind != "git" && c.Kind != kind {
				return nil, fmt.Errorf("input '%s': this job did not receive %s connection '%s' (a run from a fork receives no connections)", name, kind, value)
			}
			for k, v := range connectionEnv(c) {
				ci("CONNECTION_"+envName(name)+"_"+k, v)
			}
		}
	}
	for k, v := range inputs {
		add("INPUT_"+envName(k), v)
	}
	// In name order, as environ maps them, so names that map alike resolve the same way every time.
	for _, k := range slices.Sorted(maps.Keys(s.j.vars)) {
		if v := s.j.vars[k]; !v.secret {
			ci("VAR_"+envName(v.name), v.value)
		}
	}
	// Secret variables never reach a step on their own: only those its env: maps (variables.md).
	for _, k := range slices.Sorted(maps.Keys(s.step.Env)) {
		for _, m := range macroRef.FindAllStringSubmatch(s.step.Env[k], -1) {
			if v := s.j.vars[strings.ToLower(strings.TrimSpace(m[1]))]; v != nil && v.secret {
				ci("SECRET_"+envName(v.name), v.value)
			}
		}
	}
	serverURI, _ := s.j.vars.get("System.ServerUri")
	ci("TASK_DIR", dir)
	ci("WORKSPACE", s.workspace)
	ci("TEMP", s.temp)
	ci("SERVER_URI", serverURI)
	// No ACCESS_TOKEN: the job token never enters a step's environment (security.md section 3).
	ci("AGENT_VERSION", version.Version)
	sdkDir, err := writeSDK(filepath.Join(s.j.cfg.Work, "_tasks", "_sdk", version.Version))
	if err != nil {
		return nil, fmt.Errorf("write the task SDKs: %w", err)
	}
	for _, p := range [][2]string{{"NODE_PATH", filepath.Join(sdkDir, "node_modules")}, {"PSModulePath", sdkDir}} {
		if cur := envValue(env, p[0]); cur != "" {
			p[1] += string(os.PathListSeparator) + cur
		}
		add(p[0], p[1])
	}
	return env, nil
}

// connectionEnv is a connection as the MZ_CONNECTION_<INPUTNAME>_ variables after the prefix: URL,
// SCHEME (token, basic, kubeconfig or none, by the auth fields it has), AUTH_<FIELD> for each
// secret auth field and DATA_<FIELD> for the others. The job masks every secret field from its
// start.
func connectionEnv(c protocol.Connection) map[string]string {
	a := c.Auth
	out := map[string]string{"URL": c.URL, "SCHEME": "none"}
	if c.Provider != "" { // a cloud connection (design/cloud-tasks-plan.md)
		return cloudConnectionEnv(c)
	}
	switch {
	case a.Kubeconfig != "":
		out["SCHEME"] = "kubeconfig"
	case a.Token != "":
		out["SCHEME"] = "token"
	case a.Username != "":
		out["SCHEME"] = "basic"
	}
	for k, v := range map[string]string{"AUTH_TOKEN": a.Token, "AUTH_PASSWORD": a.Password, "AUTH_KUBECONFIG": a.Kubeconfig,
		"DATA_USERNAME": a.Username, "DATA_CACERT": a.CACert} {
		if v != "" {
			out[k] = v
		}
	}
	if a.Insecure {
		out["DATA_INSECURE"] = "true"
	}
	return out
}

// cloudConnectionEnv is a cloud connection as the MZ_CONNECTION_<INPUTNAME>_ variables: SCHEME
// cloud, DATA_PROVIDER and DATA_REGION, AUTH_<FIELD> for each secret credential and DATA_<FIELD>
// for each identifier or scope. The CloudCommand and CloudCli tasks read these to build the CLI's
// own environment; the job masks every AUTH_ value from its start.
func cloudConnectionEnv(c protocol.Connection) map[string]string {
	cl := c.Auth.Cloud
	if cl == nil {
		cl = &protocol.CloudAuth{}
	}
	out := map[string]string{"URL": c.URL, "SCHEME": "cloud", "DATA_PROVIDER": c.Provider}
	if c.Region != "" {
		out["DATA_REGION"] = c.Region
	}
	if cl.Ambient {
		out["DATA_AMBIENT"] = "true"
	}
	for k, v := range map[string]string{
		"AUTH_SECRETACCESSKEY": cl.SecretAccessKey, "AUTH_SESSIONTOKEN": cl.SessionToken,
		"AUTH_CLIENTSECRET": cl.ClientSecret, "AUTH_PRIVATEKEY": cl.PrivateKey,
		"DATA_ACCESSKEYID": cl.AccessKeyID, "DATA_ROLEARN": cl.RoleARN, "DATA_EXTERNALID": cl.ExternalID,
		"DATA_TENANTID": cl.TenantID, "DATA_CLIENTID": cl.ClientID, "DATA_SUBSCRIPTIONID": cl.SubscriptionID,
		"DATA_USEROCID": cl.UserOCID, "DATA_TENANCYOCID": cl.TenancyOCID, "DATA_FINGERPRINT": cl.Fingerprint,
	} {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

// writeSDK writes the embedded SDKs under dir, where a file that differs is written again, and
// returns dir: the Node package at node_modules/@ci/task-sdk and the PowerShell module at TaskSdk.
func writeSDK(dir string) (string, error) {
	return dir, fs.WalkDir(sdk.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(p, "powershell/")
		if after, ok := strings.CutPrefix(p, "node/"); ok {
			rel = path.Join("node_modules/@ci/task-sdk", after)
		}
		data, err := sdk.FS.ReadFile(p)
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if old, err := os.ReadFile(dst); err == nil && bytes.Equal(old, data) {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
}
