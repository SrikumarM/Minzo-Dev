// SPDX-License-Identifier: Apache-2.0

// LinuxDeb822Repository adds or removes an apt repository written as a deb822 .sources file.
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
		return run(r, sys{root: "/", isRoot: func() bool { return os.Geteuid() == 0 }, get: download})
	})
}

const maxKey = 1 << 20

// download fetches a key of at most maxKey bytes; a redirect to anything but https is refused.
func download(url string) ([]byte, error) {
	resp, err := httpget.Do(url, httpget.Options{Timeout: time.Minute})
	if resp != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return nil, err
	}
	if resp.Request.URL.Scheme != "https" {
		return nil, fmt.Errorf("%s was redirected to %s, which is not https", url, resp.Request.URL.Redacted())
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxKey+1))
	if err == nil && len(b) > maxKey {
		err = fmt.Errorf("%s returned more than %d bytes", url, maxKey)
	}
	return b, err
}
