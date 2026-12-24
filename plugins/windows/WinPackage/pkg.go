// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// entry is a product's key under the Uninstall keys of HKLM.
type entry struct {
	Name, Version, QuietUninstall string
	MSI                           bool
}

// machine finds installed products and runs installers. Find returns nil when id is not installed.
// Exec runs a whole command line as written, its program first, and returns the exit code.
type machine interface {
	Find(id string) (*entry, error)
	Exec(cmdline string) (code int, err error)
}

// fetcher downloads an https URL into dir and returns the file's path.
type fetcher func(rawURL, dir string) (string, error)

var guid = regexp.MustCompile(`^\{?[0-9A-Fa-f]{8}-(?:[0-9A-Fa-f]{4}-){3}[0-9A-Fa-f]{12}\}?$`)

func run(r *task.Run, m machine, fetch fetcher) error {
	id, err := task.Required("productId")
	if err != nil {
		return err
	}
	if err := check.Line("productId", id); err != nil {
		return err
	}
	if strings.ContainsAny(id, `\/`) || len(id) > 255 {
		return fmt.Errorf("the input productId is %q; it is a key name, without \\ or /, of at most 255 characters", id)
	}
	if guid.MatchString(id) {
		id = "{" + strings.ToUpper(strings.Trim(id, "{}")) + "}"
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	codes, err := returnCodes()
	if err != nil {
		return err
	}
	src, args := task.Input("path"), task.Input("arguments")
	if err := check.Line("arguments", args); err != nil {
		return err
	}
	isURL, msi, err := installer(src, state)
	if err != nil {
		return err
	}
	shown := src
	if u, err := url.Parse(src); isURL && err == nil {
		shown = u.Redacted()
	}
	e, err := m.Find(id)
	if err != nil {
		return err
	}
	if e != nil {
		task.Log("Product %s: installed (%s %s)", id, e.Name, e.Version)
	} else {
		task.Log("Product %s: not installed", id)
	}

	restart := false
	// check runs a command line and turns its exit code into an error or a restart.
	check := func(cmdline string) error {
		task.Log("Running: %s", cmdline)
		code, err := m.Exec(cmdline)
		if err != nil {
			return err
		}
		task.Log("Exit code %d", code)
		if !slices.Contains(codes, code) {
			return fmt.Errorf("exit code %d is not one of the expected return codes %v", code, codes)
		}
		restart = restart || code == 3010
		return nil
	}
	switch {
	case state == "present" && e == nil:
		if _, err := os.Stat(src); !isURL && err != nil {
			return fmt.Errorf("the installer %s cannot be read: %w", src, err)
		}
		err = r.Change("install "+id+" from "+shown, func() error {
			file := src
			if isURL {
				dir := os.Getenv("MZ_TEMP")
				if dir == "" {
					dir = os.TempDir()
				}
				task.Log("Downloading %s", shown)
				var err error
				if file, err = fetch(src, dir); err != nil {
					return err
				}
			}
			cmdline := `"` + file + `"`
			if msi {
				cmdline = `msiexec.exe /i "` + file + `" /qn /norestart`
			}
			if args != "" {
				cmdline += " " + args
			}
			if err := check(cmdline); err != nil {
				return err
			}
			// A wrong productId would make every later run install the package again.
			if again, err := m.Find(id); err != nil || again == nil {
				return fmt.Errorf("the installer succeeded, but %s is still not listed under the Uninstall keys: is the productId right? (%v)", id, err)
			}
			return nil
		})
	case state == "absent" && e != nil:
		// The id goes into the msiexec command line, so only a product code may stand there.
		if e.MSI && !guid.MatchString(id) {
			return fmt.Errorf("the input productId is %q; an MSI product is removed by its product code, a GUID such as {0AB1C2D3-1111-2222-3333-444455556666}", id)
		}
		cmdline := "msiexec.exe /x " + id + " /qn /norestart"
		if !e.MSI {
			if e.QuietUninstall == "" {
				return fmt.Errorf("%s has no QuietUninstallString under its Uninstall key, so it cannot be removed without a prompt; remove it with a script step", id)
			}
			cmdline = e.QuietUninstall
		}
		err = r.Change("remove "+id+" with "+cmdline, func() error { return check(cmdline) })
	}
	if err != nil {
		return err
	}
	if restart {
		task.Warning("A restart is needed to finish the change; this task does not restart the machine")
	}
	task.SetOutput("restartNeeded", strconv.FormatBool(restart))
	return nil
}

func returnCodes() ([]int, error) {
	list := task.List("expectedReturnCodes")
	if len(list) == 0 {
		list = []string{"0", "3010"}
	}
	var codes []int
	for _, s := range list {
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, fmt.Errorf("the input expectedReturnCodes holds %q, not an integer", s)
		}
		codes = append(codes, n)
	}
	return codes, nil
}

// installer checks the path input: an https URL or a local file, ending in .msi or .exe.
func installer(src, state string) (isURL, msi bool, err error) {
	if src == "" {
		if state == "present" {
			return false, false, errors.New("the input path is required when state is present")
		}
		return false, false, nil
	}
	name := src
	if u, perr := url.Parse(src); perr == nil && u.Scheme != "" && len(u.Scheme) > 1 {
		if u.Scheme != "https" {
			return false, false, fmt.Errorf("the input path is %q; a URL must start with https://", src)
		}
		if u.Host == "" || u.User != nil {
			return false, false, fmt.Errorf("the input path is %q; a URL needs a host and no user name or password in it", u.Redacted())
		}
		if name, err = urlFile(u); err != nil {
			return false, false, err
		}
		isURL = true
	} else if err := check.Path("path", src); err != nil {
		return false, false, err
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".msi":
		return isURL, true, nil
	case ".exe":
		return isURL, false, nil
	}
	return false, false, fmt.Errorf("the input path is %q; it must name a .msi or .exe file", src)
}

// urlFile is the file name at the end of an installer URL. The path is percent-decoded, so %5C
// gives a \ that Windows reads as a folder break: such a name could leave the download folder.
func urlFile(u *url.URL) (string, error) {
	name := path.Base(u.Path)
	if name == "." || name == ".." || name == "/" || strings.ContainsAny(name, `\:`) {
		return "", fmt.Errorf("the input path is %q; the URL must end in a plain file name, without \\ or :", u.Redacted())
	}
	return name, nil
}

// download saves an https URL into a new folder under dir, following https redirects only.
func download(rawURL, dir string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	name, err := urlFile(u)
	if err != nil {
		return "", err
	}
	c := &http.Client{Timeout: time.Hour, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 10 {
			return fmt.Errorf("refusing the redirect to %s", req.URL.Redacted())
		}
		return nil
	}}
	resp, err := c.Get(rawURL)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", u.Redacted(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: %s", u.Redacted(), resp.Status)
	}
	sub, err := os.MkdirTemp(dir, "WinPackage-")
	if err != nil {
		return "", err
	}
	file := filepath.Join(sub, name)
	f, err := os.Create(file)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return "", fmt.Errorf("download %s: %w", u.Redacted(), err)
	}
	return file, f.Close()
}
