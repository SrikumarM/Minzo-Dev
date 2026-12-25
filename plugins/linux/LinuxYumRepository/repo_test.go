// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// setInputs sets the inputs, with REPOSDIR the test's folder unless given.
func setInputs(t *testing.T, dir string, in map[string]string) {
	t.Helper()
	t.Setenv("INPUT_REPOSDIR", dir)
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
}

// runTwice checks a checkOnly run, a real run, and a second real run that changes nothing.
func runTwice(t *testing.T, path, before string, wantAfter string, wantGone bool) {
	t.Helper()
	want := wantAfter != before || wantGone
	r := &task.Run{CheckOnly: true}
	if err := run(r); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != before || r.Changed != want {
		t.Fatalf("checkOnly left %q, changed %v; want %q, %v", b, r.Changed, before, want)
	}
	r = &task.Run{}
	if err := run(r); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if wantGone {
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("the file is still there: %q", b)
		}
	} else if string(b) != wantAfter {
		t.Fatalf("file\n%s\nwant\n%s", b, wantAfter)
	}
	if r.Changed != want {
		t.Errorf("changed %v, want %v", r.Changed, want)
	}
	r = &task.Run{}
	if err := run(r); err != nil || r.Changed {
		t.Errorf("second run changed %v, %v", r.Changed, err)
	}
}

const other = "# local repositories\n[base]\nname=Base\nbaseurl=https://mirror.example.com/base\n\n"

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, before string
		in           map[string]string
		after        string
		gone         bool
	}{
		{"new file", "", map[string]string{"DESCRIPTION": "EPEL", "BASEURL": "https://dl.example.com/epel/$releasever/", "ENABLED": "true", "GPGCHECK": "false"},
			"[epel]\nname=EPEL\nbaseurl=https://dl.example.com/epel/$releasever/\nenabled=1\ngpgcheck=0\n", false},
		{"section added after others", other, map[string]string{"DESCRIPTION": "EPEL", "METALINK": "https://mirrors.example.com/metalink?repo=epel"},
			other + "[epel]\nname=EPEL\nmetalink=https://mirrors.example.com/metalink?repo=epel\n", false},
		{"blank line before a new section", "[base]\nname=Base\nbaseurl=https://b.example.com", map[string]string{"DESCRIPTION": "E", "MIRRORLIST": "https://m.example.com/list"},
			"[base]\nname=Base\nbaseurl=https://b.example.com\n\n[epel]\nname=E\nmirrorlist=https://m.example.com/list", false}, // no final line break, as before
		{"one key changes, the rest stays", other + "[epel]\n# keep me\nname=EPEL\nbaseurl=https://old.example.com\nsslverify=0\n\n[z]\nname=Z\n",
			map[string]string{"BASEURL": "https://new.example.com"},
			other + "[epel]\n# keep me\nname=EPEL\nbaseurl=https://new.example.com\nsslverify=0\n\n[z]\nname=Z\n", false},
		{"equal by meaning", "[epel]\nname=EPEL\nbaseurl=https://a.example.com, https://b.example.com\nenabled=True\ngpgcheck = yes\n",
			map[string]string{"BASEURL": "https://a.example.com\nhttps://b.example.com", "ENABLED": "true", "GPGCHECK": "true"},
			"[epel]\nname=EPEL\nbaseurl=https://a.example.com, https://b.example.com\nenabled=True\ngpgcheck = yes\n", false},
		{"continuation lines replaced", "[epel]\nname=EPEL\nbaseurl=https://a.example.com\n  https://b.example.com\nenabled=1\n",
			map[string]string{"BASEURL": "https://c.example.com"},
			"[epel]\nname=EPEL\nbaseurl=https://c.example.com\nenabled=1\n", false},
		{"continuation lines equal", "[epel]\nname=EPEL\nbaseurl=https://a.example.com\n\thttps://b.example.com\n",
			map[string]string{"BASEURL": "https://a.example.com,https://b.example.com"},
			"[epel]\nname=EPEL\nbaseurl=https://a.example.com\n\thttps://b.example.com\n", false},
		{"new keys go after the last key", "[epel]\nname=EPEL\nbaseurl=https://a.example.com\n\n# next\n[z]\nname=Z\n",
			map[string]string{"PRIORITY": "10", "SKIPIFUNAVAILABLE": "true"},
			"[epel]\nname=EPEL\nbaseurl=https://a.example.com\npriority=10\nskip_if_unavailable=1\n\n# next\n[z]\nname=Z\n", false},
		{"duplicate key collapsed", "[epel]\nname=EPEL\nbaseurl=https://a.example.com\nenabled=0\nenabled=1\n",
			map[string]string{"ENABLED": "true"}, "[epel]\nname=EPEL\nbaseurl=https://a.example.com\nenabled=1\n", false},
		{"crlf kept", "[epel]\r\nname=EPEL\r\nbaseurl=https://a.example.com\r\n", map[string]string{"ENABLED": "false"},
			"[epel]\r\nname=EPEL\r\nbaseurl=https://a.example.com\r\nenabled=0\r\n", false},
		{"every option", "", map[string]string{
			"DESCRIPTION": "All of them", "BASEURL": "https://a.example.com/x", "METALINK": "https://m.example.com/ml",
			"MIRRORLIST": "http://m.example.com/list", "ENABLED": "true", "GPGCHECK": "true",
			"GPGKEY": "file:///etc/pki/rpm-gpg/KEY-1,https://k.example.com/KEY-2", "REPOGPGCHECK": "false",
			"ASYNC": "true", "BANDWIDTH": "10M", "COST": "500", "COUNTME": "true", "DELTARPMPERCENTAGE": "75",
			"DELTARPMMETADATAPERCENTAGE": "100", "ENABLEGROUPS": "false", "EXCLUDE": "kernel*\nfoo-1.2", "FAILOVERMETHOD": "priority",
			"GPGCAKEY": "https://k.example.com/CA", "HTTPCACHING": "packages", "INCLUDE": "/etc/yum/extra.conf",
			"INCLUDEPKGS": "nginx, nginx-*", "IPRESOLVE": "ipv4", "KEEPALIVE": "true", "METADATAEXPIRE": "6h",
			"METADATAEXPIREFILTER": "read-only:present", "MIRRORLISTEXPIRE": "-1", "MODULEHOTFIXES": "true",
			"PASSWORD": "s3cr3t", "PRIORITY": "1", "PROTECT": "false", "PROXY": "_none_", "PROXYPASSWORD": "pr0xy",
			"PROXYUSERNAME": "puser", "RETRIES": "0", "S3ENABLED": "false", "SKIPIFUNAVAILABLE": "true",
			"SSLCHECKCERTPERMISSIONS": "true", "SSLCACERT": "/etc/pki/ca.pem", "SSLCLIENTCERT": "/etc/pki/c.pem",
			"SSLCLIENTKEY": "/etc/pki/c.key", "SSLVERIFY": "true", "THROTTLE": "50%", "TIMEOUT": "30",
			"UIREPOIDVARS": "releasever basearch", "USERNAME": "repo user"},
			"[epel]\nname=All of them\nbaseurl=https://a.example.com/x\nmetalink=https://m.example.com/ml\nmirrorlist=http://m.example.com/list\n" +
				"enabled=1\ngpgcheck=1\ngpgkey=file:///etc/pki/rpm-gpg/KEY-1 https://k.example.com/KEY-2\nrepo_gpgcheck=0\nasync=1\n" +
				"bandwidth=10M\ncost=500\ncountme=1\ndeltarpm_percentage=75\ndeltarpm_metadata_percentage=100\nenablegroups=0\n" +
				"exclude=kernel* foo-1.2\nfailovermethod=priority\ngpgcakey=https://k.example.com/CA\nhttp_caching=packages\n" +
				"include=/etc/yum/extra.conf\nincludepkgs=nginx nginx-*\nip_resolve=IPv4\nkeepalive=1\nmetadata_expire=6h\n" +
				"metadata_expire_filter=read-only:present\nmirrorlist_expire=-1\nmodule_hotfixes=1\npassword=s3cr3t\npriority=1\n" +
				"protect=0\nproxy=_none_\nproxy_password=pr0xy\nproxy_username=puser\nretries=0\ns3_enabled=0\nskip_if_unavailable=1\n" +
				"ssl_check_cert_permissions=1\nsslcacert=/etc/pki/ca.pem\nsslclientcert=/etc/pki/c.pem\nsslclientkey=/etc/pki/c.key\n" +
				"sslverify=1\nthrottle=50%\ntimeout=30\nui_repoid_vars=releasever basearch\nusername=repo user\n", false},
		{"absent keeps the other sections", other + "[epel]\nname=EPEL\nbaseurl=https://a.example.com\n\n[z]\nname=Z\n",
			map[string]string{"STATE": "absent"}, other + "[z]\nname=Z\n", false},
		{"absent of the last section removes the file", "[epel]\nname=EPEL\nbaseurl=https://a.example.com\n",
			map[string]string{"STATE": "absent"}, "", true},
		{"absent keeps the comment above the next section", "[epel]\nname=EPEL\n# inside\nbaseurl=https://a.example.com\n\n#released updates\n[updates]\nname=U\n",
			map[string]string{"STATE": "absent"}, "#released updates\n[updates]\nname=U\n", false},
		{"absent with nothing to remove", other, map[string]string{"STATE": "absent"}, other, false},
		{"absent of a missing file", "", map[string]string{"STATE": "absent"}, "", false},
		{"other file name", "", map[string]string{"FILE": "extras", "DESCRIPTION": "E", "BASEURL": "https://a.example.com"},
			"[epel]\nname=E\nbaseurl=https://a.example.com\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := "epel"
			if f := tt.in["FILE"]; f != "" {
				file = f
			}
			p := filepath.Join(dir, file+".repo")
			if tt.before != "" {
				os.WriteFile(p, []byte(tt.before), 0o644)
			}
			setInputs(t, dir, tt.in)
			t.Setenv("INPUT_NAME", "epel")
			runTwice(t, p, tt.before, tt.after, tt.gone)
		})
	}
}

func TestRequired(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name, before string
		in           map[string]string
		want         string
	}{
		{"no description for a new section", "", map[string]string{"BASEURL": "https://a.example.com"}, "description is required"},
		{"no url for a new section", "", map[string]string{"DESCRIPTION": "E"}, "baseurl, metalink or mirrorlist is required"},
		{"no url in the old section", "[epel]\nname=E\n", map[string]string{"ENABLED": "true"}, "baseurl, metalink or mirrorlist"},
		{"section twice", "[epel]\nname=E\n[epel]\nname=F\n", map[string]string{"BASEURL": "https://a.example.com"}, "twice"},
		{"section twice for absent", "[epel]\nname=E\n[epel]\nname=F\n", map[string]string{"STATE": "absent"}, "twice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "epel.repo")
			if tt.before != "" {
				os.WriteFile(p, []byte(tt.before), 0o644)
			}
			setInputs(t, dir, tt.in)
			t.Setenv("INPUT_NAME", "epel")
			r := &task.Run{}
			if err := run(r); err == nil || !strings.Contains(err.Error(), tt.want) || r.Changed {
				t.Errorf("error %v, changed %v; want %q", err, r.Changed, tt.want)
			}
			if b, _ := os.ReadFile(p); string(b) != tt.before {
				t.Errorf("the file changed to %q", b)
			}
		})
	}
}

func TestReposdirMissing(t *testing.T) {
	task.Out = io.Discard
	dir := filepath.Join(t.TempDir(), "nope")
	setInputs(t, dir, map[string]string{"NAME": "epel", "DESCRIPTION": "E", "BASEURL": "https://a.example.com"})
	if err := run(&task.Run{}); err == nil || !strings.Contains(err.Error(), "not an existing folder") {
		t.Errorf("error %v", err)
	}
	t.Setenv("INPUT_STATE", "absent")
	if r := (&task.Run{}); run(r) != nil || r.Changed {
		t.Errorf("absent in a missing folder should change nothing")
	}
}

func TestNotAFile(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "epel.repo"), 0o755)
	setInputs(t, dir, map[string]string{"NAME": "epel", "DESCRIPTION": "E", "BASEURL": "https://a.example.com"})
	if err := run(&task.Run{}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("error %v", err)
	}
}

func TestModeAndOwner(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	p := filepath.Join(dir, "epel.repo")
	setInputs(t, dir, map[string]string{"NAME": "epel", "DESCRIPTION": "E", "BASEURL": "https://a.example.com", "MODE": "0600",
		"OWNER": strconv.Itoa(os.Getuid()), "GROUP": strconv.Itoa(os.Getgid())})
	if os.Getuid() < 0 {
		t.Skip("no user ids here")
	}
	r := &task.Run{CheckOnly: true}
	if err := run(r); err != nil || !r.Changed {
		t.Fatalf("checkOnly: %v %v", r.Changed, err)
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatal("checkOnly created the file")
	}
	runAndCheck := func(wantChanged bool) {
		t.Helper()
		r := &task.Run{}
		if err := run(r); err != nil || r.Changed != wantChanged {
			t.Fatalf("changed %v, %v; want %v", r.Changed, err, wantChanged)
		}
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v %v", fi.Mode(), err)
		}
	}
	runAndCheck(true)
	runAndCheck(false)

	// The mode differs while the content is equal: still a change.
	os.Chmod(p, 0o644)
	r = &task.Run{CheckOnly: true}
	if err := run(r); err != nil || !r.Changed {
		t.Fatalf("checkOnly of a mode change: %v %v", r.Changed, err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o644 {
		t.Fatal("checkOnly changed the mode")
	}
	runAndCheck(true)
	runAndCheck(false)

	// The content changes and the mode is kept by the write.
	t.Setenv("INPUT_ENABLED", "true")
	runAndCheck(true)
	runAndCheck(false)
	if fi, _ := os.Stat(p); fi != nil {
		if uid, gid, ok := textfile.Owner(fi); ok && (uid != os.Getuid() || gid != os.Getgid()) {
			t.Errorf("owner %d:%d", uid, gid)
		}
	}
}

func TestOwnerName(t *testing.T) {
	task.Out = io.Discard
	if os.Getuid() != 0 {
		t.Skip("needs root to look up and chown to root by name")
	}
	if _, err := os.Stat("/etc/passwd"); err != nil {
		t.Skip("no /etc/passwd")
	}
	dir := t.TempDir()
	setInputs(t, dir, map[string]string{"NAME": "epel", "DESCRIPTION": "E", "BASEURL": "https://a.example.com", "OWNER": "root", "GROUP": "root"})
	if err := run(&task.Run{}); err != nil {
		t.Fatal(err)
	}
	if r := (&task.Run{}); run(r) != nil || r.Changed {
		t.Error("second run changed")
	}
	t.Setenv("INPUT_OWNER", "no-such-user-xyz")
	if err := run(&task.Run{}); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("error %v", err)
	}
}

func TestNeedsRoot(t *testing.T) {
	defer func(f func() int) { geteuid = f }(geteuid)
	geteuid = func() int { return 1000 }
	err := rootErr(&fs.PathError{Op: "open", Path: "/etc/yum.repos.d/x.repo", Err: fs.ErrPermission})
	if err == nil || !strings.HasPrefix(err.Error(), "needs root: run the agent as root") {
		t.Errorf("error %v", err)
	}
	geteuid = func() int { return 0 }
	if err := rootErr(fs.ErrPermission); strings.Contains(err.Error(), "needs root") {
		t.Errorf("root got %v", err)
	}
	if rootErr(nil) != nil {
		t.Error("nil error changed")
	}
}

// A non-root run in a folder it cannot write fails with the root message, and checkOnly still works.
func TestNeedsRootReal(t *testing.T) {
	if os.Geteuid() <= 0 {
		t.Skip("runs only as a user other than root")
	}
	task.Out = io.Discard
	dir := t.TempDir()
	os.Chmod(dir, 0o555)
	defer os.Chmod(dir, 0o755)
	setInputs(t, dir, map[string]string{"NAME": "epel", "DESCRIPTION": "E", "BASEURL": "https://a.example.com"})
	if r := (&task.Run{CheckOnly: true}); run(r) != nil || !r.Changed {
		t.Error("checkOnly failed")
	}
	if err := run(&task.Run{}); err == nil || !strings.Contains(err.Error(), "needs root") {
		t.Errorf("error %v", err)
	}
}

func TestSecretsHidden(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	dir := t.TempDir()
	p := filepath.Join(dir, "epel.repo")
	os.WriteFile(p, []byte("[base]\nname=B\nbaseurl=https://b.example.com\npassword=otherSecret1\n\n[epel]\nname=E\nbaseurl=https://a.example.com\npassword=oldSecret2\n"), 0o600)
	setInputs(t, dir, map[string]string{"NAME": "epel", "PASSWORD": "newSecret3", "PROXYPASSWORD": "proxySecret4", "PROXY": "http://proxy.example.com:3128", "DIFF": "true"})
	for _, checkOnly := range []bool{true, false} {
		out.Reset()
		if err := run(&task.Run{CheckOnly: checkOnly}); err != nil {
			t.Fatal(err)
		}
		log := out.String()
		for _, s := range []string{"otherSecret1", "oldSecret2"} {
			if strings.Contains(log, s) {
				t.Errorf("checkOnly=%v: the log holds %s:\n%s", checkOnly, s, log)
			}
		}
		for _, s := range []string{"newSecret3", "proxySecret4"} {
			if strings.Count(log, s) != 1 || !strings.Contains(log, "##mz[task.setsecret]"+s+"\n") {
				t.Errorf("checkOnly=%v: %s should be only in its setsecret line:\n%s", checkOnly, s, log)
			}
		}
		if !strings.Contains(log, "-password=<hidden 2>") || !strings.Contains(log, "+password=<hidden 3>") ||
			!strings.Contains(log, "+proxy_password=<hidden 4>") {
			t.Errorf("checkOnly=%v: the diff does not show the masked change:\n%s", checkOnly, log)
		}
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "password=newSecret3\n") || !strings.Contains(string(b), "password=otherSecret1\n") {
		t.Errorf("file %q", b)
	}

	// Only a password changes: the diff shows it under a new marker.
	t.Setenv("INPUT_PASSWORD", "newSecret5")
	out.Reset()
	if err := run(&task.Run{}); err != nil {
		t.Fatal(err)
	}
	if log := out.String(); !strings.Contains(log, "-password=<hidden 2>\n+password=<hidden 4>\n") ||
		strings.Count(log, "newSecret5") != 1 || strings.Contains(log, "newSecret3") {
		t.Errorf("log:\n%s", log)
	}

	// Only the line ending of a password line changes: the masked texts are equal, so one line says so.
	out.Reset()
	logDiff(&inputs{path: p, diff: true}, []byte("password=newSecret5\r\n"), []byte("password=newSecret5\n"))
	if log := out.String(); !strings.Contains(log, "A hidden value in") || strings.Contains(log, "newSecret5") {
		t.Errorf("log:\n%s", log)
	}
}

func TestWarnReadablePassword(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	dir := t.TempDir()
	setInputs(t, dir, map[string]string{"NAME": "epel", "DESCRIPTION": "E", "BASEURL": "https://a.example.com", "PASSWORD": "pw"})
	if err := run(&task.Run{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "type=warning]") {
		t.Errorf("no warning:\n%s", out.String())
	}
	out.Reset()
	t.Setenv("INPUT_MODE", "0600")
	if err := run(&task.Run{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "type=warning]") {
		t.Errorf("a warning with mode 0600:\n%s", out.String())
	}
}

func TestDiff(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	dir := t.TempDir()
	p := filepath.Join(dir, "epel.repo")
	os.WriteFile(p, []byte("[epel]\nname=E\nbaseurl=https://a.example.com\nenabled=0\n"), 0o644)
	setInputs(t, dir, map[string]string{"NAME": "epel", "ENABLED": "true", "DIFF": "true"})
	if err := run(&task.Run{CheckOnly: true}); err != nil {
		t.Fatal(err)
	}
	if log := out.String(); !strings.Contains(log, "-enabled=0\n") || !strings.Contains(log, "+enabled=1\n") {
		t.Errorf("log:\n%s", log)
	}
	out.Reset()
	t.Setenv("INPUT_DIFF", "false")
	if err := run(&task.Run{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "+enabled") {
		t.Errorf("a diff without diff:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "variable=repoFile;isOutput=true]"+task.Escape(p)) {
		t.Errorf("no repoFile output:\n%s", out.String())
	}
}

func TestParse(t *testing.T) {
	lines := strings.Split("top=1\n[a]\nk=1\n  more\n# c\n\tnot continued\n[b ]\n[broken\nx = y", "\n")
	secs := parse(lines)
	if len(secs) != 3 || secs[0].id != "a" || secs[1].id != "b" || secs[2].id != "" {
		t.Fatalf("sections %+v", secs)
	}
	if e := secs[0].entries; len(e) != 1 || e[0].value != "1 more" || e[0].last != 3 {
		t.Errorf("entries %+v", e)
	}
	if e := secs[2].entries; len(e) != 1 || e[0].key != "x" || e[0].value != "y" {
		t.Errorf("entries %+v", e)
	}
}
