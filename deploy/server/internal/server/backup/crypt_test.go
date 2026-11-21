// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"bytes"
	"crypto/rand"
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
// change would make each of those backups look like one made under another CI_MASTER_KEY.
func TestMasterKeyFingerprint(t *testing.T) {
	if got := MasterKeyFingerprint("k1"); got != "bc7895f49f05703c" {
		t.Errorf("fingerprint of k1 = %q", got)
	}
}
