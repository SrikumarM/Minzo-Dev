// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// The feed tasks of batch T3-3 (docs/tasks/MavenFeedAuth.md, GradleFeedAuth.md, PipFeedAuth.md,
// TwineFeedAuth.md and CargoFeedAuth.md, ADR 0028). Like NpmFeedAuth@1 and NuGetFeedAuth@1 they
// give package-feed credentials to the later steps of the job: through job environment
// variables, or a 0600 file in Agent.TempDirectory, which the agent empties when the job ends.
// Only MavenFeedAuth@1 and GradleFeedAuth@1 write into the agent user's own files, as their
// pages say, and undo that when the job ends.
func init() {
	taskRunners["MavenFeedAuth@1"] = runMavenFeedAuth
	taskRunners["GradleFeedAuth@1"] = runGradleFeedAuth
	taskRunners["PipFeedAuth@1"] = runPipFeedAuth
	taskRunners["TwineFeedAuth@1"] = runTwineFeedAuth
	taskRunners["CargoFeedAuth@1"] = runCargoFeedAuth
}

// namedFeed is a connection with the name the task files its credentials under.
type namedFeed struct {
	name string
	c    *protocol.Connection
}

// feedUserPass is the user name and password a feed takes for c: a token goes as the password of
// tokenUser, which token feeds accept.
func feedUserPass(c *protocol.Connection, tokenUser string) (string, string) {
	if c.Auth.Token != "" {
		return tokenUser, c.Auth.Token
	}
	return c.Auth.Username, c.Auth.Password
}

// feedTargets is feedConnection at feedUrl when the two are set, named after the connection, or
// else every connection of the list inputs, in order. Setting only one of the pair, or the pair
// with a list, fails.
func feedTargets(s *stepRun, lists ...string) ([]namedFeed, error) {
	one, err := s.connection("feedConnection", "package-feed")
	if err != nil {
		return nil, err
	}
	if feedURL := s.inputs["feedUrl"]; one != nil || feedURL != "" {
		if one == nil || feedURL == "" {
			return nil, errors.New("the inputs feedConnection and feedUrl are set together")
		}
		for _, l := range lists {
			if s.inputs[l] != "" {
				return nil, fmt.Errorf("the input feedConnection cannot be combined with %s", l)
			}
		}
		c := *one
		c.URL = feedURL
		return []namedFeed{{s.inputs["feedConnection"], &c}}, nil
	}
	var out []namedFeed
	for _, l := range lists {
		for _, name := range connectionNames(s.inputs[l]) {
			c, err := s.connectionNamed(l, "package-feed", name)
			if err != nil {
				return nil, err
			}
			out = append(out, namedFeed{name, c})
		}
	}
	return out, nil
}

// runMavenFeedAuth adds a <server> entry per feed to the agent user's ~/.m2/settings.xml and
// puts the file back as it was when the job ends. With feedConnection, the entries are the ids
// of artifactsFeeds (the connection's name when it is empty), all with its credentials; without
// it, one entry per connection of mavenServiceConnections, named after the connection.
func runMavenFeedAuth(_ context.Context, s *stepRun) (string, error) {
	one, err := s.connection("feedConnection", "package-feed")
	if err != nil {
		return "", err
	}
	ids := connectionNames(s.inputs["artifactsFeeds"])
	var feeds []namedFeed
	switch {
	case one != nil:
		if len(ids) == 0 {
			ids = []string{s.inputs["feedConnection"]}
		}
		for _, id := range ids {
			feeds = append(feeds, namedFeed{id, one})
		}
		if s.inputs["mavenServiceConnections"] != "" {
			s.warn("feedConnection is set, so mavenServiceConnections was ignored")
		}
	case len(ids) > 0:
		return "", errors.New("the input artifactsFeeds names the entries that get the credentials of feedConnection, so it needs feedConnection; list connections in mavenServiceConnections instead")
	default:
		if feeds, err = feedTargets(s, "mavenServiceConnections"); err != nil {
			return "", err
		}
	}
	if len(feeds) == 0 {
		s.warn("no feed connection was given, so no credentials were written")
		return protocol.Succeeded, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	file := filepath.Join(home, ".m2", "settings.xml")
	old, err := os.ReadFile(file)
	existed := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	mode := fs.FileMode(0o600)
	if fi, err := os.Stat(file); err == nil {
		mode = fi.Mode().Perm()
	}
	// One entry per id, the last feed of an id winning.
	var order []string
	ours := map[string]string{} // id to the <server> element this job writes
	for _, f := range feeds {
		user, pass := feedUserPass(f.c, "token")
		if esc := xmlAttr(pass); esc != pass {
			s.m.Add(esc)
		}
		if _, ok := ours[f.name]; !ok {
			order = append(order, f.name)
		}
		ours[f.name] = "<server>\n      <id>" + xmlAttr(f.name) + "</id>\n      <username>" + xmlAttr(user) +
			"</username>\n      <password>" + xmlAttr(pass) + "</password>\n    </server>"
	}
	// An id the file has is replaced where it stands; the others are added to <servers>.
	present := map[string]bool{}
	if _, err := mavenSettings(string(old), func(id, _ string) (string, bool) { present[id] = true; return "", false }, ""); err != nil {
		return "", fmt.Errorf("%s: %w", file, err)
	}
	var add strings.Builder
	for _, id := range order {
		if !present[id] {
			add.WriteString("    " + ours[id] + "\n")
		}
	}
	replaced := map[string][]string{} // id to the entries this job replaced, in file order
	text, err := mavenSettings(string(old), func(id, raw string) (string, bool) {
		e, ok := ours[id]
		if ok {
			replaced[id] = append(replaced[id], raw)
		}
		return e, ok
	}, add.String())
	if err != nil {
		return "", fmt.Errorf("%s: %w", file, err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return "", err
	}
	// Registered before the write, so a write that failed half way is undone too. It takes out
	// only the entries this job wrote, from the file as it is then, so the entries another agent
	// under the same user wrote meanwhile stay.
	s.atJobEnd(func() error {
		cur, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("remove the entries of MavenFeedAuth@1 from %s: %w", file, err)
		}
		used := map[string]int{}
		text, err := mavenSettings(string(cur), func(id, raw string) (string, bool) {
			if raw != ours[id] {
				return "", false // not written by this job, or changed since
			}
			k := used[id]
			used[id]++
			if k < len(replaced[id]) {
				return replaced[id][k], true
			}
			return "", true
		}, "")
		empty, _ := mavenSettings("", nil, "")
		switch {
		case err != nil:
			return fmt.Errorf("remove the entries of MavenFeedAuth@1 from %s: %w", file, err)
		case text == string(cur):
			return nil
		case !existed && text == empty:
			return os.Remove(file)
		}
		// The original permissions only once the file is as it was: it may hold another job's entries.
		m := fs.FileMode(0o600)
		if text == string(old) {
			m = mode
		}
		if err := writeFileAtomic(file, text); err != nil {
			return fmt.Errorf("remove the entries of MavenFeedAuth@1 from %s: %w", file, err)
		}
		return os.Chmod(file, m)
	})
	// shortcut: the agent user's own settings.xml holds the credentials while the job runs, so two agents under one user see each other's entries, an agent that dies mid-job leaves them there, and two jobs that write one id can leave the first job's entry, give each job its own settings file through MAVEN_ARGS once every supported Maven reads it (TD-183)
	if err := writeFileAtomic(file, text); err != nil {
		return "", err
	}
	s.log(fmt.Sprintf("Added the server entries %s to %s for the rest of the job; they are taken out again when the job ends",
		strings.Join(order, ", "), file))
	return protocol.Succeeded, nil
}

// writeFileAtomic replaces file with text through a temp file beside it, readable by the agent's
// user only, so a failed write leaves the old file whole.
func writeFileAtomic(file, text string) error {
	return writeAtomic(file, func(w io.Writer) error {
		_, err := io.WriteString(w, text)
		return err
	})
}

// mavenSettings is the settings.xml text old with each <server> entry of <settings><servers>
// that change accepts replaced by the text change returns, or removed with its line when that
// is "", and add inserted into <servers>, which is made when there is none. change gets the
// entry's trimmed id and its text from <server> to </server>. Everything else is kept as it is,
// a UTF-8 byte order mark too; a file that declares another encoding is refused.
func mavenSettings(old string, change func(id, raw string) (string, bool), add string) (string, error) {
	if strings.TrimSpace(old) == "" {
		return "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<settings>\n  <servers>\n" + add + "  </servers>\n</settings>\n", nil
	}
	bom := ""
	if rest, ok := strings.CutPrefix(old, "\ufeff"); ok {
		bom, old = "\ufeff", rest
	}
	type edit struct {
		from, to int64
		text     string
	}
	var edits []edit
	var path []string
	var start, startEnd int64 // of the element last started
	var id string
	d := xml.NewDecoder(strings.NewReader(old))
	d.CharsetReader = func(label string, _ io.Reader) (io.Reader, error) {
		return nil, fmt.Errorf("it declares the encoding %s, and only UTF-8 can be edited: save it as UTF-8", label)
	}
	for {
		off := d.InputOffset()
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			path = append(path, t.Name.Local)
			startEnd = d.InputOffset()
			if p := strings.Join(path, "/"); p == "settings/servers/server" {
				start, id = off, ""
			} else if p == "settings/servers" || p == "settings" {
				start = off
			}
		case xml.CharData:
			if strings.Join(path, "/") == "settings/servers/server/id" {
				id += string(t)
			}
		case xml.EndElement:
			// A self-closing element ends where its start ends.
			empty := off == startEnd && strings.HasSuffix(old[:off], "/>")
			switch strings.Join(path, "/") {
			case "settings/servers/server":
				end := d.InputOffset()
				if change == nil {
					break
				}
				if text, ok := change(strings.TrimSpace(id), old[start:end]); ok {
					from, to := start, end
					if text == "" {
						from, to = wholeLine(old, from, to)
					}
					edits = append(edits, edit{from, to, text})
				}
			case "settings/servers":
				if empty {
					edits = append(edits, edit{start, off, "<servers>\n" + add + "  </servers>"})
				} else if add != "" {
					at := lineStart(old, off)
					edits = append(edits, edit{at, at, add})
				}
				add = ""
			case "settings":
				if empty {
					edits = append(edits, edit{start, off, "<settings>\n  <servers>\n" + add + "  </servers>\n</settings>"})
				} else if add != "" {
					at := lineStart(old, off)
					edits = append(edits, edit{at, at, "  <servers>\n" + add + "  </servers>\n"})
				}
				add = ""
			}
			path = path[:len(path)-1]
			startEnd = -1
		}
	}
	if add != "" {
		return "", errors.New("it has no <settings> element")
	}
	var b strings.Builder
	b.WriteString(bom)
	at := int64(0)
	for _, e := range edits {
		b.WriteString(old[at:e.from])
		b.WriteString(e.text)
		at = e.to
	}
	b.WriteString(old[at:])
	return b.String(), nil
}

// wholeLine is from..to widened to its whole line, line end included, when only blanks stand
// beside it there, so that a removed element leaves no empty line.
func wholeLine(text string, from, to int64) (int64, int64) {
	ls := lineStart(text, from)
	if ls > 0 && text[ls-1] != '\n' {
		return from, to
	}
	rest := text[to:]
	j := strings.IndexByte(rest, '\n')
	if j < 0 {
		j = len(rest) - 1
	}
	if strings.TrimSpace(rest[:j+1]) != "" {
		return from, to
	}
	return ls, to + int64(j) + 1
}

// lineStart is off, or the start of its line when only blanks come before it there, so that an
// insertion keeps the indentation of the closing tag at off.
func lineStart(text string, off int64) int64 {
	if i := strings.LastIndexByte(text[:off], '\n'); i >= 0 && strings.TrimSpace(text[i+1:off]) == "" {
		return int64(i + 1)
	}
	return off
}

// gradleInitScript gives the Maven repositories of a build whose URL is a key of the JSON file
// GRADLE_FEED_AUTH_FILE names their credentials. It does nothing in a build without the variable.
const gradleInitScript = `// Written by GradleFeedAuth@1 and removed when its job ends.
def path = System.getenv('GRADLE_FEED_AUTH_FILE')
if (path && new File(path).isFile()) {
    def feeds = new groovy.json.JsonSlurper().parse(new File(path))
    def auth = { repos ->
        repos.withType(MavenArtifactRepository).configureEach { r ->
            def c = r.url == null ? null : feeds[r.url.toString().replaceAll('/+$', '').toLowerCase()]
            if (c) {
                r.credentials.username = c.username
                r.credentials.password = c.password
            }
        }
    }
    settingsEvaluated { s ->
        auth(s.pluginManagement.repositories)
        try { auth(s.dependencyResolutionManagement.repositories) } catch (MissingPropertyException ignored) {}
    }
    allprojects {
        auth(buildscript.repositories)
        auth(repositories)
        pluginManager.withPlugin('maven-publish') { auth(extensions.getByName('publishing').repositories) }
    }
}
`

// gradleURL is a quoted http(s) URL in a Gradle build file.
var gradleURL = regexp.MustCompile(`["'](https?://[^"'\s$]+)["']`)

// runGradleFeedAuth gives feedConnection's credentials to the feed URLs of repositoryUrl, or to
// those of the build files on the connection's host, through an auth file in
// Agent.TempDirectory that an init script in the Gradle user home reads.
func runGradleFeedAuth(_ context.Context, s *stepRun) (string, error) {
	c, err := s.connection("feedConnection", "package-feed")
	if err != nil {
		return "", err
	}
	urls := lines(s.inputs["repositoryUrl"])
	if len(urls) == 0 {
		var files []string
		for _, f := range lines(s.inputs["buildFiles"]) {
			files = append(files, s.underWorkDir(f))
		}
		listed := len(files) > 0
		if !listed {
			for _, f := range []string{"settings.gradle", "settings.gradle.kts", "build.gradle", "build.gradle.kts"} {
				files = append(files, filepath.Join(s.workDir, f))
			}
		}
		for _, f := range files {
			b, err := os.ReadFile(f)
			if errors.Is(err, fs.ErrNotExist) && !listed {
				continue
			}
			if err != nil {
				return "", fmt.Errorf("read buildFiles: %w", err)
			}
			for _, m := range gradleURL.FindAllStringSubmatch(string(b), -1) {
				// Only the connection's own host gets its credentials, never a public repository.
				if c != nil && sameHost(m[1], c.URL) && !slices.Contains(urls, m[1]) {
					urls = append(urls, m[1])
				}
			}
		}
	}
	if len(urls) == 0 {
		s.log("No feed URL was found, so nothing was configured")
		return protocol.Succeeded, nil
	}
	if c == nil {
		return "", errors.New("the input feedConnection is required: it gives the feeds their credentials")
	}
	if v := s.inputs["pluginToolVersion"]; v != "" {
		s.warn("pluginToolVersion has no effect: the task installs no credential plugin")
	}
	authFile := filepath.Join(s.temp, "gradle-feed-auth.json")
	feeds := map[string]map[string]string{}
	if b, err := os.ReadFile(authFile); err == nil {
		if err := json.Unmarshal(b, &feeds); err != nil {
			return "", fmt.Errorf("read %s: %w", authFile, err)
		}
	}
	user, pass := feedUserPass(c, "token")
	for _, u := range urls {
		feeds[strings.ToLower(strings.TrimRight(u, "/"))] = map[string]string{"username": user, "password": pass}
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // a password with < > & stays as the masker knows it
	if err := enc.Encode(feeds); err != nil {
		return "", err
	}
	if err := os.WriteFile(authFile, []byte(b.String()), 0o600); err != nil {
		return "", fmt.Errorf("write the Gradle auth file: %w", err)
	}
	home := s.inputs["gradleUserHome"]
	switch {
	case home != "":
		home = s.underWorkDir(home)
	case envValue(s.env, "GRADLE_USER_HOME") != "":
		home = envValue(s.env, "GRADLE_USER_HOME")
	default:
		h, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(h, ".gradle")
	}
	// One script per job folder: a later run of the job finds it, another agent writes its own.
	script := filepath.Join(home, "init.d", fmt.Sprintf("feed-auth-%x.gradle", sha256.Sum256([]byte(authFile))))
	if _, err := os.Stat(script); err != nil {
		if err := os.MkdirAll(filepath.Dir(script), 0o700); err != nil {
			return "", err
		}
		// shortcut: the init script goes into the Gradle user home, which agents under one user share, so an agent that dies mid-job leaves it there (it acts only in a build with GRADLE_FEED_AUTH_FILE set), pass it with --init-script from a GradleBuild@1 input when that is a problem (TD-184)
		// Registered before the write, and the write is atomic: a half-written script in init.d
		// would break every Gradle build of the user.
		s.atJobEnd(func() error {
			if err := os.Remove(script); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		})
		if err := writeFileAtomic(script, gradleInitScript); err != nil {
			return "", err
		}
	}
	s.setJobEnv("GRADLE_FEED_AUTH_FILE", authFile)
	s.log(fmt.Sprintf("The Gradle builds of the rest of the job get the credentials of connection '%s' for %s, through %s",
		s.inputs["feedConnection"], strings.Join(urls, ", "), script))
	return protocol.Succeeded, nil
}

// sameHost reports whether two URLs have the same scheme and host, ignoring case.
func sameHost(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	return err1 == nil && err2 == nil && ua.Host != "" && strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}

// runPipFeedAuth sets PIP_INDEX_URL and PIP_EXTRA_INDEX_URL for the later steps of the job, each
// index URL with its credentials in it.
func runPipFeedAuth(_ context.Context, s *stepRun) (string, error) {
	feeds, err := feedTargets(s, "artifactFeeds", "pythonDownloadServiceConnections")
	if err != nil {
		return "", err
	}
	if len(feeds) == 0 {
		s.warn("no feed connection was given, so no index was set")
		return protocol.Succeeded, nil
	}
	var indexes []string
	for _, f := range feeds {
		u, err := url.Parse(strings.TrimSpace(f.c.URL))
		if err != nil || u.Host == "" {
			return "", fmt.Errorf("connection '%s': '%s' is not an index URL", f.name, f.c.URL)
		}
		user, pass := feedUserPass(f.c, "__token__")
		u.User = url.UserPassword(user, pass)
		// The URL carries the password escaped; the masker knows it plain only.
		if _, esc, _ := strings.Cut(u.User.String(), ":"); esc != pass {
			s.m.Add(esc)
		}
		indexes = append(indexes, u.String())
	}
	if !boolInput(s, "onlyAddExtraIndex", false) {
		s.setJobEnv("PIP_INDEX_URL", indexes[0])
		indexes = indexes[1:]
	}
	s.setJobEnv("PIP_EXTRA_INDEX_URL", strings.Join(indexes, " "))
	var names []string
	for _, f := range feeds {
		names = append(names, f.name)
	}
	s.log("pip in the later steps of the job uses the indexes of " + strings.Join(names, ", "))
	return protocol.Succeeded, nil
}

// runTwineFeedAuth writes a .pypirc with one section per upload target into Agent.TempDirectory
// and points the variable PYPIRC_PATH at it; the file of an earlier run is removed.
func runTwineFeedAuth(_ context.Context, s *stepRun) (string, error) {
	feeds, err := feedTargets(s, "artifactFeed", "pythonUploadServiceConnection")
	if err != nil {
		return "", err
	}
	if len(feeds) == 0 {
		s.warn("no feed connection was given, so no .pypirc was written")
		return protocol.Succeeded, nil
	}
	var names, sections []string
	for _, f := range feeds {
		if strings.ContainsAny(f.name+f.c.URL, "[]\r\n") {
			return "", fmt.Errorf("connection '%s' cannot be written to a .pypirc", f.name)
		}
		user, pass := feedUserPass(f.c, "__token__")
		names = append(names, f.name)
		sections = append(sections, "["+f.name+"]\nrepository = "+f.c.URL+"\nusername = "+user+"\npassword = "+pass+"\n")
	}
	text := "[distutils]\nindex-servers =\n    " + strings.Join(names, "\n    ") + "\n\n" + strings.Join(sections, "\n")
	file, err := writeTemp(s.temp, "pypirc-*", []byte(text))
	if err != nil {
		return "", fmt.Errorf("write the .pypirc: %w", err)
	}
	if prev := envValue(s.env, "PYPIRC_PATH"); prev != "" && filepath.Dir(prev) == filepath.Clean(s.temp) {
		os.Remove(prev)
	}
	s.setVariable("PYPIRC_PATH", file)
	s.log("Wrote the upload targets " + strings.Join(names, ", ") + " to " + file + " ($(PYPIRC_PATH)) for the later steps of the job")
	return protocol.Succeeded, nil
}

var (
	cargoTable  = regexp.MustCompile(`^\[\s*registries\s*(?:\.\s*("[^"]*"|'[^']*'|[A-Za-z0-9_-]+)\s*)?\]`)
	cargoIndex  = regexp.MustCompile(`^index\s*=\s*("[^"]*"|'[^']*')`)
	cargoInline = regexp.MustCompile(`^("[^"]*"|'[^']*'|[A-Za-z0-9_-]+)\s*=\s*\{[^}]*\bindex\s*=\s*("[^"]*"|'[^']*')`)
)

// cargoRegistries reads the registries a cargo config.toml declares, name to index URL: the
// index of each [registries.<name>] table and each <name> = { index = "..." } of [registries].
// shortcut: a TOML subset, one key per line and strings without escapes, read the file with a TOML parser if configs need more (TD-185)
func cargoRegistries(text string) map[string]string {
	unquote := func(v string) string { return strings.Trim(v, `"'`) }
	out := map[string]string{}
	table, inRegistries := "", false
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			m := cargoTable.FindStringSubmatch(line)
			table, inRegistries = "", m != nil && m[1] == ""
			if m != nil {
				table = unquote(m[1])
			}
			continue
		}
		if m := cargoIndex.FindStringSubmatch(line); table != "" && m != nil {
			out[table] = unquote(m[1])
		} else if m := cargoInline.FindStringSubmatch(line); inRegistries && m != nil {
			out[unquote(m[1])] = unquote(m[2])
		}
	}
	return out
}

// runCargoFeedAuth sets CARGO_REGISTRIES_<NAME>_TOKEN for the registries of configFile, for the
// later steps of the job: feedConnection's for each of registryNames, or each connection of
// cargoServiceConnections for the registry with its index URL. crates-io sets
// CARGO_REGISTRY_TOKEN.
func runCargoFeedAuth(_ context.Context, s *stepRun) (string, error) {
	file, err := inputPath(s, "configFile")
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("read configFile: %w", err)
	}
	registries := cargoRegistries(string(b))
	one, err := s.connection("feedConnection", "package-feed")
	if err != nil {
		return "", err
	}
	var set []namedFeed // registry name and its connection
	names := connectionNames(s.inputs["registryNames"])
	switch {
	case one != nil || len(names) > 0:
		if one == nil || len(names) == 0 {
			return "", errors.New("the inputs feedConnection and registryNames are set together")
		}
		if s.inputs["cargoServiceConnections"] != "" {
			return "", errors.New("the input feedConnection cannot be combined with cargoServiceConnections")
		}
		for _, n := range names {
			if _, ok := registries[n]; !ok && n != "crates-io" {
				return "", fmt.Errorf("%s declares no registry '%s'", file, n)
			}
			set = append(set, namedFeed{n, one})
		}
	default:
		feeds, err := feedTargets(s, "cargoServiceConnections")
		if err != nil {
			return "", err
		}
		index := func(u string) string { return strings.TrimPrefix(strings.TrimSpace(u), "sparse+") }
		for _, f := range feeds {
			found := false
			for _, n := range slices.Sorted(maps.Keys(registries)) {
				if sameFeed(index(registries[n]), index(f.c.URL)) {
					set, found = append(set, namedFeed{n, f.c}), true
				}
			}
			if !found {
				return "", fmt.Errorf("connection '%s': no registry of %s has the index %s", f.name, file, f.c.URL)
			}
		}
	}
	if len(set) == 0 {
		s.warn("no credential input was given, so no token was set")
		return protocol.Succeeded, nil
	}
	for _, r := range set {
		token := r.c.Auth.Token
		if token == "" {
			// cargo sends the token as the Authorization header as it is.
			token = "Basic " + base64.StdEncoding.EncodeToString([]byte(r.c.Auth.Username+":"+r.c.Auth.Password))
		}
		prefix := "CARGO_REGISTRIES_" + strings.ToUpper(strings.ReplaceAll(r.name, "-", "_")) + "_"
		if r.name == "crates-io" {
			prefix = "CARGO_REGISTRY_"
		}
		s.setJobEnv(prefix+"TOKEN", token)
		// cargo reads the variable only through this provider, and wants one named for a
		// registry with auth-required.
		s.setJobEnv(prefix+"CREDENTIAL_PROVIDER", "cargo:token")
		s.log(fmt.Sprintf("Registry '%s' gets a token for the later steps of the job, in %sTOKEN", r.name, prefix))
	}
	return protocol.Succeeded, nil
}
