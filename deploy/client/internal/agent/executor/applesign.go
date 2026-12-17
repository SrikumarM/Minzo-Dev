// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"minzo.dev/minzo/internal/protocol"
)

// InstallSigningCertificate@1 and InstallProvisioningProfile@1 (docs/tasks/), built in batch
// macOS and not yet run on a real Mac: the tests run them against fake security and openssl
// programs.
func init() {
	taskRunners["InstallSigningCertificate@1"] = runInstallSigningCertificate
	taskRunners["InstallProvisioningProfile@1"] = runInstallProvisioningProfile
}

// appleOS is the agent's OS; a variable so tests run the macOS path with fake tools.
var appleOS = runtime.GOOS

// appleOnly refuses an agent that is not macOS.
func appleOnly(task string) error {
	if appleOS != "darwin" {
		return fmt.Errorf("%s runs on macOS agents only; this agent runs %s", task, appleOS)
	}
	return nil
}

// appleOpenSSL is the openssl of macOS, LibreSSL, which reads the RC2 and 3DES .p12 files that
// Keychain Access exports; a variable so tests use a fake.
var appleOpenSSL = "/usr/bin/openssl"

// appleOutput runs argv with env, logged as a command line, and returns its standard output; a
// failure returns an error with its standard error. A program named by an absolute path runs as
// it is, any other is looked up on the step's PATH.
func appleOutput(ctx context.Context, s *stepRun, env []string, argv ...string) (string, error) {
	p := argv[0]
	if !filepath.IsAbs(p) {
		var err error
		if p, err = stepLookPath(s, p); err != nil {
			return "", err
		}
	}
	s.command(argv)
	cmd := exec.CommandContext(ctx, p, argv[1:]...)
	cmd.Env, cmd.Dir = env, s.workDir
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s %s: %v: %s", argv[0], argv[1], err, strings.TrimSpace(stderr.String()))
	}
	return out.String(), nil
}

// atJobEndRun has the job run argv when it ends.
func (s *stepRun) atJobEndRun(argv ...string) {
	s.atJobEnd(func() error {
		if b, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil {
			return fmt.Errorf("%s %s at the end of the job: %v: %s", filepath.Base(argv[0]), argv[1], err, bytes.TrimSpace(b))
		}
		return nil
	})
}

// runInstallSigningCertificate imports the .p12 of certSecureFile into a keychain: a new one in
// Agent.TempDirectory that is deleted when the job ends, the default one or a custom one. It sets
// the outputs signingIdentity and keychainPath.
// shortcut: security takes the keychain and certificate passwords only as arguments (create-keychain
// -p, unlock-keychain -p, import -P, set-key-partition-list -k), so other users of the Mac can
// read them from the process list while it runs; call the Security framework when that matters
// (TD-209)
func runInstallSigningCertificate(ctx context.Context, s *stepRun) (string, error) {
	if err := appleOnly("InstallSigningCertificate@1"); err != nil {
		return "", err
	}
	ref := s.inputs["certSecureFile"]
	if ref == "" {
		return "", errors.New("the input certSecureFile is required")
	}
	certPwd, kcPwd := s.inputs["certPwd"], s.inputs["keychainPassword"]
	mode := pick(inputOr(s, "keychain", "temp"), "temp", "default", "custom")
	switch {
	case mode != "temp" && mode != "default" && mode != "custom":
		return "", fmt.Errorf("the input keychain is %q: use temp, default or custom", mode)
	case mode == "custom" && s.inputs["customKeychainPath"] == "":
		return "", errors.New("the input customKeychainPath is required when keychain = custom")
	case mode != "temp" && kcPwd == "":
		return "", fmt.Errorf("the input keychainPassword is required when keychain = %s", mode)
	}
	pkcsArgs, err := splitArgs(s.inputs["opensslPkcsArgs"])
	if err != nil {
		return "", err
	}
	security, err := stepLookPath(s, "security")
	if err != nil {
		return "", err
	}
	sf, err := fetchSecureFile(ctx, s, ref)
	if err != nil {
		return "", err
	}
	// A name of its own, so deleting it spares the file a SecureFileDownload@1 step wrote.
	p12, err := writeTemp(s.temp, "cert-*.p12", sf.Content)
	if err != nil {
		return "", fmt.Errorf("write the certificate of secure file '%s': %w", ref, err)
	}
	defer os.Remove(p12)
	s.log("Downloaded secure file " + sf.Name + " to " + p12)

	openssl := "openssl"
	if _, err := os.Stat(appleOpenSSL); err == nil {
		openssl = appleOpenSSL
	}
	sslEnv := append(slices.Clip(s.env), "CERT_PWD="+certPwd)
	sslArgs := append([]string{openssl, "pkcs12", "-in", p12, "-nokeys", "-clcerts", "-passin", "env:CERT_PWD"}, pkcsArgs...)
	out, err := appleOutput(ctx, s, sslEnv, sslArgs...)
	if err != nil && strings.Contains(err.Error(), "unsupported") && !slices.Contains(sslArgs, "-legacy") {
		// OpenSSL 3 reads the RC2 and 3DES ciphers of older .p12 files only with -legacy.
		s.log("openssl does not support the cipher of the .p12; trying again with -legacy")
		out, err = appleOutput(ctx, s, sslEnv, append(sslArgs, "-legacy")...)
	}
	if err != nil {
		return "", fmt.Errorf("read the certificate of secure file '%s': %w", ref, err)
	}
	cert, err := firstCert([]byte(out))
	if err != nil {
		return "", fmt.Errorf("read the certificate of secure file '%s': %w", ref, err)
	}
	sum := sha1.Sum(cert.Raw)
	fingerprint := strings.ToUpper(hex.EncodeToString(sum[:]))
	identity := cmp.Or(s.inputs["signingIdentity"], cert.Subject.CommonName)

	sec := func(args ...string) (string, error) {
		return appleOutput(ctx, s, s.env, append([]string{"security"}, args...)...)
	}
	var kc string
	create := false
	switch mode {
	case "temp":
		if kcPwd == "" {
			kcPwd = rand.Text()
			s.m.Add(kcPwd)
		}
		kc, create = filepath.Join(s.temp, "signing-"+strings.ToLower(rand.Text()[:10])+".keychain-db"), true
	case "default":
		if out, err = sec("default-keychain"); err != nil {
			return "", err
		}
		kc = strings.Trim(strings.TrimSpace(out), `"`)
	case "custom":
		kc = s.underWorkDir(s.inputs["customKeychainPath"])
		// macOS stores a keychain named x.keychain as the file x.keychain-db.
		names := []string{kc}
		if strings.HasSuffix(kc, ".keychain") {
			names = append(names, kc+"-db")
		}
		create = true
		for _, n := range names {
			if _, err := os.Stat(n); err == nil {
				kc, create = n, false
				break
			}
		}
		if create {
			kc = names[len(names)-1]
			if err := os.MkdirAll(filepath.Dir(kc), 0o700); err != nil {
				return "", err
			}
		}
	}
	if create {
		if _, err := sec("create-keychain", "-p", kcPwd, kc); err != nil {
			return "", err
		}
		if mode == "temp" {
			s.atJobEndRun(security, "delete-keychain", kc)
		}
		if _, err := sec("set-keychain-settings", "-lut", "21600", kc); err != nil {
			return "", err
		}
	}
	if mode == "custom" && boolInput(s, "deleteCustomKeychain", false) {
		s.atJobEndRun(security, "delete-keychain", kc)
	}
	if _, err := sec("unlock-keychain", "-p", kcPwd, kc); err != nil {
		return "", err
	}
	if mode != "default" {
		// Codesign looks for identities in the user's search list; the job's end restores it.
		if out, err = sec("list-keychains", "-d", "user"); err != nil {
			return "", err
		}
		var list []string
		for l := range strings.Lines(out) {
			if l = strings.Trim(strings.TrimSpace(l), `"`); l != "" {
				list = append(list, l)
			}
		}
		if !slices.Contains(list, kc) && !slices.Contains(list, strings.TrimSuffix(kc, "-db")) {
			if _, err := sec(append([]string{"list-keychains", "-d", "user", "-s", kc}, list...)...); err != nil {
				return "", err
			}
			s.atJobEndRun(append([]string{security, "list-keychains", "-d", "user", "-s"}, list...)...)
		}
	}
	added := true
	if _, err := sec("import", p12, "-P", certPwd, "-A", "-t", "cert", "-f", "pkcs12", "-k", kc); err != nil {
		if !strings.Contains(err.Error(), "already exists in the keychain") {
			return "", err
		}
		// This step did not add the identity, so deleteCert leaves it.
		added = false
		s.log("The identity is already in " + kc)
	}
	if added && mode != "temp" && boolInput(s, "deleteCert", false) {
		s.atJobEndRun(security, "delete-identity", "-Z", fingerprint, kc)
	}
	if boolInput(s, "setUpPartitionIdACLForPrivateKey", false) {
		if _, err := sec("set-key-partition-list", "-S", "apple-tool:,apple:,codesign:", "-s", "-k", kcPwd, kc); err != nil {
			return "", err
		}
	}
	s.log(fmt.Sprintf("Imported %s (SHA-1 %s) into %s", identity, fingerprint, kc))
	s.setOutput("signingIdentity", identity)
	s.setOutput("keychainPath", kc)
	return protocol.Succeeded, nil
}

// firstCert is the first certificate in the PEM text b.
func firstCert(b []byte) (*x509.Certificate, error) {
	for {
		var blk *pem.Block
		if blk, b = pem.Decode(b); blk == nil {
			return nil, errors.New("openssl printed no certificate")
		}
		if blk.Type == "CERTIFICATE" {
			return x509.ParseCertificate(blk.Bytes)
		}
	}
}

// profileUUID is the form of a provisioning profile's UUID, which names its file.
var profileUUID = regexp.MustCompile(`^[0-9A-Fa-f-]{8,64}$`)

// runInstallProvisioningProfile copies the profile from secure files or a path into the user's
// two provisioning-profile folders as <UUID><ext>, Xcode 16 and later reading the second, and sets
// the outputs provisioningProfileUuid and provisioningProfileName.
func runInstallProvisioningProfile(ctx context.Context, s *stepRun) (string, error) {
	if err := appleOnly("InstallProvisioningProfile@1"); err != nil {
		return "", err
	}
	var file, name string
	switch loc := pick(inputOr(s, "provisioningProfileLocation", "secureFiles"), "secureFiles", "sourceRepository"); loc {
	case "secureFiles":
		ref := s.inputs["provProfileSecureFile"]
		if ref == "" {
			return "", errors.New("the input provProfileSecureFile is required when provisioningProfileLocation = secureFiles")
		}
		sf, err := fetchSecureFile(ctx, s, ref)
		if err != nil {
			return "", err
		}
		if file, err = writeTemp(s.temp, "profile-*", sf.Content); err != nil {
			return "", fmt.Errorf("write the profile of secure file '%s': %w", ref, err)
		}
		defer os.Remove(file)
		name = sf.Name
	case "sourceRepository":
		var err error
		if file, err = inputPath(s, "provProfileSourceRepository"); err != nil {
			return "", err
		}
		name = file
	default:
		return "", fmt.Errorf("the input provisioningProfileLocation is %q: use secureFiles or sourceRepository", loc)
	}
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".mobileprovision" && ext != ".provisionprofile" {
		return "", fmt.Errorf("%s is not a .mobileprovision or .provisionprofile file", name)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	v, err := decodeProfile(ctx, s, s.env, file)
	if err != nil {
		return "", err
	}
	uuid, _ := v["UUID"].(string)
	pname, _ := v["Name"].(string)
	if !profileUUID.MatchString(uuid) {
		return "", fmt.Errorf("%s is not a valid provisioning profile: its UUID is %q", name, uuid)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	remove := boolInput(s, "removeProfile", true)
	for _, dir := range []string{filepath.Join(home, "Library", "MobileDevice", "Provisioning Profiles"),
		filepath.Join(home, "Library", "Developer", "Xcode", "UserData", "Provisioning Profiles")} {
		dest := filepath.Join(dir, uuid+ext)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		// A profile that was there before the step is not the job's to remove.
		_, err := os.Stat(dest)
		existed := err == nil
		if err := os.WriteFile(dest, b, 0o644); err != nil {
			return "", err
		}
		s.log("Installed provisioning profile " + pname + " as " + dest)
		if remove && !existed {
			s.atJobEnd(func() error {
				if err := os.Remove(dest); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
				return nil
			})
		}
	}
	s.setOutput("provisioningProfileUuid", uuid)
	s.setOutput("provisioningProfileName", pname)
	return protocol.Succeeded, nil
}

// decodeProfile reads the property list signed into the provisioning profile file.
func decodeProfile(ctx context.Context, s *stepRun, env []string, file string) (map[string]any, error) {
	out, err := appleOutput(ctx, s, env, "security", "cms", "-D", "-i", file)
	if err != nil {
		return nil, err
	}
	v, err := plistValue([]byte(out))
	m, ok := v.(map[string]any)
	if err != nil || !ok {
		return nil, fmt.Errorf("%s does not hold a property list: %v", file, err)
	}
	return m, nil
}

// plistValue decodes the value of the XML property list b: a dict is a map[string]any, an array
// a []any, true and false bools, and every other element its text.
func plistValue(b []byte) (any, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	for {
		tok, err := d.Token()
		if err != nil {
			if err == io.EOF {
				err = errors.New("no value")
			}
			return nil, err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local != "plist" {
			return plistElem(d, se)
		}
	}
}

func plistElem(d *xml.Decoder, se xml.StartElement) (any, error) {
	switch se.Name.Local {
	case "dict", "array":
		m, a, key := map[string]any{}, []any{}, ""
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.EndElement:
				if se.Name.Local == "dict" {
					return m, nil
				}
				return a, nil
			case xml.StartElement:
				if t.Name.Local == "key" {
					if err := d.DecodeElement(&key, &t); err != nil {
						return nil, err
					}
					continue
				}
				v, err := plistElem(d, t)
				if err != nil {
					return nil, err
				}
				m[key], a = v, append(a, v)
			}
		}
	case "true", "false":
		return se.Name.Local == "true", d.Skip()
	}
	var text string
	err := d.DecodeElement(&text, &se)
	return strings.TrimSpace(text), err
}
