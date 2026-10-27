// SPDX-License-Identifier: Apache-2.0

package lint

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
)

// sep joins the words of a name: spaces, line breaks, non-breaking spaces, `_` and `-`.
const sep = `[\s\x{00a0}_-]*`

// banned matches third-party CI product names (docs/TRADEMARKS.md). Every word is split into
// fragments, so this file never matches its own pattern. It runs over whole files, so a name
// wrapped across two lines still matches.
var banned = regexp.MustCompile(`(?i)` + strings.Join([]string{
	// Long names match anywhere, including inside identifiers such as FOO_BAR_URL or fooBarClient.
	`azure` + sep + `dev` + `ops`,
	`azure` + sep + `pipe` + `lines?`,
	`azure` + sep + `re` + `pos?`,
	`team` + sep + `foun` + `dation`,
	`jen` + `kins`,
	`git` + `hub` + sep + `actions`,
	`bit` + `bucket` + sep + `pipelines`,
	`team` + `city`,
	`build` + `kite`,
	// Names ending in "ci" and short names need a non-alphanumeric neighbour, so `xcodebuild`
	// and "client" do not match.
	`(?:git` + `lab|circle|tra` + `vis)` + sep + `ci(?:[^a-z0-9]|$)`,
	`(?:^|[^a-z0-9])(?:az` + `do|vs` + `ts|tf` + `s|code` + `build|code` + `pipeline)(?:[^a-z0-9]|$)`,
	// Short names in camelCase identifiers, such as a client type.
	`(?-i:(?:Az` + `[Dd]o|Vs` + `ts|Tf` + `s)[A-Z])`,
	`##` + `vso`,
}, "|"))

// brandExcluded lists the only paths allowed to name the foreign format (docs/TRADEMARKS.md).
func brandExcluded(rel string) bool {
	return strings.HasPrefix(rel, "tools/migrate/") ||
		strings.HasPrefix(rel, "docs/migration/") ||
		rel == "internal/server/gitprovider/kinds.go" ||
		rel == "deploy/server/internal/server/gitprovider/kinds.go" // the server repository's copy
}

func TestNoBannedNames(t *testing.T) {
	walkText(t, repoRoot(t), func(rel string, data []byte) {
		if brandExcluded(rel) {
			return
		}
		for _, loc := range banned.FindAllIndex(data, -1) {
			// The match may start with the separator before a short name; count it, so a
			// name right after a line break reports that line.
			line := bytes.Count(data[:loc[0]+1], []byte("\n")) + 1
			t.Errorf("%s:%d: third-party CI name %q; see docs/TRADEMARKS.md", rel, line, data[loc[0]:loc[1]])
		}
	})
}

func TestBannedMatcher(t *testing.T) {
	flagged := []string{
		"Azure " + "DevOps", "AZURE-" + "PIPELINES.yml", "azure " + "repos", "Az" + "DO",
		"vs" + "ts", "T" + "FS", "Team Foun" + "dation Server", "Jen" + "kinsfile",
		"GitHub " + "Actions", "Git" + "Lab CI", "Bitbucket " + "Pipelines", "Circle" + "CI",
		"Travis " + "CI", "Team" + "City", "Build" + "kite", "Code" + "Build", "Code" + "Pipeline",
		"##" + "VSO[task.setvariable]",
		"AZURE_" + "DEVOPS_PAT", "azureDev" + "OpsClient", "JEN" + "KINS_URL", "GITLAB" + "_CI_TOKEN",
		"Azure\n" + "DevOps", "Azure " + "DevOps", "Vs" + "tsClient", "t" + "fs_url", "(Az" + "DO)",
	}
	for _, s := range flagged {
		if !banned.MatchString(s) {
			t.Errorf("%q is not flagged", s)
		}
	}
	allowed := []string{
		"xcodebuild -scheme App archive",
		"scopes vso.code and vso.code_status",
		"$(System.TeamProject)-devops-deployment",
		"github.com/batikair/pipelines",
		"GitLab merge requests",
		"Azure Key Vault",
		"a GitLab client",
		"GitLab CIDR ranges",
		"nfs and gitfs mounts",
		"travis city",
	}
	for _, s := range allowed {
		if m := banned.FindString(s); m != "" {
			t.Errorf("%q is flagged at %q", s, m)
		}
	}
}

func TestBrandExclusions(t *testing.T) {
	for rel, want := range map[string]bool{
		"docs/migration/task-map.md":            true,
		"tools/migrate/main.go":                 true,
		"internal/server/gitprovider/kinds.go":  true,
		"internal/server/gitprovider/github.go": false,
		"docs/TRADEMARKS.md":                    false,
		"docs/migration.md":                     false,
	} {
		if got := brandExcluded(rel); got != want {
			t.Errorf("brandExcluded(%q) = %v, want %v", rel, got, want)
		}
	}
}
