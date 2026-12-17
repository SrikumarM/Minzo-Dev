// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"minzo.dev/minzo/internal/protocol"
)

// The installer tasks of the second Tier 2 batch (docs/tasks/Install*.md, ADR 0028). Each puts
// one tool in the tool cache (toolcache.go) and on PATH for the later steps of the job.

// rangeInput is the version range in input name, checked so a typo fails with its own message.
func rangeInput(name, spec string) (string, error) {
	if _, ok := parseRange(spec); !ok {
		return "", fmt.Errorf("the input %s is %q, which is not a version or version range", name, spec)
	}
	return spec, nil
}

// runInstallGo puts Go version on PATH, downloading it from goDownloadUrl when the cache lacks it.
func runInstallGo(ctx context.Context, s *stepRun) (string, error) {
	version := strings.TrimPrefix(inputOr(s, "version", "1.10"), "go")
	if _, parts, ok := parseSemver(version); !ok || parts < 2 {
		return "", fmt.Errorf("the input version is %q, which is not a Go release number such as 1.23.4", version)
	}
	arch := toolArch()
	dir := s.cachedTool("go", version, arch)
	if dir == "" {
		ext := ".tar.gz"
		if runtime.GOOS == "windows" {
			ext = ".zip"
		}
		url := fmt.Sprintf("%s/go%s.%s-%s%s", strings.TrimSuffix(inputOr(s, "goDownloadUrl", "https://dl.google.com/go"), "/"),
			version, runtime.GOOS, runtime.GOARCH, ext)
		var err error
		if dir, err = s.cacheTool("go", version, arch, func(dir string) error {
			return downloadInto(ctx, s, url, ext, fetchOpts{}, dir, func(file string) error {
				return verifySHA256(ctx, s, file, url+".sha256", "")
			})
		}); err != nil {
			return "", fmt.Errorf("Go %s for %s/%s could not be installed: %w", version, runtime.GOOS, runtime.GOARCH, err)
		}
	}
	root := homeFolder(dir)
	s.setVariable("GOROOT", root)
	s.prependPath(filepath.Join(root, "bin"))
	for _, v := range [][2]string{{"goPath", "GOPATH"}, {"goBin", "GOBIN"}} {
		if p := s.inputs[v[0]]; p != "" {
			s.setVariable(v[1], p)
		}
	}
	return protocol.Succeeded, nil
}

// downloadInto downloads url, checks the file with verify when it is not nil, and extracts it
// into dir.
func downloadInto(ctx context.Context, s *stepRun, url, ext string, o fetchOpts, dir string, verify func(file string) error) error {
	f, err := download(ctx, s, url, ext, o)
	if err != nil {
		return err
	}
	defer os.Remove(f)
	if verify != nil {
		if err := verify(f); err != nil {
			return err
		}
	}
	return unpack(ctx, s, f, dir)
}

// verifySHA256 checks file against the sha256 published at sums: the first word of the
// document, or with name, the word before name on its line (a SHASUMS256.txt). A checksum that
// is not published is a warning, not a failure: a mirror may not copy the checksum files.
func verifySHA256(ctx context.Context, s *stepRun, file, sums, name string) error {
	_, err := checkPublishedSHA256(ctx, s, file, sums, name)
	return err
}

// checkPublishedSHA256 is verifySHA256 that also says whether the file was checked: false, with a
// warning, when no checksum is published.
func checkPublishedSHA256(ctx context.Context, s *stepRun, file, sums, name string) (bool, error) {
	text, err := getText(ctx, s, sums, fetchOpts{})
	if err != nil && !isNotFound(err) {
		return false, fmt.Errorf("read the published checksum: %w", err)
	}
	want := ""
	for _, line := range strings.Split(text, "\n") {
		if f := strings.Fields(line); len(f) > 0 && (name == "" || len(f) == 2 && strings.TrimPrefix(f[1], "*") == name) {
			want = f[0]
			break
		}
	}
	if want == "" {
		s.warn("no checksum is published at " + redactURL(sums) + ", so the download was not verified")
		return false, nil
	}
	if _, err := hex.DecodeString(want); err != nil || len(want) != 2*sha256.Size {
		// Such as a web page a site answers for every path.
		return false, fmt.Errorf("%s holds no sha256 checksum", redactURL(sums))
	}
	if err := checkHash(file, sha256.New(), want); err != nil {
		return false, err
	}
	s.log("The download matches its published sha256")
	return true, nil
}

// nodeRelease is one entry of the Node.js release index, index.json.
type nodeRelease struct {
	Version string   `json:"version"`
	Files   []string `json:"files"`
}

// runInstallNode puts the newest Node.js release in the version range on PATH.
func runInstallNode(ctx context.Context, s *stepRun) (string, error) {
	spec := inputOr(s, "version", "10.x")
	name := "version"
	if strings.EqualFold(s.inputs["versionSource"], "fromFile") {
		p, err := inputPath(s, "versionFilePath")
		if err != nil {
			return "", err
		}
		if spec, err = firstLine(p); err != nil {
			return "", err
		}
		name = "versionFilePath"
	}
	spec, err := rangeInput(name, spec)
	if err != nil {
		return "", err
	}
	retries, err := wholeInput(s, "retryCountOnDownloadFails", 5)
	if err != nil {
		return "", err
	}
	delay, err := wholeInput(s, "delayBetweenRetries", 1000)
	if err != nil {
		return "", err
	}
	o := fetchOpts{retries: cmp.Or(retries, -1), delay: time.Duration(delay) * time.Millisecond}
	arch := toolArch()
	if runtime.GOOS == "windows" && boolInput(s, "force32bit", false) {
		arch = "x86"
	}
	bin, err := nodeBin(ctx, s, spec, strings.TrimSuffix(inputOr(s, "nodejsMirror", nodeMirror), "/"), arch, o, boolInput(s, "checkLatest", false), false)
	if err != nil {
		return "", err
	}
	s.prependPath(bin)
	return protocol.Succeeded, nil
}

// nodeMirror is where Node.js releases come from unless InstallNode@1 names another mirror. A var
// for the tests.
var nodeMirror = "https://nodejs.org/dist"

// nodeVerified is what <arch>.complete of a cached Node.js holds when its download from mirror
// matched the published sha256; an unverified one holds nothing.
func nodeVerified(mirror string) []byte { return []byte("verified " + mirror + "\n") }

// nodeBin returns the folder of the node binary of the newest Node.js release in the version range
// spec for arch: from the tool cache unless checkLatest, else downloaded from mirror into the cache
// and checked against its published sha256. InstallNode@1 and the node handler of plugin tasks
// share it (ADR 0029). With strict, for the node handler, only a copy from nodeMirror whose sha256
// was verified counts, and a download without a published sha256 fails.
func nodeBin(ctx context.Context, s *stepRun, spec, mirror, arch string, o fetchOpts, checkLatest, strict bool) (string, error) {
	trusted := func(dir string) bool {
		b, err := os.ReadFile(dir + ".complete")
		return !strict || err == nil && bytes.Equal(b, nodeVerified(nodeMirror))
	}
	version := ""
	if !checkLatest {
		var cached []string
		for _, v := range s.cachedVersions("node", arch) {
			if trusted(filepath.Join(s.toolsDir(), "node", v, arch)) {
				cached = append(cached, v)
			}
		}
		version = newestMatch(spec, cached, false)
	}
	osName, ext, key := "linux", ".tar.gz", "linux-"+arch
	switch runtime.GOOS {
	case "windows":
		osName, ext, key = "win", ".zip", "win-"+arch+"-zip"
	case "darwin":
		osName, key = "darwin", "osx-"+arch+"-tar"
	}
	if version == "" {
		var index []nodeRelease
		if err := getJSON(ctx, s, mirror+"/index.json", o, &index); err != nil {
			return "", fmt.Errorf("read the Node.js release index: %w", err)
		}
		var fits []string
		for _, r := range index {
			for _, f := range r.Files {
				if f == key {
					fits = append(fits, strings.TrimPrefix(r.Version, "v"))
				}
			}
		}
		if version = newestMatch(spec, fits, false); version == "" {
			return "", fmt.Errorf("no Node.js release for %s fits %q", key, spec)
		}
	}
	s.log(fmt.Sprintf("Node.js %s fits %q", version, spec))
	dir := s.cachedTool("node", version, arch)
	if dir == "" || !trusted(dir) {
		name := fmt.Sprintf("node-v%s-%s-%s%s", version, osName, arch, ext)
		url := fmt.Sprintf("%s/v%s/%s", mirror, version, name)
		verified := false
		var err error
		if dir, err = s.cacheTool("node", version, arch, func(dir string) error {
			return downloadInto(ctx, s, url, ext, o, dir, func(file string) error {
				ok, err := checkPublishedSHA256(ctx, s, file, fmt.Sprintf("%s/v%s/SHASUMS256.txt", mirror, version), name)
				if err == nil && strict && !ok {
					err = errors.New("no sha256 is published for " + name + ", and plugin tasks run only a verified Node.js")
				}
				verified = ok
				return err
			})
		}); err != nil {
			return "", fmt.Errorf("Node.js %s could not be installed: %w", version, err)
		}
		if verified {
			if err := os.WriteFile(dir+".complete", nodeVerified(mirror), 0o644); err != nil {
				return "", err
			}
		}
	}
	bin := homeFolder(dir)
	if runtime.GOOS != "windows" {
		bin = filepath.Join(bin, "bin")
	}
	return bin, nil
}

// firstLine is the first line of the file at p, trimmed; an empty one is an error.
func firstLine(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", fmt.Errorf("the version file cannot be read: %w", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			return line, nil
		}
	}
	return "", fmt.Errorf("the version file %s is empty", p)
}

// nugetTools is the list of NuGet client releases at dist.nuget.org/tools.json.
type nugetTools struct {
	Exe []struct {
		Version string `json:"version"`
		URL     string `json:"url"`
	} `json:"nuget.exe"`
}

// runInstallNuGet puts the newest NuGet client in versionSpec on PATH. An empty versionSpec
// takes the newest release that is not a preview.
func runInstallNuGet(ctx context.Context, s *stepRun) (string, error) {
	spec, err := rangeInput("versionSpec", s.inputs["versionSpec"])
	if err != nil {
		return "", err
	}
	arch := toolArch()
	version := ""
	if !boolInput(s, "checkLatest", false) {
		version = newestMatch(spec, s.cachedVersions("NuGet", arch), false)
	}
	url := ""
	if version == "" {
		var tools nugetTools
		if err := getJSON(ctx, s, nugetToolsList, fetchOpts{}, &tools); err != nil {
			return "", fmt.Errorf("read the NuGet client releases: %w", err)
		}
		urls := map[string]string{}
		var all []string
		for _, t := range tools.Exe {
			urls[t.Version] = t.URL
			all = append(all, t.Version)
		}
		if version = newestMatch(spec, all, false); version == "" {
			return "", fmt.Errorf("no NuGet client release fits %q", spec)
		}
		url = urls[version]
	}
	s.log(fmt.Sprintf("NuGet %s fits %q", version, spec))
	dir := s.cachedTool("NuGet", version, arch)
	if dir == "" {
		if dir, err = s.cacheTool("NuGet", version, arch, func(dir string) error {
			f, err := download(ctx, s, url, ".exe", fetchOpts{})
			if err != nil {
				return err
			}
			if err := os.Rename(f, filepath.Join(dir, "nuget.exe")); err != nil {
				return err
			}
			if runtime.GOOS == "windows" {
				return nil
			}
			// On Linux the client runs under Mono; the wrapper lets later steps call nuget.
			return os.WriteFile(filepath.Join(dir, "nuget"), []byte("#!/bin/sh\nexec mono \""+filepath.Join(dir, "nuget.exe")+"\" \"$@\"\n"), 0o755)
		}); err != nil {
			return "", fmt.Errorf("NuGet %s could not be installed: %w", version, err)
		}
	}
	s.prependPath(dir)
	return protocol.Succeeded, nil
}

// runInstallJava sets JAVA_HOME to a JDK the agent has, or to one extracted from jdkFile.
func runInstallJava(ctx context.Context, s *stepRun) (string, error) {
	version := inputOr(s, "versionSpec", "8")
	arch := s.inputs["jdkArchitectureOption"]
	if arch == "" {
		return "", errors.New("the input jdkArchitectureOption is required")
	}
	named := fmt.Sprintf("JAVA_HOME_%s_%s", version, strings.ToUpper(arch))
	var home string
	switch src := s.inputs["jdkSourceOption"]; {
	case strings.EqualFold(src, "PreInstalled"):
		home, _ = s.j.vars.get(named)
		if home == "" {
			home = os.Getenv(named)
		}
		if home == "" {
			return "", fmt.Errorf("the agent has no JDK %s for %s: set the environment variable %s on the agent", version, arch, named)
		}
	case strings.EqualFold(src, "LocalDirectory"):
		file, err := inputPath(s, "jdkFile")
		if err != nil {
			return "", err
		}
		dest, err := inputPath(s, "jdkDestinationDirectory")
		if err != nil {
			return "", err
		}
		if boolInput(s, "cleanDestinationDirectory", true) {
			err = cleanFolder(s, dest)
		} else {
			err = os.MkdirAll(dest, 0o755)
		}
		if err != nil {
			return "", err
		}
		if boolInput(s, "createExtractDirectory", true) {
			if dest = filepath.Join(dest, named); os.MkdirAll(dest, 0o755) != nil {
				return "", fmt.Errorf("the folder %s cannot be created", dest)
			}
		}
		if err := unpack(ctx, s, file, dest); err != nil {
			return "", err
		}
		if home = dest; !isDir(filepath.Join(home, "bin")) {
			home = homeFolder(dest)
		}
		if mac := filepath.Join(home, "Contents", "Home"); isDir(filepath.Join(mac, "bin")) {
			home = mac
		}
		if !isDir(filepath.Join(home, "bin")) {
			return "", fmt.Errorf("the archive %s holds no bin folder at its root or in one top folder", file)
		}
		s.setVariable(named, home)
	default:
		return "", fmt.Errorf("the input jdkSourceOption is %q: use LocalDirectory or PreInstalled", src)
	}
	s.log("JAVA_HOME is " + home)
	s.setVariable("JAVA_HOME", home)
	s.prependPath(filepath.Join(home, "bin"))
	return protocol.Succeeded, nil
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// The public NuGet client release list and the gallery's package content base; tests point
// them elsewhere.
var (
	nugetToolsList = "https://dist.nuget.org/tools.json"
	nugetOrgFlat   = "https://api.nuget.org/v3-flatcontainer/"
)

// testPlatformLocation is the folder of the console test runner inside the package.
var testPlatformLocation = filepath.Join("tools", "net462", "Common7", "IDE", "Extensions", "TestPlatform")

// runInstallTestPlatform puts the test platform package in the tool cache and sets
// TestPlatform.Location to its console runner's folder for TestPlatformRun@1.
func runInstallTestPlatform(ctx context.Context, s *stepRun) (string, error) {
	in := s.inputs
	var version, base, share string
	var o fetchOpts
	switch sel := cmp.Or(in["packageFeedSelector"], "nugetOrg"); {
	case strings.EqualFold(sel, "netShare"):
		if share = in["netShare"]; share == "" {
			return "", errors.New("the input netShare is required when packageFeedSelector = netShare")
		}
		name := strings.ToLower(filepath.Base(share))
		version = strings.TrimSuffix(strings.TrimPrefix(name, "microsoft.testplatform."), ".nupkg")
		if _, _, ok := parseSemver(version); !ok || version == name {
			return "", fmt.Errorf("the package name %s does not read as microsoft.testplatform.<version>.nupkg", filepath.Base(share))
		}
	default:
		base = nugetOrgFlat
		if strings.EqualFold(sel, "customFeed") {
			if p := in["password"]; p != "" {
				s.m.Add(p)
				o.header = http.Header{"Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte(in["username"]+":"+p))}}
			}
			var err error
			if base, err = packageBase(ctx, s, in["customFeed"], o); err != nil {
				return "", err
			}
		}
		if strings.EqualFold(in["versionSelector"], "specificVersion") {
			if version = in["testPlatformVersion"]; version == "" {
				return "", errors.New("the input testPlatformVersion is required when versionSelector = specificVersion")
			}
		} else {
			var list struct {
				Versions []string `json:"versions"`
			}
			if err := getJSON(ctx, s, base+"microsoft.testplatform/index.json", o, &list); err != nil {
				return "", fmt.Errorf("read the test platform versions: %w", err)
			}
			pre := !strings.EqualFold(in["versionSelector"], "latestStable")
			if version = newestMatch("", list.Versions, pre); version == "" {
				return "", errors.New("the feed has no test platform version")
			}
		}
	}
	version = strings.ToLower(version)
	s.log("Test platform " + version)
	arch := toolArch()
	dir := s.cachedTool("TestPlatform", version, arch)
	if dir == "" {
		var err error
		if dir, err = s.cacheTool("TestPlatform", version, arch, func(dir string) error {
			if share != "" {
				return unpack(ctx, s, share, dir)
			}
			url := fmt.Sprintf("%smicrosoft.testplatform/%s/microsoft.testplatform.%s.nupkg", base, version, version)
			return downloadInto(ctx, s, url, ".nupkg", o, dir, nil)
		}); err != nil {
			return "", fmt.Errorf("test platform %s could not be installed: %w", version, err)
		}
	}
	loc := filepath.Join(dir, testPlatformLocation)
	if _, err := os.Stat(filepath.Join(loc, "vstest.console.exe")); err != nil {
		return "", fmt.Errorf("the package holds no console runner in %s", testPlatformLocation)
	}
	s.setVariable("TestPlatform.Location", loc)
	s.log("TestPlatform.Location is " + loc)
	return protocol.Succeeded, nil
}

// packageBase is the package content base address of the NuGet v3 feed whose service index is
// at feed, ending in /.
func packageBase(ctx context.Context, s *stepRun, feed string, o fetchOpts) (string, error) {
	if feed == "" {
		return "", errors.New("the input customFeed is required when packageFeedSelector = customFeed")
	}
	var index struct {
		Resources []struct {
			ID   string `json:"@id"`
			Type string `json:"@type"`
		} `json:"resources"`
	}
	if err := getJSON(ctx, s, feed, o, &index); err != nil {
		return "", fmt.Errorf("read the feed's service index: %w", err)
	}
	for _, r := range index.Resources {
		if strings.HasPrefix(r.Type, "PackageBaseAddress/3.0.0") {
			return strings.TrimSuffix(r.ID, "/") + "/", nil
		}
	}
	return "", fmt.Errorf("%s is not a NuGet v3 service index: it lists no PackageBaseAddress", feed)
}
