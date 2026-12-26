// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"minzo.dev/minzo/internal/protocol"
)

// NuGetCli@1 and NuGetFeedAuth@1 (docs/tasks/NuGetCli.md and NuGetFeedAuth.md, ADR 0028), and the
// NuGet helpers DotNetCli@1 shares. A feed's credentials never go into a file: NuGet reads them
// from a NuGetPackageSourceCredentials_<source name> environment variable, which nuget, dotnet
// and MSBuild all honour. A generated NuGet.Config lists sources only.
func init() {
	taskRunners["NuGetCli@1"] = runNuGetCli
	taskRunners["NuGetFeedAuth@1"] = runNuGetFeedAuth
}

const (
	nugetOrg        = "https://api.nuget.org/v3/index.json"
	nugetCredPrefix = "NuGetPackageSourceCredentials_"
	// nugetPushSource names the one source of the NuGet.Config a push writes.
	nugetPushSource = "push"
)

// runNuGetCli runs nuget restore, pack, push or a custom command with the nuget on PATH: nuget.exe
// on Windows, the Mono wrapper InstallNuGet@1 writes elsewhere.
func runNuGetCli(_ context.Context, s *stepRun) (string, error) {
	nuget, err := stepLookPath(s, "nuget")
	if err != nil {
		return "", fmt.Errorf("%w: run InstallNuGet@1 first", err)
	}
	verbosity := func(name string) []string {
		return []string{"-Verbosity", pick(inputOr(s, name, "Detailed"), "Quiet", "Normal", "Detailed")}
	}
	switch pick(inputOr(s, "command", "restore"), "restore", "pack", "push", "custom") {
	case "restore":
		files, err := findFiles(s, inputOr(s, "restoreSolution", "**/*.sln"))
		if err != nil {
			return "", err
		}
		cfg, env, cleanup, err := restoreFeeds(s)
		if err != nil {
			return "", err
		}
		defer cleanup()
		flags := []string{"-NonInteractive"}
		if cfg != "" {
			flags = append(flags, "-ConfigFile", cfg)
		}
		if boolInput(s, "noCache", false) {
			flags = append(flags, "-NoCache")
		}
		if boolInput(s, "disableParallelProcessing", false) {
			flags = append(flags, "-DisableParallelProcessing")
		}
		if d := s.inputs["restoreDirectory"]; d != "" {
			flags = append(flags, "-PackagesDirectory", s.underWorkDir(d))
		}
		flags = append(flags, verbosity("verbosityRestore")...)
		return runEach(s, files, func(f string) []string { return slices.Concat([]string{nuget, "restore", f}, flags) }, s.workDir, s.env, env)
	case "pack":
		files, err := findFiles(s, inputOr(s, "packagesToPack", "**/*.csproj"))
		if err != nil {
			return "", err
		}
		version, err := packVersion(s, inputOr(s, "packTimezone", "utc"))
		if err != nil {
			return "", err
		}
		flags := []string{"-NonInteractive"}
		if out := setInput(s, "packDestination", "$(Build.ArtifactStagingDirectory)"); out != "" {
			flags = append(flags, "-OutputDirectory", s.underWorkDir(out))
		}
		var props []string
		if c := setInput(s, "configuration", "$(BuildConfiguration)"); c != "" {
			props = append(props, "Configuration="+msbuildEscape(c))
		}
		if p := strings.Trim(s.inputs["buildProperties"], "; "); p != "" {
			props = append(props, p)
		}
		if len(props) > 0 {
			flags = append(flags, "-Properties", strings.Join(props, ";"))
		}
		switch {
		case version != "":
			flags = append(flags, "-Version", version)
		case boolInput(s, "includeReferencedProjects", false):
			flags = append(flags, "-IncludeReferencedProjects")
		}
		if boolInput(s, "includeSymbols", false) {
			flags = append(flags, "-Symbols")
		}
		if boolInput(s, "toolPackage", false) {
			flags = append(flags, "-Tool")
		}
		if b := s.inputs["basePath"]; b != "" {
			flags = append(flags, "-BasePath", s.underWorkDir(b))
		}
		flags = append(flags, verbosity("verbosityPack")...)
		return runEach(s, files, func(f string) []string { return slices.Concat([]string{nuget, "pack", f}, flags) }, s.workDir, s.env, nil)
	case "push":
		files, err := findFiles(s, inputOr(s, "packagesToPush", "$(Build.ArtifactStagingDirectory)/**/*.nupkg;!$(Build.ArtifactStagingDirectory)/**/*.symbols.nupkg"))
		if err != nil {
			return "", err
		}
		feed, err := pushFeed(s)
		if err != nil {
			return "", err
		}
		cfg, env, cleanup, key, err := pushSource(s, feed)
		if err != nil {
			return "", err
		}
		defer cleanup()
		flags := []string{"-Source", nugetPushSource, "-ApiKey", key, "-ConfigFile", cfg, "-NonInteractive"}
		if t, err := wholeInput(s, "requestTimeout", 0); err != nil {
			return "", err
		} else if t > 0 {
			flags = append(flags, "-Timeout", fmt.Sprint(min(t, 600)))
		}
		if boolInput(s, "allowPackageConflicts", false) {
			flags = append(flags, "-SkipDuplicate")
		}
		flags = append(flags, verbosity("verbosityPush")...)
		return runEach(s, files, func(f string) []string { return slices.Concat([]string{nuget, "push", f}, flags) }, s.workDir, s.env, env)
	default:
		args, err := splitArgs(s.inputs["arguments"])
		if err != nil {
			return "", err
		} else if len(args) == 0 {
			return "", errors.New("the input arguments is required when command = custom")
		}
		return runCLI(s, append([]string{nuget}, args...), s.workDir, s.env)
	}
}

// runNuGetFeedAuth gives each feed's credentials to the later steps of the job, through one
// NuGetPackageSourceCredentials_<name> environment variable per source name: the connection's
// own name, and the name of each source with the feed's URL in a NuGet.Config of the sources.
// Running it again adds to the feeds; a source name set again takes the new credentials.
func runNuGetFeedAuth(_ context.Context, s *stepRun) (string, error) {
	feeds, err := feedTargets(s, "nuGetServiceConnections")
	if err != nil {
		return "", err
	}
	if len(feeds) == 0 {
		s.warn("no feed connection was given, so no credentials were set")
		return protocol.Succeeded, nil
	}
	// shortcut: only the NuGet.Config files of the sources name a feed's sources, so a source defined in the user profile or written later needs the connection's name, add a credential-provider plugin that matches by URL when teams keep feeds outside the repository (TD-154)
	sources, err := nugetSources(nugetConfigsUnder(s.sources))
	if err != nil {
		return "", err
	}
	for _, f := range feeds {
		names := []string{f.name}
		for _, src := range sources {
			if sameFeed(src[1], f.c.URL) && !slices.Contains(names, src[0]) {
				names = append(names, src[0])
			}
		}
		for _, n := range names {
			s.setJobEnv(nugetCredPrefix+n, nugetCred(f.c))
		}
		s.log(fmt.Sprintf("NuGet sources named %s get the credentials of connection '%s' for the later steps of the job", strings.Join(names, ", "), f.name))
	}
	return protocol.Succeeded, nil
}

// restoreFeeds returns the NuGet.Config a restore reads ("" for NuGet's own search), the
// environment entries with the feed credentials, and a cleanup for the end of the step.
// feedsToUse select writes a NuGet.Config of platformFeed and nuget.org; config reads the
// sources of nugetConfigPath, or of every NuGet.Config of the sources when it is empty, and gives
// each connection of externalFeedCredentials to the sources with its URL.
func restoreFeeds(s *stepRun) (cfg string, env []string, cleanup func(), err error) {
	cleanup = func() {}
	if strings.EqualFold(inputOr(s, "feedsToUse", "select"), "config") {
		feeds, err := s.connections("externalFeedCredentials", "package-feed")
		if err != nil || len(feeds) == 0 {
			if p := s.inputs["nugetConfigPath"]; p != "" {
				cfg = s.underWorkDir(p)
			}
			return cfg, nil, cleanup, err
		}
		files := nugetConfigsUnder(s.sources)
		if p := s.inputs["nugetConfigPath"]; p != "" {
			cfg = s.underWorkDir(p)
			files = []string{cfg}
		}
		sources, err := nugetSources(files)
		if err != nil {
			return "", nil, cleanup, err
		}
		names := connectionNames(s.inputs["externalFeedCredentials"])
		for i, c := range feeds {
			found := false
			for _, src := range sources {
				if sameFeed(src[1], c.URL) {
					env, found = append(env, nugetCredPrefix+src[0]+"="+nugetCred(c)), true
				}
			}
			if !found {
				s.warn(fmt.Sprintf("no NuGet.Config source has the URL of connection '%s', %s, so its credentials were not used", names[i], c.URL))
			}
		}
		return cfg, env, cleanup, nil
	}
	feed, err := s.connection("platformFeed", "package-feed")
	if err != nil {
		return "", nil, cleanup, err
	}
	var sources [][2]string
	if feed != nil {
		sources = append(sources, [2]string{"feed", feed.URL})
		env = append(env, nugetCredPrefix+"feed="+nugetCred(feed))
	}
	if boolInput(s, "includeNuGetOrg", true) {
		sources = append(sources, [2]string{"nuget.org", nugetOrg})
	}
	if cfg, err = writeNuGetConfig(s, sources); err != nil {
		return "", nil, cleanup, err
	}
	return cfg, env, func() { os.RemoveAll(filepath.Dir(cfg)) }, nil
}

// pushFeed is the connection a push goes to: publishPlatformFeed for nuGetFeedType internal,
// publishFeedCredentials for external.
func pushFeed(s *stepRun) (*protocol.Connection, error) {
	input := "publishPlatformFeed"
	if strings.EqualFold(inputOr(s, "nuGetFeedType", "internal"), "external") {
		input = "publishFeedCredentials"
	}
	c, err := s.connection(input, "package-feed")
	if err == nil && c == nil {
		err = fmt.Errorf("the input %s is required", input)
	}
	return c, err
}

// pushSource writes a NuGet.Config whose one source, named nugetPushSource, is feed, and returns
// it with the environment entry of its credentials, a cleanup and the API key. The key is a
// "basic-auth" stand-in: NuGet takes the real token or user name and password from the
// NuGetPackageSourceCredentials_ variable, so the credential stays out of the command line, where
// another user of the machine could read it from the process list.
func pushSource(s *stepRun, feed *protocol.Connection) (cfg string, env []string, cleanup func(), key string, err error) {
	if cfg, err = writeNuGetConfig(s, [][2]string{{nugetPushSource, feed.URL}}); err != nil {
		return "", nil, func() {}, "", err
	}
	key = "basic-auth"
	// nuget.org authenticates a push with the API key in the X-NuGet-ApiKey header, which no
	// NuGetPackageSourceCredentials_ variable can set, so a nuget.org push is the one feed whose
	// token has to stay on the command line and be read by other users while it runs. Every other
	// feed takes HTTP basic credentials from the environment, so its token or password never gets
	// there. (TD-226)
	if feed.Auth.Token != "" && isNuGetOrg(feed.URL) {
		key = feed.Auth.Token
	}
	return cfg, []string{nugetCredPrefix + nugetPushSource + "=" + nugetCred(feed)}, func() { os.RemoveAll(filepath.Dir(cfg)) }, key, nil
}

// isNuGetOrg reports whether raw is a nuget.org URL, whose push needs the API key on argv.
func isNuGetOrg(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "nuget.org" || strings.HasSuffix(host, ".nuget.org")
}

// nugetCred is the value NuGet reads from a NuGetPackageSourceCredentials_<name> variable. A
// token goes as the password of a fixed user name, which token feeds accept.
func nugetCred(c *protocol.Connection) string {
	user, pass := c.Auth.Username, c.Auth.Password
	if c.Auth.Token != "" {
		user, pass = "token", c.Auth.Token
	}
	return "Username=" + user + ";Password=" + pass
}

// writeNuGetConfig writes a NuGet.Config that lists sources (name, URL) and nothing else, in a
// new folder of Agent.TempDirectory: dotnet nuget push reads the config of its working folder.
func writeNuGetConfig(s *stepRun, sources [][2]string) (string, error) {
	dir, err := os.MkdirTemp(s.temp, "nuget-*")
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<configuration>\n  <packageSources>\n    <clear />\n")
	for _, src := range sources {
		b.WriteString(`    <add key="` + xmlAttr(src[0]) + `" value="` + xmlAttr(src[1]) + "\" />\n")
	}
	b.WriteString("  </packageSources>\n</configuration>\n")
	f := filepath.Join(dir, "NuGet.Config")
	if err := os.WriteFile(f, []byte(b.String()), 0o600); err != nil {
		return "", fmt.Errorf("write the NuGet config: %w", err)
	}
	return f, nil
}

func xmlAttr(v string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(v))
	return b.String()
}

// nugetConfigsUnder finds the NuGet.Config files under root, in the spellings NuGet reads.
func nugetConfigsUnder(root string) []string {
	files, _ := globFind(root, "**/nuget.config\n**/NuGet.Config\n**/NuGet.config", false, true)
	return files
}

// nugetSources reads the package sources of the NuGet.Config files, as (name, URL) pairs.
func nugetSources(files []string) ([][2]string, error) {
	var out [][2]string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var cfg struct {
			Sources []struct {
				Key   string `xml:"key,attr"`
				Value string `xml:"value,attr"`
			} `xml:"packageSources>add"`
		}
		if err := xml.Unmarshal(b, &cfg); err != nil {
			return nil, fmt.Errorf("read %s: %w", f, err)
		}
		for _, src := range cfg.Sources {
			out = append(out, [2]string{src.Key, src.Value})
		}
	}
	return out, nil
}

// sameFeed reports whether two feed URLs are the same, ignoring case and a trailing slash.
func sameFeed(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(a, "/"), strings.TrimRight(b, "/"))
}

// findFiles matches patterns separated by ; or new lines under System.DefaultWorkingDirectory,
// a leading ! excluding; matching nothing is an error.
func findFiles(s *stepRun, patterns string) ([]string, error) {
	files, err := globFind(s.workDir, strings.ReplaceAll(patterns, ";", "\n"), false, false)
	if err == nil && len(files) == 0 {
		err = fmt.Errorf("no file matches %s", patterns)
	}
	return files, err
}

// setInput is inputOr, "" when the value still holds a $(macro) no variable set, such as
// $(BuildConfiguration) in a pipeline without that variable.
func setInput(s *stepRun, name, def string) string {
	if v := inputOr(s, name, def); !strings.Contains(v, "$(") {
		return v
	}
	return ""
}

// runEach runs argv(f) for each of files in dir, with extra added to env. Every one runs, so
// one failing project does not hide the others, and the step fails when any failed.
func runEach(s *stepRun, files []string, argv func(string) []string, dir string, env, extra []string) (string, error) {
	env = append(slices.Clip(env), extra...)
	result := protocol.Succeeded
	for _, f := range files {
		r, err := runCLI(s, argv(f), dir, env)
		if err != nil {
			return "", err
		}
		if r != protocol.Succeeded {
			result = r
		}
		if s.ctx.Err() != nil {
			break
		}
	}
	return result, nil
}

var (
	buildNumberVersion = regexp.MustCompile(`\d+\.\d+\.\d+(?:\.\d+)?`)
	semVer             = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)
)

// packVersion is the package version versioningScheme asks for, "" for off. tz is utc or local,
// for byPrereleaseNumber.
func packVersion(s *stepRun, tz string) (string, error) {
	scheme := pick(inputOr(s, "versioningScheme", "off"), "off", "byPrereleaseNumber", "byEnvVar", "byBuildNumber", "bySemVerBuildNumber")
	number, _ := s.j.vars.get("Build.BuildNumber")
	switch scheme {
	case "byPrereleaseNumber":
		now := time.Now().UTC()
		if strings.EqualFold(tz, "local") {
			now = time.Now()
		}
		return fmt.Sprintf("%s.%s.%s-ci-%s", inputOr(s, "majorVersion", "1"), inputOr(s, "minorVersion", "0"),
			inputOr(s, "patchVersion", "0"), now.Format("20060102-150405")), nil
	case "byEnvVar":
		name := s.inputs["versionEnvVar"]
		v := envValue(s.env, name)
		if v == "" {
			v, _ = s.j.vars.get(name)
		}
		if v == "" {
			return "", fmt.Errorf("versioningScheme byEnvVar: the variable '%s' is not set", name)
		}
		return v, nil
	case "byBuildNumber":
		if v := buildNumberVersion.FindString(number); v != "" {
			return v, nil
		}
		return "", fmt.Errorf("versioningScheme byBuildNumber: the run number '%s' holds no version such as 1.2.3", number)
	case "bySemVerBuildNumber":
		if semVer.MatchString(number) {
			return number, nil
		}
		return "", fmt.Errorf("versioningScheme bySemVerBuildNumber: the run number '%s' is not a semantic version", number)
	}
	return "", nil
}
