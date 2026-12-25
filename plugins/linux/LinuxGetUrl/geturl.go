// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"time"

	"minzo.dev/plugins/internal/checksum"
	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/linux/internal/urltask"
)

func run(r *task.Run) error {
	c, err := urltask.ReadConn(10)
	if err != nil {
		return err
	}
	dest, err := task.Required("dest")
	if err != nil {
		return err
	}
	if err := urltask.AbsPath("dest", dest); err != nil {
		return err
	}
	force, _, err := task.Bool("force")
	if err != nil {
		return err
	}
	backup, _, err := task.Bool("backup")
	if err != nil {
		return err
	}
	a, err := urltask.ReadAttrs()
	if err != nil {
		return err
	}
	// Every input is checked; a checksum URL is the first request.
	var want *checksum.Checksum
	if v := task.Input("checksum"); v != "" {
		ck, err := checksum.Parse(v, "", path.Base(c.URL.Path), func(raw string) ([]byte, error) { return fetch(c, raw) })
		if err != nil {
			return fmt.Errorf("the input checksum: %w", err)
		}
		want = &ck
	}

	real := dest
	if p, err := filepath.EvalSymlinks(dest); err == nil {
		real = p
	}
	old, err := os.Stat(real)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	existing := err == nil && old.Mode().IsRegular()
	if err == nil && !existing && !old.IsDir() {
		return fmt.Errorf("the dest %s is neither a file nor a folder", dest)
	}
	out := map[string]string{"dest": real, "url": c.URL.Redacted()}
	defer func() {
		for _, k := range []string{"dest", "checksumDest", "checksumSrc", "statusCode", "size", "url", "backupFile"} {
			task.SetOutput(k, out[k])
		}
	}()
	if existing && !force {
		ok := want == nil
		if !ok {
			if ok, err = sameSum(real, *want); err != nil {
				return err
			}
		}
		if ok {
			if want == nil {
				task.Log("%s exists and force is false, so it is not downloaded", real)
			} else {
				task.Log("%s has the wanted %s checksum, so it is not downloaded", real, want.Algo)
			}
			return finish(r, real, a, out)
		}
	}

	target, o := c.URL, c.Opts
	if len(c.Strip) > 0 {
		// shortcut: the final URL is asked twice, once here to find it and once by Download; add the header
		// list to httpget if a server minds.
		resp, err := c.Send(c.URL, o)
		if resp != nil {
			resp.Body.Close()
			if err == nil && resp.Request.URL.String() != c.URL.String() {
				target = resp.Request.URL
				o.Header = o.Header.Clone()
				for _, h := range c.Strip {
					o.Header.Del(h)
				}
				o.Redirects = "none"
			}
		}
		if err != nil {
			return err
		}
	}
	o = c.ForURL(target, o)

	bak := ""
	if backup && existing && !r.CheckOnly {
		// A hard link keeps the old file as it is, owner and all, once the download is renamed over it.
		bak = real + "." + time.Now().Format("20060102T150405.000000") + "~"
		if err := os.Link(real, bak); err != nil {
			if bak, err = textfile.Backup(real); err != nil {
				return needsRoot(err, "back up "+real)
			}
		}
	}
	matches := func(p string) (bool, error) {
		if p == real {
			return false, nil // the existing file, checked above: force or a wrong checksum brought us here
		}
		s, size, err := sha1File(p)
		if err != nil {
			return false, err
		}
		out["checksumSrc"], out["size"] = s, strconv.FormatInt(size, 10)
		if want == nil {
			return true, nil
		}
		ok, err := sameSum(p, *want)
		if err == nil && !ok {
			task.Log("The download does not have the %s checksum %s", want.Algo, want.Hex)
		}
		return ok, err
	}
	o.Private = a.HasMode() // the mode input may be tighter than the default 0644
	dr := &task.Run{CheckOnly: r.CheckOnly}
	file, resp, err := httpget.Download(dr, target.String(), dest, o, matches)
	r.Changed = r.Changed || dr.Changed
	if resp != nil {
		out["statusCode"], out["url"] = strconv.Itoa(resp.StatusCode), resp.Request.URL.Redacted()
	}
	replaced := dr.Changed && err == nil && existing
	if bak != "" {
		if replaced {
			task.Log("Backed up %s to %s", real, bak)
			out["backupFile"] = bak
		} else {
			os.Remove(bak)
		}
	}
	if errors.Is(err, fs.ErrPermission) && r.CheckOnly {
		// Download compares through a temporary file in the folder, which this agent may not write.
		task.Log("Would download %s to %s (checkOnly: cannot compare, the folder is not writable)", target.Redacted(), dest)
		r.Changed = true
		return nil
	}
	if err != nil {
		return needsRoot(err, "write "+dest)
	}
	if replaced && r.CheckOnly && backup {
		task.Log("Would back up %s (checkOnly)", real)
	}
	if replaced && !r.CheckOnly {
		// Download keeps the replaced file's mode, not its owner: give it back unless owner or group is set.
		// Only root can; another agent user gets a warning rather than a step that fails after the change.
		if uid, gid, ok := textfile.Owner(old); ok && os.Geteuid() != 0 && uid != os.Geteuid() {
			task.Warning(fmt.Sprintf("%s now belongs to the agent user, not to user %d: run the agent as root to keep the owner", file, uid))
		} else if ok && os.Geteuid() == 0 {
			if a.UID < 0 {
				a.UID = uid
			}
			if a.GID < 0 {
				a.GID = gid
			}
		}
	}
	return finish(r, file, a, out)
}

// needsRoot gives a permission error the message of the plugin contract.
func needsRoot(err error, what string) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("needs root: run the agent as root to %s: %w", what, err)
	}
	return err
}

// finish applies the owner, group and mode to file and fills in the outputs read from it.
func finish(r *task.Run, file string, a urltask.Attrs, out map[string]string) error {
	out["dest"] = file
	if err := a.Apply(r, file); err != nil {
		return err
	}
	if s, size, err := sha1File(file); err == nil {
		out["checksumDest"] = s
		if out["size"] == "" {
			out["size"] = strconv.FormatInt(size, 10)
		}
	}
	return nil
}

func sha1File(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	s, err := checksum.Sum("sha1", f)
	if err != nil {
		return "", 0, err
	}
	fi, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	return s, fi.Size(), nil
}

func sameSum(p string, want checksum.Checksum) (bool, error) {
	f, err := os.Open(p)
	if err != nil {
		return false, err
	}
	defer f.Close()
	got, err := checksum.Sum(want.Algo, f)
	return got == want.Hex, err
}

// fetch reads a checksum file, with the url input's settings and credentials only for its own host.
func fetch(c *urltask.Conn, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("the checksum URL is not an http or https URL")
	}
	if u.User != nil {
		p, _ := u.User.Password()
		urltask.Secret(p)
	}
	resp, err := c.Send(u, c.Opts)
	if resp != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err == nil && len(data) > 1<<20 {
		err = errors.New("the checksum file is over 1 MiB")
	}
	return data, err
}
