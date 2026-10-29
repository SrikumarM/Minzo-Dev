// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// InstallPython@1 (docs/tasks/InstallPython.md). CPython comes from the release registry of
// prebuilt builds; each package carries a setup script that installs it into
// <tools>/Python/<version>/<arch> and writes the .complete marker, the layout of toolcache.go.
// PyPy comes from the PyPy release list and is cached under PyPy/<Python version>/<arch>.

var (
	pythonRegistry = "https://raw.githubusercontent.com/actions/python-versions/main/versions-manifest.json"
	pypyRegistry   = "https://downloads.python.org/pypy/versions.json"
	// pythonOS is the agent's OS; a variable so tests run the macOS refusal.
	pythonOS = runtime.GOOS
)

type pythonRelease struct {
	Version string `json:"version"`
	Stable  bool   `json:"stable"`
	Files   []struct {
		Arch            string `json:"arch"`
		Platform        string `json:"platform"`
		PlatformVersion string `json:"platform_version"`
		URL             string `json:"download_url"`
	} `json:"files"`
}

type pypyRelease struct {
	PyPyVersion   string `json:"pypy_version"`
	PythonVersion string `json:"python_version"`
	Stable        bool   `json:"stable"`
	Files         []struct {
		Arch     string `json:"arch"`
		Platform string `json:"platform"`
		URL      string `json:"download_url"`
	} `json:"files"`
}

func runInstallPython(ctx context.Context, s *stepRun) (string, error) {
	spec := inputOr(s, "versionSpec", "3.x")
	arch := cmp.Or(s.inputs["architecture"], "x64")
	tool := "Python"
	if rest, ok := strings.CutPrefix(strings.ToLower(spec), "pypy"); ok {
		tool, spec = "PyPy", cmp.Or(strings.TrimLeft(rest, "-"), "3")
	}
	spec, err := rangeInput("versionSpec", spec)
	if err != nil {
		return "", err
	}
	version := newestMatch(spec, s.cachedVersions(tool, arch), false)
	switch {
	case version != "":
	case boolInput(s, "disableDownloadFromRegistry", false):
		return "", fmt.Errorf("the tool cache holds no %s %s for %s, and disableDownloadFromRegistry is set", tool, spec, arch)
	case tool == "PyPy":
		version, err = installPyPy(ctx, s, spec, arch)
	default:
		version, err = installCPython(ctx, s, spec, arch)
	}
	if err != nil {
		return "", err
	}
	dir := s.cachedTool(tool, version, arch)
	s.log(fmt.Sprintf("%s %s is in %s", tool, version, dir))
	s.setOutput("pythonLocation", dir)
	if tool == "Python" && runtime.GOOS != "windows" {
		s.setJobEnv("LD_LIBRARY_PATH", pythonLibPath(s, dir))
	}
	if boolInput(s, "addToPath", true) {
		if runtime.GOOS == "windows" {
			s.prependPath(dir)
			s.prependPath(filepath.Join(dir, "Scripts"))
		} else {
			s.prependPath(dir)
			s.prependPath(filepath.Join(dir, "bin"))
		}
	}
	return protocol.Succeeded, nil
}

// installCPython downloads the newest registry build in spec for the agent and runs its setup
// script, which fills the tool cache.
func installCPython(ctx context.Context, s *stepRun, spec, arch string) (string, error) {
	// shortcut: the registry's macOS builds install system-wide into /Library/Frameworks with
	// sudo, which a build-user agent cannot do and which would share one install across jobs, so
	// macOS gets CPython only from the tool cache; unpack the macOS packages into the tool cache
	// when macOS agents need downloaded CPython (TD-213)
	if pythonOS == "darwin" {
		return "", fmt.Errorf("InstallPython@1 does not download CPython on macOS agents: the registry's macOS builds install into /Library/Frameworks with sudo. Put Python %s in the tool cache, install it on the agent, or use PyPy", spec)
	}
	pre := boolInput(s, "allowUnstable", false)
	var o fetchOpts
	if t := s.inputs["githubToken"]; t != "" {
		s.m.Add(t)
		o.header = http.Header{"Authorization": {"token " + t}}
	}
	var rels []pythonRelease
	if err := getJSON(ctx, s, pythonRegistry, o, &rels); err != nil {
		return "", fmt.Errorf("read the Python release registry: %w", err)
	}
	platform, osVersion := "linux", linuxVersionID()
	if runtime.GOOS == "windows" {
		platform = "win32"
	}
	urls, built := map[string]string{}, map[string]string{}
	var fits []string
	for _, r := range rels {
		if !r.Stable && !pre {
			continue
		}
		for _, f := range r.Files {
			if f.Arch != arch || f.Platform != platform {
				continue
			}
			// Prefer the build for this agent's OS release, else the newest OS release.
			cur, seen := built[r.Version]
			if seen && (cur == osVersion || f.PlatformVersion != osVersion && f.PlatformVersion <= cur) {
				continue
			}
			urls[r.Version], built[r.Version] = f.URL, f.PlatformVersion
		}
		if _, ok := urls[r.Version]; ok && !slices.Contains(fits, r.Version) {
			fits = append(fits, r.Version)
		}
	}
	version := newestMatch(spec, fits, pre)
	if version == "" {
		return "", fmt.Errorf("the registry has no Python build for %s %s that fits %q", platform, arch, spec)
	}
	if platform == "linux" && built[version] != osVersion {
		s.warn(fmt.Sprintf("Python %s is built for Ubuntu %s; this agent runs OS release %q", version, built[version], osVersion))
	}
	ext, setup := ".tar.gz", []string{"bash", "./setup.sh"}
	if platform == "win32" {
		ext, setup = ".zip", []string{"powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Unrestricted", "-File", ".\\setup.ps1"}
	}
	tmp, err := os.MkdirTemp(s.temp, "python-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if err := downloadInto(ctx, s, urls[version], ext, fetchOpts{}, tmp, nil); err != nil {
		return "", fmt.Errorf("Python %s could not be downloaded: %w", version, err)
	}
	tools := s.toolsDir()
	env := append(slices.Clip(s.env), "AGENT_TOOLSDIRECTORY="+tools, "RUNNER_TOOL_CACHE="+tools)
	if platform == "linux" {
		// The setup script runs the interpreter it installed.
		env = append(env, "LD_LIBRARY_PATH="+pythonLibPath(s, filepath.Join(tools, "Python", version, arch)))
	}
	r, err := s.exec(setup, tmp, env)
	switch {
	case err != nil:
		return "", err
	case r.err != nil:
		return "", r.err
	case r.signal != "" || r.exitCode != 0:
		return "", fmt.Errorf("the setup script of Python %s failed (exit code %d)", version, r.exitCode)
	case s.cachedTool("Python", version, arch) == "":
		return "", fmt.Errorf("the setup script of Python %s did not mark it complete in the tool cache", version)
	}
	return version, nil
}

// installPyPy caches the newest PyPy build whose Python version fits spec.
func installPyPy(ctx context.Context, s *stepRun, spec, arch string) (string, error) {
	pre := boolInput(s, "allowUnstable", false)
	var rels []pypyRelease
	if err := getJSON(ctx, s, pypyRegistry, fetchOpts{}, &rels); err != nil {
		return "", fmt.Errorf("read the PyPy release list: %w", err)
	}
	platform, parch := "linux", map[string]string{"x64": "x64", "arm64": "aarch64", "x86": "i686"}[arch]
	switch runtime.GOOS {
	case "darwin":
		platform, parch = "darwin", arch
	case "windows":
		platform, parch = "win64", arch
		if arch == "x86" {
			platform = "win32"
		}
	}
	type pick struct{ pypy, url string }
	best := map[string]pick{} // by Python version, the newest PyPy build
	var fits []string
	for _, r := range rels {
		if !r.Stable && !pre {
			continue
		}
		for _, f := range r.Files {
			if f.Platform != platform || f.Arch != parch {
				continue
			}
			old, ok := best[r.PythonVersion]
			if !ok {
				fits = append(fits, r.PythonVersion)
			}
			ov, _, _ := parseSemver(old.pypy)
			nv, _, _ := parseSemver(r.PyPyVersion)
			if !ok || nv.compare(ov) > 0 {
				best[r.PythonVersion] = pick{r.PyPyVersion, f.URL}
			}
		}
	}
	version := newestMatch(spec, fits, pre)
	if version == "" {
		return "", fmt.Errorf("no PyPy build for %s %s has a Python version that fits %q", platform, arch, spec)
	}
	p := best[version]
	s.log(fmt.Sprintf("PyPy %s has Python %s", p.pypy, version))
	ext := ".tar.bz2"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	_, err := s.cacheTool("PyPy", version, arch, func(dir string) error {
		if err := downloadInto(ctx, s, p.url, ext, fetchOpts{}, dir, nil); err != nil {
			return err
		}
		if err := flatten(dir); err != nil {
			return err
		}
		if runtime.GOOS == "windows" {
			return nil
		}
		// Later steps call python; the archive names the interpreter pypy3 or pypy.
		for _, n := range []string{"pypy3", "pypy"} {
			if _, err := os.Lstat(filepath.Join(dir, "bin", n)); err == nil {
				if err := os.Symlink(n, filepath.Join(dir, "bin", "python")); err != nil && !os.IsExist(err) {
					return err
				}
				return nil
			}
		}
		return fmt.Errorf("the PyPy archive holds no bin/pypy3")
	})
	return version, err
}

// pythonLibPath is LD_LIBRARY_PATH with the lib folder of the CPython install dir first. The
// registry's Linux builds look for libpython only in the tool cache folder they were built in,
// /opt/hostedtoolcache, so an interpreter anywhere else cannot start without it.
func pythonLibPath(s *stepRun, dir string) string {
	lib := filepath.Join(dir, "lib")
	old := envValue(s.env, "LD_LIBRARY_PATH")
	if old == "" || slices.Contains(filepath.SplitList(old), lib) {
		return cmp.Or(old, lib)
	}
	return lib + string(os.PathListSeparator) + old
}

// flatten moves the contents of dir's one top folder, if it has one, up into dir.
func flatten(dir string) error {
	top := homeFolder(dir)
	if top == dir {
		return nil
	}
	ents, err := os.ReadDir(top)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if err := os.Rename(filepath.Join(top, e.Name()), filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return os.Remove(top)
}

// linuxVersionID is VERSION_ID of /etc/os-release, such as 22.04, or "".
func linuxVersionID() string {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "VERSION_ID="); ok {
			return strings.Trim(v, `"'`)
		}
	}
	return ""
}
