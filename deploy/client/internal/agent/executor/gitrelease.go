// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/batikair/pipelines/internal/protocol"
)

// GitReleaseManage@1 (docs/tasks/GitReleaseManage.md, ADR 0028, T3-4) creates, edits or deletes
// a release on the github or gitlab host behind a git connection, uploads its assets and appends
// a changelog to its notes. A gitlab release has no id, draft, pre-release or latest flag: the
// API names it by its tag.
func init() {
	taskRunners["GitReleaseManage@1"] = runGitReleaseManage
}

// changeLogMax is the most commits a changelog lists, as the reference task does.
const changeLogMax = 250

// gitCommit is a commit as github (sha, commit.message) or gitlab (id, title, message) lists it.
type gitCommit struct {
	SHA     string `json:"sha"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Message string `json:"message"`
	Commit  struct {
		Message string `json:"message"`
	} `json:"commit"`
}

func (c gitCommit) id() string   { return cmp.Or(c.SHA, c.ID) }
func (c gitCommit) text() string { return cmp.Or(c.Commit.Message, c.Message, c.Title) }

type gitRelease struct {
	s   *stepRun
	h   *gitHost
	tag string
}

func runGitReleaseManage(ctx context.Context, s *stepRun) (string, error) {
	h, err := newReleaseHost(s, "gitConnection", inputOr(s, "repositoryName", "$(Build.Repository.Name)"))
	if err != nil {
		return "", err
	}
	g := &gitRelease{s: s, h: h, tag: s.inputs["tag"]}
	switch action := pick(inputOr(s, "action", "create"), "create", "edit", "delete"); action {
	case "create":
		err = g.create(ctx)
	case "edit", "delete":
		if g.tag == "" {
			return "", fmt.Errorf("the input tag is required when action = %s", action)
		}
		if action == "edit" {
			err = g.edit(ctx)
		} else {
			err = g.delete(ctx)
		}
	default:
		return "", fmt.Errorf("the input action is '%s': use create, edit or delete", action)
	}
	if err != nil {
		return "", err
	}
	return protocol.Succeeded, nil
}

// path is gh on github and gl on gitlab under the API path of the repository.
func (g *gitRelease) path(gh, gl string) string {
	if g.h.kind == "github" {
		gl = gh
	}
	return g.h.root() + "/" + gl
}

func (g *gitRelease) create(ctx context.Context) error {
	s, h := g.s, g.h
	target := inputOr(s, "target", "$(Build.SourceVersion)")
	if target == "" {
		return errors.New("the input target is required when action = create")
	}
	if pick(inputOr(s, "tagSource", "gitTag"), "gitTag", "userSpecifiedTag") == "userSpecifiedTag" {
		if g.tag == "" {
			return errors.New("the input tag is required when tagSource = userSpecifiedTag")
		}
	} else {
		sha, err := g.commit(ctx, target)
		if err != nil {
			return err
		}
		if g.tag, err = g.tagOn(ctx, sha); err != nil || g.tag == "" {
			return err
		}
	}
	g.ignored()
	notes, err := g.notes(ctx, target)
	if err != nil {
		return err
	}
	title := cmp.Or(s.inputs["title"], g.tag)
	var rel release
	if h.kind == "github" {
		err = h.call(ctx, http.MethodPost, g.path("releases", ""), map[string]any{"tag_name": g.tag, "target_commitish": target,
			"name": title, "body": notes, "draft": boolInput(s, "isDraft", false), "prerelease": boolInput(s, "isPreRelease", false),
			"make_latest": pick(inputOr(s, "makeLatest", "true"), "true", "false", "legacy")}, &rel)
	} else {
		err = h.call(ctx, http.MethodPost, g.path("", "releases"), map[string]any{"tag_name": g.tag, "ref": target, "name": title,
			"description": notes}, &rel)
	}
	if isHostCode(err, http.StatusConflict) || alreadyExists(err) {
		return fmt.Errorf("a release for tag '%s' already exists; use action: edit to change it", g.tag)
	}
	if err != nil {
		return err
	}
	s.log(fmt.Sprintf("Created release '%s' at %s", g.tag, target))
	return g.upload(ctx, &rel, false)
}

func (g *gitRelease) edit(ctx context.Context) error {
	s, h := g.s, g.h
	rel, err := g.find(ctx)
	if err != nil {
		return err
	}
	g.ignored()
	notes, err := g.notes(ctx, inputOr(s, "target", "$(Build.SourceVersion)"))
	if err != nil {
		return err
	}
	// Only the fields that are set change.
	body := map[string]any{}
	if v := s.inputs["title"]; v != "" {
		body["name"] = v
	}
	if h.kind == "github" {
		if notes != "" {
			body["body"] = notes
		}
		if v := s.inputs["target"]; v != "" {
			body["target_commitish"] = v
		}
		for in, field := range map[string]string{"isDraft": "draft", "isPreRelease": "prerelease"} {
			if s.inputs[in] != "" {
				body[field] = boolInput(s, in, false)
			}
		}
		if v := s.inputs["makeLatest"]; v != "" {
			body["make_latest"] = pick(v, "true", "false", "legacy")
		}
	} else if notes != "" {
		body["description"] = notes
	}
	if len(body) == 0 {
		s.log(fmt.Sprintf("Release '%s': no field to change", g.tag))
	} else {
		method, path := http.MethodPatch, g.path(fmt.Sprintf("releases/%d", rel.ID), "")
		if h.kind == "gitlab" {
			method, path = http.MethodPut, g.path("", "releases/"+url.PathEscape(g.tag))
		}
		if err := h.call(ctx, method, path, body, nil); err != nil {
			return err
		}
		s.log(fmt.Sprintf("Updated release '%s'", g.tag))
	}
	return g.upload(ctx, rel, true)
}

// delete deletes the release; the tag stays.
func (g *gitRelease) delete(ctx context.Context) error {
	rel, err := g.find(ctx)
	if err != nil {
		return err
	}
	if err := g.h.call(ctx, http.MethodDelete, g.path(fmt.Sprintf("releases/%d", rel.ID), "releases/"+url.PathEscape(g.tag)), nil, nil); err != nil {
		return err
	}
	g.s.log(fmt.Sprintf("Deleted release '%s'; the tag stays", g.tag))
	return nil
}

// find returns the release of g.tag, a draft too.
func (g *gitRelease) find(ctx context.Context) (*release, error) {
	missing := fmt.Errorf("the repository has no release with tag '%s'", g.tag)
	var rel release
	err := g.h.call(ctx, http.MethodGet, g.path("releases/tags/"+url.PathEscape(g.tag), "releases/"+url.PathEscape(g.tag)), nil, &rel)
	if !isHostCode(err, http.StatusNotFound) {
		if err != nil {
			return nil, err
		}
		return &rel, nil
	}
	if g.h.kind == "gitlab" {
		return nil, missing
	}
	// github's releases/tags/<tag> leaves drafts out, so look through the list.
	var found *release
	err = getPages(ctx, g.h, g.path("releases", ""), func(r release) bool {
		if r.Tag == g.tag {
			found = &r
		}
		return found == nil
	})
	if err == nil && found == nil {
		err = missing
	}
	return found, err
}

var fullSHA = regexp.MustCompile(`^[0-9a-fA-F]{40}([0-9a-fA-F]{24})?$`)

// commit is the SHA of ref, a commit SHA or a branch name.
func (g *gitRelease) commit(ctx context.Context, ref string) (string, error) {
	if fullSHA.MatchString(ref) {
		return strings.ToLower(ref), nil
	}
	var c gitCommit
	// github takes a branch's / as is, gitlab escaped.
	gh := strings.ReplaceAll(url.PathEscape(ref), "%2F", "/")
	if err := g.h.call(ctx, http.MethodGet, g.path("commits/"+gh, "repository/commits/"+url.PathEscape(ref)), nil, &c); err != nil {
		return "", fmt.Errorf("find the commit of target '%s': %w", ref, err)
	}
	return c.id(), nil
}

// anchored compiles the regular expression of input name to match a whole tag, nil when it is
// empty.
func anchored(s *stepRun, name string) (*regexp.Regexp, error) {
	v := s.inputs[name]
	if v == "" {
		return nil, nil
	}
	re, err := regexp.Compile("^(?:" + v + ")$")
	if err != nil {
		return nil, fmt.Errorf("the input %s is not a valid regular expression: %w", name, err)
	}
	return re, nil
}

// tagOn is the tag on commit sha that tagPattern matches, "" with a warning when there is none.
func (g *gitRelease) tagOn(ctx context.Context, sha string) (string, error) {
	re, err := anchored(g.s, "tagPattern")
	if err != nil {
		return "", err
	}
	type tag struct {
		Name   string    `json:"name"`
		Commit gitCommit `json:"commit"`
	}
	var found []string
	err = getPages(ctx, g.h, g.path("tags", "repository/tags"), func(t tag) bool {
		if strings.EqualFold(t.Commit.id(), sha) && (re == nil || re.MatchString(t.Name)) {
			found = append(found, t.Name)
		}
		return true
	})
	if err != nil {
		return "", err
	}
	what := "tag"
	if re != nil {
		what = fmt.Sprintf("tag that matches tagPattern '%s'", g.s.inputs["tagPattern"])
	}
	switch len(found) {
	case 0:
		g.s.warn(fmt.Sprintf("commit %s has no %s, so no release is created", sha, what))
		return "", nil
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("commit %s has more than one %s: %s; set tagPattern to pick one", sha, what, strings.Join(found, ", "))
}

// ignored warns about the inputs a gitlab release has no field for.
func (g *gitRelease) ignored() {
	if g.h.kind != "gitlab" {
		return
	}
	for _, in := range [][2]string{{"isDraft", "false"}, {"isPreRelease", "false"}, {"makeLatest", "true"}} {
		if v := g.s.inputs[in[0]]; v != "" && !strings.EqualFold(v, in[1]) {
			g.s.warn(fmt.Sprintf("a gitlab release has no draft, pre-release or latest flag, so the input %s = %s was ignored", in[0], v))
		}
	}
}

// notes are the release notes of releaseNotesSource, with the changelog after them.
func (g *gitRelease) notes(ctx context.Context, target string) (string, error) {
	s := g.s
	var text string
	if pick(inputOr(s, "releaseNotesSource", "filePath"), "filePath", "inline") == "inline" {
		text = s.inputs["releaseNotesInline"]
	} else if s.inputs["releaseNotesFilePath"] != "" {
		p, _ := inputPath(s, "releaseNotesFilePath")
		b, err := os.ReadFile(p)
		if err != nil {
			return "", fmt.Errorf("read releaseNotesFilePath: %w", err)
		}
		text = string(b)
	}
	if !boolInput(s, "addChangeLog", true) {
		return text, nil
	}
	log, err := g.changelog(ctx, target)
	if err != nil {
		return "", err
	}
	if text = strings.TrimRight(text, "\r\n"); text != "" {
		text += "\n\n"
	}
	return text + log, nil
}

// changelog lists the changes from the release changeLogCompareToRelease picks to target.
func (g *gitRelease) changelog(ctx context.Context, target string) (string, error) {
	head, err := g.commit(ctx, target)
	if err != nil {
		return "", err
	}
	base, err := g.compareRelease(ctx)
	if err != nil {
		return "", err
	}
	commits, more, err := g.commits(ctx, base, head)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("## Changes\n\n")
	if pick(inputOr(g.s, "changeLogType", "commitBased"), "commitBased", "issueBased") == "issueBased" {
		if err := g.issueLog(ctx, &b, commits); err != nil {
			return "", err
		}
	} else {
		for _, c := range commits {
			fmt.Fprintf(&b, "- %s %s\n", c.id()[:min(7, len(c.id()))], c.subject())
		}
		if len(commits) == 0 {
			b.WriteString("No commits.\n")
		}
	}
	if more {
		fmt.Fprintf(&b, "\nThe list stops at %d commits.\n", changeLogMax)
	}
	return b.String(), nil
}

// subject is the first line of the commit's message.
func (c gitCommit) subject() string {
	l, _, _ := strings.Cut(strings.TrimSpace(c.text()), "\n")
	return strings.TrimSpace(l)
}

// compareRelease is the tag of the release the changelog starts from, "" for none. Both hosts
// list releases newest first; a gitlab release is never a draft or a pre-release.
func (g *gitRelease) compareRelease(ctx context.Context) (string, error) {
	mode := pick(inputOr(g.s, "changeLogCompareToRelease", "lastFullRelease"), "lastFullRelease", "lastNonDraftRelease", "lastNonDraftReleaseByTag")
	var re *regexp.Regexp
	switch mode {
	case "lastFullRelease", "lastNonDraftRelease":
	case "lastNonDraftReleaseByTag":
		if g.s.inputs["changeLogCompareToReleaseTag"] == "" {
			return "", errors.New("the input changeLogCompareToReleaseTag is required when changeLogCompareToRelease = lastNonDraftReleaseByTag")
		}
		var err error
		if re, err = anchored(g.s, "changeLogCompareToReleaseTag"); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("the input changeLogCompareToRelease is '%s': use lastFullRelease, lastNonDraftRelease or lastNonDraftReleaseByTag", mode)
	}
	var found string
	err := getPages(ctx, g.h, g.path("releases", "releases"), func(r release) bool {
		if r.Tag == g.tag || r.Draft || mode == "lastFullRelease" && r.Prerelease || re != nil && !re.MatchString(r.Tag) {
			return true
		}
		found = r.Tag
		return false
	})
	return found, err
}

// commits are the commits from release tag base to head, newest first, at most changeLogMax;
// more reports there were more. With no base they are the commits of head.
func (g *gitRelease) commits(ctx context.Context, base, head string) (list []gitCommit, more bool, err error) {
	if base == "" {
		g.s.log("No earlier release to compare with: the changelog lists the commits of " + head)
		err = getPages(ctx, g.h, g.path("commits?sha="+head, "repository/commits?ref_name="+head), func(c gitCommit) bool {
			if more = len(list) == changeLogMax; !more {
				list = append(list, c)
			}
			return !more
		})
		return list, more, err
	}
	g.s.log("The changelog lists the commits since release " + base)
	var ans struct {
		Commits []gitCommit `json:"commits"`
		Total   int         `json:"total_commits"` // github
	}
	// shortcut: github answers the first 250 commits of a compare and gitlab every one; the list
	// stops at 250 as the reference does, page the compare when a longer changelog is needed (TD-191)
	path := g.path("compare/"+url.PathEscape(base)+"..."+head, "repository/compare?from="+url.QueryEscape(base)+"&to="+head)
	if err := g.h.call(ctx, http.MethodGet, path, nil, &ans); err != nil {
		return nil, false, err
	}
	list = ans.Commits
	slices.Reverse(list) // both hosts answer oldest first
	more = ans.Total > len(list) || len(list) > changeLogMax
	return list[:min(len(list), changeLogMax)], more, nil
}

// issueRef is an issue or pull request reference, #12, or a gitlab merge request, !12, each with
// an optional project path in front, as in group/project!12.
var issueRef = regexp.MustCompile(`(?:^|\W)((?:[\w.-]+/)+[\w.-]+)?([#!])(\d+)\b`)

// changeLogLabel is one section of an issue-based changelog.
type changeLogLabel struct {
	Label, DisplayName, State string
}

// issueLog writes the issues and pull requests the commits reference, in sections by label.
func (g *gitRelease) issueLog(ctx context.Context, b *strings.Builder, commits []gitCommit) error {
	raw, set := g.s.inputs["changeLogLabels"]
	if !set {
		raw = `[{ "label" : "bug", "displayName" : "Bugs", "state" : "closed" }]`
	}
	var labels []changeLogLabel
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &labels); err != nil {
			return fmt.Errorf("the input changeLogLabels is not a JSON array of label, displayName and state objects: %w", err)
		}
	}
	var order []string
	for _, l := range labels {
		if n := cmp.Or(l.DisplayName, l.Label); !slices.Contains(order, n) {
			order = append(order, n)
		}
	}
	order = append(order, "Others")
	sections := map[string][]string{}
	seen := map[string]bool{}
	for _, c := range commits {
		for _, m := range issueRef.FindAllStringSubmatch(c.text(), -1) {
			ref := m[2] + m[3]
			// A reference to another project is not this release's.
			if seen[ref] || m[2] == "!" && g.h.kind == "github" || m[1] != "" && !strings.EqualFold(m[1], g.h.repo) {
				continue
			}
			seen[ref] = true
			kind := "issues"
			if m[2] == "!" {
				kind = "merge_requests"
			}
			var is struct {
				Title  string          `json:"title"`
				State  string          `json:"state"`
				Labels json.RawMessage `json:"labels"` // github: [{name}]; gitlab: [name]
			}
			err := g.h.call(ctx, http.MethodGet, g.path("issues/"+m[3], kind+"/"+m[3]), nil, &is)
			if isHostCode(err, http.StatusNotFound) {
				g.s.log(ref + " is not on the host, so the changelog leaves it out")
				continue
			}
			if err != nil {
				return err
			}
			names := []string{}
			if json.Unmarshal(is.Labels, &names) != nil {
				var objs []struct{ Name string }
				_ = json.Unmarshal(is.Labels, &objs)
				for _, o := range objs {
					names = append(names, o.Name)
				}
			}
			state := map[string]string{"opened": "open", "merged": "closed"}[is.State]
			state = cmp.Or(state, is.State)
			sec := "Others"
			for _, l := range labels {
				if slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, l.Label) }) &&
					(l.State == "" || strings.EqualFold(l.State, state)) {
					sec = cmp.Or(l.DisplayName, l.Label)
					break
				}
			}
			sections[sec] = append(sections[sec], fmt.Sprintf("- %s %s\n", ref, is.Title))
		}
	}
	var parts []string
	for _, sec := range order {
		if len(sections[sec]) == 0 {
			continue
		}
		text := strings.Join(sections[sec], "")
		if len(labels) > 0 {
			text = "### " + sec + "\n\n" + text
		}
		parts = append(parts, text)
	}
	if len(parts) == 0 {
		parts = []string{"The commits reference no issue or pull request.\n"}
	}
	b.WriteString(strings.Join(parts, "\n"))
	return nil
}

// genericBad are the characters a gitlab generic package name segment does not take; they
// become -.
var genericBad = regexp.MustCompile(`[^A-Za-z0-9._+-]+`)

// githubBad are the characters github replaces in an uploaded asset's name, each run with '.'.
var githubBad = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// assetName is the name the host gives the asset uploaded from file.
func (g *gitRelease) assetName(file string) string {
	if g.h.kind == "github" {
		return githubBad.ReplaceAllString(filepath.Base(file), ".")
	}
	return filepath.Base(file)
}

// alreadyExists reports whether err is github's answer that the thing exists already.
func alreadyExists(err error) bool {
	return isHostCode(err, http.StatusUnprocessableEntity) && strings.Contains(err.Error(), "already_exists")
}

// deleteAsset removes asset a from the release.
func (g *gitRelease) deleteAsset(ctx context.Context, a releaseAsset) error {
	path := g.path(fmt.Sprintf("releases/assets/%d", a.ID), fmt.Sprintf("releases/%s/assets/links/%d", url.PathEscape(g.tag), a.ID))
	if err := g.h.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return err
	}
	g.s.log("Removed asset " + a.Name)
	return nil
}

// upload attaches the files assets matches to rel. On edit, assetUploadMode removes every
// existing asset first (delete) or only those of an uploaded file's name (replace).
func (g *gitRelease) upload(ctx context.Context, rel *release, edit bool) error {
	s, h := g.s, g.h
	pattern, set := s.inputs["assets"]
	if !set {
		pattern = inputOr(s, "assets", "$(Build.ArtifactStagingDirectory)/*")
	}
	if strings.TrimSpace(pattern) == "" {
		return nil
	}
	files, err := globFind(s.workDir, pattern, false, true)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		s.warn(fmt.Sprintf("no file matches assets '%s', so the release gets no assets", strings.TrimSpace(pattern)))
		return nil
	}
	replace := edit && pick(inputOr(s, "assetUploadMode", "delete"), "delete", "replace") == "replace"
	if edit {
		names := map[string]bool{}
		for _, f := range files {
			names[g.assetName(f)] = true
		}
		old, err := rel.files(h.kind)
		if err != nil {
			return err
		}
		for _, a := range old {
			if replace && !names[a.Name] {
				continue
			}
			if err := g.deleteAsset(ctx, a); err != nil {
				return err
			}
		}
	}
	for _, f := range files {
		err := g.uploadOne(ctx, rel, f)
		// github refuses a name the release has: replace removes that asset, as the release lists
		// it now, and uploads again.
		if replace && h.kind == "github" && alreadyExists(err) {
			var old *releaseAsset
			if err := getPages(ctx, h, g.path(fmt.Sprintf("releases/%d/assets", rel.ID), ""), func(a releaseAsset) bool {
				if a.Name == g.assetName(f) {
					old = &a
				}
				return old == nil
			}); err != nil {
				return err
			}
			if old != nil {
				if err = g.deleteAsset(ctx, *old); err == nil {
					err = g.uploadOne(ctx, rel, f)
				}
			}
		}
		if err != nil {
			return err
		}
		s.log("Uploaded asset " + filepath.Base(f))
	}
	return nil
}

// uploadOne attaches file to rel. github takes it at the release's upload URL. gitlab keeps
// files in packages, so it goes to the project's generic package release-assets, version the
// tag, and the release gets a link to it.
func (g *gitRelease) uploadOne(ctx context.Context, rel *release, file string) error {
	h, name := g.h, filepath.Base(file)
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	var method, u string
	if h.kind == "gitlab" {
		// shortcut: tags and file names that differ only in characters a package path does not
		// take share a package file, and a removed link leaves its file; clean up through the
		// packages API when that matters (TD-192)
		method, u = http.MethodPut, g.path("", "packages/generic/release-assets/"+genericBad.ReplaceAllString(g.tag, "-")+"/"+genericBad.ReplaceAllString(name, "-"))
	} else {
		u, _, _ = strings.Cut(rel.UploadURL, "{")
		method, u = http.MethodPost, u+"?name="+url.QueryEscape(name)
	}
	resp, err := h.send(ctx, method, u, f, map[string]string{"Content-Type": "application/octet-stream"})
	if err != nil {
		return err
	}
	resp.Body.Close()
	if h.kind == "github" {
		return nil
	}
	return h.call(ctx, http.MethodPost, g.path("", "releases/"+url.PathEscape(g.tag)+"/assets/links"),
		map[string]any{"name": name, "url": h.base.String() + "/" + u, "link_type": "other"}, nil)
}
