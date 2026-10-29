// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// The installers of batch T3-2 (docs/tasks/InstallDocker.md, InstallHelm.md, InstallKubectl.md
// and InstallRuby.md, ADR 0028), over the tool cache of toolcache.go.
func init() {
	taskRunners["InstallDocker@1"] = runInstallDocker
	taskRunners["InstallHelm@1"] = runInstallHelm
	taskRunners["InstallKubectl@1"] = runInstallKubectl
	taskRunners["InstallRuby@1"] = runInstallRuby
}

// The upstream download sites; tests point them elsewhere.
var (
	dockerDownloads  = "https://download.docker.com"
	helmDownloads    = "https://get.helm.sh"
	kubectlDownloads = "https://dl.k8s.io/release"
	rubyIndex        = "https://cache.ruby-lang.org/pub/ruby/index.txt"
)

// releaseChars are the characters a release number may hold; it goes into a URL path and a
// cache folder name.
var releaseChars = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]*$`)

// releaseInput is the release number in input name, without a leading v. latest is the release
// that latest returns.
func releaseInput(s *stepRun, name, def string, latest func() (string, error)) (string, error) {
	v := strings.TrimSpace(inputOr(s, name, def))
	if strings.EqualFold(v, "latest") {
		var err error
		if v, err = latest(); err != nil {
			return "", fmt.Errorf("read the latest release: %w", err)
		}
		s.log("The latest release is " + v)
	}
	v = strings.TrimPrefix(v, "v")
	if _, parts, ok := parseSemver(v); !ok || parts < 3 || !releaseChars.MatchString(v) {
		return "", fmt.Errorf("the input %s is %q, which is not a release number such as 1.2.3", name, v)
	}
	return v, nil
}

// latestLine is the first line of the text document at u: a site's latest release.
func latestLine(ctx context.Context, s *stepRun, u string) func() (string, error) {
	return func() (string, error) {
		text, err := getText(ctx, s, u, fetchOpts{})
		v, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
		return v, err
	}
}

// dockerArchive is a static archive in a folder listing of the docker download site.
var dockerArchive = regexp.MustCompile(`href="docker-([0-9][0-9A-Za-z.+-]*)\.(?:tgz|zip)"`)

// runInstallDocker puts the docker CLI of dockerVersion from the releaseType channel's static
// archives on PATH.
func runInstallDocker(ctx context.Context, s *stepRun) (string, error) {
	channel := strings.ToLower(inputOr(s, "releaseType", "stable"))
	if !slices.Contains([]string{"stable", "edge", "test", "nightly"}, channel) {
		return "", fmt.Errorf("the input releaseType is %q: use stable, edge, test or nightly", channel)
	}
	osDir, ext, exe := "linux", ".tgz", "docker"
	switch runtime.GOOS {
	case "darwin":
		osDir = "mac"
	case "windows":
		if channel == "nightly" {
			return "", errors.New("the nightly channel has no Windows builds")
		}
		osDir, ext, exe = "win", ".zip", "docker.exe"
	}
	arch := toolArch()
	march := map[string]string{"x64": "x86_64", "arm64": "aarch64"}[arch]
	if march == "" {
		return "", fmt.Errorf("there are no docker static builds for %s", arch)
	}
	folder := fmt.Sprintf("%s/%s/static/%s/%s/", dockerDownloads, osDir, channel, march)
	version, err := releaseInput(s, "dockerVersion", "latest", func() (string, error) {
		// The site has no latest-release file; its folder listing names every archive.
		page, err := getText(ctx, s, folder, fetchOpts{})
		if err != nil {
			return "", err
		}
		var all []string
		for _, m := range dockerArchive.FindAllStringSubmatch(page, -1) {
			all = append(all, m[1])
		}
		if v := newestMatch("", all, channel != "stable"); v != "" {
			return v, nil
		}
		return "", fmt.Errorf("%s lists no docker archive", redactURL(folder))
	})
	if err != nil {
		return "", err
	}
	if v, _, _ := parseSemver(version); v.major < 20 || v.major == 20 && v.minor < 10 {
		s.warn(fmt.Sprintf("docker %s is older than 20.10: current docker engines refuse its API version, and it has no docker compose", version))
	}
	dir := s.cachedTool("docker", version, arch)
	if dir == "" {
		url := folder + "docker-" + version + ext
		if dir, err = s.cacheTool("docker", version, arch, func(dir string) error {
			tmp, err := os.MkdirTemp(s.temp, "docker-*")
			if err != nil {
				return err
			}
			defer os.RemoveAll(tmp)
			// The site publishes no checksums; one a mirror publishes beside the archive is checked.
			if err := downloadInto(ctx, s, url, ext, fetchOpts{}, tmp, func(file string) error {
				return verifySHA256(ctx, s, file, url+".sha256", "")
			}); err != nil {
				return err
			}
			// Only the client: the archive also holds the engine and its helpers.
			return os.Rename(filepath.Join(tmp, "docker", exe), filepath.Join(dir, exe))
		}); err != nil {
			return "", fmt.Errorf("docker %s (%s) could not be installed: %w", version, channel, err)
		}
	}
	s.prependPath(dir)
	return protocol.Succeeded, nil
}

// runInstallHelm puts the helm client of helmVersionToInstall on PATH.
func runInstallHelm(ctx context.Context, s *stepRun) (string, error) {
	version, err := releaseInput(s, "helmVersionToInstall", "latest", latestLine(ctx, s, helmDownloads+"/helm-latest-version"))
	if err != nil {
		return "", err
	}
	arch := toolArch()
	dir := s.cachedTool("helm", version, arch)
	if dir == "" {
		ext := ".tar.gz"
		if runtime.GOOS == "windows" {
			ext = ".zip"
		}
		name := fmt.Sprintf("helm-v%s-%s-%s%s", version, runtime.GOOS, runtime.GOARCH, ext)
		url := helmDownloads + "/" + name
		if dir, err = s.cacheTool("helm", version, arch, func(dir string) error {
			if err := downloadInto(ctx, s, url, ext, fetchOpts{}, dir, func(file string) error {
				return verifySHA256(ctx, s, file, url+".sha256sum", name)
			}); err != nil {
				return err
			}
			return flatten(dir) // the archive holds <os>-<arch>/helm
		}); err != nil {
			return "", fmt.Errorf("helm %s could not be installed: %w", version, err)
		}
	}
	s.prependPath(dir)
	return protocol.Succeeded, nil
}

// runInstallKubectl puts the kubectl client of kubectlVersion on PATH.
func runInstallKubectl(ctx context.Context, s *stepRun) (string, error) {
	version, err := releaseInput(s, "kubectlVersion", "latest", latestLine(ctx, s, kubectlDownloads+"/stable.txt"))
	if err != nil {
		return "", err
	}
	arch := toolArch()
	dir := s.cachedTool("kubectl", version, arch)
	if dir == "" {
		exe := "kubectl"
		if runtime.GOOS == "windows" {
			exe = "kubectl.exe"
		}
		url := fmt.Sprintf("%s/v%s/bin/%s/%s/%s", kubectlDownloads, version, runtime.GOOS, runtime.GOARCH, exe)
		if dir, err = s.cacheTool("kubectl", version, arch, func(dir string) error {
			f, err := download(ctx, s, url, filepath.Ext(exe), fetchOpts{})
			if err != nil {
				return err
			}
			defer os.Remove(f)
			if err := verifySHA256(ctx, s, f, url+".sha256", ""); err != nil {
				return err
			}
			if err := os.Chmod(f, 0o755); err != nil {
				return err
			}
			return os.Rename(f, filepath.Join(dir, exe))
		}); err != nil {
			return "", fmt.Errorf("kubectl %s could not be installed: %w", version, err)
		}
	}
	s.prependPath(dir)
	return protocol.Succeeded, nil
}

// rubySource is one source release of the Ruby release index.
type rubySource struct{ url, sha256 string }

// runInstallRuby selects the newest Ruby in versionSpec from the tool cache, building it from
// the source release first when the cache holds none that fits.
//
// shortcut: Ruby is built from source on Linux and only selected from the cache on Windows,
// because the public prebuilt Linux Rubies run only from the folder they were built in; fetch
// prebuilt archives from the server's externals mirror once it exists (TD-175)
func runInstallRuby(ctx context.Context, s *stepRun) (string, error) {
	spec, err := rangeInput("versionSpec", inputOr(s, "versionSpec", ">= 2.4"))
	if err != nil {
		return "", err
	}
	arch := toolArch()
	version := newestMatch(spec, s.cachedVersions("Ruby", arch), false)
	if version == "" {
		if runtime.GOOS == "windows" {
			return "", fmt.Errorf("the tool cache holds no Ruby %s for %s: on Windows the task only selects a Ruby already in %s",
				spec, arch, filepath.Join(s.toolsDir(), "Ruby"))
		}
		if version, err = buildRuby(ctx, s, spec, arch); err != nil {
			return "", err
		}
	}
	dir := s.cachedTool("Ruby", version, arch)
	s.log(fmt.Sprintf("Ruby %s is in %s", version, dir))
	s.setOutput("rubyLocation", dir)
	if boolInput(s, "addToPath", true) {
		s.prependPath(filepath.Join(dir, "bin"))
	}
	return protocol.Succeeded, nil
}

// buildRuby builds the newest source release in spec into the tool cache and returns its
// version.
func buildRuby(ctx context.Context, s *stepRun, spec, arch string) (string, error) {
	text, err := getText(ctx, s, rubyIndex, fetchOpts{})
	if err != nil {
		return "", fmt.Errorf("read the Ruby release index: %w", err)
	}
	// Tab-separated: name, url, sha1, sha256, sha512.
	srcs := map[string]rubySource{}
	var all []string
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		v, ok := strings.CutPrefix(f[0], "ruby-")
		if !ok || len(f) < 4 || !strings.HasSuffix(f[1], ".tar.gz") || !releaseChars.MatchString(v) {
			continue
		}
		srcs[v] = rubySource{f[1], f[3]}
		all = append(all, v)
	}
	version := newestMatch(spec, all, false)
	if version == "" {
		return "", fmt.Errorf("no Ruby release fits %q", spec)
	}
	src := srcs[version]
	s.log(fmt.Sprintf("Ruby %s fits %q and is not in the tool cache: building it from source, which takes several minutes", version, spec))
	_, err = s.cacheTool("Ruby", version, arch, func(dir string) error {
		tmp, err := os.MkdirTemp(s.temp, "ruby-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		if err := downloadInto(ctx, s, src.url, ".tar.gz", fetchOpts{}, tmp, func(file string) error {
			if err := checkHash(file, sha256.New(), src.sha256); err != nil {
				return err
			}
			s.log("The download matches its published sha256")
			return nil
		}); err != nil {
			return err
		}
		s.group("Build Ruby " + version)
		defer s.endgroup()
		for _, argv := range [][]string{
			{"sh", "configure", "--prefix=" + dir, "--disable-install-doc"},
			{"make", "-j" + strconv.Itoa(runtime.NumCPU())},
			{"make", "install"},
		} {
			s.command(argv)
			r, err := s.exec(argv, homeFolder(tmp), s.env)
			switch {
			case err != nil:
				return err
			case r.err != nil:
				return r.err
			case r.signal != "" || r.exitCode != 0:
				return fmt.Errorf("%s failed (exit code %d): building Ruby needs a C compiler, make, and the OpenSSL, libyaml, zlib and libffi development files",
					strings.Join(argv[:2], " "), r.exitCode)
			}
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("Ruby %s could not be installed: %w", version, err)
	}
	return version, nil
}
