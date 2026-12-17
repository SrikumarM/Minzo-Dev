// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"minzo.dev/minzo/internal/protocol"
)

// ReleaseAssetDownload@1 (docs/tasks/ReleaseAssetDownload.md, batch T3-4) downloads release assets
// through the host API of a git connection.
func init() {
	taskRunners["ReleaseAssetDownload@1"] = runReleaseAssetDownload
}

// releasePages caps the pages read to find a release by name.
// shortcut: a release past the newest 1000 is not found by name, page further when a repository has more (TD-189)
const releasePages = 10

// runReleaseAssetDownload downloads the assets of one release of userRepository whose names
// itemPattern keeps into downloadPath.
func runReleaseAssetDownload(ctx context.Context, s *stepRun) (string, error) {
	h, err := newReleaseHost(s, "connection", s.inputs["userRepository"])
	if err != nil {
		return "", err
	}
	typ := pick(inputOr(s, "defaultVersionType", "latest"), "latest", "specificVersion", "specificTag")
	version := strings.TrimSpace(s.inputs["version"])
	if typ != "latest" && version == "" {
		return "", fmt.Errorf("defaultVersionType %s needs version", typ)
	}
	dest := s.underWorkDir(inputOr(s, "downloadPath", "$(System.ArtifactsDirectory)"))
	rel, err := findRelease(ctx, h, typ, version)
	if err != nil {
		return "", h.denied(err, "its release", "read the releases of")
	}
	s.stat("Release", fmt.Sprintf("%s (tag %s)", rel.Name, rel.Tag))
	all, err := rel.files(h.kind)
	if err != nil {
		return "", err
	}
	keep := newItemPattern(s.inputs["itemPattern"]).keep
	var assets []releaseAsset
	for _, a := range all {
		if !keep(a.Name) {
			continue
		}
		if a.Name == "." || !filepath.IsLocal(a.Name) || strings.ContainsAny(a.Name, `/\`) {
			return "", fmt.Errorf("the release asset name '%s' is not a plain file name, so nothing was downloaded", a.Name)
		}
		assets = append(assets, a)
	}
	if len(assets) == 0 {
		s.warn(fmt.Sprintf("itemPattern kept none of the %d assets of the release, so nothing was downloaded", len(all)))
		return protocol.Succeeded, nil
	}
	if err := os.MkdirAll(dest, 0o777); err != nil {
		return "", err
	}
	for _, a := range assets {
		n, err := h.download(ctx, a, filepath.Join(dest, a.Name))
		if err != nil {
			return "", fmt.Errorf("download the asset %s: %w", a.Name, err)
		}
		s.log(fmt.Sprintf("Downloaded %s (%s) to %s", a.Name, sizeText(n), dest))
	}
	s.stat("Assets downloaded", strconv.Itoa(len(assets)))
	return protocol.Succeeded, nil
}

// findRelease returns the release that typ and version pick: latest is the newest release that
// is neither a draft nor a prerelease, specificTag the release of tag version, and
// specificVersion the release whose id (github, all digits) or name is version.
func findRelease(ctx context.Context, h *gitHost, typ, version string) (*release, error) {
	root := h.root() + "/releases"
	var rel release
	switch {
	case typ == "latest" && h.kind == "gitlab":
		return &rel, h.call(ctx, http.MethodGet, root+"/permalink/latest", nil, &rel)
	case typ == "latest":
		return &rel, h.call(ctx, http.MethodGet, root+"/latest", nil, &rel)
	case typ == "specificTag" && h.kind == "gitlab":
		return &rel, h.call(ctx, http.MethodGet, root+"/"+url.PathEscape(version), nil, &rel)
	case typ == "specificTag":
		return &rel, h.call(ctx, http.MethodGet, root+"/tags/"+url.PathEscape(version), nil, &rel)
	}
	if _, err := strconv.ParseUint(version, 10, 64); err == nil && h.kind == "github" {
		return &rel, h.call(ctx, http.MethodGet, root+"/"+version, nil, &rel)
	}
	var found *release
	n := 0
	err := getPages(ctx, h, root, func(r release) bool {
		if r.Name == version {
			found = &r
		}
		n++
		return found == nil && n < releasePages*100
	})
	if err == nil && found == nil {
		err = fmt.Errorf("the repository %s has no release named '%s' among its newest %d", h.repo, version, releasePages*100)
	}
	return found, err
}

// download writes asset a to file through a temporary file in its folder, renamed when complete,
// and returns its size. github answers the asset's API URL with the file when asked for
// application/octet-stream. A link the connection's credentials may not go to is fetched
// without them, and only over https.
func (h *gitHost) download(ctx context.Context, a releaseAsset, file string) (int64, error) {
	u, err := url.Parse(a.URL)
	if err != nil {
		return 0, fmt.Errorf("the asset link does not parse: %w", err)
	}
	if !h.trusted(u) && u.Scheme != "https" {
		return 0, fmt.Errorf("it links to %s over %s: a link outside the repository is fetched only over https", u.Host, u.Scheme)
	}
	var header map[string]string
	if h.kind == "github" {
		header = map[string]string{"Accept": "application/octet-stream"}
	}
	resp, err := h.send(ctx, http.MethodGet, a.URL, nil, header)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	// A gitlab link the token does not go to may answer with the sign-in page instead of the file.
	got := resp.Request.URL
	if strings.HasSuffix(got.Path, "/users/sign_in") {
		return 0, errors.New("the host answered with its sign-in page: the connection cannot read this asset")
	}
	if !strings.EqualFold(got.Host, u.Host) {
		h.s.log(fmt.Sprintf("The asset %s came from %s://%s", a.Name, got.Scheme, got.Host))
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+"-*.part")
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(tmp, resp.Body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o644) // a temp file is 0600
	}
	if err == nil {
		err = os.Rename(tmp.Name(), file)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return 0, err
	}
	return n, nil
}
