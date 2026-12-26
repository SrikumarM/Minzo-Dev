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
// Format 3 adds a tag after each sealed chunk: an HMAC-SHA256, under a key derived from
// MZ_MASTER_KEY, of the SHA-256 of everything before the chunks, the chunk's nonce and its sealed
// bytes. The file key does not prove who wrote a file: whoever holds the job's private key opens
// it, and anyone with the public key can seal a new one. The tag does, so a restore runs the SQL
// of a file this server wrote and nothing else (Check). Format 2 files, which have no tags, are
// still read, but restore only when the caller accepts them unchecked.
//
// The strings below are cryptographic inputs, not labels, so the format number names the whole set:
// a reader that knows format 3 knows these values and no others.
const (
	magic     = "MINZO-BACKUP\n"
	format    = 3
	unsigned2 = 2 // the format before chunk tags
	chunkSize = 64 << 10
	maxHeader = 64 << 10
	hpkeInfo  = "minzo backup v2\n"
	pubPrefix = "minzo-backup-public:"
	keyPrefix = "minzo-backup-private:"
	// masterLabel is the HMAC label of MasterKeyFingerprint.
	masterLabel = "minzo backup master key fingerprint"
	// signLabel is the HMAC label of the key that tags each chunk.
	signLabel = "minzo backup chunk tag key"
	tagSize   = sha256.Size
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
	// Kind is "audit" for an audit log backup, whose body is JSON lines of AuditRecord holding the
	// chain sequences FromSeq..ToSeq; empty is a database backup, a pg_dump archive.
	Kind    string `json:"kind,omitempty"`
	FromSeq int64  `json:"fromSeq,omitempty"`
	ToSeq   int64  `json:"toSeq,omitempty"`

	trust *trust // shared with the reader Decrypt returned; Check sets it
}

// trust is what Check decided about a file Decrypt opened: the key its chunk tags must verify
// under, or that the caller reads it unchecked. Until one is set, the reader refuses to read, so
// no caller can run a file's SQL without Check.
type trust struct {
	key       []byte
	unchecked bool
}

func (h Header) arm(key []byte) {
	if h.trust != nil {
		h.trust.key = key
	}
}

func (h Header) readUnchecked() {
	if h.trust != nil {
		h.trust.unchecked = true
	}
}

// signKey is the key of the chunk tags of a server whose MZ_MASTER_KEY is masterKey.
func signKey(masterKey string) []byte {
	m := hmac.New(sha256.New, []byte(masterKey))
	m.Write([]byte(signLabel))
	return m.Sum(nil)
}

// chunkTag is the tag of chunk n, whose sealed bytes are ct, in a file whose bytes before the
// chunks hash to bind.
func chunkTag(key, bind []byte, n uint64, final bool, ct []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(bind)
	m.Write(nonce(n, final))
	m.Write(ct)
	return m.Sum(nil)
}

// prefix is the start of a file before its chunks.
func prefix(header, sealed []byte) []byte {
	buf := []byte(magic)
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(header)))
	buf = append(buf, header...)
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(sealed)))
	return append(buf, sealed...)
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

// keyBytes decodes a key's text under its prefix.
func keyBytes(s, prefix string) ([]byte, bool) {
	if rest, ok := strings.CutPrefix(strings.TrimSpace(s), prefix); ok {
		b, err := base64.StdEncoding.DecodeString(rest)
		return b, err == nil
	}
	return nil, false
}

// ParsePublic reads the text form of a public key.
func ParsePublic(s string) (*ecdh.PublicKey, error) {
	b, ok := keyBytes(s, pubPrefix)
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
	b, ok := keyBytes(s, keyPrefix)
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

// MasterKeyFingerprint tells whether two servers share MZ_MASTER_KEY without recording it: an HMAC
// keyed by the master key, of a label belonging to the backup format. It is not the master key and
// cannot be turned back into it.
func MasterKeyFingerprint(masterKey string) string {
	m := hmac.New(sha256.New, []byte(masterKey))
	m.Write([]byte(masterLabel))
	return hex.EncodeToString(m.Sum(nil)[:8])
}

// Encrypt writes the header to w and returns the writer of the plaintext, whose chunks it tags
// under masterKey, the server's MZ_MASTER_KEY. Close writes the final chunk; without it the file is
// truncated and will not decrypt.
func Encrypt(w io.Writer, pub *ecdh.PublicKey, h Header, masterKey string) (io.WriteCloser, error) {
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
	buf := prefix(hj, sealed)
	if _, err := w.Write(buf); err != nil {
		return nil, err
	}
	sum, bind := sha256.Sum256(hj), sha256.Sum256(buf)
	return &writer{w: w, gcm: gcm, aad: sum[:], buf: make([]byte, 0, chunkSize), key: signKey(masterKey), bind: bind[:]}, nil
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
	w         io.Writer
	gcm       cipher.AEAD
	aad       []byte
	buf       []byte
	n         uint64
	out       []byte
	key, bind []byte // of the chunk tags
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
	w.out = append(w.out, chunkTag(w.key, w.bind, w.n, final, w.out)...)
	w.n++
	w.buf = w.buf[:0]
	_, err := w.w.Write(w.out)
	return err
}

var errNotBackup = errors.New("not a Minzo backup file")

// ReadHeader reads the cleartext header and the sealed file key from r, leaving r at the first chunk.
func ReadHeader(r io.Reader) (h Header, raw, sealed []byte, err error) {
	m := make([]byte, len(magic))
	if _, err := io.ReadFull(r, m); err != nil || string(m) != magic {
		return h, nil, nil, errNotBackup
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
	if h.Format != format && h.Format != unsigned2 {
		return h, nil, nil, fmt.Errorf("the backup file starts as format %d but its header says format %d", format, h.Format)
	}
	return h, raw, sealed, nil
}

// Decrypt reads a backup file from r with the private key and returns its header and the reader of
// the plaintext. The reader fails, rather than ends early, when the file is cut short or changed,
// and reads nothing until Check has passed the header.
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
	fileKey, err := hpke.Open(sk, hpkeKDF, hpkeAEAD, append([]byte(hpkeInfo), raw...), sealed)
	if err != nil {
		return h, nil, errors.New("the backup header or its key does not decrypt: the file was changed")
	}
	gcm, err := newGCM(fileKey)
	if err != nil {
		return h, nil, err
	}
	sum, bind := sha256.Sum256(raw), sha256.Sum256(prefix(raw, sealed))
	tags := 0
	if h.Format == format {
		tags = tagSize
	}
	h.trust = &trust{}
	return h, &reader{r: br, gcm: gcm, aad: sum[:], in: make([]byte, chunkSize+gcm.Overhead()+tags), tags: tags, bind: bind[:], trust: h.trust}, nil
}

type reader struct {
	r     io.Reader
	gcm   cipher.AEAD
	aad   []byte
	in    []byte
	out   []byte
	n     uint64
	done  bool
	tags  int    // the size of the tag after each chunk: tagSize, or 0 in format 2
	bind  []byte // what each tag binds the chunk to
	trust *trust
}

var (
	errChanged   = errors.New("the backup file is cut short or was changed")
	errUnchecked = errors.New("the backup was read before its header was checked")
)

func (r *reader) Read(p []byte) (int, error) {
	for len(r.out) == 0 {
		if r.done {
			return 0, io.EOF
		}
		if !r.trust.unchecked && (r.trust.key == nil || r.tags == 0) {
			return 0, errUnchecked
		}
		k, err := io.ReadFull(r.r, r.in)
		final := err != nil // a short chunk is the final one
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return 0, err
		}
		if k < r.gcm.Overhead()+r.tags {
			return 0, errChanged
		}
		ct, tag := r.in[:k-r.tags], r.in[k-r.tags:k]
		// The tag is checked before the chunk is opened: the file key does not prove who wrote it.
		if r.trust.key != nil && !hmac.Equal(tag, chunkTag(r.trust.key, r.bind, r.n, final, ct)) {
			return 0, errChanged
		}
		if r.out, err = r.gcm.Open(r.in[:0:0], nonce(r.n, final), ct, r.aad); err != nil {
			return 0, errChanged
		}
		r.n++
		r.done = final
	}
	k := copy(p, r.out)
	r.out = r.out[k:]
	return k, nil
}
