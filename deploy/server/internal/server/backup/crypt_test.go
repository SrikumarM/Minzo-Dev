// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"bytes"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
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
	w, err := Encrypt(&out, k, Header{ServerVersion: "1.2.3", SchemaVersion: 29, MasterKeyFingerprint: MasterKeyFingerprint(testMasterKey)}, testMasterKey)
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
	h, r, err := Decrypt(bytes.NewReader(file), k)
	if err != nil {
		return nil, err
	}
	if err := Check(h, testMasterKey, false); err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

// testMasterKey is the MZ_MASTER_KEY of the server the tests' files come from.
const testMasterKey = "mk"

// fileKey opens the file key of file with priv, as the holder of a job's private key can.
func fileKey(t *testing.T, priv string, file []byte) (raw, sealed, key []byte) {
	t.Helper()
	_, raw, sealed, err := ReadHeader(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	k, _ := ParsePrivate(priv)
	sk, _ := hpke.NewDHKEMPrivateKey(k)
	if key, err = hpke.Open(sk, hpkeKDF, hpkeAEAD, append([]byte(hpkeInfo), raw...), sealed); err != nil {
		t.Fatal(err)
	}
	return raw, sealed, key
}

// sealChunk seals plain as the final chunk 0 of a file with header raw under key, the way the
// writer does, and appends tag when it is not nil.
func sealChunk(t *testing.T, raw, key, plain, tag []byte) []byte {
	t.Helper()
	gcm, err := newGCM(key)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return append(gcm.Seal(nil, nonce(0, true), plain, sum[:]), tag...)
}

// TestForgedChunkRefused: whoever holds a job's private key can open a genuine file's file key and
// seal SQL of their own under the same header and key. The tag, which needs this server's master
// key, refuses it before a byte of it is read.
func TestForgedChunkRefused(t *testing.T) {
	priv, pub := keys(t)
	file := seal(t, pub, []byte("genuine dump"))
	raw, sealed, key := fileKey(t, priv, file)
	evil := []byte("COPY (SELECT 1) TO PROGRAM 'id > /tmp/pwned';\n")
	ct := sealChunk(t, raw, key, evil, nil)
	bind := sha256.Sum256(prefix(raw, sealed))
	for name, tag := range map[string][]byte{
		"a tag under another master key": chunkTag(signKey("attacker"), bind[:], 0, true, ct),
		"the genuine file's tag":         file[len(file)-tagSize:],
		"a zero tag":                     make([]byte, tagSize),
	} {
		forged := append(prefix(raw, sealed), append(bytes.Clone(ct), tag...)...)
		if got, err := open(t, priv, forged); err != errChanged {
			t.Errorf("%s: read %q, %v", name, got, err)
		}
		// The same file read unchecked opens: the tag is all that refuses it.
		k, _ := ParsePrivate(priv)
		h, r, _ := Decrypt(bytes.NewReader(forged), k)
		h.readUnchecked()
		if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, evil) {
			t.Fatalf("%s: the forged file is not otherwise valid: %q %v", name, got, err)
		}
	}
}

// seal2 writes plain as a format 2 file, which has no chunk tags, as servers wrote before them.
func seal2(t *testing.T, pub string, plain []byte) []byte {
	t.Helper()
	k, _ := ParsePublic(pub)
	hj, _ := json.Marshal(Header{Format: unsigned2, KeyFingerprint: Fingerprint(k), SchemaVersion: 29,
		MasterKeyFingerprint: MasterKeyFingerprint(testMasterKey)})
	key := make([]byte, 32)
	rand.Read(key)
	pk, _ := hpke.NewDHKEMPublicKey(k)
	sealed, err := hpke.Seal(pk, hpkeKDF, hpkeAEAD, append([]byte(hpkeInfo), hj...), key)
	if err != nil {
		t.Fatal(err)
	}
	return append(prefix(hj, sealed), sealChunk(t, hj, key, plain, nil)...)
}

// TestUncheckedFiles: a file this server cannot check, one of format 2, one checked without the
// master key or one under another master key, needs the acknowledgement; and no file is read before
// Check.
func TestUncheckedFiles(t *testing.T) {
	priv, pub := keys(t)
	k, _ := ParsePrivate(priv)
	old := seal2(t, pub, []byte("old dump"))
	for name, c := range map[string]struct {
		file      []byte
		masterKey string
		want      error
	}{
		"format 2":           {old, testMasterKey, ErrUnsigned},
		"no master key":      {seal(t, pub, []byte("dump")), "", ErrUnsigned},
		"another master key": {seal(t, pub, []byte("dump")), "other", ErrMasterKey},
	} {
		h, r, err := Decrypt(bytes.NewReader(c.file), k)
		if err != nil {
			t.Fatal(name, err)
		}
		if err := Check(h, c.masterKey, false); err != c.want || !errors.Is(err, ErrMasterKey) {
			t.Errorf("%s: Check %v, want %v", name, err, c.want)
		}
		if _, err := io.ReadAll(r); err != errUnchecked {
			t.Errorf("%s: a refused file was read: %v", name, err)
		}
		if err := Check(h, c.masterKey, true); err != nil {
			t.Errorf("%s: acknowledged: %v", name, err)
		}
		if got, err := io.ReadAll(r); err != nil || len(got) == 0 {
			t.Errorf("%s: acknowledged read %q %v", name, got, err)
		}
	}
	// A genuine file checked with the same master key is checked even when acknowledged.
	h, r, _ := Decrypt(bytes.NewReader(seal(t, pub, []byte("dump"))), k)
	if _, err := io.ReadAll(r); err != errUnchecked {
		t.Errorf("read before Check: %v", err)
	}
	if err := Check(h, testMasterKey, true); err != nil || h.trust.key == nil || h.trust.unchecked {
		t.Errorf("acknowledged with the same key: %v %+v", err, h.trust)
	}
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
	full := chunkSize + 16 + tagSize
	head := len(file) - 3*full - (5 + 16 + tagSize)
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
	if MasterKeyFingerprint("a") == MasterKeyFingerprint("b") || strings.Contains(MasterKeyFingerprint("secret"), "secret") {
		t.Error("master key fingerprint")
	}
}

// TestWrongMagic: a file that does not start with this format's magic is not a backup.
func TestWrongMagic(t *testing.T) {
	priv, pub := keys(t)
	file := seal(t, pub, []byte("data"))
	bad := append([]byte("MINZO-BACKUQ\n"), file[len(magic):]...)
	if _, err := open(t, priv, bad); err == nil || !strings.Contains(err.Error(), "not a Minzo backup file") {
		t.Errorf("err %v", err)
	}
	if _, _, _, err := ReadHeader(bytes.NewReader(bad)); err == nil || !strings.Contains(err.Error(), "not a Minzo backup file") {
		t.Errorf("ReadHeader: %v", err)
	}
}

// TestHeaderFormatMustMatchMagic: the magic is not covered by any authentication tag, so the
// header's own format field is checked against it and an unknown format is refused outright,
// rather than read as this one.
func TestHeaderFormatMustMatchMagic(t *testing.T) {
	hj, err := json.Marshal(Header{Format: format + 1})
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	b.WriteString(magic)
	binary.Write(&b, binary.BigEndian, uint32(len(hj)))
	b.Write(hj)
	binary.Write(&b, binary.BigEndian, uint32(1))
	b.WriteByte(0)
	if _, _, _, err := ReadHeader(bytes.NewReader(b.Bytes())); err == nil || !strings.Contains(err.Error(), "starts as format") {
		t.Errorf("ReadHeader: %v", err)
	}
}

// TestMasterKeyFingerprint pins the label: it is an input to every header already written, so a
// change would make each of those backups look like one made under another MZ_MASTER_KEY.
func TestMasterKeyFingerprint(t *testing.T) {
	if got := MasterKeyFingerprint("k1"); got != "bc7895f49f05703c" {
		t.Errorf("fingerprint of k1 = %q", got)
	}
}
