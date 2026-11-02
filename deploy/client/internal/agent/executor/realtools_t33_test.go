// SPDX-License-Identifier: Apache-2.0

//go:build realtools

package executor

// Real-tool runs of the T3-3 feed tasks: a later step's real mvn, gradle, pip, twine and cargo
// use the credentials an earlier FeedAuth step gave the job. The Maven repository and the cargo
// sparse registry are basic-auth HTTP servers of the test; the Python index comes from the
// environment:
//   T33_PYPI       URL of a pypiserver that asks for user ci, password T33_PYPI_PASS, to list,
//                  download and upload

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// authServer is a basic-auth HTTP file server: GET reads, PUT writes. Every request without
// user:pass is answered 401 with a challenge and counted.
type authServer struct {
	*httptest.Server
	mu      sync.Mutex
	files   map[string][]byte
	denied  int
	granted int
}

func newAuthServer(t *testing.T, user, pass string, files map[string][]byte) *authServer {
	a := &authServer{files: files}
	a.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if u, p, ok := r.BasicAuth(); !ok || u != user || p != pass {
			a.denied++
			w.Header().Set("WWW-Authenticate", `Basic realm="t33"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		a.granted++
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			a.files[r.URL.Path] = b
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet, http.MethodHead:
			b, ok := a.files[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Write(b)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(a.Close)
	return a
}

func (a *authServer) file(p string) ([]byte, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	b, ok := a.files[p]
	return b, ok
}

const libPom = `<project><modelVersion>4.0.0</modelVersion><groupId>com.example</groupId><artifactId>t33lib</artifactId><version>1.0</version></project>`

// mavenRepo is a Maven repository under /maven/ with com.example:t33lib:1.0.
func mavenRepo(t *testing.T, user, pass string) *authServer {
	var jar bytes.Buffer
	z := zip.NewWriter(&jar)
	w, _ := z.Create("META-INF/MANIFEST.MF")
	w.Write([]byte("Manifest-Version: 1.0\n"))
	z.Close()
	base := "/maven/com/example/t33lib/1.0/t33lib-1.0"
	return newAuthServer(t, user, pass, map[string][]byte{base + ".pom": []byte(libPom), base + ".jar": jar.Bytes()})
}

// TestRealT33Maven: MavenFeedAuth writes the server entry; a later mvn resolves a dependency
// from the basic-auth repository and deploys a file to it with that entry; the job end puts the
// user's settings.xml back.
func TestRealT33Maven(t *testing.T) {
	need(t, "mvn")
	home, _ := os.UserHomeDir()
	settings := filepath.Join(home, ".m2", "settings.xml")
	orig := "<settings>\n  <interactiveMode>false</interactiveMode>\n</settings>\n"
	writeTree(t, filepath.Dir(settings), map[string]string{"settings.xml": orig})
	t.Cleanup(func() { os.Remove(settings) })
	pass := "mvn-Secret-77"
	repo := mavenRepo(t, "deployer", pass)
	newFakeTask(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"pom.xml": `<project><modelVersion>4.0.0</modelVersion>
<groupId>com.example</groupId><artifactId>app</artifactId><version>1.0</version>
<repositories><repository><id>internal</id><url>` + repo.URL + `/maven/</url></repository></repositories>
<dependencies><dependency><groupId>com.example</groupId><artifactId>t33lib</artifactId><version>1.0</version></dependency></dependencies>
</project>`, "out.txt": "deployed"})
	f := &fakeReports{}
	dumpOnFail(t, f, 3)
	mvn := "mvn -B -ntp -Dmaven.repo.local=" + filepath.Join(work, "m2repo")
	runInWork(t, f, work, t3conns(fakeMessage(
		step("MavenFeedAuth", map[string]string{"mavenServiceConnections": "internal"}),
		fakeStep(map[string]string{"sh": mvn + " dependency:resolve"}),
		fakeStep(map[string]string{"sh": mvn + " deploy:deploy-file -DrepositoryId=internal -Durl=" + repo.URL + "/maven/ -Dfile=out.txt" +
			" -DgroupId=com.example -DartifactId=up -Dversion=2.0 -Dpackaging=txt -DgeneratePom=false"}),
	), map[string]protocol.Connection{"internal": {Kind: "package-feed", URL: repo.URL + "/maven/", Auth: protocol.ConnectionAuth{Username: "deployer", Password: pass}}}))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	if b, ok := repo.file("/maven/com/example/up/2.0/up-2.0.txt"); !ok || string(b) != "deployed" {
		t.Errorf("deployed file %q, %v", b, ok)
	}
	if _, err := os.Stat(filepath.Join(work, "m2repo", "com", "example", "t33lib", "1.0", "t33lib-1.0.jar")); err != nil {
		t.Errorf("the dependency was not resolved: %v", err)
	}
	if got := readFile(t, settings); got != orig {
		t.Errorf("settings.xml after the job:\n%s", got)
	}
	noSecretInLog(t, f, 3, pass)
}

// TestRealT33Gradle: GradleFeedAuth finds the repository URL in build.gradle; a later gradle
// resolves a dependency from it and publishes with maven-publish; the init script goes at the
// job end.
func TestRealT33Gradle(t *testing.T) {
	need(t, "gradle")
	pass := "gradle-Secret-88"
	repo := mavenRepo(t, "token", pass)
	gh := t.TempDir()
	t.Setenv("GRADLE_USER_HOME", gh)
	newFakeTask(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"settings.gradle": "rootProject.name = 'app'\n", "build.gradle": `
apply plugin: 'maven-publish'
group = 'com.example'
version = '3.0'
repositories { maven { url = '` + repo.URL + `/maven/'; allowInsecureProtocol = true } }
configurations { lib }
dependencies { lib 'com.example:t33lib:1.0' }
tasks.register('fetch') { doLast { configurations.lib.files.each { println "got " + it.name } } }
publishing {
  publications { p(MavenPublication) { artifactId = 'gup'; artifact(file('out.txt')) { extension = 'txt' } } }
  repositories { maven { url = '` + repo.URL + `/maven/'; allowInsecureProtocol = true } }
}
`, "out.txt": "published"})
	f := &fakeReports{}
	dumpOnFail(t, f, 3)
	runInWork(t, f, work, t3conns(fakeMessage(
		step("GradleFeedAuth", map[string]string{"feedConnection": "feed"}),
		fakeStep(map[string]string{"sh": "gradle --no-daemon -q fetch"}),
		fakeStep(map[string]string{"sh": "gradle --no-daemon -q publish"}),
	), map[string]protocol.Connection{"feed": {Kind: "package-feed", URL: repo.URL + "/maven/", Auth: protocol.ConnectionAuth{Token: pass}}}))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	if !hasLine(t, f, 2, "got t33lib-1.0.jar") {
		t.Errorf("fetch %q", f.stepOutput(t, 2))
	}
	if b, ok := repo.file("/maven/com/example/gup/3.0/gup-3.0.txt"); !ok || string(b) != "published" {
		t.Errorf("published file %q, %v", b, ok)
	}
	if left, _ := os.ReadDir(filepath.Join(gh, "init.d")); len(left) != 0 {
		t.Errorf("init.d after the job: %v", left)
	}
	noSecretInLog(t, f, 3, pass)
}

// pyWheel is a minimal wheel of t33demo 1.0.
func pyWheel(t *testing.T) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range map[string]string{
		"t33demo/__init__.py":            "X = 1\n",
		"t33demo-1.0.dist-info/METADATA": "Metadata-Version: 2.1\nName: t33demo\nVersion: 1.0\n",
		"t33demo-1.0.dist-info/WHEEL":    "Wheel-Version: 1.0\nGenerator: t33\nRoot-Is-Purelib: true\nTag: py3-none-any\n",
		"t33demo-1.0.dist-info/RECORD":   "",
	} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	z.Close()
	return b.Bytes()
}

// TestRealT33Python: TwineFeedAuth's .pypirc lets a later twine upload a wheel to a real
// pypiserver that asks for a password, and PipFeedAuth's index URL lets a later pip download it.
func TestRealT33Python(t *testing.T) {
	index := envOrSkip(t, "T33_PYPI")
	pass := envOrSkip(t, "T33_PYPI_PASS")
	need(t, "twine")
	need(t, "pip")
	newFakeTask(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{"dist/t33demo-1.0-py3-none-any.whl": string(pyWheel(t))})
	host, _ := url.Parse(index)
	f := &fakeReports{}
	dumpOnFail(t, f, 4)
	runInWork(t, f, work, t3conns(fakeMessage(
		step("TwineFeedAuth", map[string]string{"artifactFeed": "pyfeed"}),
		fakeStep(map[string]string{"sh": `twine upload --disable-progress-bar -r pyfeed --config-file "$(PYPIRC_PATH)" dist/*`}),
		step("PipFeedAuth", map[string]string{"artifactFeeds": "pyindex"}),
		fakeStep(map[string]string{"sh": `pip download --no-deps --disable-pip-version-check --no-cache-dir -d got t33demo==1.0 && ls got`},
			"env", map[string]string{"PIP_TRUSTED_HOST": host.Hostname()}),
	), map[string]protocol.Connection{
		"pyfeed":  {Kind: "package-feed", URL: index + "/", Auth: protocol.ConnectionAuth{Username: "ci", Password: pass}},
		"pyindex": {Kind: "package-feed", URL: index + "/simple/", Auth: protocol.ConnectionAuth{Username: "ci", Password: pass}},
	}))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded)
	if !hasLine(t, f, 4, "t33demo-1.0-py3-none-any.whl") {
		t.Errorf("pip download %q", f.stepOutput(t, 4))
	}
	noSecretInLog(t, f, 4, pass)
}

// crate is the .crate file of name 0.1.0 and its sha256.
func crate(t *testing.T, name string) ([]byte, string) {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for p, body := range map[string]string{
		"Cargo.toml": "[package]\nname = \"" + name + "\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
		"src/lib.rs": "pub fn x() -> u32 { 1 }\n",
	} {
		if err := tw.WriteHeader(&tar.Header{Name: name + "-0.1.0/" + p, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	sum := sha256.Sum256(b.Bytes())
	return b.Bytes(), hex.EncodeToString(sum[:])
}

// TestRealT33Cargo: CargoFeedAuth matches the connection to the registry of .cargo/config.toml
// by its index URL; a later cargo fetches a crate from a sparse registry that wants the token on
// every request (auth-required).
func TestRealT33Cargo(t *testing.T) {
	need(t, "cargo")
	pass := "cargo-Secret-99"
	t.Setenv("CARGO_HOME", t.TempDir())
	body, sum := crate(t, "t33dep")
	files := map[string][]byte{}
	reg := newAuthServer(t, "u", pass, files)
	reg.mu.Lock()
	files["/index/config.json"] = []byte(`{"dl":"` + reg.URL + `/dl/{crate}/{version}/download","api":"` + reg.URL + `","auth-required":true}`)
	files["/index/t3/3d/t33dep"] = []byte(`{"name":"t33dep","vers":"0.1.0","deps":[],"cksum":"` + sum + `","features":{},"yanked":false}` + "\n")
	files["/dl/t33dep/0.1.0/download"] = body
	reg.mu.Unlock()
	newFakeTask(t)
	work := t.TempDir()
	src := filepath.Join(work, "12", "s")
	writeTree(t, src, map[string]string{
		".cargo/config.toml": "[registries]\ncorp = { index = \"sparse+" + reg.URL + "/index/\" }\n",
		"Cargo.toml":         "[package]\nname = \"app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n[dependencies]\nt33dep = { version = \"0.1\", registry = \"corp\" }\n",
		"src/lib.rs":         "pub fn y() -> u32 { t33dep::x() }\n",
	})
	f := &fakeReports{}
	dumpOnFail(t, f, 2)
	runInWork(t, f, work, t3conns(fakeMessage(
		step("CargoFeedAuth", map[string]string{"configFile": ".cargo/config.toml", "cargoServiceConnections": "crates"}),
		fakeStep(map[string]string{"sh": "cargo build"}),
	), map[string]protocol.Connection{"crates": {Kind: "package-feed", URL: reg.URL + "/index", Auth: protocol.ConnectionAuth{Username: "u", Password: pass}}}))
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded)
	if reg.granted < 3 {
		t.Errorf("the registry granted %d requests", reg.granted)
	}
	noSecretInLog(t, f, 2, pass, base64.StdEncoding.EncodeToString([]byte("u:"+pass)))
}
