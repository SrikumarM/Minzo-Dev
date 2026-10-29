// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// InstallDotNet@1 (docs/tasks/InstallDotNet.md): resolves releases against the .NET release
// index, then extracts each package into installationPath, where versions sit side by side.
// <installationPath>/<packageType>-<version>.complete marks a finished install.

var dotnetIndex = "https://builds.dotnet.microsoft.com/dotnet/release-metadata/releases-index.json"

type dotnetChannel struct {
	Version  string `json:"channel-version"`
	Releases string `json:"releases.json"`
}

type dotnetPackage struct {
	Version   string `json:"version"`
	VSVersion string `json:"vs-version"`
	Files     []struct {
		Name string `json:"name"`
		RID  string `json:"rid"`
		URL  string `json:"url"`
		Hash string `json:"hash"`
	} `json:"files"`
}

type dotnetReleases struct {
	Releases []struct {
		Runtime *dotnetPackage  `json:"runtime"`
		SDK     *dotnetPackage  `json:"sdk"`
		SDKs    []dotnetPackage `json:"sdks"`
	} `json:"releases"`
}

// globalJSON is the sdk section of a global.json file.
type globalJSON struct {
	SDK struct {
		Version         string `json:"version"`
		RollForward     string `json:"rollForward"`
		AllowPrerelease *bool  `json:"allowPrerelease"`
	} `json:"sdk"`
}

func runInstallDotNet(ctx context.Context, s *stepRun) (string, error) {
	in := s.inputs
	kind := strings.ToLower(cmp.Or(in["packageType"], "sdk"))
	if kind != "sdk" && kind != "runtime" {
		return "", fmt.Errorf("the input packageType is %q: use sdk or runtime", in["packageType"])
	}
	timeout, err := wholeInput(s, "requestTimeout", 300000)
	if err != nil || timeout > 600000 {
		return "", errors.New("the input requestTimeout must be a whole number of milliseconds, at most 600000")
	}
	o := fetchOpts{timeout: time.Duration(timeout) * time.Millisecond}
	idx := &dotnetLookup{s: s, o: o}
	var want []*dotnetPackage
	switch {
	case kind == "sdk" && boolInput(s, "useGlobalJson", false):
		if want, err = idx.fromGlobalJSON(ctx, workingDir(s, s.workDir)); err != nil {
			return "", err
		}
	case kind == "sdk" && in["vsVersion"] != "":
		p, err := idx.newest(ctx, kind, "", false, func(p *dotnetPackage) bool {
			return slices.Contains(strings.Split(strings.ReplaceAll(p.VSVersion, " ", ""), ","), in["vsVersion"])
		})
		if err != nil {
			return "", err
		}
		want = append(want, p)
	default:
		spec := in["version"]
		if spec == "" {
			return "", errors.New("the input version is required unless useGlobalJson or vsVersion is set")
		}
		r, ok := parseRange(spec)
		if !ok {
			return "", fmt.Errorf("the input version is %q, which is not <major>.x, <major>.<minor>.x or a version", spec)
		}
		pre := boolInput(s, "includePreviewVersions", false) || strings.Contains(spec, "-")
		p, err := idx.newest(ctx, kind, spec, pre, func(p *dotnetPackage) bool {
			v, _, _ := parseSemver(p.Version)
			return r.match(v, pre)
		})
		if err != nil {
			return "", err
		}
		want = append(want, p)
	}
	defPath := filepath.Join(s.toolsDir(), "dotnet")
	path := s.underWorkDir(inputOr(s, "installationPath", "$(Agent.ToolsDirectory)/dotnet"))
	check := boolInput(s, "checkForExistingVersion", false) && samePath(path, defPath)
	if err := os.MkdirAll(path, 0o755); err != nil {
		return "", err
	}
	rid := dotnetRID()
	for _, p := range want {
		marker := filepath.Join(path, kind+"-"+p.Version+".complete")
		if _, err := os.Stat(marker); err == nil && check {
			s.log(fmt.Sprintf(".NET %s %s is already in %s", kind, p.Version, path))
			continue
		}
		if err := installDotNet(ctx, s, p, rid, path, o); err != nil {
			return "", fmt.Errorf(".NET %s %s could not be installed: %w", kind, p.Version, err)
		}
		if err := os.WriteFile(marker, nil, 0o644); err != nil {
			return "", err
		}
	}
	s.prependPath(path)
	s.setVariable("DOTNET_ROOT", path)
	lookup := "0"
	if boolInput(s, "performMultiLevelLookup", false) {
		lookup = "1"
	}
	s.setVariable("DOTNET_MULTILEVEL_LOOKUP", lookup)
	return protocol.Succeeded, nil
}

// dotnetRID is the runtime identifier of the agent's packages.
func dotnetRID() string {
	switch runtime.GOOS {
	case "windows":
		return "win-" + toolArch()
	case "darwin":
		return "osx-" + toolArch()
	}
	return "linux-" + toolArch()
}

// installDotNet downloads the package of p for rid, checks its sha512 and extracts it into path.
func installDotNet(ctx context.Context, s *stepRun, p *dotnetPackage, rid, path string, o fetchOpts) error {
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	for _, f := range p.Files {
		if f.RID != rid || !strings.HasSuffix(f.Name, ext) {
			continue
		}
		file, err := download(ctx, s, f.URL, ext, o)
		if err != nil {
			return err
		}
		defer os.Remove(file)
		if f.Hash != "" {
			if err := checkHash(file, sha512.New(), f.Hash); err != nil {
				return err
			}
		}
		return unpack(ctx, s, file, path)
	}
	return fmt.Errorf("the release has no %s package for %s", ext, rid)
}

// dotnetLookup reads the release index and each channel's releases once per step.
type dotnetLookup struct {
	s        *stepRun
	o        fetchOpts
	channels []dotnetChannel
	releases map[string]*dotnetReleases
}

// packages lists the packages of kind in the channels that can hold a version in spec; an empty
// spec reads every channel.
func (d *dotnetLookup) packages(ctx context.Context, kind, spec string) ([]*dotnetPackage, error) {
	if d.channels == nil {
		var idx struct {
			Channels []dotnetChannel `json:"releases-index"`
		}
		if err := getJSON(ctx, d.s, dotnetIndex, d.o, &idx); err != nil {
			return nil, fmt.Errorf("read the .NET release index: %w", err)
		}
		d.channels, d.releases = idx.Channels, map[string]*dotnetReleases{}
	}
	in := func(semver) bool { return true }
	if sv, parts, ok := parseSemver(spec); ok && !strings.ContainsAny(spec, "<>=~^ |") {
		in = func(cv semver) bool { return cv.major == sv.major && (parts < 2 || cv.minor == sv.minor) }
	}
	var out []*dotnetPackage
	for _, c := range d.channels {
		if cv, _, _ := parseSemver(c.Version); !in(cv) {
			continue
		}
		rel := d.releases[c.Version]
		if rel == nil {
			rel = &dotnetReleases{}
			if err := getJSON(ctx, d.s, c.Releases, d.o, rel); err != nil {
				return nil, fmt.Errorf("read the .NET %s releases: %w", c.Version, err)
			}
			d.releases[c.Version] = rel
		}
		for _, r := range rel.Releases {
			if kind == "runtime" {
				if r.Runtime != nil && r.Runtime.Version != "" {
					out = append(out, r.Runtime)
				}
				continue
			}
			for i := range r.SDKs {
				out = append(out, &r.SDKs[i])
			}
			if len(r.SDKs) == 0 && r.SDK != nil && r.SDK.Version != "" {
				out = append(out, r.SDK)
			}
		}
	}
	return out, nil
}

// newest is the newest package of kind that keep accepts. A pre-release counts only with pre.
func (d *dotnetLookup) newest(ctx context.Context, kind, spec string, pre bool, keep func(*dotnetPackage) bool) (*dotnetPackage, error) {
	all, err := d.packages(ctx, kind, spec)
	if err != nil {
		return nil, err
	}
	var best *dotnetPackage
	var bestV semver
	for _, p := range all {
		v, _, ok := parseSemver(p.Version)
		if !ok || v.pre != "" && !pre || !keep(p) {
			continue
		}
		if best == nil || v.compare(bestV) > 0 {
			best, bestV = p, v
		}
	}
	if best == nil {
		return nil, fmt.Errorf("no .NET %s release fits %q", kind, cmp.Or(spec, d.s.inputs["vsVersion"]))
	}
	return best, nil
}

// fromGlobalJSON picks, for each global.json under dir, the newest SDK its version and
// rollForward policy allow.
func (d *dotnetLookup) fromGlobalJSON(ctx context.Context, dir string) ([]*dotnetPackage, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case e.IsDir() && (e.Name() == ".git" || e.Name() == "node_modules"):
			return filepath.SkipDir
		case !e.IsDir() && strings.EqualFold(e.Name(), "global.json"):
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no global.json file is under %s", dir)
	}
	var out []*dotnetPackage
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var g globalJSON
		if err := json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &g); err != nil {
			return nil, fmt.Errorf("%s cannot be parsed: %w", f, err)
		}
		want, _, ok := parseSemver(g.SDK.Version)
		if !ok {
			d.s.warn(fmt.Sprintf("%s names no sdk.version, so it was skipped", f))
			continue
		}
		pre := want.pre != "" || g.SDK.AllowPrerelease != nil && *g.SDK.AllowPrerelease
		same, channels, err := rollForward(g.SDK.RollForward, want)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		p, err := d.newest(ctx, "sdk", channels, pre, func(p *dotnetPackage) bool {
			v, _, _ := parseSemver(p.Version)
			return v.compare(want) >= 0 && same(v)
		})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		d.s.log(fmt.Sprintf("%s asks for SDK %s (rollForward %s): %s", f, g.SDK.Version, cmp.Or(g.SDK.RollForward, "latestPatch"), p.Version))
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

// rollForward is the test of an sdk.rollForward policy, which newer SDKs may stand in for want,
// and the spec of the channels that hold them. A feature band is the hundreds of the patch number.
func rollForward(policy string, want semver) (func(semver) bool, string, error) {
	minor := fmt.Sprintf("%d.%d", want.major, want.minor)
	switch strings.ToLower(cmp.Or(policy, "latestPatch")) {
	case "disable":
		return func(v semver) bool { return v.compare(want) == 0 }, minor, nil
	case "patch", "latestpatch":
		return func(v semver) bool {
			return v.major == want.major && v.minor == want.minor && v.patch/100 == want.patch/100
		}, minor, nil
	case "feature", "latestfeature":
		return func(v semver) bool { return v.major == want.major && v.minor == want.minor }, minor, nil
	case "minor", "latestminor":
		return func(v semver) bool { return v.major == want.major }, fmt.Sprint(want.major), nil
	case "major", "latestmajor":
		return func(semver) bool { return true }, "", nil
	}
	return nil, "", fmt.Errorf("sdk.rollForward %q is not a known policy", policy)
}
