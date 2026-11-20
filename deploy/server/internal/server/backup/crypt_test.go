// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"bytes"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func keys(t *testing.T) (priv, pub string) {
	t.Helper()
	priv, pub, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return priv, pub
}

func seal(t *testing.T, pub string, plain []byte) []byte {
	t.Helper()
	k, err := ParsePublic(pub)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w, err := Encrypt(&out, k, Header{ServerVersion: "1.2.3", SchemaVersion: 29})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func open(t *testing.T, priv string, file []byte) ([]byte, error) {
	t.Helper()
	k, err := ParsePrivate(priv)
	if err != nil {
		t.Fatal(err)
	}
	_, r, err := Decrypt(bytes.NewReader(file), k)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

func TestRoundTrip(t *testing.T) {
	priv, pub := keys(t)
	for _, n := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1, 3*chunkSize + 17} {
		plain := make([]byte, n)
		rand.Read(plain)
		file := seal(t, pub, plain)
		got, err := open(t, priv, file)
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("%d bytes: %v", n, err)
		}
		h, _, _, err := ReadHeader(bytes.NewReader(file))
		if err != nil || h.SchemaVersion != 29 || h.ServerVersion != "1.2.3" || h.Format != format {
			t.Fatalf("header %+v %v", h, err)
		}
	}
}

func TestWrongKey(t *testing.T) {
	_, pub := keys(t)
	other, _ := keys(t)
	if _, err := open(t, other, seal(t, pub, []byte("data"))); err == nil || !strings.Contains(err.Error(), "encrypted for key") {
		t.Fatalf("err %v", err)
	}
}

func TestTruncation(t *testing.T) {
	priv, pub := keys(t)
	plain := make([]byte, 3*chunkSize+5)
	file := seal(t, pub, plain)
	full := chunkSize + 16
	head := len(file) - 3*full - (5 + 16)
	// cut at a chunk boundary (the final chunk is gone) and inside a chunk
	for _, cut := range []int{head + 3*full, head + 2*full, head + full + 100, len(file) - 1} {
		if _, err := open(t, priv, file[:cut]); err != errChanged {
			t.Errorf("cut at %d: %v", cut, err)
		}
	}
}

func TestTamper(t *testing.T) {
	priv, pub := keys(t)
	file := seal(t, pub, make([]byte, 2*chunkSize))
	chunk := bytes.Clone(file)
	chunk[len(chunk)-chunkSize-40] ^= 1
	if _, err := open(t, priv, chunk); err != errChanged {
		t.Errorf("tampered chunk: %v", err)
	}
	// the header's schema version changed from 29 to 19
	header := bytes.Replace(file, []byte(`"schemaVersion":29`), []byte(`"schemaVersion":19`), 1)
	if bytes.Equal(header, file) {
		t.Fatal("no header field to change")
	}
	if _, err := open(t, priv, header); err == nil {
		t.Error("tampered header decrypted")
	}
}

func TestParseKeys(t *testing.T) {
	priv, pub := keys(t)
	if _, err := ParsePublic(priv); err == nil {
		t.Error("a private key parsed as public")
	}
	if _, err := ParsePrivate(pub); err == nil {
		t.Error("a public key parsed as private")
	}
	if MasterKeyFingerprint("a", format) == MasterKeyFingerprint("b", format) || strings.Contains(MasterKeyFingerprint("secret", format), "secret") {
		t.Error("master key fingerprint")
	}
}

// sealV1 writes a format 1 file the way the AgentHall server did, from literals rather than from
// the package's V1 constants: a typo in one of those would otherwise pass every test here and
// still lose every backup an operator already has.
func sealV1(t *testing.T, pub string, h Header, plain []byte) []byte {
	t.Helper()
	k, err := ParsePublic(pub)
	if err != nil {
		t.Fatal(err)
	}
	h.Format, h.KeyFingerprint = 1, Fingerprint(k)
	hj, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	fileKey := make([]byte, 32)
	rand.Read(fileKey)
	pk, err := hpke.NewDHKEMPublicKey(k)
	if err != nil {
		t.Fatal(err)
	}
	sealedKey, err := hpke.Seal(pk, hpkeKDF, hpkeAEAD, append([]byte("agenthall backup v1\n"), hj...), fileKey)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	out.WriteString("AGENTHALL-BACKUP\n")
	binary.Write(&out, binary.BigEndian, uint32(len(hj)))
	out.Write(hj)
	binary.Write(&out, binary.BigEndian, uint32(len(sealedKey)))
	out.Write(sealedKey)
	gcm, err := newGCM(fileKey)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(hj)
	w := &writer{w: &out, gcm: gcm, aad: sum[:], buf: make([]byte, 0, chunkSize)}
	if _, err := w.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// TestFormat1Restores is the compatibility this server owes every backup already taken.
func TestFormat1Restores(t *testing.T) {
	priv, pub := keys(t)
	plain := make([]byte, 2*chunkSize+9)
	rand.Read(plain)
	file := sealV1(t, pub, Header{ServerVersion: "0.9.0", SchemaVersion: 29}, plain)
	got, err := open(t, priv, file)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("a format 1 backup did not restore: %v", err)
	}
	h, _, _, err := ReadHeader(bytes.NewReader(file))
	if err != nil || h.Format != formatV1 || h.ServerVersion != "0.9.0" {
		t.Fatalf("header %+v %v", h, err)
	}
}

// TestMagicFormatMismatch: the magic is not covered by any authentication tag, so a file naming
// one format and claiming another in its header is refused rather than read as either.
func TestMagicFormatMismatch(t *testing.T) {
	priv, pub := keys(t)
	v2 := seal(t, pub, []byte("data"))
	v1 := sealV1(t, pub, Header{}, []byte("data"))
	for _, file := range [][]byte{
		append([]byte(magicV1), v2[len(magic):]...), // a format 2 file under the format 1 magic
		append([]byte(magic), v1[len(magicV1):]...), // and the other way round
	} {
		if _, err := open(t, priv, file); err == nil || !strings.Contains(err.Error(), "starts as format") {
			t.Errorf("err %v", err)
		}
		if _, _, _, err := ReadHeader(bytes.NewReader(file)); err == nil || !strings.Contains(err.Error(), "starts as format") {
			t.Errorf("ReadHeader: %v", err)
		}
	}
}

// TestOldKeyPrefixes: a key file written before the rename is the same key, and still takes and
// opens a new format 2 backup.
func TestOldKeyPrefixes(t *testing.T) {
	priv, pub := keys(t)
	oldPriv := strings.Replace(priv, keyPrefix, keyPrefixV1, 1)
	oldPub := strings.Replace(pub, pubPrefix, pubPrefixV1, 1)
	if oldPriv == priv || oldPub == pub {
		t.Fatal("the key text does not carry the current prefix")
	}
	now, err := ParsePublic(pub)
	if err != nil {
		t.Fatal(err)
	}
	old, err := ParsePublic(oldPub)
	if err != nil || !bytes.Equal(old.Bytes(), now.Bytes()) {
		t.Fatalf("the old public prefix parsed to another key: %v", err)
	}
	nowPriv, err := ParsePrivate(priv)
	if err != nil {
		t.Fatal(err)
	}
	oldKey, err := ParsePrivate(oldPriv)
	if err != nil || !bytes.Equal(oldKey.Bytes(), nowPriv.Bytes()) {
		t.Fatalf("the old private prefix parsed to another key: %v", err)
	}
	file := seal(t, oldPub, []byte("data"))
	if h, _, _, err := ReadHeader(bytes.NewReader(file)); err != nil || h.Format != format {
		t.Fatalf("header %+v %v", h, err)
	}
	if got, err := open(t, oldPriv, file); err != nil || string(got) != "data" {
		t.Fatalf("%q %v", got, err)
	}
}

// TestMasterKeyFingerprintPerFormat pins both labels: the format 1 value is what an AgentHall
// server wrote into every format 1 header, so changing it would make each of those backups look
// like one made under another CI_MASTER_KEY.
func TestMasterKeyFingerprintPerFormat(t *testing.T) {
	if got := MasterKeyFingerprint("k1", formatV1); got != "5c9fe5e632a82ca4" {
		t.Errorf("format 1 fingerprint of k1 = %q", got)
	}
	if got := MasterKeyFingerprint("k1", format); got != "bc7895f49f05703c" {
		t.Errorf("format 2 fingerprint of k1 = %q", got)
	}
}
