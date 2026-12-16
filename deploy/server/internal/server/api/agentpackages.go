// SPDX-License-Identifier: Apache-2.0

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"minzo.dev/minzo/internal/server/store"
)

// AgentFiles maps each unversioned name served under /download/ to its file in the agents folder
// (ADR 0041). Each of these names resolves to the newest uploaded version of that file, and to
// the copy in the agents folder only while nothing is uploaded under it (ADR 0058).
// minzo-client and minzo-client.exe are the addresses the dashboard, the install scripts and the docs
// use. The names that carry the platform stay: an installed agent takes an update only from a name
// that starts with minzo-client-, and older copies of the scripts ask for them. No alias is served for any name
// used before these, so an agent installed under an older build cannot self-update and has to be
// reinstalled. Nothing else in that folder is reachable.
var AgentFiles = map[string]string{
	"minzo-client": "minzo-client-linux-amd64", "minzo-client.exe": "minzo-client-windows-amd64.exe",
	"minzo-client-linux-amd64": "minzo-client-linux-amd64", "minzo-client-windows-amd64.exe": "minzo-client-windows-amd64.exe",
	"minzo-client-linux-amd64.tar.gz": "minzo-client-linux-amd64.tar.gz",
	"install-agent.sh":                "install-agent.sh", "install-agent.ps1": "install-agent.ps1",
}

// agentPackage is one downloadable file the downloads page lists. versioned files carry the agent
// version: a binary's own, and the Linux package's (it holds the Linux binary).
type agentPackage struct{ name, os, arch, versionFrom string }

var agentPackages = []agentPackage{
	{"minzo-client-linux-amd64", "linux", "amd64", "minzo-client-linux-amd64"},
	{"minzo-client-linux-amd64.tar.gz", "linux", "amd64", "minzo-client-linux-amd64"},
	{"install-agent.sh", "linux", "", ""},
	{"minzo-client-windows-amd64.exe", "windows", "amd64", "minzo-client-windows-amd64.exe"},
	{"install-agent.ps1", "windows", "", ""},
}

type packageJSON struct {
	Name    string `json:"name"`
	OS      string `json:"os"`
	Arch    string `json:"arch,omitempty"`
	Version string `json:"version,omitempty"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
}

// hashCache keeps each file's SHA-256 until its size or modification time changes, so the page
// does not rehash the binaries on every request.
type hashCache struct {
	mu sync.Mutex
	m  map[string]hashEntry
}

type hashEntry struct {
	size int64
	mod  time.Time
	sum  string
}

func (h *hashCache) sum(path string, size int64, mod time.Time) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e, ok := h.m[path]; ok && e.size == size && e.mod.Equal(mod) {
		return e.sum, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	d := sha256.New()
	if _, err := io.Copy(d, f); err != nil {
		return "", err
	}
	if h.m == nil {
		h.m = map[string]hashEntry{}
	}
	e := hashEntry{size, mod, hex.EncodeToString(d.Sum(nil))}
	h.m[path] = e
	return e.sum, nil
}

// agentPackageList lists the files the downloads page offers, with the details it shows.
// serverUrl is MZ_PUBLIC_URL, empty when unset (the page then uses its own origin).
//
// Each name is resolved the same way /download/<name> resolves it: the newest upload, and the copy
// in MZ_AGENT_DIR only when nothing is uploaded under that name. Reading the disk here while the
// download served an upload would show a size and a checksum belonging to a file nobody can get.
func (s *Server) agentPackageList(c *call) error {
	items := []packageJSON{}
	for _, p := range agentPackages {
		if f, err := s.agentFile(c.ctx(), p.name, ""); err == nil {
			items = append(items, packageJSON{p.name, p.os, p.arch, f.Version, f.Size, f.SHA256})
			continue
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		path := filepath.Join(s.opts.AgentDir, p.name)
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		sum, err := s.hashes.sum(path, st.Size(), st.ModTime())
		if err != nil {
			continue
		}
		v := ""
		if p.versionFrom != "" {
			// build-agents.sh writes <binary>.version; without it the binary is the server's own build.
			v = s.opts.AgentVersion
			if vb, err := os.ReadFile(filepath.Join(s.opts.AgentDir, p.versionFrom+".version")); err == nil {
				v = strings.TrimSpace(string(vb))
			}
		}
		items = append(items, packageJSON{p.name, p.os, p.arch, v, st.Size(), sum})
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"serverUrl": s.opts.PublicURL, "items": items})
	return nil
}
