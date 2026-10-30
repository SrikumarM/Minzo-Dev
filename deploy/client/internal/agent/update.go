// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

type updateState struct {
	Exe, New, Old string
	Version       string
	Status        string
	Error         string
}

// StageUpdate downloads and verifies u, then starts a detached copy of the current agent to swap
// the executable after this process exits. The service manager performs the final restart.
func StageUpdate(ctx context.Context, c *Client, work string, u protocol.AgentUpdate) error {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return err
	}
	newFile := exe + ".new"
	f, err := os.OpenFile(newFile, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return fmt.Errorf("the agent cannot update %s; reinstall it in a folder writable by its service account: %w", exe, err)
	}
	h := sha256.New()
	err = c.DownloadUpdate(ctx, u.URL, io.MultiWriter(f, h))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(newFile)
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != u.SHA256 {
		os.Remove(newFile)
		return fmt.Errorf("download checksum is %s, want %s", got, u.SHA256)
	}
	if err := os.Chmod(newFile, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(work, "_update"), 0o750); err != nil {
		return err
	}
	helper := filepath.Join(work, "_update", "Agenthall-updater")
	if runtime.GOOS == "windows" {
		helper += ".exe"
	}
	if err := copyFile(exe, helper, 0o700); err != nil {
		return err
	}
	stateFile := filepath.Join(work, "_update", "state.json")
	state := updateState{Exe: exe, New: newFile, Old: exe + ".old", Version: u.Version, Status: "updating"}
	b, _ := json.Marshal(state)
	if err := os.WriteFile(stateFile, b, 0o600); err != nil {
		return err
	}
	cmd := exec.Command(helper, "apply-update", stateFile)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

// ApplyUpdate is the private helper command. It validates that the replacement can start before
// leaving it for the service manager; otherwise it restores the previous executable.
func ApplyUpdate(stateFile string) error {
	time.Sleep(2 * time.Second)
	var s updateState
	b, err := os.ReadFile(stateFile)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	os.Remove(s.Old)
	if err := os.Rename(s.Exe, s.Old); err != nil {
		return finishUpdate(stateFile, s, err)
	}
	if err := os.Rename(s.New, s.Exe); err != nil {
		_ = os.Rename(s.Old, s.Exe)
		return finishUpdate(stateFile, s, err)
	}
	check := exec.Command(s.Exe, "version")
	out, err := check.Output()
	want := "Agenthall " + s.Version
	if err != nil || strings.TrimSpace(string(out)) != want {
		failed := s.Exe + ".failed"
		_ = os.Rename(s.Exe, failed)
		_ = os.Rename(s.Old, s.Exe)
		if err != nil {
			return finishUpdate(stateFile, s, fmt.Errorf("new binary did not start: %w", err))
		}
		return finishUpdate(stateFile, s, fmt.Errorf("new binary reports %q, want %q", strings.TrimSpace(string(out)), want))
	}
	s.Status, s.Error = "done", ""
	return writeUpdateState(stateFile, s)
}

func finishUpdate(file string, s updateState, err error) error {
	s.Status, s.Error = "failed", err.Error()
	_ = writeUpdateState(file, s)
	return err
}

func writeUpdateState(file string, s updateState) error {
	b, _ := json.Marshal(s)
	return os.WriteFile(file, b, 0o600)
}

// UpdateResult returns a completed helper result for the next heartbeat.
func UpdateResult(work string) (version, status, message string) {
	b, err := os.ReadFile(filepath.Join(work, "_update", "state.json"))
	if err != nil {
		return "", "", ""
	}
	var s updateState
	if json.Unmarshal(b, &s) != nil || (s.Status != "done" && s.Status != "failed") {
		return "", "", ""
	}
	return s.Version, s.Status, s.Error
}
