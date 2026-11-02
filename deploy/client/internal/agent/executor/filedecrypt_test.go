// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// The vectors are `printf 'hello secret\n' | openssl enc -<cipher> -pass pass:pw` from OpenSSL 3.5,
// with -nosalt or -pbkdf2 where named.
var opensslVectors = map[string]string{
	"aes-256-cbc": "U2FsdGVkX186xEkJ+gcm/+zp/X4dPS7SXR6nTd1Oiek=",
	"des3":        "U2FsdGVkX18vpooQakhG4KH1GRcdiRjuOEb+uaoUd60=",
	"nosalt":      "qEe0gn3DAH6QcflmzB9i7A==",
	"pbkdf2":      "U2FsdGVkX1923FGVbNJE8gQyE96fgBUx+e1qYpeVcEw=",
}

func vector(t *testing.T, name string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(opensslVectors[name])
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOpensslDecrypt(t *testing.T) {
	for _, c := range []struct{ vector, cipher string }{{"aes-256-cbc", "aes-256-cbc"}, {"des3", "DES3"}, {"nosalt", "aes-256-cbc"}} {
		got, err := opensslDecrypt(c.cipher, "pw", vector(t, c.vector))
		if err != nil || string(got) != "hello secret\n" {
			t.Errorf("%s: %q, %v", c.vector, got, err)
		}
	}
	for _, c := range []struct{ vector, cipher, pass, want string }{
		{"aes-256-cbc", "aes-256-cbc", "wrong", "bad decrypt"},
		{"pbkdf2", "aes-256-cbc", "pw", "bad decrypt"},
		{"aes-256-cbc", "rc4", "pw", "not supported"},
		{"des3", "aes-128-cbc", "pw", "bad decrypt"},
	} {
		if _, err := opensslDecrypt(c.cipher, c.pass, vector(t, c.vector)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s with %s/%s: %v, want %q", c.vector, c.cipher, c.pass, err, c.want)
		}
	}
	if _, err := opensslDecrypt("aes-256-cbc", "pw", []byte("Salted__abc")); err == nil {
		t.Error("a cut salt decrypted")
	}
}

func TestFileDecryptStep(t *testing.T) {
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"keys/k.enc": string(vector(t, "aes-256-cbc"))})
	f := &fakeReports{}
	step := fakeStep(map[string]string{"cipher": "aes-256-cbc", "inFile": "k.enc", "passphrase": "pw", "workingDirectory": "keys"},
		"task", map[string]string{"name": "FileDecrypt", "version": "1.0.0"})
	runInWork(t, f, work, fakeMessage(step))
	wantResults(t, f, protocol.Succeeded)
	if b, err := os.ReadFile(filepath.Join(src, "keys", "k.enc.out")); err != nil || string(b) != "hello secret\n" {
		t.Fatalf("out %q, %v", b, err)
	}
	if strings.Contains(strings.Join(f.stepLines(t, 1), "\n"), "pw") {
		t.Fatal("the passphrase reached the log")
	}
}
