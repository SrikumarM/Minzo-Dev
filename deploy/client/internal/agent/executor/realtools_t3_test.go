// SPDX-License-Identifier: Apache-2.0

//go:build realtools

package executor

// Real-tool runs of the T3-1 task runners against real curl, FTP servers, MySQL, OpenSSH, CMake,
// Ant, Grunt, Gulp, bash and cmd.exe. The servers come from the environment:
//   T3_FTP    host of a pure-ftpd (user ftpci, password T3_FTP_PASS) with an unreadable /rtlocked
//   T3_VSFTP  host of a vsftpd (user vsci, password vsPass9), which answers no MLSD
//   T3_MYSQL  host of a MySQL 8 server whose root password is T3_MYSQL_ROOT

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

func envOrSkip(t *testing.T, name string) string {
	v := os.Getenv(name)
	if v == "" {
		t.Skipf("%s is not set", name)
	}
	return v
}

// noSecretInLog fails when a line of steps 1..n holds one of the secrets, and wants every
// ##[command] line of them free of the secrets too.
func noSecretInLog(t *testing.T, f *fakeReports, n int, secrets ...string) {
	t.Helper()
	for seq := 1; seq <= n; seq++ {
		for _, l := range f.stepLines(t, seq) {
			for _, s := range secrets {
				if strings.Contains(l, s) {
					t.Errorf("step %d logged the secret %q: %q", seq, s, l)
				}
			}
		}
	}
}

func t3conns(m map[string]any, c map[string]protocol.Connection) map[string]any {
	m["connections"] = c
	m["variables"].(map[string]string)["Build.BuildId"] = "99"
	return m
}

// ftpCurl runs the real curl against the FTP server with user:pass and returns stdout; a failure
// fails the test.
func ftpCurl(t *testing.T, userPass string, args ...string) string {
	t.Helper()
	cmd := exec.Command("curl", append([]string{"-sS", "-u", userPass}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("curl %q: %v\n%s", args, err, out)
	}
	return string(out)
}

// ftpNames is the names an MLSD of url lists, without . and ..
func ftpNames(t *testing.T, userPass, url string) []string {
	t.Helper()
	var names []string
	for l := range strings.SplitSeq(ftpCurl(t, userPass, "-X", "MLSD", url), "\n") {
		if _, n, ok := strings.Cut(strings.TrimRight(l, "\r"), " "); ok && n != "." && n != ".." {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return names
}

func wantNames(t *testing.T, userPass, url string, want ...string) {
	t.Helper()
	if got := ftpNames(t, userPass, url); !slices.Equal(got, want) {
		t.Errorf("%s lists %q, want %q", url, got, want)
	}
}

// TestRealT3FtpTransfer uploads to a real pure-ftpd: a clean with MLSD, preservePaths, nested
// remote folders, cleanContents, a missing folder, a failed middle file, a folder the user may not
// open and an unsafe remote folder.
func TestRealT3FtpTransfer(t *testing.T) {
	host := envOrSkip(t, "T3_FTP")
	pass := envOrSkip(t, "T3_FTP_PASS")
	need(t, "curl")
	up := "ftpci:" + pass
	srv := "ftp://" + host + "/%2F"
	rt := fmt.Sprintf("rt%d", time.Now().UnixNano())
	newFakeTask(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"site/index.html": "<h1>i</h1>", "site/css/x.css": "body{}", "site/img/a b.png": "png",
		"fe/a.txt": "a", "fe/b.txt": "b", "fe/c.txt": "c", "stale.txt": "old"})
	// A stale file to clean, and a folder where fe/b.txt must go, so its upload fails.
	ftpCurl(t, up, "--ftp-create-dirs", "-T", filepath.Join(src, "stale.txt"), srv+rt+"/site/old/stale.txt")
	ftpCurl(t, up, "--ftp-create-dirs", "-T", filepath.Join(src, "stale.txt"), srv+rt+"/fe/b.txt/x")
	f := &fakeReports{}
	dumpOnFail(t, f, 8)
	ftp := func(in map[string]string) map[string]any {
		in["serverEndpoint"] = "ftp"
		return step("FtpTransfer", in, "condition", "always()")
	}
	runInWork(t, f, work, t3conns(fakeMessage(
		ftp(map[string]string{"rootDirectory": "site", "remoteDirectory": "/" + rt + "/site/", "preservePaths": "true", "clean": "true",
			"enableUtf8": "true"}),
		step("FtpTransfer", map[string]string{"credentialsOption": "inputs", "serverUrl": "ftp://" + host, "username": "ftpci", "password": pass,
			"rootDirectory": "site", "filePatterns": "**/*.css\n**/*.png", "remoteDirectory": "/" + rt + "/a/b/c/"}),
		ftp(map[string]string{"rootDirectory": "site", "filePatterns": "index.html", "remoteDirectory": "/" + rt + "/a/", "cleanContents": "true"}),
		ftp(map[string]string{"rootDirectory": "site", "filePatterns": "index.html", "remoteDirectory": "/" + rt + "/missing/deep/", "clean": "true"}),
		ftp(map[string]string{"rootDirectory": "fe", "remoteDirectory": "/" + rt + "/fe/"}),
		ftp(map[string]string{"rootDirectory": "site", "filePatterns": "index.html", "remoteDirectory": "/rtlocked/inner/", "clean": "true"}),
		ftp(map[string]string{"rootDirectory": "site", "filePatterns": "index.html", "remoteDirectory": "/" + rt + "//", "clean": "true"}),
		ftp(map[string]string{"rootDirectory": "site", "filePatterns": "index.html", "remoteDirectory": "/", "cleanContents": "true"}),
	), map[string]protocol.Connection{"ftp": {Kind: "generic", URL: "ftp://" + host, Auth: protocol.ConnectionAuth{Username: "ftpci", Password: pass}}}))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed,
		protocol.Failed, protocol.Failed)

	wantNames(t, up, srv+rt+"/site/", "css", "img", "index.html")
	wantNames(t, up, srv+rt+"/site/img/", "a b.png")
	if got := ftpCurl(t, up, srv+rt+"/site/css/x.css"); got != "body{}" {
		t.Errorf("x.css holds %q", got)
	}
	wantNames(t, up, srv+rt+"/a/", "index.html") // b/c/ cleaned away
	wantNames(t, up, srv+rt+"/missing/deep/", "index.html")
	if !hasLine(t, f, 4, "does not exist, so there is nothing to clean") {
		t.Errorf("step 4 %q", f.stepOutput(t, 4))
	}
	t.Logf("fail-early: %q, locked: %q, unsafe: %q / %q", issueTexts(f.record(5).Issues), issueTexts(f.record(6).Issues),
		issueTexts(f.record(7).Issues), issueTexts(f.record(8).Issues))
	if !issueWith(f, 6, "/rtlocked/inner") {
		t.Errorf("a folder the user may not open must fail with its name: %q", issueTexts(f.record(6).Issues))
	}
	if !issueWith(f, 7, "refusing to clean") || !issueWith(f, 8, "refusing to clean") {
		t.Errorf("unsafe cleans: %q / %q", issueTexts(f.record(7).Issues), issueTexts(f.record(8).Issues))
	}
	wantNames(t, up, srv+rt+"/", "a", "fe", "missing", "site")
	noSecretInLog(t, f, 8, pass)
	for seq := 1; seq <= 6; seq++ { // 7 and 8 refuse before curl runs
		commandLine(t, f, seq, " -K ")
	}
}

// TestRealT3FtpTransferVsftpd uploads to a real vsftpd, which has no MLSD: a plain upload works,
// a clean fails.
func TestRealT3FtpTransferVsftpd(t *testing.T) {
	host := envOrSkip(t, "T3_VSFTP")
	need(t, "curl")
	newFakeTask(t)
	work := t.TempDir()
	writeTree(t, filepath.Join(work, "12", "s"), map[string]string{"site/index.html": "<h1>v</h1>", "site/css/x.css": "x"})
	rt := fmt.Sprintf("rt%d", time.Now().UnixNano())
	f := &fakeReports{}
	dumpOnFail(t, f, 2)
	runInWork(t, f, work, fakeMessage(
		step("FtpTransfer", map[string]string{"credentialsOption": "inputs", "serverUrl": "ftp://" + host, "username": "vsci", "password": "vsPass9",
			"rootDirectory": "site", "remoteDirectory": rt + "/up/", "preservePaths": "true"}),
		step("FtpTransfer", map[string]string{"credentialsOption": "inputs", "serverUrl": "ftp://" + host, "username": "vsci", "password": "vsPass9",
			"rootDirectory": "site", "remoteDirectory": rt + "/up/", "clean": "true"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Failed)
	if got := ftpCurl(t, "vsci:vsPass9", "ftp://"+host+"/"+rt+"/up/css/x.css"); got != "x" {
		t.Errorf("x.css holds %q", got)
	}
	t.Logf("clean on vsftpd: %q", issueTexts(f.record(2).Issues))
	noSecretInLog(t, f, 2, "vsPass9")
}

// TestRealT3CurlUpload uploads to the real pure-ftpd through a connection and to an HTTP server
// that takes PUT, with the password typed in.
func TestRealT3CurlUpload(t *testing.T) {
	host := envOrSkip(t, "T3_FTP")
	pass := envOrSkip(t, "T3_FTP_PASS")
	need(t, "curl")
	up := "ftpci:" + pass
	rt := fmt.Sprintf("rt%d", time.Now().UnixNano())
	var mu sync.Mutex
	puts := map[string]string{}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		u, p, _ := r.BasicAuth()
		mu.Lock()
		puts[r.Method+" "+r.URL.Path] = u + ":" + p + " " + string(b)
		mu.Unlock()
	}))
	defer hs.Close()
	newFakeTask(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"out/a.zip": "A", "out/b.zip": "B", "out/c.txt": "C",
		"fe/a.txt": "a", "fe/b.txt": "b", "fe/c.txt": "c"})
	ftpCurl(t, up, "--ftp-create-dirs", "-T", filepath.Join(src, "out", "c.txt"), "ftp://"+host+"/"+rt+"/cfe/b.txt/x")
	f := &fakeReports{}
	dumpOnFail(t, f, 3)
	runInWork(t, f, work, t3conns(fakeMessage(
		step("CurlUpload", map[string]string{"files": "out/*.zip", "serviceEndpoint": "ftp", "remotePath": rt + "/curl/"}),
		step("CurlUpload", map[string]string{"files": "out/c.txt", "authType": "UserAndPass", "url": hs.URL + "/put/", "username": "me",
			"password": "h77p-Pass", "remotePath": ""}),
		step("CurlUpload", map[string]string{"files": "fe/*.txt", "serviceEndpoint": "ftp", "remotePath": rt + "/cfe/"}),
	), map[string]protocol.Connection{"ftp": {Kind: "generic", URL: "ftp://" + host, Auth: protocol.ConnectionAuth{Username: "ftpci", Password: pass}}}))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed)
	wantNames(t, up, "ftp://"+host+"/"+rt+"/curl/", "a.zip", "b.zip")
	if got := ftpCurl(t, up, "ftp://"+host+"/"+rt+"/curl/b.zip"); got != "B" {
		t.Errorf("b.zip holds %q", got)
	}
	if got := puts["PUT /put/c.txt"]; got != "me:h77p-Pass C" {
		t.Errorf("HTTP puts %q", puts)
	}
	t.Logf("fail-early: %q", issueTexts(f.record(3).Issues))
	noSecretInLog(t, f, 3, pass, "h77p-Pass")
}

// TestRealT3MySqlScriptRun runs SQL with the real mysql client against a MySQL 8 server.
func TestRealT3MySqlScriptRun(t *testing.T) {
	host := envOrSkip(t, "T3_MYSQL")
	root := envOrSkip(t, "T3_MYSQL_ROOT")
	need(t, "mysql")
	t.Log(runTool(t, ".", "mysql", "--version"))
	// The server may still start.
	for i := 0; ; i++ {
		cmd := exec.Command("mysql", "-h", host, "-uroot", "-p"+root, "-e", "select 1")
		if cmd.Run() == nil {
			break
		}
		if i == 60 {
			t.Fatal("MySQL does not answer")
		}
		time.Sleep(2 * time.Second)
	}
	const pw = `p"w\d#x 1'q`
	newFakeTask(t)
	work := t.TempDir()
	writeTree(t, filepath.Join(work, "12", "s"), map[string]string{"db/schema.sql": "DROP TABLE IF EXISTS items;\n" +
		"CREATE TABLE items (id INT PRIMARY KEY, name VARCHAR(20));\nINSERT INTO items VALUES (1, 'one'), (2, 'two');\n"})
	f := &fakeReports{}
	dumpOnFail(t, f, 6)
	runInWork(t, f, work, fakeMessage(
		step("MySqlScriptRun", map[string]string{"TaskNameSelector": "InlineSqlTask", "ServerName": host, "SqlUsername": "root", "SqlPassword": root,
			"SqlInline": "CREATE DATABASE IF NOT EXISTS t3;\nDROP USER IF EXISTS 'ci'@'%';\n" +
				`CREATE USER 'ci'@'%' IDENTIFIED BY 'p"w\\d#x 1''q';` + "\nGRANT ALL ON t3.* TO 'ci'@'%';\n"}),
		step("MySqlScriptRun", map[string]string{"SqlFile": "db/schema.sql", "ServerName": host, "DatabaseName": "t3", "SqlUsername": "ci",
			"SqlPassword": pw}),
		step("MySqlScriptRun", map[string]string{"TaskNameSelector": "InlineSqlTask", "ServerName": host, "DatabaseName": "t3", "SqlUsername": "ci",
			"SqlPassword": pw, "SqlInline": "INSERT INTO items VALUES (3, 'three');\nSELECT COUNT(*) AS n FROM items;", "SqlAdditionalArguments": "--connect-timeout=10"}),
		step("MySqlScriptRun", map[string]string{"TaskNameSelector": "InlineSqlTask", "ServerName": host, "DatabaseName": "t3", "SqlUsername": "ci",
			"SqlPassword": pw, "SqlInline": "SELECT * FROM nosuch;"}),
		step("MySqlScriptRun", map[string]string{"TaskNameSelector": "InlineSqlTask", "ServerName": host, "SqlUsername": "ci",
			"SqlPassword": "wrong", "SqlInline": "SELECT 1;"}, "condition", "always()"),
		step("MySqlScriptRun", map[string]string{"TaskNameSelector": "InlineSqlTask", "ServerName": host, "DatabaseName": "t3", "SqlUsername": "ci",
			"SqlPassword": pw, "SqlInline": "SELECT CONCAT('row:', id, ':', name) AS r FROM items ORDER BY id;"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed, protocol.Succeeded)
	if !hasLine(t, f, 3, "3") {
		t.Errorf("count %q", f.stepOutput(t, 3))
	}
	for _, r := range []string{"row:1:one", "row:2:two", "row:3:three"} {
		if !hasLine(t, f, 6, r) {
			t.Errorf("rows %q", f.stepOutput(t, 6))
		}
	}
	if !hasLine(t, f, 4, "nosuch' doesn't exist") || !hasLine(t, f, 5, "Access denied") {
		t.Errorf("errors %q / %q", f.stepOutput(t, 4), f.stepOutput(t, 5))
	}
	noSecretInLog(t, f, 6, pw, root)
	for seq := 1; seq <= 6; seq++ {
		commandLine(t, f, seq, " --defaults-extra-file=")
		if hasLine(t, f, seq, "password on the command line") {
			t.Errorf("step %d warned of a password on the command line", seq)
		}
	}
}

// sshd starts the real sshd on 127.0.0.1:port with a new host key, taking the public key
// authorized, and returns the known_hosts line of its host key.
func sshd(t *testing.T, port int, authorized string) string {
	t.Helper()
	dir := t.TempDir()
	runTool(t, dir, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(dir, "host"))
	writeFile(t, dir, "authorized_keys", authorized)
	writeFile(t, dir, "sshd_config", fmt.Sprintf("Port %d\nListenAddress 127.0.0.1\nHostKey %s\nAuthorizedKeysFile %s\n"+
		"StrictModes no\nUsePAM no\nPasswordAuthentication no\nPermitRootLogin prohibit-password\nPidFile %s\n",
		port, filepath.Join(dir, "host"), filepath.Join(dir, "authorized_keys"), filepath.Join(dir, "pid")))
	if err := os.MkdirAll("/run/sshd", 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/usr/sbin/sshd", "-D", "-e", "-f", filepath.Join(dir, "sshd_config"))
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	pub, err := os.ReadFile(filepath.Join(dir, "host.pub"))
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(string(pub))
	return fmt.Sprintf("[127.0.0.1]:%d %s %s", port, f[0], f[1])
}

func keyPair(t *testing.T, pass string) (priv []byte, pub string) {
	t.Helper()
	dir := t.TempDir()
	runTool(t, dir, "ssh-keygen", "-q", "-t", "ed25519", "-N", pass, "-C", "t3", "-f", filepath.Join(dir, "k"))
	priv, err := os.ReadFile(filepath.Join(dir, "k"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "k.pub"))
	return priv, string(b)
}

func sshAgents(t *testing.T) []string {
	out, _ := exec.Command("pgrep", "-x", "ssh-agent").Output()
	return strings.Fields(string(out))
}

// TestRealT3SshKeySetup loads a plain key and a passphrase key with the real ssh-agent and
// ssh-add, then logs in to two real sshd with them in a later step; the job end stops the agent
// and leaves the user's ssh files as they were.
func TestRealT3SshKeySetup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sshd runs on Linux")
	}
	need(t, "/usr/sbin/sshd")
	need(t, "ssh-agent")
	t.Log(runTool(t, ".", "ssh", "-V"))
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	const oldHosts, oldConfig = "old.example ssh-rsa AAAAOLD\n", "Host other\n  HostName other.example\n"
	writeTree(t, sshDir, map[string]string{"known_hosts": oldHosts, "config": oldConfig})
	before := sshAgents(t)
	k1, pub1 := keyPair(t, "")
	k2, pub2 := keyPair(t, "s3cret-Phrase")
	host1, host2 := sshd(t, 2222, pub1), sshd(t, 2223, pub2)
	time.Sleep(time.Second)
	newFakeTask(t)
	f := newArtifactReports(t)
	f.secureFiles = map[string][]byte{"k1": k1, "k2": k2}
	dumpOnFail(t, f, 7)
	work := t.TempDir()
	const ssh = "ssh -o BatchMode=yes "
	req := runInWork(t, f, work, fakeMessage(
		step("SshKeySetup", map[string]string{"knownHostsEntry": host1, "sshKeySecureFile": "k1", "addEntryToConfig": "true",
			"configHostAlias": "h1", "configHostname": "127.0.0.1", "configUser": "root", "configPort": "2222", "sshPublicKey": pub1}),
		step("SecureFileDownload", map[string]string{"secureFile": "k2"}),
		step("SshKeySetup", map[string]string{"knownHostsEntry": host2, "sshKeySecureFile": "k2", "sshPassphrase": "s3cret-Phrase"}),
		fakeStep(map[string]string{"sh": "set -e; " + ssh + "h1 echo one-ok; " + ssh + "-p 2223 root@127.0.0.1 echo two-ok; " +
			`ssh-add -l | sed 's/^/agent: /'; echo "keys=$(ssh-add -l | wc -l)"; test -f "$AGENT_TEMPDIRECTORY/k2" && echo "download kept"`}),
		// An unknown host is refused: BatchMode, and no known_hosts line.
		fakeStep(map[string]string{"sh": ssh + "-o UserKnownHostsFile=/dev/null -o StrictHostKeyChecking=yes -p 2222 root@127.0.0.1 true"}),
		step("SshKeySetup", map[string]string{"knownHostsEntry": host2, "sshKeySecureFile": "k2", "sshPassphrase": "wrong"}, "condition", "always()"),
		fakeStep(map[string]string{"sh": `ps -o pid,args -C ssh-agent; echo "sock=$SSH_AUTH_SOCK"`}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed,
		protocol.Succeeded)
	for _, want := range []string{"one-ok", "two-ok", "keys=2", "download kept"} {
		if !hasLine(t, f, 4, want) {
			t.Errorf("step 4 has no %q: %q", want, f.stepOutput(t, 4))
		}
	}
	noSecretInLog(t, f, 7, "s3cret-Phrase")
	if len(req.Issues) != 0 {
		t.Errorf("job issues %q", issueTexts(req.Issues))
	}
	if left := sshAgents(t); len(left) != len(before) {
		t.Errorf("ssh-agents before %q, after the job %q", before, left)
	}
	for name, want := range map[string]string{"known_hosts": oldHosts, "config": oldConfig} {
		if b, _ := os.ReadFile(filepath.Join(sshDir, name)); string(b) != want {
			t.Errorf("%s after the job: %q, want %q", name, b, want)
		}
	}
}

// TestRealT3Builds runs CMake, Ant, Grunt and Gulp on tiny projects.
func TestRealT3Builds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the projects are built on Linux")
	}
	for _, tool := range []string{"cmake", "cc", "ant", "java", "node", "npm"} {
		need(t, tool)
	}
	isolate(t)
	newFakeTask(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{
		"c/CMakeLists.txt": "cmake_minimum_required(VERSION 3.10)\nproject(hello C)\nadd_executable(hello main.c)\n",
		"c/main.c":         "#include <stdio.h>\nint main(void) { printf(\"hello from c\\n\"); return 0; }\n",
		"j/src/Hello.java": "public class Hello { public static void main(String[] a) { System.out.println(\"hello from java\"); } }\n",
		"j/build.xml": `<project name="t3" default="build">
  <target name="clean"><delete dir="out"/></target>
  <target name="build">
    <mkdir dir="out/classes"/>
    <javac srcdir="src" destdir="out/classes" includeantruntime="false"/>
    <java classname="Hello" classpath="out/classes" fork="true"/>
    <echo message="msg=${msg}"/>
  </target>
  <target name="report">
    <mkdir dir="out/reports"/>
    <echo file="out/reports/TEST-Hello.xml"><![CDATA[<testsuite name="Hello" tests="2" failures="1"><testcase classname="Hello" name="ok"/><testcase classname="Hello" name="bad"><failure message="boom">trace</failure></testcase></testsuite>]]></echo>
  </target>
  <target name="broken"><fail message="ant-broke"/></target>
</project>
`,
		"web/package.json": `{"name":"t3web","version":"1.0.0","private":true}`,
		"web/Gruntfile.js": `module.exports = function (grunt) {
  grunt.registerTask('build', function () { grunt.file.write('dist/grunt.txt', 'g'); grunt.log.writeln('grunt built ' + grunt.option('flavor')); });
  grunt.registerTask('broken', function () { grunt.fail.fatal('grunt-broke'); });
};
`,
		"web/gulpfile.js": `const fs = require('fs');
exports.build = function build(cb) { fs.mkdirSync('dist', { recursive: true }); fs.writeFileSync('dist/gulp.txt', 'g'); console.log('gulp built'); cb(); };
exports.broken = function broken(cb) { cb(new Error('gulp-broke')); };
`,
	})
	f := &fakeReports{}
	dumpOnFail(t, f, 17)
	runInWork(t, f, work, fakeMessage(
		step("CMakeBuild", map[string]string{"workingDirectory": "c/build", "cmakeArgs": `.. -DCMAKE_BUILD_TYPE=Release`}),
		step("CMakeBuild", map[string]string{"workingDirectory": "c/build", "cmakeArgs": "--build ."}),
		step("CMakeBuild", map[string]string{"workingDirectory": "c/build", "cmakeArgs": "--build . && ./hello", "runInsideShell": "true"}),
		step("CMakeBuild", map[string]string{"workingDirectory": "c/build", "cmakeArgs": "--build . --target nosuch"}),
		step("AntBuild", map[string]string{"buildFile": "j/build.xml", "targets": "clean build report", "options": "-Dmsg=hi",
			"testResultsFiles": "**/TEST-*.xml"}, "condition", "always()"),
		step("AntBuild", map[string]string{"buildFile": "j/build.xml", "targets": "broken", "publishJUnitResults": "false"}, "condition", "always()"),
		fakeStep(map[string]string{"sh": "cd web && npm install --no-audit --no-fund grunt@1 grunt-cli@1 gulp@5 >/dev/null && echo npm-ok"},
			"condition", "always()"),
		step("GruntRun", map[string]string{"gruntFile": "web/Gruntfile.js", "targets": "build", "arguments": "--flavor=blue"}, "condition", "always()"),
		step("GruntRun", map[string]string{"gruntFile": "web/Gruntfile.js", "targets": "broken"}, "condition", "always()"),
		step("GulpRun", map[string]string{"gulpFile": "web/gulpfile.js", "targets": "build"}, "condition", "always()"),
		step("GulpRun", map[string]string{"gulpFile": "web/gulpfile.js", "targets": "broken"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Succeeded, protocol.Failed,
		protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Succeeded, protocol.Failed)
	t.Log(runTool(t, ".", "cmake", "--version"), runTool(t, ".", "ant", "-version"), runTool(t, ".", "node", "--version"))
	checks := map[int][]string{3: {"hello from c"}, 5: {"hello from java", "msg=hi"}, 6: {"ant-broke"}, 8: {"grunt built blue"},
		9: {"grunt-broke"}, 10: {"gulp built"}, 11: {"gulp-broke"}}
	for seq, wants := range checks {
		for _, w := range wants {
			if !hasLine(t, f, seq, w) {
				t.Errorf("step %d has no %q: %q", seq, w, f.stepOutput(t, seq))
			}
		}
	}
	for _, p := range []string{"c/build/hello", "web/dist/grunt.txt", "web/dist/gulp.txt"} {
		if _, err := os.Stat(filepath.Join(src, p)); err != nil {
			t.Error(err)
		}
	}
	reps := f.testReports()
	if len(reps) != 1 || reps[0].StepSeq != 5 || reps[0].Run.Passed != 1 || reps[0].Run.Failed != 1 {
		t.Errorf("test reports %+v", reps)
	}
	commandLine(t, f, 8, "--gruntfile "+filepath.Join(src, "web", "Gruntfile.js")+" build --flavor=blue")
}

// TestRealT3CmdScript runs batch files with the real cmd.exe: arguments, a failure exit, stderr,
// and modifyEnvironment carried over to a later step.
func TestRealT3CmdScript(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd.exe runs on Windows")
	}
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{
		"tools/pack.cmd": "@echo off\r\necho arg1=%1\r\necho arg2=%~2\r\necho cwd=%CD%\r\nexit /b 0\r\n",
		"tools/fail.cmd": "@echo off\r\necho failing\r\nexit /b 3\r\n",
		"tools/soft.cmd": "@echo off\r\nset T3_SOFT=no\r\ncmd /c exit 5\r\n",
		"tools/err.cmd":  "@echo off\r\necho oops 1>&2\r\n",
		"tools/env.cmd":  "@echo off\r\nset T3_NEW=hello world\r\n" + `set "PATH=C:\t3-extra;%PATH%"` + "\r\nexit /b 0\r\n",
		"tools/show.cmd": "@echo off\r\necho new=%T3_NEW%\r\necho path=%PATH%\r\necho soft=%T3_SOFT%\r\nset T3_\r\nset PROMPT\r\nexit /b 0\r\n",
	})
	f := &fakeReports{}
	dumpOnFail(t, f, 8)
	req := runInWork(t, f, work, fakeMessage(
		step("CmdScript", map[string]string{"filename": "tools/pack.cmd", "arguments": `42 "a b"`}),
		step("CmdScript", map[string]string{"filename": "tools/pack.cmd", "workingFolder": "."}),
		step("CmdScript", map[string]string{"filename": "tools/fail.cmd", "modifyEnvironment": "true"}),
		step("CmdScript", map[string]string{"filename": "tools/err.cmd"}, "condition", "always()"),
		step("CmdScript", map[string]string{"filename": "tools/err.cmd", "failOnStandardError": "true"}, "condition", "always()"),
		step("CmdScript", map[string]string{"filename": "tools/env.cmd", "modifyEnvironment": "true"}, "condition", "always()"),
		step("CmdScript", map[string]string{"filename": "tools/soft.cmd", "modifyEnvironment": "true"}, "condition", "always()"),
		step("CmdScript", map[string]string{"filename": "tools/show.cmd"}, "condition", "always()"),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Succeeded, protocol.Failed, protocol.Succeeded,
		protocol.Failed, protocol.Succeeded)
	for seq, wants := range map[int][]string{1: {"arg1=42", "arg2=a b", "cwd=" + filepath.Join(src, "tools")}, 2: {"cwd=" + src},
		8: {"new=hello world", `path=C:\t3-extra;`, "soft="}} {
		for _, w := range wants {
			if !hasLine(t, f, seq, w) {
				t.Errorf("step %d has no %q: %q", seq, w, f.stepOutput(t, seq))
			}
		}
	}
	if !issueWith(f, 3, "exited with code 3") || !issueWith(f, 5, "failOnStderr") || !issueWith(f, 7, "exited with code 5") {
		t.Errorf("issues %q / %q / %q", issueTexts(f.record(3).Issues), issueTexts(f.record(5).Issues), issueTexts(f.record(7).Issues))
	}
	var set []string
	for _, l := range f.stepOutput(t, 6) {
		if k, ok := strings.CutPrefix(l, "Set "); ok {
			set = append(set, strings.TrimSuffix(k, " for the later steps"))
		}
	}
	slices.Sort(set)
	t.Logf("step 6 set %q; step 8: %q; job issues %q", set, f.stepOutput(t, 8), issueTexts(req.Issues))
	if !slices.Equal(set, []string{"PATH", "T3_NEW"}) && !slices.Equal(set, []string{"Path", "T3_NEW"}) {
		t.Errorf("modifyEnvironment set %q, want only the path and T3_NEW", set)
	}
	if hasLine(t, f, 8, "T3_SOFT=") || hasLine(t, f, 6, "Set PROMPT") {
		t.Errorf("a failed batch file or cmd.exe's own PROMPT leaked: %q", f.stepOutput(t, 8))
	}
}

// TestRealT3SshKeySetupWindows loads a passphrase key into Git for Windows' ssh-agent, lists it in
// a later step, and checks the job end stops the agent without a warning. The user profile is a
// temp folder, so the user's own ssh files are not touched.
func TestRealT3SshKeySetupWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Git for Windows' ssh-agent")
	}
	git := `C:\Program Files\Git\usr\bin`
	if _, err := os.Stat(filepath.Join(git, "ssh-agent.exe")); err != nil {
		t.Skip("no Git for Windows")
	}
	t.Setenv("PATH", git+string(os.PathListSeparator)+os.Getenv("PATH"))
	profile := t.TempDir()
	t.Setenv("USERPROFILE", profile)
	t.Setenv("HOME", profile)
	k, pub := keyPair(t, "w1n-Phrase")
	f := newArtifactReports(t)
	f.secureFiles = map[string][]byte{"wk": k}
	work := t.TempDir()
	writeTree(t, filepath.Join(work, "12", "s"), map[string]string{"list.cmd": "@echo off\r\necho sock=%SSH_AUTH_SOCK%\r\nssh-add.exe -l\r\n"})
	dumpOnFail(t, f, 3)
	req := runInWork(t, f, work, fakeMessage(
		step("SshKeySetup", map[string]string{"knownHostsEntry": "git.example ssh-ed25519 AAAAHOST", "sshKeySecureFile": "wk",
			"sshPassphrase": "w1n-Phrase", "addEntryToConfig": "true", "configHostAlias": "gx", "configHostname": "git.example", "sshPublicKey": pub}),
		step("SshKeySetup", map[string]string{"knownHostsEntry": "git2.example ssh-ed25519 AAAAHOST2", "sshKeySecureFile": "wk",
			"sshPassphrase": "w1n-Phrase"}),
		step("CmdScript", map[string]string{"filename": "list.cmd"}),
	))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	if !hasLine(t, f, 3, "t3 (ED25519)") {
		t.Errorf("list %q", f.stepOutput(t, 3))
	}
	t.Logf("job issues %q", issueTexts(req.Issues))
	if len(req.Issues) != 0 {
		t.Errorf("job issues %q", issueTexts(req.Issues))
	}
	for _, n := range []string{"known_hosts", "config"} {
		if b, err := os.ReadFile(filepath.Join(profile, ".ssh", n)); err != nil || len(b) != 0 {
			t.Errorf("%s after the job: %q %v", n, b, err)
		}
	}
	out, _ := exec.Command("tasklist", "/FI", "IMAGENAME eq ssh-agent.exe", "/FO", "CSV", "/NH").Output()
	t.Logf("ssh-agent processes after the job: %s", out)
}
