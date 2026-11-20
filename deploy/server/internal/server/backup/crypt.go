// SPDX-License-Identifier: Apache-2.0

// Package backup takes encrypted pg_dump backups of the server's database to S3 destinations and
// restores them (ADR 0047).
package backup

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// The file is: magic, a big-endian uint32 length and the header JSON, a uint32 length and the
// HPKE-sealed file key, then the chunks. Each chunk is chunkSize bytes of plaintext sealed with
// AES-256-GCM under the file key; its nonce is an 11-byte counter and a final flag, and its
// additional data is the SHA-256 of the header, so chunks cannot be dropped, reordered or cut off
// and the header cannot be changed.
//
// The strings below are cryptographic inputs, not labels, so the rename of the product made a new
// format rather than an edit: format 2 is Minzo throughout and the reader still accepts format 1,
// whose values stay here under a V1 name because every backup already taken needs them (ADR 0055).
const (
	magic       = "MINZO-BACKUP\n"
	magicV1     = "AGENTHALL-BACKUP\n"
	format      = 2
	formatV1    = 1
	chunkSize   = 64 << 10
	maxHeader   = 64 << 10
	hpkeInfo    = "minzo backup v2\n"
	hpkeInfoV1  = "agenthall backup v1\n"
	pubPrefix   = "minzo-backup-public:"
	pubPrefixV1 = "agenthall-backup-public:"
	keyPrefix   = "minzo-backup-private:"
	keyPrefixV1 = "agenthall-backup-private:"
	// masterLabel is the HMAC label of MasterKeyFingerprint; the V1 one is still read, because
	// every format 1 header holds its output.
	masterLabel   = "minzo backup master key fingerprint"
	masterLabelV1 = "agenthall backup master key fingerprint"
)

// Header is the cleartext start of a backup file: enough to decide whether, and with which key, a
// restore can go ahead before anything is decrypted.
type Header struct {
	Format               int       `json:"format"`
	KeyFingerprint       string    `json:"keyFingerprint"`
	ServerVersion        string    `json:"serverVersion"`
	SchemaVersion        int       `json:"schemaVersion"`
	SchemaName           string    `json:"schemaName"`
	MasterKeyFingerprint string    `json:"masterKeyFingerprint"`
	CreatedAt            time.Time `json:"createdAt"`
}

var (
	hpkeKDF  = hpke.HKDFSHA256()
	hpkeAEAD = hpke.AES256GCM()
)

// GenerateKey returns a new X25519 key pair as the private and the public key text.
func GenerateKey() (private, public string, err error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return keyPrefix + base64.StdEncoding.EncodeToString(k.Bytes()), EncodePublic(k.PublicKey()), nil
}

// EncodePublic is the text form of a public key that a job stores.
func EncodePublic(k *ecdh.PublicKey) string {
	return pubPrefix + base64.StdEncoding.EncodeToString(k.Bytes())
}

// keyBytes decodes a key's text under the current prefix or the one AgentHall printed: the key is
// the same X25519 bytes either way, so a key file made before the rename still works (ADR 0055).
func keyBytes(s, prefix, prefixV1 string) ([]byte, bool) {
	s = strings.TrimSpace(s)
	for _, p := range []string{prefix, prefixV1} {
		if rest, ok := strings.CutPrefix(s, p); ok {
			b, err := base64.StdEncoding.DecodeString(rest)
			return b, err == nil
		}
	}
	return nil, false
}

// ParsePublic reads the text form of a public key.
func ParsePublic(s string) (*ecdh.PublicKey, error) {
	b, ok := keyBytes(s, pubPrefix, pubPrefixV1)
	if !ok {
		return nil, errors.New("the public key must be the line minzo-server backup keygen printed, starting " + pubPrefix)
	}
	k, err := ecdh.X25519().NewPublicKey(b)
	if err != nil {
		return nil, errors.New("the public key is not an X25519 key")
	}
	return k, nil
}

// ParsePrivate reads a private key file's text.
func ParsePrivate(s string) (*ecdh.PrivateKey, error) {
	b, ok := keyBytes(s, keyPrefix, keyPrefixV1)
	if !ok {
		return nil, errors.New("the private key must be the file minzo-server backup keygen wrote, starting " + keyPrefix)
	}
	k, err := ecdh.X25519().NewPrivateKey(b)
	if err != nil {
		return nil, errors.New("the private key is not an X25519 key")
	}
	return k, nil
}

// Fingerprint names a public key without giving it away: 16 hex digits of its SHA-256.
func Fingerprint(k *ecdh.PublicKey) string {
	sum := sha256.Sum256(k.Bytes())
	return hex.EncodeToString(sum[:8])
}

// MasterKeyFingerprint tells whether two servers share CI_MASTER_KEY without recording it: an HMAC
// keyed by the master key, of the label of the format being judged. The label belongs to the
// format, not to the server: a format 1 header holds the output of the AgentHall label, so judging
// an old backup with the Minzo one would report it as made under another master key. Every format
// but 1 is judged with the current label.
func MasterKeyFingerprint(masterKey string, format int) string {
	label := masterLabel
	if format == formatV1 {
		label = masterLabelV1
	}
	m := hmac.New(sha256.New, []byte(masterKey))
	m.Write([]byte(label))
	return hex.EncodeToString(m.Sum(nil)[:8])
}

// Encrypt writes the header to w and returns the writer of the plaintext. Close writes the final
// chunk; without it the file is truncated and will not decrypt.
func Encrypt(w io.Writer, pub *ecdh.PublicKey, h Header) (io.WriteCloser, error) {
	h.Format, h.KeyFingerprint = format, Fingerprint(pub)
	hj, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	fileKey := make([]byte, 32)
	if _, err := rand.Read(fileKey); err != nil {
		return nil, err
	}
	pk, err := hpke.NewDHKEMPublicKey(pub)
	if err != nil {
		return nil, err
	}
	sealed, err := hpke.Seal(pk, hpkeKDF, hpkeAEAD, append([]byte(hpkeInfo), hj...), fileKey)
	if err != nil {
		return nil, err
	}
	gcm, err := newGCM(fileKey)
	if err != nil {
		return nil, err
	}
	buf := []byte(magic)
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(hj)))
	buf = append(buf, hj...)
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(sealed)))
	buf = append(buf, sealed...)
	if _, err := w.Write(buf); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(hj)
	return &writer{w: w, gcm: gcm, aad: sum[:], buf: make([]byte, 0, chunkSize)}, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func nonce(n uint64, final bool) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint64(b[3:11], n)
	if final {
		b[11] = 1
	}
	return b
}

type writer struct {
	w   io.Writer
	gcm cipher.AEAD
	aad []byte
	buf []byte
	n   uint64
	out []byte
}

// Write seals each full chunk as soon as another byte follows it, so the final chunk is always
// shorter than chunkSize and a reader knows it by its size.
func (w *writer) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		if len(w.buf) == chunkSize {
			if err := w.seal(false); err != nil {
				return total - len(p), err
			}
		}
		k := copy(w.buf[len(w.buf):chunkSize], p)
		w.buf, p = w.buf[:len(w.buf)+k], p[k:]
	}
	return total, nil
}

func (w *writer) Close() error {
	if len(w.buf) == chunkSize {
		if err := w.seal(false); err != nil {
			return err
		}
	}
	return w.seal(true)
}

func (w *writer) seal(final bool) error {
	w.out = w.gcm.Seal(w.out[:0], nonce(w.n, final), w.buf, w.aad)
	w.n++
	w.buf = w.buf[:0]
	_, err := w.w.Write(w.out)
	return err
}

var errNotBackup = errors.New("not a Minzo backup file")

// readMagic reads the file's first bytes and returns the format they name. The shorter magic is
// read first and extended only when it does not match: reading the longer one would swallow four
// bytes of a format 2 file's header length.
func readMagic(r io.Reader) (int, error) {
	m := make([]byte, len(magic))
	if _, err := io.ReadFull(r, m); err != nil {
		return 0, errNotBackup
	}
	if string(m) == magic {
		return format, nil
	}
	rest := make([]byte, len(magicV1)-len(magic))
	if _, err := io.ReadFull(r, rest); err != nil || string(m)+string(rest) != magicV1 {
		return 0, errNotBackup
	}
	return formatV1, nil
}

// infoFor is a format's HPKE info. It is part of the sealing of the file key, so a format 1 file
// opens only under the format 1 info.
func infoFor(format int) string {
	if format == formatV1 {
		return hpkeInfoV1
	}
	return hpkeInfo
}

// ReadHeader reads the cleartext header and the sealed file key from r, leaving r at the first chunk.
func ReadHeader(r io.Reader) (h Header, raw, sealed []byte, err error) {
	magicFormat, err := readMagic(r)
	if err != nil {
		return h, nil, nil, err
	}
	read := func() ([]byte, error) {
		var n uint32
		if err := binary.Read(r, binary.BigEndian, &n); err != nil {
			return nil, err
		}
		if n > maxHeader {
			return nil, errors.New("header too large")
		}
		b := make([]byte, n)
		_, err := io.ReadFull(r, b)
		return b, err
	}
	if raw, err = read(); err == nil {
		sealed, err = read()
	}
	if err != nil {
		return h, nil, nil, fmt.Errorf("backup header: %w", err)
	}
	if err = json.Unmarshal(raw, &h); err != nil {
		return h, nil, nil, fmt.Errorf("backup header: %w", err)
	}
	// The magic is outside the HPKE info and the chunks' additional data, so this check is the only
	// thing binding it to the header: a file that starts as one format and claims another is
	// refused, rather than read as whichever of the two suits it.
	if h.Format != magicFormat {
		return h, nil, nil, fmt.Errorf("the backup file starts as format %d but its header says format %d", magicFormat, h.Format)
	}
	return h, raw, sealed, nil
}

// Decrypt reads a backup file from r with the private key and returns its header and the reader of
// the plaintext. The reader fails, rather than ends early, when the file is cut short or changed.
func Decrypt(r io.Reader, priv *ecdh.PrivateKey) (Header, io.Reader, error) {
	br := bufio.NewReaderSize(r, chunkSize+16)
	h, raw, sealed, err := ReadHeader(br)
	if err != nil {
		return h, nil, err
	}
	if fp := Fingerprint(priv.PublicKey()); fp != h.KeyFingerprint {
		return h, nil, fmt.Errorf("this backup is encrypted for key %s; the private key given is %s", h.KeyFingerprint, fp)
	}
	sk, err := hpke.NewDHKEMPrivateKey(priv)
	if err != nil {
		return h, nil, err
	}
	fileKey, err := hpke.Open(sk, hpkeKDF, hpkeAEAD, append([]byte(infoFor(h.Format)), raw...), sealed)
	if err != nil {
		return h, nil, errors.New("the backup header or its key does not decrypt: the file was changed")
	}
	gcm, err := newGCM(fileKey)
	if err != nil {
		return h, nil, err
	}
	sum := sha256.Sum256(raw)
	return h, &reader{r: br, gcm: gcm, aad: sum[:], in: make([]byte, chunkSize+gcm.Overhead())}, nil
}

type reader struct {
	r    io.Reader
	gcm  cipher.AEAD
	aad  []byte
	in   []byte
	out  []byte
	n    uint64
	done bool
}

var errChanged = errors.New("the backup file is cut short or was changed")

func (r *reader) Read(p []byte) (int, error) {
	for len(r.out) == 0 {
		if r.done {
			return 0, io.EOF
		}
		k, err := io.ReadFull(r.r, r.in)
		final := err != nil // a short chunk is the final one
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return 0, err
		}
		if k < r.gcm.Overhead() {
			return 0, errChanged
		}
		if r.out, err = r.gcm.Open(r.in[:0:0], nonce(r.n, final), r.in[:k], r.aad); err != nil {
			return 0, errChanged
		}
		r.n++
		r.done = final
	}
	k := copy(p, r.out)
	r.out = r.out[k:]
	return k, nil
}
