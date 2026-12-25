// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	precheck "minzo.dev/plugins/windows/internal/ready"
	"minzo.dev/plugins/windows/internal/web"
)

// entry is an installed product: an Uninstall key of HKLM, an applied patch or an app package.
type entry struct {
	Name, Version, QuietUninstall string
	MSI                           bool
	Products                      []string // msp: the product codes the patch is applied to
	FullName                      string   // msix: the package full name
}

// command is one program run: Line is the whole command line as written, its program first; Dir is the
// working folder (empty: the agent's); Wait also waits for the processes the program starts.
type command struct {
	Line, Dir string
	Wait      bool
}

// machine reads the installed state and runs installers. Find returns nil when id is not installed; its
// provider is msp (applied patches), msix (app packages) or anything else (the Uninstall keys).
type machine interface {
	Find(provider, id string) (*entry, error)
	Exec(c command) (code int, err error)
	Appx(file, fullName string) error // adds the package file, or removes the package fullName
	Service(name string) (bool, error)
	FileVersion(file string) (string, error)
	// Ready fails when the agent cannot run an installer or uninstaller; it is checked before such a change, so a
	// refused step reports none. An msix package needs no such check.
	Ready() error
}

// fetcher downloads an https URL into a new folder under dir and returns the file's path.
type fetcher func(rawURL, dir string, o httpget.Options) (string, error)

var (
	guid = regexp.MustCompile(`^\{?[0-9A-Fa-f]{8}-(?:[0-9A-Fa-f]{4}-){3}[0-9A-Fa-f]{12}\}?$`)
	// appxName is a package name as an app manifest allows it; no wildcard reaches Get-AppxPackage.
	appxName    = regexp.MustCompile(`^[A-Za-z0-9.-]{3,50}$`)
	fileVersion = regexp.MustCompile(`^[0-9]{1,5}(\.[0-9]{1,5}){0,3}$`)
	// kinds maps an installer's extension to its provider.
	kinds = map[string]string{".msi": "msi", ".msp": "msp", ".exe": "registry", ".msix": "msix", ".msixbundle": "msix", ".appx": "msix", ".appxbundle": "msix"}
)

// spec is the checked inputs.
type spec struct {
	id, state, provider, src, args, dir, logPath string
	createsPath, createsService, createsVersion  string
	isURL, wait, auto                            bool
	codes                                        []int
	web                                          httpget.Options
}

// read checks every input before anything is read or changed.
func read() (*spec, error) {
	s := &spec{id: task.Input("productId")}
	if err := check.Line("productId", s.id); err != nil {
		return nil, err
	}
	if strings.ContainsAny(s.id, `\/`) || len(s.id) > 255 {
		return nil, fmt.Errorf("the input productId is %q; it is a key name, without \\ or /, of at most 255 characters", s.id)
	}
	if guid.MatchString(s.id) {
		s.id = "{" + strings.ToUpper(strings.Trim(s.id, "{}")) + "}"
	}
	var err error
	if s.state, err = task.Choice("state", "present", "absent"); err != nil {
		return nil, err
	}
	if s.state == "" {
		s.state = "present"
	}
	if s.provider, err = task.Choice("provider", "auto", "msi", "msix", "msp", "registry"); err != nil {
		return nil, err
	}
	if s.codes, err = returnCodes(); err != nil {
		return nil, err
	}
	if s.args, err = arguments(); err != nil {
		return nil, err
	}
	for _, p := range []struct {
		name string
		v    *string
	}{{"chdir", &s.dir}, {"logPath", &s.logPath}, {"createsPath", &s.createsPath}} {
		if *p.v = task.Input(p.name); *p.v != "" {
			if err := check.Path(p.name, *p.v); err != nil {
				return nil, err
			}
		}
	}
	if s.createsVersion = task.Input("createsVersion"); s.createsVersion != "" {
		if s.createsPath == "" {
			return nil, errors.New("the input createsVersion needs the input createsPath")
		}
		if !fileVersion.MatchString(s.createsVersion) || len(versionParts(s.createsVersion)) == 0 {
			return nil, fmt.Errorf("the input createsVersion is %q; give a file version such as 1.2.3.4, each part at most 65535", s.createsVersion)
		}
	}
	s.createsService = task.Input("createsService")
	if err := check.Line("createsService", s.createsService); err != nil {
		return nil, err
	}
	if strings.ContainsAny(s.createsService, `\/`) || len(s.createsService) > 256 {
		return nil, fmt.Errorf("the input createsService is %q; give a service name, without \\ or /, of at most 256 characters", s.createsService)
	}
	if s.wait, _, err = task.Bool("waitForChildren"); err != nil {
		return nil, err
	}
	if s.web, err = web.Options(); err != nil {
		return nil, err
	}
	if s.web.Method, err = web.Method("urlMethod"); err != nil {
		return nil, err
	}
	s.src = task.Input("path")
	kind := ""
	if s.isURL, kind, err = installer(s.src, s.state); err != nil {
		return nil, err
	}
	switch {
	case s.provider == "" || s.provider == "auto":
		s.auto, s.provider = true, kind // empty without a path: the Uninstall key tells msi from registry
	case kind != "" && kind != s.provider:
		return nil, fmt.Errorf("the input provider is %s, but the input path names a %s file", s.provider, filepath.Ext(s.src))
	}
	return s, s.conflicts()
}

// conflicts checks the inputs that only some providers or states use.
func (s *spec) conflicts() error {
	switch {
	case s.id == "" && s.createsPath == "" && s.createsService == "":
		return errors.New("the input productId is required, unless createsPath or createsService tells whether the package is installed")
	case s.provider == "msp" && s.id != "" && !guid.MatchString(s.id):
		return fmt.Errorf("the input productId is %q; for a patch it is the patch code, a GUID such as {0AB1C2D3-1111-2222-3333-444455556666}", s.id)
	case s.provider == "msix" && s.id != "" && !appxName.MatchString(s.id):
		return fmt.Errorf("the input productId is %q; for an app package it is the package name, such as Contoso.App: 3 to 50 letters, digits, dots or dashes", s.id)
	// Removing by productId with provider auto, the Uninstall key tells whether it is an MSI product.
	case s.logPath != "" && (s.provider == "msix" || s.provider == "registry" && (!s.auto || s.state == "present")):
		return fmt.Errorf("the input logPath works only for msi and msp packages, not %s", s.provider)
	case s.state == "absent" && s.id == "" && (s.isURL || s.src == "" || s.provider != "msi" && s.provider != "registry"):
		return errors.New("the input productId is required to remove a package, unless path is a local .msi file or an uninstaller .exe")
	case s.state == "absent" && s.id == "" && s.provider == "msi" && s.args != "":
		return errors.New("the input arguments is not used when removing an msi package")
	}
	if s.provider == "msix" {
		for name, set := range map[string]bool{"arguments": s.args != "", "chdir": s.dir != "", "waitForChildren": s.wait} {
			if set {
				return fmt.Errorf("the input %s is not used for msix packages", name)
			}
		}
	}
	return nil
}

func run(r *task.Run, m machine, fetch fetcher) error {
	s, err := read()
	if err != nil {
		return err
	}
	shown := s.src
	if u, err := url.Parse(s.src); s.isURL && err == nil {
		shown = u.Redacted()
	}
	installed, e, err := s.detect(m, true)
	if err != nil {
		return err
	}

	restart, rc := false, ""
	// exec runs a command and turns its exit code into an error or a restart.
	exec := func(cmdline string) error {
		task.Log("Running: %s", cmdline)
		code, err := m.Exec(command{Line: cmdline, Dir: s.dir, Wait: s.wait})
		if err != nil {
			return err
		}
		task.Log("Exit code %d", code)
		rc = strconv.Itoa(code)
		if !slices.Contains(s.codes, code) {
			return fmt.Errorf("exit code %d is not one of the expected return codes %v", code, s.codes)
		}
		restart = restart || code == 3010
		return nil
	}
	ready := m.Ready
	if s.provider == "msix" {
		ready = func() error { return nil }
	}
	switch {
	case s.state == "present" && !installed:
		if _, err := os.Stat(s.src); !s.isURL && err != nil {
			return fmt.Errorf("the installer %s cannot be read: %w", s.src, err)
		}
		err = precheck.Change(r, "install "+s.what()+" from "+shown, ready, func() error {
			file := s.src
			if s.isURL {
				dir := os.Getenv("MZ_TEMP")
				if dir == "" {
					dir = os.TempDir()
				}
				task.Log("Downloading %s", shown)
				var err error
				if file, err = fetch(s.src, dir, s.web); err != nil {
					return err
				}
			}
			if s.provider == "msix" {
				task.Log("Adding the app package %s", file)
				err = m.Appx(file, "")
			} else {
				err = exec(s.installLine(file))
			}
			if err != nil {
				return err
			}
			// A wrong productId or creates* input would make every later run install the package again.
			again, _, err := s.detect(m, false)
			if err != nil || !again {
				return fmt.Errorf("the installer succeeded, but %s is still not found: is the productId right, and the creates inputs? (%v)", s.what(), err)
			}
			return nil
		})
	case s.state == "absent" && installed:
		var lines []string
		if lines, err = s.removeLines(e); err != nil {
			return err
		}
		if s.provider == "msix" {
			err = precheck.Change(r, "remove the app package "+e.FullName, ready, func() error { return m.Appx("", e.FullName) })
			break
		}
		err = precheck.Change(r, "remove "+s.what()+" with "+strings.Join(lines, " and "), ready, func() error {
			for _, l := range lines {
				if err := exec(l); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if rc != "" {
		task.SetOutput("rc", rc)
	}
	if err != nil {
		return err
	}
	if restart {
		task.Warning("A restart is needed to finish the change; this task does not restart the machine")
	}
	task.SetOutput("restartNeeded", strconv.FormatBool(restart))
	task.SetOutput("rebootRequired", strconv.FormatBool(restart))
	return nil
}

// what names the package in the log.
func (s *spec) what() string {
	if s.id != "" {
		return s.id
	}
	if s.createsPath != "" {
		return "the package of " + s.createsPath
	}
	return "the package of the service " + s.createsService
}

// detect tells whether the package is installed: every check given must hold.
func (s *spec) detect(m machine, log bool) (bool, *entry, error) {
	say := func(format string, a ...any) {
		if log {
			task.Log(format, a...)
		}
	}
	ok := true
	var e *entry
	if s.id != "" {
		var err error
		if e, err = m.Find(s.provider, s.id); err != nil {
			return false, nil, err
		}
		if e != nil {
			say("Product %s: installed (%s %s)", s.id, e.Name, e.Version)
		} else {
			say("Product %s: not installed", s.id)
			ok = false
		}
	}
	if s.createsPath != "" {
		_, err := os.Stat(s.createsPath)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			say("%s: not found", s.createsPath)
			ok = false
		case err != nil:
			return false, nil, fmt.Errorf("read createsPath: %w", err)
		case s.createsVersion != "":
			v, err := m.FileVersion(s.createsPath)
			if err != nil {
				return false, nil, err
			}
			same := slices.Equal(versionParts(v), versionParts(s.createsVersion))
			say("%s: file version %s, wanted %s", s.createsPath, v, s.createsVersion)
			ok = ok && same
		default:
			say("%s: found", s.createsPath)
		}
	}
	if s.createsService != "" {
		found, err := m.Service(s.createsService)
		if err != nil {
			return false, nil, err
		}
		say("Service %s: found %v", s.createsService, found)
		ok = ok && found
	}
	return ok, e, nil
}

// installLine is the command line that installs file.
func (s *spec) installLine(file string) string {
	line := `"` + file + `"`
	switch s.provider {
	case "msi":
		line = `msiexec.exe /i "` + file + `" /qn /norestart` + s.msiLog()
	case "msp":
		line = `msiexec.exe /p "` + file + `" /qn /norestart` + s.msiLog()
	}
	if s.args != "" {
		line += " " + s.args
	}
	return line
}

func (s *spec) msiLog() string {
	if s.logPath == "" {
		return ""
	}
	return ` /L*V "` + s.logPath + `"`
}

// removeLines are the command lines that remove the installed package e (nil when only creates* found it).
func (s *spec) removeLines(e *entry) ([]string, error) {
	tail := " /qn /norestart" + s.msiLog()
	switch {
	case s.provider == "msix":
		return nil, nil
	case s.provider == "msp":
		var lines []string
		for _, p := range e.Products {
			// Both codes passed guid, so nothing else stands in the command line.
			if !guid.MatchString(p) {
				return nil, fmt.Errorf("the patch %s is applied to %q, which is not a product code", s.id, p)
			}
			lines = append(lines, "msiexec.exe /package "+p+" /uninstall "+s.id+tail)
		}
		if len(lines) == 0 {
			return nil, fmt.Errorf("the patch %s is not applied to any product", s.id)
		}
		return lines, nil
	case e == nil && s.provider == "msi":
		return []string{`msiexec.exe /x "` + s.src + `"` + tail}, nil
	case e == nil:
		return []string{s.installLine(s.src)}, nil // path is the uninstaller
	case s.auto && e.MSI || !s.auto && s.provider == "msi":
		// The id goes into the msiexec command line, so only a product code may stand there.
		if !guid.MatchString(s.id) {
			return nil, fmt.Errorf("the input productId is %q; an MSI product is removed by its product code, a GUID such as {0AB1C2D3-1111-2222-3333-444455556666}", s.id)
		}
		return []string{"msiexec.exe /x " + s.id + tail}, nil
	case s.logPath != "":
		return nil, fmt.Errorf("the input logPath works only for msi and msp packages; %s is not one", s.id)
	case e.QuietUninstall == "":
		return nil, fmt.Errorf("%s has no QuietUninstallString under its Uninstall key, so it cannot be removed without a prompt; remove it with a script step", s.id)
	}
	return []string{e.QuietUninstall}, nil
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

// arguments reads the arguments input: one line is used as written; more lines are one argument each,
// quoted as Windows programs read their command line.
func arguments() (string, error) {
	var args []string
	for _, l := range strings.Split(task.Input("arguments"), "\n") {
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		if err := check.Line("arguments", l); err != nil {
			return "", err
		}
		args = append(args, l)
	}
	if len(args) == 1 {
		return args[0], nil
	}
	for i, a := range args {
		args[i] = quoteArg(a)
	}
	return strings.Join(args, " "), nil
}

// quoteArg quotes one argument for the Windows command line rules: in quotes when it holds a space, a tab
// or a quote, a quote escaped with a backslash, and the backslashes before a quote doubled.
func quoteArg(a string) string {
	if !strings.ContainsAny(a, " \t\"") {
		return a
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for i := 0; i < len(a); i++ {
		switch a[i] {
		case '\\':
			slashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, slashes+1))
			slashes = 0
		default:
			slashes = 0
		}
		b.WriteByte(a[i])
	}
	b.WriteString(strings.Repeat(`\`, slashes))
	b.WriteByte('"')
	return b.String()
}

// versionParts parses a dotted file version into four numbers, missing parts 0; nil when it is not one.
func versionParts(v string) []uint64 {
	parts := strings.Split(v, ".")
	if len(parts) > 4 {
		return nil
	}
	out := make([]uint64, 4)
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil {
			return nil
		}
		out[i] = n
	}
	return out
}

// installer checks the path input: an https URL or a local file, with an installer's extension, which
// gives its provider.
func installer(src, state string) (isURL bool, kind string, err error) {
	if src == "" {
		if state == "present" {
			return false, "", errors.New("the input path is required when state is present")
		}
		return false, "", nil
	}
	name := src
	if u, perr := url.Parse(src); perr == nil && u.Scheme != "" && len(u.Scheme) > 1 {
		if u.Scheme != "https" {
			return false, "", fmt.Errorf("the input path is %q; a URL must start with https://", src)
		}
		if u.Host == "" || u.User != nil {
			return false, "", fmt.Errorf("the input path is %q; a URL needs a host and no user name or password in it", u.Redacted())
		}
		if name, err = urlFile(u); err != nil {
			return false, "", err
		}
		isURL = true
	} else if err := check.Path("path", src); err != nil {
		return false, "", err
	}
	if kind = kinds[strings.ToLower(filepath.Ext(name))]; kind == "" {
		return false, "", fmt.Errorf("the input path is %q; it must name a .msi, .msp, .exe, .msix, .msixbundle, .appx or .appxbundle file", src)
	}
	return isURL, kind, nil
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

// download saves an https URL into a new folder under dir, under the URL's own file name, so the server
// cannot choose the extension and with it how the file is run. A redirect to http is refused before it is sent.
func download(rawURL, dir string, o httpget.Options) (string, error) {
	o.HTTPSOnly = true
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	name, err := urlFile(u)
	if err != nil {
		return "", err
	}
	sub, err := os.MkdirTemp(dir, "WinPackage-")
	if err != nil {
		return "", err
	}
	file, _, err := httpget.Download(&task.Run{}, rawURL, filepath.Join(sub, name), o, nil)
	if err != nil {
		os.RemoveAll(sub)
		return "", fmt.Errorf("download %s: %w", u.Redacted(), err)
	}
	return file, nil
}
