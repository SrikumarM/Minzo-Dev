// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// ImageSign@1 (docs/tasks/ImageSign.md, ADR 0028) installs the Notary Project CLI, notation, and
// verifies image signatures with it.
func init() {
	taskRunners["ImageSign@1"] = runImageSign
}

// The notation release list and download base; tests point them elsewhere.
var (
	notationReleases  = "https://api.github.com/repos/notaryproject/notation/releases?per_page=100"
	notationDownloads = "https://github.com/notaryproject/notation/releases/download"
)

func runImageSign(ctx context.Context, s *stepRun) (string, error) {
	cmd := pick(inputOr(s, "command", "install"), "install", "sign", "verify")
	if err := notationOSError(runtime.GOOS); err != nil && (cmd == "install" || cmd == "verify") {
		return "", err
	}
	switch cmd {
	case "install":
		return installNotation(ctx, s)
	case "verify":
		return verifyImages(s)
	case "sign":
		// shortcut: sign is refused, here and at compile time, because its only plugin reads the
		// key from a cloud connection's key vault; add it with the cloud connection kind (TD-200)
		return "", errors.New("command sign is not supported: its only plugin, cloudKeyVault, needs a cloud connection, and cloud connections are not built yet")
	default:
		return "", fmt.Errorf("the input command is %q: use install or verify", cmd)
	}
}

// notationOSError refuses an OS the task does not support: on macOS notation ignores
// XDG_CONFIG_HOME, so verify could not give it a configuration of the step's own.
func notationOSError(goos string) error {
	if goos == "darwin" {
		return errors.New("ImageSign@1 runs on Linux and Windows agents only: on macOS notation ignores XDG_CONFIG_HOME, so the step cannot give it its own trust policy and store")
	}
	return nil
}

// installNotation puts notation of version, or the custom build at url, in the tool cache and on
// PATH.
func installNotation(ctx context.Context, s *stepRun) (string, error) {
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	var version, url string
	var verify func(file string) error
	if boolInput(s, "isCustomVersion", false) {
		url = strings.TrimSpace(s.inputs["url"])
		if !strings.HasPrefix(strings.ToLower(url), "https://") {
			return "", errors.New("the input url must be the https URL of a notation release archive")
		}
		sum := strings.ToLower(strings.TrimSpace(s.inputs["checksum"]))
		if b, err := hex.DecodeString(sum); err != nil || len(b) != sha256.Size {
			return "", errors.New("the input checksum must be the SHA-256 of the archive at url, as 64 hex digits")
		}
		ext = ".tar.gz"
		if strings.HasSuffix(strings.ToLower(redactURL(url)), ".zip") {
			ext = ".zip"
		}
		// The cache folder is named by the checksum, so a different build never reuses it.
		version = "custom-" + sum
		verify = func(file string) error {
			if err := checkHash(file, sha256.New(), sum); err != nil {
				return err
			}
			s.log("The download matches the input checksum")
			return nil
		}
	} else {
		var err error
		if version, err = notationVersion(ctx, s, inputOr(s, "version", "1.3.2")); err != nil {
			return "", err
		}
		name := fmt.Sprintf("notation_%s_%s_%s%s", version, runtime.GOOS, runtime.GOARCH, ext)
		url = fmt.Sprintf("%s/v%s/%s", notationDownloads, version, name)
		sums := fmt.Sprintf("%s/v%s/notation_%s_checksums.txt", notationDownloads, version, version)
		verify = func(file string) error { return verifySHA256(ctx, s, file, sums, name) }
	}
	arch := toolArch()
	dir := s.cachedTool("notation", version, arch)
	if dir == "" {
		var err error
		if dir, err = s.cacheTool("notation", version, arch, func(dir string) error {
			return downloadInto(ctx, s, url, ext, fetchOpts{}, dir, verify)
		}); err != nil {
			return "", fmt.Errorf("notation %s could not be installed: %w", version, err)
		}
	}
	// A release archive holds notation at its root; a custom one may hold it in a top folder.
	s.prependPath(homeFolder(dir))
	return protocol.Succeeded, nil
}

// notationVersion is the release spec names: spec itself when it is a full release number, else
// the newest cached release that fits, else the newest release that fits, such as 1.3.2 for 1.3
// or 1.
func notationVersion(ctx context.Context, s *stepRun, spec string) (string, error) {
	spec = strings.TrimPrefix(strings.TrimSpace(spec), "v")
	_, parts, ok := parseSemver(spec)
	if !ok || !releaseChars.MatchString(spec) {
		return "", fmt.Errorf("the input version is %q, which is not a release number such as 1.3.2, 1.3 or 1", spec)
	}
	if parts == 3 {
		return spec, nil
	}
	if v := newestMatch(spec, s.cachedVersions("notation", toolArch()), false); v != "" {
		s.log(fmt.Sprintf("notation %s in the tool cache fits %q", v, spec))
		return v, nil
	}
	var rels []struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := getJSON(ctx, s, notationReleases, fetchOpts{}, &rels); err != nil {
		return "", fmt.Errorf("read the notation releases: %w", err)
	}
	var all []string
	for _, r := range rels {
		if v := strings.TrimPrefix(r.Tag, "v"); !r.Draft && !r.Prerelease && releaseChars.MatchString(v) {
			all = append(all, v)
		}
	}
	v := newestMatch(spec, all, false)
	if v == "" {
		return "", fmt.Errorf("no notation release fits %q", spec)
	}
	s.log(fmt.Sprintf("notation %s fits %q", v, spec))
	return v, nil
}

// verifyImages runs notation verify for each of artifactRefs with a notation configuration of the
// step's own, which holds trustPolicy and trustStore. Registry credentials come from the docker
// config in DOCKER_CONFIG, which ContainerImage@1 login sets for the rest of the job, or the
// agent user's own.
func verifyImages(s *stepRun) (string, error) {
	var refs []string
	for r := range strings.SplitSeq(s.inputs["artifactRefs"], ",") {
		if r = strings.TrimSpace(r); r != "" {
			if strings.HasPrefix(r, "-") {
				return "", fmt.Errorf("artifactRefs holds %q, which is not an image reference", r)
			}
			refs = append(refs, r)
		}
	}
	if len(refs) == 0 {
		// shortcut: the image of an earlier push is not used, because the agent does not record
		// pushes; record ImageBuild@1 and ContainerImage@1 push digests when pipelines need it (TD-201)
		return "", errors.New("artifactRefs is required: the agent does not track image pushes")
	}
	policy, err := inputPath(s, "trustPolicy")
	if err != nil {
		return "", err
	}
	store, err := inputPath(s, "trustStore")
	if err != nil {
		return "", err
	}
	if !isDir(filepath.Join(store, "x509")) {
		return "", fmt.Errorf("the trust store %s holds no x509 folder: lay it out as x509/<ca, signingAuthority or tsa>/<name>/<certificate files>", store)
	}
	b, err := os.ReadFile(policy)
	if err != nil {
		return "", fmt.Errorf("the trust policy cannot be read: %w", err)
	}
	if !json.Valid(b) {
		return "", fmt.Errorf("the trust policy %s is not JSON", policy)
	}
	exe, err := stepLookPath(s, "notation")
	if err != nil {
		return "", fmt.Errorf("%w: run ImageSign@1 with command: install earlier in the job", err)
	}
	// notation reads its configuration from <user config folder>/notation, which Go takes from
	// XDG_CONFIG_HOME on Linux and APPDATA on Windows.
	home, err := os.MkdirTemp(s.temp, "notation-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(home)
	cfg := filepath.Join(home, "notation")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		return "", err
	}
	// notation 1.3.2 reads trustpolicy.json and not trustpolicy.oci.json alone; both are written.
	for _, name := range []string{"trustpolicy.oci.json", "trustpolicy.json"} {
		if err := os.WriteFile(filepath.Join(cfg, name), b, 0o600); err != nil {
			return "", err
		}
	}
	if err := os.CopyFS(filepath.Join(cfg, "truststore"), os.DirFS(store)); err != nil {
		return "", fmt.Errorf("copy the trust store: %w", err)
	}
	homeVar := "XDG_CONFIG_HOME"
	if runtime.GOOS == "windows" {
		homeVar = "APPDATA"
	}
	env := append(slices.Clip(s.env), homeVar+"="+home)
	var flags []string
	if boolInput(s, "allowReferrersAPI", false) {
		// Experimental before notation 1.2; from 1.2 the Referrers API is always tried first.
		env = append(env, "NOTATION_EXPERIMENTAL=1")
		flags = append(flags, "--allow-referrers-api")
	}
	result := protocol.Succeeded
	for _, ref := range refs {
		r, err := runCLI(s, append(append([]string{exe, "verify"}, flags...), ref), s.sources, env)
		if err != nil {
			return "", err
		}
		if r != protocol.Succeeded {
			result = r
		}
	}
	return result, nil
}
