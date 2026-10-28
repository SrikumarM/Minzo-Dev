// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// FtpTransfer@1 (docs/tasks/FtpTransfer.md, ADR 0028) drives curl, one FTP session per curl run:
// one for the commands after login and the listing of the remote folder, one per subfolder a
// clean walks, one for the deletes and one for the upload.
// shortcut: a clean reads folders with MLSD, so a server that answers only LIST cannot be cleaned,
// and the custom commands go in the first session, not the upload session; parse LIST output and
// keep one FTP connection open when a server needs either (TD-167).
func init() {
	taskRunners["FtpTransfer@1"] = runFtpTransfer
}

func runFtpTransfer(_ context.Context, s *stepRun) (string, error) {
	var server string
	var auth protocol.ConnectionAuth
	if strings.EqualFold(inputOr(s, "credentialsOption", "serviceEndpoint"), "inputs") {
		server, auth = s.inputs["serverUrl"], protocol.ConnectionAuth{Username: s.inputs["username"], Password: s.inputs["password"]}
		s.m.Add(auth.Secrets()...)
	} else {
		c, err := s.connection("serverEndpoint", "generic")
		if err == nil && c == nil {
			err = errors.New("the input serverEndpoint is required when credentialsOption = serviceEndpoint")
		}
		if err != nil {
			return "", err
		}
		server, auth = c.URL, c.Auth
	}
	if auth.Token != "" {
		return "", errors.New("an FTP login takes a user name and password, and the connection holds a token")
	}
	u, err := url.Parse(strings.TrimSpace(server))
	if err != nil || u.Host == "" || u.Scheme != "ftp" && u.Scheme != "ftps" {
		return "", fmt.Errorf("'%s' is not an ftp:// or ftps:// URL", server)
	}
	root, err := inputPath(s, "rootDirectory")
	if err != nil {
		return "", err
	}
	patterns := inputOr(s, "filePatterns", "**")
	files, err := globFind(root, patterns, false, true)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", fmt.Errorf("no file under %s matches '%s'", root, strings.Join(lines(patterns), "', '"))
	}
	// curl's ftps:// is implicit FTPS; the page's ftps:// is explicit FTPS that TLS must protect.
	scheme, tls := "ftp", []string{"--ssl"}
	switch {
	case boolInput(s, "implicitFTPS", false):
		scheme, tls = "ftps", nil
	case u.Scheme == "ftps":
		tls = []string{"--ssl-reqd"}
	}
	if boolInput(s, "trustSSL", false) {
		tls = append(tls, "--insecure")
	}
	base := &url.URL{Scheme: scheme, Host: u.Host}
	remote := inputOr(s, "remoteDirectory", "/upload/$(Build.BuildId)/")
	preserve := boolInput(s, "preservePaths", false)
	var uploads []string // upload-file and url lines of the curl config
	dest := map[string]string{}
	for _, f := range files {
		rel, err := filepath.Rel(root, f)
		if err != nil {
			return "", err
		}
		if rel = filepath.ToSlash(rel); !preserve {
			rel = path.Base(rel)
		}
		to := path.Join(remote, rel)
		if prev, dup := dest[to]; dup {
			return "", fmt.Errorf("%s and %s would both be uploaded to %s; set preservePaths: true or narrow filePatterns", prev, f, to)
		}
		dest[to] = f
		uploads = append(uploads, "upload-file = "+curlQuote(f), "url = "+curlQuote(ftpURL(base, to, "")))
	}
	curl, err := stepLookPath(s, "curl")
	if err != nil {
		return "", err
	}
	var utf8 []string
	if boolInput(s, "enableUtf8", false) {
		// The leading * lets the session go on when a server refuses OPTS UTF8, as one that is
		// always UTF-8 may.
		utf8 = []string{"quote = " + curlQuote("*OPTS UTF8 ON")}
	}
	// session runs one curl FTP session with the config lines extra and arguments args.
	session := func(extra []string, args ...string) ([]string, procResult, error) {
		cfg, err := writeCurlConfig(s, auth, append(slices.Clone(utf8), extra...))
		if err != nil {
			return nil, procResult{}, err
		}
		defer os.Remove(cfg)
		argv := append(append([]string{curl, "--silent", "--show-error", "-K", cfg}, tls...), args...)
		s.command(argv)
		return capture(s, argv, s.env)
	}
	var quotes []string
	for _, c := range lines(s.inputs["customCmds"]) {
		quotes = append(quotes, "quote = "+curlQuote(c))
	}
	clean := boolInput(s, "clean", false)
	cleanContents := !clean && boolInput(s, "cleanContents", false)
	if (clean || cleanContents) && !ftpCleanable(remote) {
		return "", fmt.Errorf("refusing to clean the remote folder '%s': it is the server's root or has an empty, '.' or '..' part", remote)
	}
	if len(quotes) > 0 || clean || cleanContents {
		// curl sends quote commands after login, before it changes folder for the transfer.
		args := []string{"--list-only", ftpURL(base, "", "/")}
		if clean || cleanContents {
			args = []string{"--request", "MLSD", ftpURL(base, remote, "/")}
		}
		out, r, err := session(quotes, args...)
		switch {
		case err != nil:
			return "", err
		case r.exitCode == 9 && (clean || cleanContents): // CWD refused: missing, or not the user's to open
			missing, err := ftpMissing(session, base, remote)
			if err != nil {
				return "", err
			}
			if !missing {
				return "", fmt.Errorf("the server refused to open the remote folder %s, so it cannot be cleaned", remote)
			}
			s.log("The remote folder " + remote + " does not exist, so there is nothing to clean")
		case r.exitCode != 0 && (clean || cleanContents):
			return "", fmt.Errorf("curl exited with code %d while listing %s with MLSD", r.exitCode, remote)
		case r.exitCode != 0:
			return "", fmt.Errorf("curl exited with code %d", r.exitCode)
		case clean || cleanContents:
			var dels []string
			if err := ftpWalk(session, base, remote, out, &dels); err != nil {
				return "", err
			}
			if d := path.Clean(remote); clean && d != "/" && d != "." {
				dels = append(dels, "quote = "+curlQuote("RMD "+d))
			}
			if len(dels) > 0 {
				s.log(fmt.Sprintf("Deleting %d remote items under %s", len(dels), remote))
				if _, r, err := session(dels, "--list-only", ftpURL(base, "", "/")); err != nil {
					return "", err
				} else if r.exitCode != 0 {
					return "", fmt.Errorf("curl exited with code %d while cleaning %s", r.exitCode, remote)
				}
			}
		}
	}
	s.log(fmt.Sprintf("Uploading %d files to %s", len(files), remote))
	// Without --fail-early curl goes on after a failed file and exits with the last file's code.
	_, r, err := session(uploads, "--ftp-create-dirs", "--fail-early")
	if err != nil {
		return "", err
	}
	if r.exitCode != 0 {
		return "", fmt.Errorf("curl exited with code %d", r.exitCode)
	}
	return protocol.Succeeded, nil
}

// ftpWalk adds a delete command to dels for every item that the MLSD lines of folder dir list:
// files first, then each subfolder after what it holds.
func ftpWalk(session func([]string, ...string) ([]string, procResult, error), base *url.URL, dir string, listing []string, dels *[]string) error {
	for _, l := range listing {
		facts, name, ok := strings.Cut(l, " ")
		if !ok || name == "." || name == ".." {
			continue
		}
		p := path.Join(dir, name)
		switch ftpType(facts) {
		case "cdir", "pdir":
		case "dir":
			out, r, err := session(nil, "--request", "MLSD", ftpURL(base, p, "/"))
			if err == nil && r.exitCode != 0 {
				err = fmt.Errorf("curl exited with code %d while listing %s", r.exitCode, p)
			}
			if err == nil {
				err = ftpWalk(session, base, p, out, dels)
			}
			if err != nil {
				return err
			}
			*dels = append(*dels, "quote = "+curlQuote("RMD "+p))
		default:
			*dels = append(*dels, "quote = "+curlQuote("DELE "+p))
		}
	}
	return nil
}

// ftpMissing reports whether the remote folder dir does not exist. curl's code 9, a refused CWD,
// also comes from a folder the user may not open, so the parent's MLSD must succeed and lack
// dir's name; a parent refused in turn is checked the same way.
func ftpMissing(session func([]string, ...string) ([]string, procResult, error), base *url.URL, dir string) (bool, error) {
	dir = path.Clean(dir)
	parent, name := path.Dir(dir), path.Base(dir)
	if parent == "." {
		parent = "" // the login folder
	}
	out, r, err := session(nil, "--request", "MLSD", ftpURL(base, parent, "/"))
	switch {
	case err != nil:
		return false, err
	case r.exitCode == 9 && parent != "" && parent != "/":
		return ftpMissing(session, base, parent)
	case r.exitCode != 0:
		return false, fmt.Errorf("curl exited with code %d while listing %s", r.exitCode, cmp.Or(parent, "the login folder"))
	}
	for _, l := range out {
		if _, n, ok := strings.Cut(l, " "); ok && n == name {
			return false, nil
		}
	}
	return true, nil
}

// ftpCleanable reports whether the remote folder dir names a folder below the root, with no
// empty, '.' or '..' part: an empty macro in '/sites/$(name)/' would clean all of /sites.
func ftpCleanable(dir string) bool {
	inner := strings.TrimSuffix(strings.TrimPrefix(dir, "/"), "/")
	return inner != "" && !slices.ContainsFunc(strings.Split(inner, "/"), func(p string) bool { return p == "" || p == "." || p == ".." })
}

// ftpType is the type fact of an MLSD line's facts, lower case.
func ftpType(facts string) string {
	for f := range strings.SplitSeq(facts, ";") {
		if k, v, ok := strings.Cut(f, "="); ok && strings.EqualFold(k, "type") {
			return strings.ToLower(v)
		}
	}
	return ""
}

// ftpURL is the URL of remote path p on the server of base, plus suffix. curl reads a URL path as
// relative to the login folder, so an absolute p starts with %2F.
func ftpURL(base *url.URL, p, suffix string) string {
	segs := strings.Split(strings.Trim(p, "/"), "/")
	for i := range segs {
		segs[i] = url.PathEscape(segs[i])
	}
	u := base.Scheme + "://" + base.Host + "/"
	if strings.HasPrefix(p, "/") {
		u += "%2F"
	}
	u += strings.Join(segs, "/")
	if suffix != "" && !strings.HasSuffix(u, suffix) {
		u += suffix
	}
	return u
}
