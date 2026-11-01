// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// StageUpdate downloads u beside the running executable, verifies its SHA-256 and that it starts
// as u.Version, then swaps it in (ADR 0034). The caller exits so the service manager restarts the
// new binary. The swap is done here, not by a detached helper, because systemd and launchd kill
// the helper with the rest of the service's process group when the agent exits. Any failure
// leaves the old executable in place.
func StageUpdate(ctx context.Context, c *Client, u protocol.AgentUpdate) error {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return err
	}
	newFile, old := exe+".new", exe+".old"
	f, err := os.OpenFile(newFile, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return fmt.Errorf("the agent cannot update %s; reinstall it in a folder writable by its service account: %w", exe, err)
	}
	h := sha256.New()
	err = c.DownloadUpdate(ctx, u.URL, io.MultiWriter(f, h))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		if got := hex.EncodeToString(h.Sum(nil)); got != strings.ToLower(u.SHA256) {
			err = fmt.Errorf("download checksum is %s, want %s", got, u.SHA256)
		}
	}
	if err == nil {
		err = os.Chmod(newFile, 0o755)
	}
	if err == nil {
		err = startsAs(ctx, newFile, u.Version)
	}
	if err != nil {
		os.Remove(newFile)
		return err
	}
	// Linux and macOS replace a running executable in place; Windows allows renaming it but not
	// deleting it, so the old file is moved aside and removed on the next start.
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		os.Remove(newFile)
		return err
	}
	if err := os.Rename(newFile, exe); err != nil {
		_ = os.Rename(old, exe)
		os.Remove(newFile)
		return err
	}
	return nil
}

// startsAs runs file's version command and checks that it reports version.
func startsAs(ctx context.Context, file, version string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, file, "version").Output()
	if err != nil {
		return fmt.Errorf("the downloaded binary did not start: %w", err)
	}
	if want := "agenthall-client " + version; strings.TrimSpace(string(out)) != want {
		return fmt.Errorf("the downloaded binary reports %q, want %q", strings.TrimSpace(string(out)), want)
	}
	return nil
}
