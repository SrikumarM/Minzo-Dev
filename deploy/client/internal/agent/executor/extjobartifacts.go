// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// ExternalJobArtifactDownload@1 (docs/tasks/ExternalJobArtifactDownload.md, batch T3-5) downloads
// the artifacts of a build on an external CI server through its REST API (extjob.go).
func init() {
	taskRunners["ExternalJobArtifactDownload@1"] = runExternalJobArtifactDownload
}

// extCommit is one commit in commits.json.
type extCommit struct {
	ID        string `json:"id"`
	Message   string `json:"message"`
	Author    string `json:"author"`
	Timestamp string `json:"timestamp,omitempty"`
	Build     int    `json:"build"`
}

// runExternalJobArtifactDownload downloads the artifacts of one build of jobName that
// itemPattern keeps into saveTo, and with downloadCommitsAndWorkItems writes the commits of the
// build, or of a range of builds, to commits.json there.
func runExternalJobArtifactDownload(ctx context.Context, s *stepRun) (string, error) {
	if boolInput(s, "propagatedArtifacts", false) { // the compiler refuses it already
		return "", errors.New("propagatedArtifacts reads cloud object storage, and cloud connections are not built yet")
	}
	e, err := newExtCI(s, "ciServerConnection")
	if err != nil {
		return "", err
	}
	job := strings.Trim(strings.TrimSpace(s.inputs["jobName"]), "/")
	if job == "" {
		return "", errors.New("the input jobName is required")
	}
	dest := s.underWorkDir(inputOr(s, "saveTo", "ciArtifacts"))
	byNumber := pick(inputOr(s, "ciBuild", "LastSuccessfulBuild"), "LastSuccessfulBuild", "BuildNumber") == "BuildNumber"
	path, which := jobPath(job), "/lastSuccessfulBuild"
	if byNumber {
		n, err := buildNumberInput(s, "ciBuildNumber", "1")
		if err != nil {
			return "", err
		}
		which = "/" + strconv.Itoa(n)
	}
	var b struct {
		Number    int `json:"number"`
		Artifacts []struct {
			RelativePath string `json:"relativePath"`
		} `json:"artifacts"`
	}
	if err := e.getJSON(ctx, path+which+"/api/json"+treeQuery("number,artifacts[fileName,relativePath]"), &b); err != nil {
		if isHostCode(err, http.StatusNotFound) {
			return "", fmt.Errorf("the external CI server has no job '%s' with build %s, or the connection cannot see it: %w", job, strings.TrimPrefix(which, "/"), err)
		}
		return "", err
	}
	s.stat("External build", fmt.Sprintf("%s #%d", job, b.Number))
	keep := newItemPattern(s.inputs["itemPattern"]).keep
	var files []string
	for _, a := range b.Artifacts {
		if !keep(a.RelativePath) {
			continue
		}
		if !localArtifactPath(a.RelativePath) {
			return "", fmt.Errorf("the artifact path '%s' leaves saveTo, so nothing was downloaded", a.RelativePath)
		}
		files = append(files, a.RelativePath)
	}
	if err := os.MkdirAll(dest, 0o777); err != nil {
		return "", err
	}
	if len(files) == 0 {
		s.warn(fmt.Sprintf("itemPattern kept none of the %d artifacts of %s #%d, so nothing was downloaded", len(b.Artifacts), job, b.Number))
	} else if err := e.downloadArtifacts(ctx, fmt.Sprintf("%s/%d", path, b.Number), files, dest); err != nil {
		return "", err
	}
	if !boolInput(s, "downloadCommitsAndWorkItems", false) {
		return protocol.Succeeded, nil
	}
	from := b.Number
	if v := strings.TrimSpace(s.inputs["startCiBuildNumber"]); byNumber && v != "" {
		if from, err = buildNumberInput(s, "startCiBuildNumber", ""); err != nil {
			return "", err
		}
		if from > b.Number {
			return "", fmt.Errorf("startCiBuildNumber %d is after ciBuildNumber %d", from, b.Number)
		}
	}
	if err := e.saveCommits(ctx, path, from, b.Number, dest, strings.TrimSpace(s.inputs["artifactDetailsFileNameSuffix"])); err != nil {
		return "", err
	}
	return protocol.Succeeded, nil
}

// buildNumberInput is the input name, or def when it is empty, as a build number: 1 or more.
func buildNumberInput(s *stepRun, name, def string) (int, error) {
	v := strings.TrimSpace(inputOr(s, name, def))
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("the input %s must be a build number, 1 or more, not '%s'", name, v)
	}
	return n, nil
}

// localArtifactPath reports whether rel, an artifact path the server sent, stays under the
// target folder: relative, in / form, with no empty, . or .. segment.
func localArtifactPath(rel string) bool {
	if rel == "" || strings.Contains(rel, `\`) {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return filepath.IsLocal(filepath.FromSlash(rel))
}

// downloadArtifacts writes each artifact rel of build (the build's URL path) to dest/rel,
// through a temporary file renamed when complete. dest is opened as a root, so a link in it
// cannot lead a file outside.
func (e *extCI) downloadArtifacts(ctx context.Context, build string, files []string, dest string) error {
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, rel := range files {
		segs := strings.Split(rel, "/")
		for i := range segs {
			segs[i] = url.PathEscape(segs[i])
		}
		n, err := e.downloadTo(ctx, root, build+"/artifact/"+strings.Join(segs, "/"), filepath.FromSlash(rel))
		if err != nil {
			return fmt.Errorf("download the artifact %s: %w", rel, err)
		}
		e.s.log(fmt.Sprintf("Downloaded %s (%s)", rel, sizeText(n)))
	}
	e.s.stat("Artifacts downloaded", fmt.Sprintf("%d to %s", len(files), dest))
	return nil
}

// downloadTo GETs path into the file name under root and returns its size.
// shortcut: e.retries is 0, so a failed request or a broken download fails the task at once;
// retry, resuming with a Range request, when flaky servers or large artifacts make it matter
// (TD-199)
func (e *extCI) downloadTo(ctx context.Context, root *os.Root, path, name string) (int64, error) {
	resp, err := e.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o777); err != nil {
			return 0, err
		}
	}
	tmp := name + ".part"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o666)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		root.Remove(tmp)
		return 0, err
	}
	return n, nil
}

// saveCommits writes the commits of builds from to to of the job at path, newest build first, to
// commits.json, or commits_<suffix>.json, in dest. A build of the range that the server no
// longer has is skipped. Work items are not saved: the platform has no work-item tracker.
func (e *extCI) saveCommits(ctx context.Context, path string, from, to int, dest, suffix string) error {
	name := "commits.json"
	if suffix != "" {
		name = "commits_" + suffix + ".json"
	}
	if name != filepath.Base(name) || !filepath.IsLocal(name) {
		return fmt.Errorf("artifactDetailsFileNameSuffix '%s' does not make a plain file name", suffix)
	}
	type changeSet struct {
		Items []struct {
			CommitID  string `json:"commitId"`
			Msg       string `json:"msg"`
			Timestamp int64  `json:"timestamp"`
			Author    struct {
				FullName string `json:"fullName"`
			} `json:"author"`
		} `json:"items"`
	}
	items := "items[commitId,msg,timestamp,author[fullName]]"
	commits := []extCommit{}
	for n := to; n >= from; n-- {
		// A freestyle build has one changeSet, a pipeline build a list of changeSets.
		var b struct {
			ChangeSet  changeSet   `json:"changeSet"`
			ChangeSets []changeSet `json:"changeSets"`
		}
		err := e.getJSON(ctx, fmt.Sprintf("%s/%d/api/json%s", path, n, treeQuery("changeSet["+items+"],changeSets["+items+"]")), &b)
		if isHostCode(err, http.StatusNotFound) && n != to {
			e.s.log(fmt.Sprintf("Build #%d does not exist on the server, so its commits are skipped", n))
			continue
		}
		if err != nil {
			return err
		}
		for _, cs := range append([]changeSet{b.ChangeSet}, b.ChangeSets...) {
			for _, it := range cs.Items {
				c := extCommit{ID: it.CommitID, Message: it.Msg, Author: it.Author.FullName, Build: n}
				if it.Timestamp > 0 {
					c.Timestamp = time.UnixMilli(it.Timestamp).UTC().Format(time.RFC3339)
				}
				commits = append(commits, c)
			}
		}
	}
	data, err := json.MarshalIndent(commits, "", "  ")
	if err != nil {
		return err
	}
	file := filepath.Join(dest, name)
	if err := os.WriteFile(file, append(data, '\n'), 0o666); err != nil {
		return err
	}
	e.s.log(fmt.Sprintf("Saved %d commits of builds #%d to #%d to %s", len(commits), from, to, file))
	e.s.log("Work items are not saved: the platform has no work-item tracker")
	return nil
}
