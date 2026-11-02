// SPDX-License-Identifier: Apache-2.0

//go:build realtools

package executor

// Real-tool run of ApkSign@1 with the real zipalign and apksigner of Android build-tools in
// ANDROID_HOME: APKs built by aapt2 are aligned and signed with a JKS keystore from the secure
// files library, and apksigner verify and zipalign -c accept them.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

func TestRealT35ApkSign(t *testing.T) {
	sdk := envOrSkip(t, "ANDROID_HOME")
	bt := filepath.Join(sdk, "build-tools", "34.0.0")
	need(t, "keytool")
	newFakeTask(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"AndroidManifest.xml": `<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="com.example.rt"><application/></manifest>`})
	os.MkdirAll(filepath.Join(src, "app"), 0o755)
	for _, n := range []string{"a", "b", "c"} {
		runTool(t, src, filepath.Join(bt, "aapt2"), "link", "-o", "app/"+n+".apk", "--manifest", "AndroidManifest.xml")
	}
	ksPass, keyPass := "store-Secret-35", "key-Secret-36"
	ks := filepath.Join(t.TempDir(), "rel.jks")
	runTool(t, src, "keytool", "-genkeypair", "-keystore", ks, "-storetype", "JKS", "-alias", "rel", "-keyalg", "RSA", "-keysize", "2048",
		"-validity", "2", "-storepass", ksPass, "-keypass", keyPass, "-dname", "CN=rt35")
	f := &fakeReports{}
	f.secureFiles = map[string][]byte{"rel.jks": []byte(readFile(t, ks))}
	dumpOnFail(t, f, 4)
	runInWork(t, f, work, t3conns(fakeMessage(
		step("ApkSign", map[string]string{"apkFiles": "app/[ab].apk", "apksignerKeystoreFile": "rel.jks",
			"apksignerKeystorePassword": ksPass, "apksignerKeystoreAlias": "rel", "apksignerKeyPassword": keyPass}),
		fakeStep(map[string]string{"sh": "set -e; for f in app/a.apk app/b.apk; do " + bt + "/zipalign -c -v 4 $f | tail -1; " +
			bt + "/apksigner verify --verbose --print-certs $f; done"}),
		step("ApkSign", map[string]string{"apkFiles": "app/c.apk", "apksignerKeystoreFile": "rel.jks",
			"apksignerKeystorePassword": "wrong-pass", "apksignerKeystoreAlias": "rel", "apksignerKeyPassword": keyPass}, "condition", "always()"),
		fakeStep(map[string]string{"sh": bt + "/apksigner verify app/c.apk"}, "condition", "always()"),
	), map[string]protocol.Connection{}))
	for seq := 1; seq <= 4; seq++ {
		t.Logf("---- step %d: %s %q", seq, f.record(seq).Result, issueTexts(f.record(seq).Issues))
		for _, l := range f.stepLines(t, seq) {
			t.Log(l)
		}
	}
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed)
	if !hasLine(t, f, 2, "Signer #1 certificate DN: CN=rt35") || !hasLine(t, f, 2, "Verified using v2 scheme (APK Signature Scheme v2): true") {
		t.Errorf("apksigner verify %q", f.stepOutput(t, 2))
	}
	if left, _ := filepath.Glob(filepath.Join(work, "_temp", "keystore-*")); len(left) != 0 {
		t.Errorf("keystores left: %v", left)
	}
	noSecretInLog(t, f, 4, ksPass, keyPass)
}
