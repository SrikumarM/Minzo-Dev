// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/batikair/pipelines/internal/protocol"
)

// runSecureFileDownload writes the secure file its secureFile input names to the job's temp
// folder, readable by the agent's user only, and sets the output secureFilePath (R17). The temp
// folder is emptied when the job ends, whatever its result.
// shortcut: secureFile must be a literal or compile-time value, because the server compares the
// stored input, and retryCount and socketTimeout are ignored, because the shared retry covers a
// lost connection; expand the input on the server and honour both when a pipeline needs them
// (TD-67).
func runSecureFileDownload(ctx context.Context, s *stepRun) (string, error) {
	path, err := downloadSecureFile(ctx, s, s.inputs["secureFile"])
	if err != nil {
		return "", err
	}
	s.setOutput("secureFilePath", path)
	return protocol.Succeeded, nil
}

// downloadSecureFile writes the secure file ref names to the job's temp folder, readable by the
// agent's user only, and returns its path.
func downloadSecureFile(ctx context.Context, s *stepRun, ref string) (string, error) {
	f, err := fetchSecureFile(ctx, s, ref)
	if err != nil {
		return "", err
	}
	path := filepath.Join(s.temp, f.Name)
	if err := os.WriteFile(path, f.Content, 0o600); err != nil {
		return "", err
	}
	s.log("Downloaded secure file " + f.Name + " to " + path)
	return path, nil
}

// fetchSecureFile asks the server for the secure file ref names. The server gives a job only a
// file that a step of its stored message names in its secure-file input (SecureFileDownload@1,
// SshKeySetup@1, ApkSign@1, InstallSigningCertificate@1, InstallProvisioningProfile@1).
func fetchSecureFile(ctx context.Context, s *stepRun, ref string) (protocol.SecureFileResponse, error) {
	var f protocol.SecureFileResponse
	if err := s.try(ctx, "Downloading the secure file", func(ctx context.Context) (err error) {
		f, err = s.j.cfg.Client.SecureFile(ctx, s.j.msg.DispatchID, s.jobToken, ref)
		return err
	}); err != nil {
		return f, fmt.Errorf("download secure file '%s': %w", ref, err)
	}
	// The server keeps names to one folder level at upload; check again before writing.
	if err := protocol.ArtifactNameError(f.Name); err != nil {
		return f, fmt.Errorf("secure file '%s': %w", ref, err)
	}
	return f, nil
}
