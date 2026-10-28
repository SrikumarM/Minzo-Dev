// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// opensslCiphers are the openssl enc ciphers FileDecrypt@1 reads, all in CBC mode: key size,
// block size and the block cipher.
var opensslCiphers = map[string]struct {
	key, block int
	make       func([]byte) (cipher.Block, error)
}{
	"aes-128-cbc":  {16, aes.BlockSize, aes.NewCipher},
	"aes-192-cbc":  {24, aes.BlockSize, aes.NewCipher},
	"aes-256-cbc":  {32, aes.BlockSize, aes.NewCipher},
	"des3":         {24, des.BlockSize, des.NewTripleDESCipher},
	"des-ede3-cbc": {24, des.BlockSize, des.NewTripleDESCipher},
}

// runFileDecrypt decrypts inFile into outFile (docs/tasks/FileDecrypt.md) in the agent's own code,
// so the agent needs no openssl binary.
func runFileDecrypt(_ context.Context, s *stepRun) (string, error) {
	dir := s.workDir
	if wd := s.inputs["workingDirectory"]; wd != "" {
		dir = s.underWorkDir(wd)
	}
	at := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(dir, p)
	}
	in := at(s.inputs["inFile"])
	out := in + ".out"
	if o := s.inputs["outFile"]; o != "" {
		out = at(o)
	}
	data, err := os.ReadFile(in)
	if err != nil {
		return "", err
	}
	plain, err := opensslDecrypt(inputOr(s, "cipher", "des3"), s.inputs["passphrase"], data)
	if err != nil {
		return "", fmt.Errorf("decrypt %s: %w", in, err)
	}
	if err := os.WriteFile(out, plain, 0o600); err != nil {
		return "", err
	}
	s.log(fmt.Sprintf("Decrypted %s to %s", in, out))
	return protocol.Succeeded, nil
}

// opensslDecrypt reverses `openssl enc -<name> -pass pass:<pass>` with the defaults of OpenSSL 1.1
// and later: the key and IV come from EVP_BytesToKey with SHA-256 and one round, over the
// passphrase and the 8-byte salt after "Salted__" (no salt when the data has no such header).
// shortcut: no -pbkdf2 or -md md5 files, add a key-derivation input when a pipeline needs them (TD-148).
func opensslDecrypt(name, pass string, data []byte) ([]byte, error) {
	c, ok := opensslCiphers[strings.ToLower(name)]
	if !ok {
		names := make([]string, 0, len(opensslCiphers))
		for n := range opensslCiphers {
			names = append(names, n)
		}
		slices.Sort(names)
		return nil, fmt.Errorf("the cipher %s is not supported; use one of %s", name, strings.Join(names, ", "))
	}
	var salt []byte
	if rest, ok := bytes.CutPrefix(data, []byte("Salted__")); ok {
		if len(rest) < 8 {
			return nil, errors.New("the file ends inside its salt")
		}
		salt, data = rest[:8], rest[8:]
	}
	var keyIV, d []byte
	for len(keyIV) < c.key+c.block {
		h := sha256.New()
		h.Write(d)
		h.Write([]byte(pass))
		h.Write(salt)
		d = h.Sum(nil)
		keyIV = append(keyIV, d...)
	}
	block, err := c.make(keyIV[:c.key])
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data)%c.block != 0 {
		return nil, fmt.Errorf("the data is not a whole number of %d-byte blocks: not a file openssl enc wrote with %s", c.block, name)
	}
	plain := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, keyIV[c.key:c.key+c.block]).CryptBlocks(plain, data)
	n := int(plain[len(plain)-1])
	if n == 0 || n > c.block || !bytes.Equal(plain[len(plain)-n:], bytes.Repeat([]byte{byte(n)}, n)) {
		return nil, errors.New("bad decrypt: the passphrase or the cipher is wrong")
	}
	return plain[:len(plain)-n], nil
}
