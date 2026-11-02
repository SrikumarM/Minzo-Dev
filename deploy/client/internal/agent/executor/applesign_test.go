// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// onMac runs the Apple tasks' macOS path with fake tools for the rest of the test; openssl is
// the one on PATH unless the test sets appleOpenSSL.
func onMac(t *testing.T) {
	saved, savedSSL := appleOS, appleOpenSSL
	appleOS, appleOpenSSL = "darwin", filepath.Join(t.TempDir(), "no-openssl")
	t.Cleanup(func() { appleOS, appleOpenSSL = saved, savedSSL })
}

// testCertPEM is a self-signed certificate with common name cn, as PEM, and its SHA-1 in upper
// case hex.
func testCertPEM(t *testing.T, cn string) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: cn, Organization: []string{"Acme Ltd"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum(der)
	return "Bag Attributes\n    friendlyName: " + cn + "\nsubject=/CN=" + cn + "\n" +
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), strings.ToUpper(hex.EncodeToString(sum[:]))
}

func outputsOf(t *testing.T, req protocol.CompleteRequest) map[string]string {
	t.Helper()
	var out map[string]string
	if err := json.Unmarshal(req.Outputs, &out); err != nil {
		t.Fatalf("outputs %s: %v", req.Outputs, err)
	}
	return out
}

// appleNoSecretInLog fails when a line of step seq's log holds one of the secrets.
func appleNoSecretInLog(t *testing.T, f *fakeReports, seq int, secrets ...string) {
	t.Helper()
	for _, l := range f.stepLines(t, seq) {
		for _, s := range secrets {
			if strings.Contains(l, s) {
				t.Errorf("step %d log line %q holds %q", seq, l, s)
			}
		}
	}
}

// TestInstallSigningCertificate: openssl reads the certificate's name with the .p12 password in
// its environment only; a temp keychain gets a generated password, joins the user's search list
// and is deleted at the job's end, which also restores the search list; a custom keychain is
// created when missing, gets the partition list, and with deleteCert and deleteCustomKeychain
// loses the identity and the file at the end; the default keychain is unlocked and left in the
// search list. The outputs carry the identity and keychain, the passwords are masked, and the .p12
// is deleted. A wrong password, a missing secure file and a missing keychain password fail.
func TestInstallSigningCertificate(t *testing.T) {
	newFakeTask(t)
	onMac(t)
	certPEM, sha := testCertPEM(t, "Apple Distribution: Acme Ltd (ABCDE12345)")
	pemFile := filepath.Join(t.TempDir(), "cert.pem")
	if err := os.WriteFile(pemFile, []byte(certPEM), 0o600); err != nil {
		t.Fatal(err)
	}
	ssl := recTool(t, "openssl", `echo "pwd=$CERT_PWD"; p=; for a; do [ "$p" = -in ] && cat "$a"; p=$a; done`,
		`[ "$CERT_PWD" = wrong ] && { echo "Mac verify error: invalid password?" >&2; exit 1; }; cat '`+pemFile+`'`)
	sec := recTool(t, "security", ":", `case "$1" in
default-keychain) echo '    "/k/login.keychain-db"';;
list-keychains) [ $# -ne 3 ] || printf '    "/k/login.keychain-db"\n    "/k/System.keychain"\n';;
create-keychain) mkdir -p "$(dirname "$4")" && touch "$4";;
delete-keychain) rm -f "$2";;
esac`)
	f := newArtifactReports(t)
	f.secureFiles = map[string][]byte{"dist.p12": []byte("p12-bytes")}
	work := t.TempDir()
	cert := func(in map[string]string, kv ...any) map[string]any {
		if _, ok := in["certSecureFile"]; !ok {
			in["certSecureFile"] = "dist.p12"
		}
		return installStep("InstallSigningCertificate", in, kv...)
	}
	req := runInWork(t, f, work, fakeMessage(
		workStep("true"),
		cert(map[string]string{"certPwd": "p12-Secret1"}, "name", "temp"),
		cert(map[string]string{"certPwd": "p12-Secret1", "keychain": "custom", "keychainPassword": "kc-Secret2",
			"customKeychainPath": "signing/custom.keychain-db", "deleteCert": "true", "deleteCustomKeychain": "true",
			"signingIdentity": "My Identity", "setUpPartitionIdACLForPrivateKey": "true", "opensslPkcsArgs": "-legacy"}, "name", "custom"),
		cert(map[string]string{"certPwd": "p12-Secret1", "keychain": "default", "keychainPassword": "kc-Secret2"}, "name", "def"),
		cert(map[string]string{"certPwd": "wrong"}, "condition", "always()"),
		cert(map[string]string{"certSecureFile": "missing.p12"}, "condition", "always()"),
		cert(map[string]string{"keychain": "custom", "customKeychainPath": "x.keychain-db"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed, protocol.Failed)
	wd := envLine(t, f, 1, "SYSTEM_DEFAULTWORKINGDIRECTORY")

	sslCalls := feedCalls(t, ssl)
	if len(sslCalls) != 4 {
		t.Fatalf("openssl calls %q", sslCalls)
	}
	p12 := strings.Fields(sslCalls[0][0])[2]
	if !strings.HasPrefix(p12, filepath.Join(work, "_temp", "cert-")) || sslCalls[0][0] != "pkcs12 -in "+p12+" -nokeys -clcerts -passin env:CERT_PWD" {
		t.Errorf("openssl %q", sslCalls[0][0])
	}
	if !strings.HasSuffix(sslCalls[1][0], " -passin env:CERT_PWD -legacy") {
		t.Errorf("openssl with opensslPkcsArgs %q", sslCalls[1][0])
	}
	wantLines(t, "openssl env and input", sslCalls[0], "pwd=p12-Secret1", "p12-bytes")
	noSecretArgs(t, sslCalls, "p12-Secret1")
	for _, c := range sslCalls {
		gone(t, strings.Fields(c[0])[2])
	}

	var got []string
	for _, c := range feedCalls(t, sec) {
		got = append(got, c[0])
	}
	if len(got) < 1 || !strings.HasPrefix(got[0], "create-keychain -p ") {
		t.Fatalf("security calls %q", got)
	}
	gen, tempKC := strings.Fields(got[0])[2], strings.Fields(got[0])[3]
	if len(gen) < 20 || !strings.HasPrefix(tempKC, filepath.Join(work, "_temp", "signing-")) || !strings.HasSuffix(tempKC, ".keychain-db") {
		t.Errorf("temp keychain %s with password %q", tempKC, gen)
	}
	customKC := filepath.Join(wd, "signing", "custom.keychain-db")
	search := "/k/login.keychain-db /k/System.keychain"
	want := []string{
		"create-keychain -p " + gen + " " + tempKC,
		"set-keychain-settings -lut 21600 " + tempKC,
		"unlock-keychain -p " + gen + " " + tempKC,
		"list-keychains -d user",
		"list-keychains -d user -s " + tempKC + " " + search,
		"import " + strings.Fields(sslCalls[0][0])[2] + " -P p12-Secret1 -A -t cert -f pkcs12 -k " + tempKC,
		"create-keychain -p kc-Secret2 " + customKC,
		"set-keychain-settings -lut 21600 " + customKC,
		"unlock-keychain -p kc-Secret2 " + customKC,
		"list-keychains -d user",
		"list-keychains -d user -s " + customKC + " " + search,
		"import " + strings.Fields(sslCalls[1][0])[2] + " -P p12-Secret1 -A -t cert -f pkcs12 -k " + customKC,
		"set-key-partition-list -S apple-tool:,apple:,codesign: -s -k kc-Secret2 " + customKC,
		"default-keychain",
		"unlock-keychain -p kc-Secret2 /k/login.keychain-db",
		"import " + strings.Fields(sslCalls[2][0])[2] + " -P p12-Secret1 -A -t cert -f pkcs12 -k /k/login.keychain-db",
		// The job's end, last registered first.
		"delete-identity -Z " + sha + " " + customKC,
		"list-keychains -d user -s " + search,
		"delete-keychain " + customKC,
		"list-keychains -d user -s " + search,
		"delete-keychain " + tempKC,
	}
	if !slices.Equal(got, want) {
		t.Errorf("security calls\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	gone(t, tempKC)
	gone(t, customKC)

	out := outputsOf(t, req)
	if out["temp.signingIdentity"] != "Apple Distribution: Acme Ltd (ABCDE12345)" || out["temp.keychainPath"] != tempKC ||
		out["custom.signingIdentity"] != "My Identity" || out["custom.keychainPath"] != customKC ||
		out["def.keychainPath"] != "/k/login.keychain-db" {
		t.Errorf("outputs %v", out)
	}
	for seq := 2; seq <= 4; seq++ {
		appleNoSecretInLog(t, f, seq, "p12-Secret1", "kc-Secret2", gen)
	}
	if !hasLine(t, f, 2, "##[command]security create-keychain -p *** "+tempKC) {
		t.Errorf("step 2 output %q", f.stepOutput(t, 2))
	}
	for seq, text := range map[int]string{5: "Mac verify error", 6: "missing.p12", 7: "keychainPassword is required when keychain = custom"} {
		if !issueWith(f, seq, text) {
			t.Errorf("step %d issues %v, want %q", seq, f.record(seq).Issues, text)
		}
	}
}

// TestInstallSigningCertificateMacQuirks: the openssl at appleOpenSSL wins over PATH; openssl
// that calls the .p12 cipher unsupported runs again with -legacy; a custom keychain named
// x.keychain is the file x.keychain-db, found whether the search list names it with -db or not,
// and created as x.keychain-db when neither file exists; an identity already in the keychain
// passes and deleteCert then leaves it, while one the step added is deleted at the job's end.
func TestInstallSigningCertificateMacQuirks(t *testing.T) {
	newFakeTask(t)
	onMac(t)
	certPEM, sha := testCertPEM(t, "Apple Development: Acme Ltd (ABCDE12345)")
	dir := t.TempDir()
	pemFile := filepath.Join(dir, "cert.pem")
	if err := os.WriteFile(pemFile, []byte(certPEM), 0o600); err != nil {
		t.Fatal(err)
	}
	ssl := recTool(t, "openssl", ":", `case "$CERT_PWD$*" in old*-legacy*) ;; old*) echo "error:0308010C:digital envelope routines::unsupported" >&2; exit 1;; esac; cat '`+pemFile+`'`)
	var err error
	if appleOpenSSL, err = exec.LookPath("openssl"); err != nil {
		t.Fatal(err)
	}
	oldKC, newKC := filepath.Join(dir, "old.keychain"), filepath.Join(dir, "new.keychain")
	if err := os.WriteFile(oldKC+"-db", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sec := recTool(t, "security", ":", `case "$1" in
list-keychains) [ $# -ne 3 ] || printf '    "%s"\n    "/k/login.keychain-db"\n' '`+oldKC+`';;
create-keychain) touch "$4";;
import) case "$4" in *dup) echo "security: SecKeychainItemImport: The specified item already exists in the keychain." >&2; exit 1;; esac;;
esac`)
	f := newArtifactReports(t)
	f.secureFiles = map[string][]byte{"dev.p12": []byte("p12")}
	custom := func(path, pwd string) map[string]any {
		return installStep("InstallSigningCertificate", map[string]string{"certSecureFile": "dev.p12", "certPwd": pwd, "keychain": "custom",
			"keychainPassword": "kc-pwd", "customKeychainPath": path, "deleteCert": "true"})
	}
	runInWork(t, f, t.TempDir(), fakeMessage(custom(oldKC, "old-dup"), custom(newKC, "p")))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	sslCalls := feedCalls(t, ssl)
	if len(sslCalls) != 3 || strings.HasSuffix(sslCalls[0][0], "-legacy") || !strings.HasSuffix(sslCalls[1][0], " -passin env:CERT_PWD -legacy") ||
		strings.HasSuffix(sslCalls[2][0], "-legacy") {
		t.Errorf("openssl calls %q", sslCalls)
	}
	if !hasLine(t, f, 1, "##[command]"+appleOpenSSL+" pkcs12 -in ") || !hasLine(t, f, 1, "trying again with -legacy") ||
		!hasLine(t, f, 1, "The identity is already in "+oldKC+"-db") {
		t.Errorf("step 1 output %q", f.stepOutput(t, 1))
	}
	var got []string
	for _, c := range feedCalls(t, sec) {
		if !strings.HasPrefix(c[0], "import ") {
			got = append(got, c[0])
		}
	}
	want := []string{
		"unlock-keychain -p kc-pwd " + oldKC + "-db",
		"list-keychains -d user",
		"create-keychain -p kc-pwd " + newKC + "-db",
		"set-keychain-settings -lut 21600 " + newKC + "-db",
		"unlock-keychain -p kc-pwd " + newKC + "-db",
		"list-keychains -d user",
		"list-keychains -d user -s " + newKC + "-db " + oldKC + " /k/login.keychain-db",
		"delete-identity -Z " + sha + " " + newKC + "-db",
		"list-keychains -d user -s " + oldKC + " /k/login.keychain-db",
	}
	if !slices.Equal(got, want) {
		t.Errorf("security calls\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	f2 := newArtifactReports(t)
	f2.secureFiles = f.secureFiles
	if out := outputsOf(t, runInWork(t, f2, t.TempDir(), fakeMessage(installStep("InstallSigningCertificate", map[string]string{"certSecureFile": "dev.p12",
		"keychain": "custom", "keychainPassword": "kc-pwd", "customKeychainPath": oldKC}, "name", "c")))); out["c.keychainPath"] != oldKC+"-db" {
		t.Errorf("outputs %v", out)
	}
}

const testProfile = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>AppIDName</key>
	<string>Acme</string>
	<key>Entitlements</key>
	<dict>
		<key>application-identifier</key>
		<string>ABCDE12345.com.acme.app</string>
		<key>get-task-allow</key>
		<false/>
	</dict>
	<key>Name</key>
	<string>%NAME%</string>
	<key>TeamIdentifier</key>
	<array>
		<string>ABCDE12345</string>
	</array>
	<key>UUID</key>
	<string>%UUID%</string>
	<key>Version</key>
	<integer>1</integer>
</dict>
</plist>
`

func profileText(name, uuid string) string {
	return strings.NewReplacer("%NAME%", name, "%UUID%", uuid).Replace(testProfile)
}

// TestInstallProvisioningProfile: security cms decodes the profile, whose UUID names the copies in
// both provisioning-profile folders of the user; removeProfile (the default) deletes them at the
// job's end, except a copy that was there before the step, removeProfile: false leaves them, and
// the downloaded secure file is deleted. The
// outputs carry the UUID and name. A file that does not decode, a UUID that is not one and a
// file that is not a profile fail.
func TestInstallProvisioningProfile(t *testing.T) {
	newFakeTask(t)
	onMac(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	sec := recTool(t, "security", ":", `[ "$1" = cms ] && cat "$4"`)
	repo := filepath.Join(t.TempDir(), "dev.provisionprofile")
	if err := os.WriteFile(repo, []byte(profileText("Mac Dev", "AAAA-BBBB-CCCC")), 0o644); err != nil {
		t.Fatal(err)
	}
	f := newArtifactReports(t)
	f.secureFiles = map[string][]byte{"app.mobileprovision": []byte(profileText("Acme App Store", "1b2c3d4e-0000-4000-8000-123456789abc")),
		"bad.mobileprovision": []byte("not a plist"), "evil.mobileprovision": []byte(profileText("Evil", "../../x")), "notes.txt": []byte("x"),
		"kept.mobileprovision": []byte(profileText("Kept", "DDDD-EEEE-FFFF"))}
	ios := filepath.Join(home, "Library", "MobileDevice", "Provisioning Profiles")
	xcode := filepath.Join(home, "Library", "Developer", "Xcode", "UserData", "Provisioning Profiles")
	app := "1b2c3d4e-0000-4000-8000-123456789abc.mobileprovision"
	// A profile already installed before the job is overwritten but not removed at its end.
	kept := "DDDD-EEEE-FFFF.mobileprovision"
	if err := os.MkdirAll(ios, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ios, kept), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	prof := func(in map[string]string, kv ...any) map[string]any {
		return installStep("InstallProvisioningProfile", in, kv...)
	}
	req := runInWork(t, f, t.TempDir(), fakeMessage(
		prof(map[string]string{"provProfileSecureFile": "app.mobileprovision"}, "name", "prof"),
		fakeStep(map[string]string{"sh": "grep -q 'Acme App Store' '" + filepath.Join(ios, app) + "' && grep -q 'Acme App Store' '" + filepath.Join(xcode, app) + "'"}),
		prof(map[string]string{"provisioningProfileLocation": "sourceRepository", "provProfileSourceRepository": repo, "removeProfile": "false"}, "name", "repo"),
		prof(map[string]string{"provProfileSecureFile": "bad.mobileprovision"}, "condition", "always()"),
		prof(map[string]string{"provProfileSecureFile": "evil.mobileprovision"}, "condition", "always()"),
		prof(map[string]string{"provProfileSecureFile": "notes.txt"}, "condition", "always()"),
		prof(map[string]string{"provProfileSecureFile": "missing.mobileprovision"}, "condition", "always()"),
		prof(map[string]string{"provProfileSecureFile": "kept.mobileprovision"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed, protocol.Failed, protocol.Failed,
		protocol.Succeeded)
	out := outputsOf(t, req)
	if out["prof.provisioningProfileUuid"] != "1b2c3d4e-0000-4000-8000-123456789abc" || out["prof.provisioningProfileName"] != "Acme App Store" ||
		out["repo.provisioningProfileUuid"] != "AAAA-BBBB-CCCC" || out["repo.provisioningProfileName"] != "Mac Dev" {
		t.Errorf("outputs %v", out)
	}
	gone(t, filepath.Join(ios, app))
	gone(t, filepath.Join(xcode, app))
	for _, dir := range []string{ios, xcode} {
		if _, err := os.Stat(filepath.Join(dir, "AAAA-BBBB-CCCC.provisionprofile")); err != nil {
			t.Errorf("the profile kept with removeProfile: false: %v", err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(ios, kept)); err != nil || !strings.Contains(string(b), "Kept") {
		t.Errorf("the profile installed before the job: %q, %v", b, err)
	}
	gone(t, filepath.Join(xcode, kept))
	calls := feedCalls(t, sec)
	if len(calls) != 5 || calls[1][0] != "cms -D -i "+repo {
		t.Fatalf("security calls %q", calls)
	}
	for _, c := range []int{0, 2, 3, 4} {
		gone(t, strings.Fields(calls[c][0])[3]) // the downloaded secure files
	}
	if entries, _ := os.ReadDir(filepath.Dir(filepath.Dir(ios))); len(entries) != 2 {
		t.Errorf("the evil UUID wrote outside the profile folders: %v", entries)
	}
	for seq, text := range map[int]string{4: "does not hold a property list", 5: `its UUID is "../../x"`, 6: "notes.txt is not a .mobileprovision or .provisionprofile file",
		7: "missing.mobileprovision"} {
		if !issueWith(f, seq, text) {
			t.Errorf("step %d issues %v, want %q", seq, f.record(seq).Issues, text)
		}
	}
}

// TestAppleTasksNeedMacOS: on an agent that is not macOS the three Apple tasks fail before they
// run anything.
func TestAppleTasksNeedMacOS(t *testing.T) {
	saved := appleOS
	appleOS = "linux"
	t.Cleanup(func() { appleOS = saved })
	f := newArtifactReports(t)
	f.secureFiles = map[string][]byte{"dist.p12": []byte("x")}
	runInWork(t, f, t.TempDir(), fakeMessage(
		installStep("XcodeBuild", map[string]string{}),
		installStep("InstallSigningCertificate", map[string]string{"certSecureFile": "dist.p12"}, "condition", "always()"),
		installStep("InstallProvisioningProfile", map[string]string{"provProfileSecureFile": "dist.p12"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Failed, protocol.Failed, protocol.Failed)
	for seq, task := range map[int]string{1: "XcodeBuild@1", 2: "InstallSigningCertificate@1", 3: "InstallProvisioningProfile@1"} {
		if !issueWith(f, seq, task+" runs on macOS agents only; this agent runs linux") {
			t.Errorf("step %d issues %v", seq, f.record(seq).Issues)
		}
	}
}

// TestPlistValue: dicts, arrays, booleans and text, nested, and a document that is not a plist.
func TestPlistValue(t *testing.T) {
	v, err := plistValue([]byte(profileText("N", "U")))
	m, _ := v.(map[string]any)
	if err != nil || m["Name"] != "N" || m["UUID"] != "U" || m["Version"] != "1" {
		t.Fatalf("plistValue = %v, %v", v, err)
	}
	ent, _ := m["Entitlements"].(map[string]any)
	ids, _ := m["TeamIdentifier"].([]any)
	if ent["get-task-allow"] != false || ent["application-identifier"] != "ABCDE12345.com.acme.app" || len(ids) != 1 || ids[0] != "ABCDE12345" {
		t.Errorf("entitlements %v, team %v", ent, ids)
	}
	if _, err := plistValue([]byte("not a plist")); err == nil {
		t.Error("text without elements decoded")
	}
}
