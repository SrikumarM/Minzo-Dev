// SPDX-License-Identifier: Apache-2.0

// LinuxAptKey adds or removes an OpenPGP key that apt trusts, written with gpg into a keyring file.
package main

import (
	"fmt"
	"io"
	"os"
	"time"

	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error {
		return run(r, system{
			gpg:   gnupg{},
			fetch: fetch,
			root:  func() bool { return os.Geteuid() == 0 },
		})
	})
}

// fetch downloads a key of at most maxKey bytes.
func fetch(url string, insecure bool) ([]byte, error) {
	resp, err := httpget.Do(url, httpget.Options{Insecure: insecure, HTTPSOnly: true, Timeout: 2 * time.Minute})
	if resp != nil {
		defer resp.Body.Close() // also open on a status error
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxKey+1))
	if err == nil && len(b) > maxKey {
		err = fmt.Errorf("%s sent more than %d bytes, which is no key", url, maxKey)
	}
	return b, err
}
