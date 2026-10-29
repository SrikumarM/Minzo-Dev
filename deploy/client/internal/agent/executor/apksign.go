// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// ApkSign@1 (docs/tasks/ApkSign.md, ADR 0028).
func init() {
	taskRunners["ApkSign@1"] = runApkSign
}

// runApkSign aligns each APK that apkFiles matches with zipalign, then signs it with apksigner
// sign. The passwords reach apksigner through environment variables it reads with env:, never
// on its command line, and the keystore is deleted when the step ends.
func runApkSign(ctx context.Context, s *stepRun) (string, error) {
	apks, err := globFind(s.sources, inputOr(s, "apkFiles", "**/*.apk"), false, false)
	if err != nil {
		return "", err
	}
	if len(apks) == 0 {
		return "", errors.New("no file matches the input apkFiles")
	}
	align, sign := boolInput(s, "zipalign", true), boolInput(s, "apksign", true)
	var zipalign, apksigner string
	var alignArgv []string
	if align {
		var release string
		if zipalign, release, err = androidTool(s, "zipalign", "zipalignFile", "zipalignVersion"); err != nil {
			return "", err
		}
		alignArgv = append([]string{zipalign}, pageAlign(release)...)
		alignArgv = append(alignArgv, "-f", "4")
	}
	var signArgv []string
	env := s.env
	if sign {
		if apksigner, _, err = androidTool(s, "apksigner", "apksignerFile", "apksignerVersion"); err != nil {
			return "", err
		}
		ref := s.inputs["apksignerKeystoreFile"]
		if ref == "" {
			return "", errors.New("the input apksignerKeystoreFile is required when apksign = true")
		}
		extra, err := splitArgs(inputOr(s, "apksignerArguments", "--verbose"))
		if err != nil {
			return "", err
		}
		ksPass, keyPass := s.inputs["apksignerKeystorePassword"], s.inputs["apksignerKeyPassword"]
		s.m.Add(ksPass)
		s.m.Add(keyPass)
		sf, err := fetchSecureFile(ctx, s, ref)
		if err != nil {
			return "", err
		}
		// A name of its own, so deleting it spares the file a SecureFileDownload@1 step wrote.
		ks, err := writeTemp(s.temp, "keystore-*", sf.Content)
		if err != nil {
			return "", fmt.Errorf("write the keystore of secure file '%s': %w", ref, err)
		}
		defer os.Remove(ks)
		s.log("Downloaded secure file " + sf.Name + " to " + ks)
		signArgv = []string{apksigner, "sign", "--ks", ks, "--ks-pass", "env:APKSIGN_KS_PASS"}
		env = append(slices.Clip(s.env), "APKSIGN_KS_PASS="+ksPass)
		if a := s.inputs["apksignerKeystoreAlias"]; a != "" {
			signArgv = append(signArgv, "--ks-key-alias", a)
		}
		if keyPass != "" {
			signArgv = append(signArgv, "--key-pass", "env:APKSIGN_KEY_PASS")
			env = append(env, "APKSIGN_KEY_PASS="+keyPass)
		}
		signArgv = append(signArgv, extra...)
	}
	for _, apk := range apks {
		if align {
			// zipalign cannot write over its input, so it writes next to it and the result replaces it.
			tmp := apk + ".aligned"
			res, err := runCLI(s, append(slices.Clip(alignArgv), apk, tmp), s.workDir, s.env)
			if err == nil && res == protocol.Succeeded {
				err = os.Rename(tmp, apk)
			}
			if err != nil || res != protocol.Succeeded {
				os.Remove(tmp)
				return res, err
			}
		}
		if sign {
			if res, err := runCLI(s, append(slices.Clip(signArgv), apk), s.workDir, env); err != nil || res != protocol.Succeeded {
				return res, err
			}
		}
	}
	return protocol.Succeeded, nil
}

// pageAlign is zipalign's flag that aligns uncompressed native libraries to memory pages: 16 KB
// pages with -P 16 from build-tools 35, else -p (4 KB), which every release takes. release is the
// build-tools release the tool came from, empty when unknown.
func pageAlign(release string) []string {
	major, _, _ := strings.Cut(release, ".")
	if n, err := strconv.Atoi(major); err == nil && n >= 35 {
		return []string{"-P", "16"}
	}
	return []string{"-p"}
}

// androidTool finds the Android build tool name and the build-tools release it came from: the
// file the input fileInput names, else the build-tools folder of the SDK in ANDROID_HOME or
// ANDROID_SDK_ROOT of the version input versionInput names, latest being the newest release
// there, else name on the step's PATH. The release is empty for a file input or the PATH.
func androidTool(s *stepRun, name, fileInput, versionInput string) (string, string, error) {
	if f := s.inputs[fileInput]; f != "" {
		return s.underWorkDir(f), "", nil
	}
	sdk := envValue(s.env, "ANDROID_HOME")
	if sdk == "" {
		sdk = envValue(s.env, "ANDROID_SDK_ROOT")
	}
	if sdk == "" {
		p, err := stepLookPath(s, name)
		return p, "", err
	}
	tools := filepath.Join(sdk, "build-tools")
	version := inputOr(s, versionInput, "latest")
	if version == "latest" {
		entries, err := os.ReadDir(tools)
		if err != nil {
			return "", "", fmt.Errorf("read the Android SDK build tools: %w", err)
		}
		var names []string
		for _, e := range entries {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		if version = newestMatch("", names, false); version == "" {
			return "", "", fmt.Errorf("%s holds no build-tools release", tools)
		}
	}
	// LookPath adds PATHEXT on Windows, where apksigner is a .bat and zipalign an .exe.
	p, err := exec.LookPath(filepath.Join(tools, version, name))
	if err != nil {
		return "", "", fmt.Errorf("%s of build-tools %s is not in %s", name, version, tools)
	}
	return p, version, nil
}
