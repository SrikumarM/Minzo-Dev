// SPDX-License-Identifier: Apache-2.0

package dnfcore

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
)

// Machine is the real machine the agent runs on.
func Machine() System {
	return System{
		Query:      query,
		Exec:       execLogged,
		Has:        func(name string) bool { _, err := exec.LookPath(name); return err == nil },
		Root:       os.Geteuid() == 0,
		LockHolder: lockHolder,
		Sleep:      time.Sleep,
		Download:   download,
		TempDir: func() (string, error) {
			return os.MkdirTemp(os.Getenv("MZ_TEMP"), "dnf-download-")
		},
	}
}

// env is the task's environment with messages in English, which the output parsing relies on.
func env() []string { return append(os.Environ(), "LC_ALL=C") }

// query runs a program without a terminal; a non-zero exit returns its code and its stderr as the error.
func query(name string, args ...string) (string, int, error) {
	c := exec.Command(name, args...)
	c.Env = env()
	out, err := c.Output()
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		msg := strings.TrimSpace(string(ee.Stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(out))
		}
		if len(msg) > 2000 {
			msg = "..." + msg[len(msg)-2000:]
		}
		return string(out), ee.ExitCode(), fmt.Errorf("%s %s: exit code %d: %s", name, strings.Join(args, " "), ee.ExitCode(), msg)
	case err != nil:
		return "", -1, err
	}
	return string(out), 0, nil
}

// execLogged runs a changing program with its output going to the step log line by line.
func execLogged(name string, args ...string) error {
	log := &task.LineLog{}
	c := exec.Command(name, args...)
	c.Env = env()
	c.Stdout, c.Stderr = log, log
	err := c.Run()
	log.Flush()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return fmt.Errorf("%s exited with code %d: see the log above", name, ee.ExitCode())
	}
	return err
}

// lockFiles are the files in which dnf 4 writes the process id of the process holding each of its locks.
var lockFiles = []string{"var/lib/dnf/rpmdb_lock.pid", "var/cache/dnf/metadata_lock.pid", "var/cache/dnf/download_lock.pid", "var/log/log_lock.pid"}

func lockHolder(root string) int {
	for _, f := range lockFiles {
		b, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil || pid <= 0 || pid == os.Getpid() {
			continue
		}
		// dnf leaves the file behind; only a live process holds the lock.
		if _, err := os.Stat("/proc/" + strconv.Itoa(pid)); err == nil {
			return pid
		}
	}
	return 0
}

var safeFile = regexp.MustCompile(`[^A-Za-z0-9._+~-]`)

// maxDownload bounds one downloaded package.
const maxDownload = 4 << 30

// download fetches an .rpm over https into dir. verify false skips the server certificate check. A redirect
// to plain http is refused, as the file is installed without a signature check.
func download(rawURL, dir string, verify bool) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	base := safeFile.ReplaceAllString(path.Base(u.Path), "_")
	if !strings.HasSuffix(base, ".rpm") || strings.HasPrefix(base, ".") {
		return "", fmt.Errorf("the URL does not end in an .rpm file name")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if !verify {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	client := &http.Client{Transport: tr, Timeout: 30 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("refusing the redirect to %s: only https is allowed", req.URL.Redacted())
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}}
	resp, err := client.Get(rawURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the server answered %s", resp.Status)
	}
	// A folder per download, so two URLs with the same file name do not clash.
	sub, err := os.MkdirTemp(dir, "u-")
	if err != nil {
		return "", err
	}
	p := filepath.Join(sub, base)
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, maxDownload+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxDownload {
		err = fmt.Errorf("the file is larger than %d bytes", int64(maxDownload))
	}
	if err != nil {
		os.Remove(p)
		return "", err
	}
	return p, nil
}
