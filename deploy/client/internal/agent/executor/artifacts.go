// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// The artifact tasks of docs/tasks/ run in the agent: the server hands out presigned URLs, and
// the agent moves the bytes to and from the object store itself (KTD11).

// objectClient sends the presigned requests. It shares the agent's TLS roots (the system's), as
// the agent's own client does, follows no redirect and sends no header of the agent's own: the
// URL is the only credential.
var objectClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// artifactAttempts bounds the tries of one artifact call or transfer (R48).
const artifactAttempts = 5

// storeError is an answer of the object store other than 2xx, a redirect included.
type storeError struct {
	status int
	text   string
}

func (e *storeError) Error() string { return "the object store answered " + e.text }

// storeErr drops the query of the URL in a request error: it holds the signature (KTD11).
func storeErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		u, _, _ := strings.Cut(ue.URL, "?")
		return fmt.Errorf("%s %s: %w", ue.Op, u, ue.Err)
	}
	return err
}

// storeDo sends one presigned request and returns its 2xx answer; the caller closes its body.
func storeDo(req *http.Request) (*http.Response, error) {
	resp, err := objectClient.Do(req)
	if err != nil {
		return nil, storeErr(err)
	}
	if resp.StatusCode/100 != 2 {
		resp.Body.Close()
		return nil, &storeError{status: resp.StatusCode, text: resp.Status}
	}
	return resp, nil
}

// storePut uploads size bytes of body to the presigned URL u.
func storePut(ctx context.Context, u string, body io.Reader, size int64) error {
	return storePutAs(ctx, u, body, size, "")
}

// storePutAs is storePut that sends a Content-Type, which a URL signed with one requires.
func storePutAs(ctx context.Context, u string, body io.Reader, size int64, contentType string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, body)
	if err != nil {
		return storeErr(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.ContentLength = size // a file body would otherwise go chunked, which S3 refuses
	resp, err := storeDo(req)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// storeGet writes at most limit bytes of the object at the presigned URL u to w.
func storeGet(ctx context.Context, u string, w io.Writer, limit int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return storeErr(err)
	}
	resp, err := storeDo(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(w, io.LimitReader(resp.Body, limit))
	return storeErr(err)
}

// try runs call until it succeeds or fails for good: a network error, a 5xx, 408 or 429 of the
// server or the object store is tried again after a back-off, up to artifactAttempts times
// (R48). A 401 of the server ends the job, as for reports. what names the call in the log.
func (s *stepRun) try(ctx context.Context, what string, call func(context.Context) error) error {
	wait := s.j.rep.t.backoffMin
	for n := 1; ; n++ {
		err := call(ctx)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		status := 0
		var se interface{ StatusCode() int }
		var oe *storeError
		var stalled *cacheStalled
		switch {
		case errors.As(err, &stalled):
			return err
		case errors.As(err, &oe):
			status = oe.status
		case errors.As(err, &se):
			if status = se.StatusCode(); status == http.StatusUnauthorized {
				s.j.rep.jobGone()
				return err
			}
		}
		if n == artifactAttempts || status != 0 && status < 500 && status != http.StatusRequestTimeout && status != http.StatusTooManyRequests {
			return err
		}
		s.log(fmt.Sprintf("%s failed and is tried again: %v", what, err))
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
		wait = min(wait*2, s.j.rep.t.backoffMax)
	}
}

// presign asks the server for a URL and masks it for the rest of the job.
func (s *stepRun) presign(ctx context.Context, r protocol.PresignRequest) (protocol.PresignResponse, error) {
	p, err := s.j.cfg.Client.Presign(ctx, s.jobToken, r)
	s.m.Add(p.URL)
	return p, err
}

// runArtifactPublish packs targetPath into a temporary archive, uploads it with a presigned
// PUT and commits it (F1). The temporary file goes whatever the outcome (R3, R46).
func runArtifactPublish(ctx context.Context, s *stepRun) (string, error) {
	id := s.j.msg.DispatchID
	target := s.inputs["targetPath"]
	if target == "" {
		target = s.workspace
	} else {
		target = s.underWorkDir(target)
	}
	name := s.inputs["artifact"]
	if name == "" {
		name = fmt.Sprintf("%s_%d_%d", s.j.msg.Job.Name, id, s.step.Seq)
	}
	if err := protocol.ArtifactNameError(name); err != nil {
		return "", err
	}
	props, err := artifactProperties(s.inputs["properties"])
	if err != nil {
		return "", err
	}
	return s.publishArtifact(ctx, target, name, props, 0)
}

// publishArtifact is the publish of runArtifactPublish once its inputs are read; limit above 0
// fails an artifact larger than limit bytes before anything is uploaded. A file is uploaded as it
// is, under its own name; a folder is packed into a tar.gz.
func (s *stepRun) publishArtifact(ctx context.Context, target, name string, props json.RawMessage, limit int64) (string, error) {
	fi, err := os.Stat(target)
	if err != nil {
		return "", fmt.Errorf("the path to publish cannot be read: %w", err)
	}
	if fi.Mode().IsRegular() {
		f, err := os.Open(target)
		if err != nil {
			return "", fmt.Errorf("the path to publish cannot be read: %w", err)
		}
		defer f.Close()
		h := sha256.New()
		n, err := io.Copy(h, f)
		if err != nil {
			return "", fmt.Errorf("read %s: %w", target, err)
		}
		if limit > 0 && n > limit {
			return "", fmt.Errorf("the artifact %s is %d bytes, over the limit of %d", name, n, limit)
		}
		sum := hex.EncodeToString(h.Sum(nil))
		s.log(fmt.Sprintf("Publishing the file %s as it is: %d bytes with the sha256 %s", target, n, sum))
		s.stat("Artifact", name)
		s.stat("Path", target)
		s.stat("File", fi.Name())
		s.stat("Size", sizeText(n))
		s.stat("SHA-256", sum)
		return s.putArtifact(ctx, f, name, fi.Name(), sum, n, props)
	}
	tmp, err := os.CreateTemp(s.temp, "artifact-*.tar.gz")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h, size := sha256.New(), &sizeCap{}
	w := bufio.NewWriterSize(io.MultiWriter(size, tmp, h), 1<<20)
	packed, err := packArchive(ctx, target, w)
	if err != nil {
		return "", fmt.Errorf("pack %s: %w", target, err)
	}
	if err := w.Flush(); err != nil {
		return "", fmt.Errorf("pack %s: %w", target, err)
	}
	if limit > 0 && size.n > limit {
		return "", fmt.Errorf("the artifact %s is %d bytes once packed, over the limit of %d", name, size.n, limit)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	s.log(fmt.Sprintf("Packed %s into an archive of %d bytes with the sha256 %s", target, size.n, sum))
	s.stat("Artifact", name)
	s.stat("Path", target)
	s.stat("Files processed", strconv.FormatInt(packed.files, 10))
	s.stat("Size before packing", sizeText(packed.bytes))
	s.stat("Size after packing", sizeText(size.n))
	if packed.bytes > 0 {
		s.stat("Compression saved", fmt.Sprintf("%.1f%%", max(0, 100*(1-float64(size.n)/float64(packed.bytes)))))
	}
	s.stat("SHA-256", sum)
	return s.putArtifact(ctx, tmp, name, "", sum, size.n, props)
}

// putArtifact uploads the size bytes of src with a presigned PUT and commits them. file is the
// name of a single file stored as it is, empty for a folder's tar.gz.
func (s *stepRun) putArtifact(ctx context.Context, src *os.File, name, file, sum string, size int64, props json.RawMessage) (string, error) {
	id := s.j.msg.DispatchID
	put := protocol.PresignRequest{DispatchID: id, Op: protocol.ArtifactPut, Artifact: name, Size: size, File: file}
	attempts, upStart := 0, time.Now()
	err := s.try(ctx, "The upload of "+name, func(ctx context.Context) error {
		attempts++
		p, err := s.presign(ctx, put)
		if err != nil {
			return err
		}
		body := &progressReader{r: io.NewSectionReader(src, 0, size), total: size, t: s.newTransfer("Upload progress")}
		return storePutAs(ctx, p.URL, body, size, p.ContentType)
	})
	var c interface {
		CommittedBy() int64
		CommittedSHA256() string
	}
	if errors.As(err, &c) && c.CommittedBy() == id && c.CommittedSHA256() == sum {
		s.log(fmt.Sprintf("The artifact %s was already published by this job, so it is not uploaded again", name))
		return protocol.Succeeded, nil
	}
	if err != nil {
		return "", fmt.Errorf("upload the artifact %s: %w", name, err)
	}
	commit := protocol.CommitRequest{DispatchID: id, Artifact: name, SHA256: sum, Size: size, File: file, Properties: props}
	if err := s.try(ctx, "The commit of "+name, func(ctx context.Context) error {
		return s.j.cfg.Client.Commit(ctx, s.jobToken, commit)
	}); err != nil {
		return "", fmt.Errorf("commit the artifact %s: %w", name, err)
	}
	upDur := time.Since(upStart)
	s.stat("Upload attempts", strconv.Itoa(attempts))
	s.stat("Upload duration", durationText(upDur))
	s.stat("Average rate", rateText(size, upDur))
	s.log("Published the artifact " + name)
	return protocol.Succeeded, nil
}

// artifactProperties checks the properties input: a JSON object of user- keys, at most
// MaxArtifactProperties bytes once compacted (R8, R50).
func artifactProperties(text string) (json.RawMessage, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &m); err != nil || m == nil {
		return nil, errors.New("the input properties must be a JSON object whose keys start with user-")
	}
	for k := range m {
		if !strings.HasPrefix(k, "user-") {
			return nil, fmt.Errorf("the property %q does not start with user-", k)
		}
	}
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(text)); err != nil {
		return nil, err
	}
	if b.Len() > protocol.MaxArtifactProperties {
		return nil, fmt.Errorf("the properties are %d bytes, over %d", b.Len(), protocol.MaxArtifactProperties)
	}
	return b.Bytes(), nil
}

// workspaceFolders are the folders of Pipeline.Workspace no artifact may take (R40).
var workspaceFolders = []string{"s", "a", "b", "TestResults"}

// runArtifactDownload picks the source run, then downloads, checks and extracts each of its
// artifacts as docs/tasks/ArtifactDownload.md says (F2).
func runArtifactDownload(ctx context.Context, s *stepRun) (string, error) {
	in := s.inputs
	req := protocol.ResolveRequest{DispatchID: s.j.msg.DispatchID, BuildType: cmp.Or(in["buildType"], "current"),
		Project: in["project"], Definition: in["definition"],
		SpecificBuildWithTriggering: boolInput(s, "specificBuildWithTriggering", false),
		BuildVersionToDownload:      cmp.Or(in["buildVersionToDownload"], "latest"), BranchName: cmp.Or(in["branchName"], "refs/heads/master"),
		PipelineID: in["pipelineId"], Tags: in["tags"],
		AllowPartiallySucceededBuilds: boolInput(s, "allowPartiallySucceededBuilds", false),
		AllowFailedBuilds:             boolInput(s, "allowFailedBuilds", false), Artifact: in["artifactName"]}
	var res protocol.ResolveResponse
	if err := s.try(ctx, "Picking the source run", func(ctx context.Context) (err error) {
		res, err = s.j.cfg.Client.Resolve(ctx, s.jobToken, req)
		return err
	}); err != nil {
		return "", fmt.Errorf("pick the run to download from: %w", err)
	}
	run := strconv.FormatInt(res.RunID, 10)
	s.setOutput("BuildNumber", run)
	s.setOutput("runId", run)
	switch {
	case len(res.Artifacts) > 0:
	case s.step.AutoDownload:
		s.log("Run " + run + " has no artifacts to download")
		return protocol.Succeeded, nil
	case req.Artifact != "":
		return "", fmt.Errorf("run %s has no artifact %s", run, req.Artifact)
	default:
		return "", fmt.Errorf("run %s has no artifacts", run)
	}
	// Step 4: with the default targetPath each artifact has its own folder, emptied first (R41);
	// with a targetPath files land in it, or in a subfolder of each artifact, over what is there.
	base, own := in["targetPath"], false
	if base == "" {
		base, own = s.workspace, true
	} else {
		base = s.underWorkDir(base)
	}
	rel := func(a protocol.ResolvedArtifact) string {
		switch {
		case own && !strings.EqualFold(req.BuildType, "current") && !strings.EqualFold(req.BuildType, "specific"):
			return filepath.Join(req.BuildType, a.Name)
		case own || req.Artifact == "":
			return a.Name
		}
		return ""
	}
	for _, a := range res.Artifacts {
		if err := protocol.ArtifactNameError(a.Name); err != nil {
			return "", err
		}
		if !own {
			continue
		}
		dest := filepath.Join(base, rel(a))
		for _, f := range slices.Concat(workspaceFolders, s.j.msg.PipelineResources) {
			if strings.EqualFold(dest, filepath.Join(s.workspace, f)) {
				return "", fmt.Errorf("the artifact %s would land in %s, a folder of the workspace or of a pipeline resource", a.Name, dest)
			}
		}
	}
	keep := newItemPattern(cmp.Or(in["itemPattern"], "**")).keep
	for _, a := range res.Artifacts {
		if err := s.downloadArtifact(ctx, res.RunID, a, base, rel(a), own, keep); err != nil {
			return "", err
		}
	}
	return protocol.Succeeded, nil
}

// downloadArtifact fetches artifact a of run runID to a temporary file, checks its sha256 and
// every entry, and only then extracts the entries keep matches into base/rel (R9, R10).
func (s *stepRun) downloadArtifact(ctx context.Context, runID int64, a protocol.ResolvedArtifact, base, rel string, own bool, keep func(string) bool) error {
	start := time.Now()
	tmp, err := os.CreateTemp(s.temp, "artifact-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	get := protocol.PresignRequest{DispatchID: s.j.msg.DispatchID, Op: protocol.ArtifactGet, Artifact: a.Name, RunID: runID}
	if err := s.try(ctx, "The download of "+a.Name, func(ctx context.Context) error {
		p, err := s.presign(ctx, get)
		if err != nil {
			return err
		}
		h.Reset()
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := tmp.Truncate(0); err != nil {
			return err
		}
		return storeGet(ctx, p.URL, io.MultiWriter(tmp, h), a.Size+1)
	}); err != nil {
		return fmt.Errorf("download the artifact %s: %w", a.Name, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != a.SHA256 {
		return fmt.Errorf("the artifact %s has the sha256 %s, not the %s it was published with, so nothing of it was extracted", a.Name, got, a.SHA256)
	}
	var files, n int
	if a.File != "" {
		files = 1
		if n, err = s.placeFile(tmp, a, base, rel, own, keep); err != nil {
			return err
		}
	} else {
		if files, err = scanArchive(ctx, tmp.Name()); err != nil {
			return fmt.Errorf("the artifact %s is not extracted: %w", a.Name, err)
		}
		root, err := openDest(base, rel, own)
		if err != nil {
			return fmt.Errorf("the folder of the artifact %s: %w", a.Name, err)
		}
		defer root.Close()
		if n, err = extractArchive(ctx, tmp.Name(), root, keep); err != nil {
			return fmt.Errorf("extract the artifact %s: %w", a.Name, err)
		}
	}
	if n == 0 && files > 0 {
		s.warn("itemPattern kept no file of the artifact " + a.Name)
	}
	s.log(fmt.Sprintf("Downloaded %d files of the artifact %s of run %d (sha256 %s) to %s", n, a.Name, runID, a.SHA256, filepath.Join(base, rel)))
	s.stat("Artifact", a.Name)
	s.stat("Run", strconv.FormatInt(runID, 10))
	s.stat("Files extracted", strconv.Itoa(n))
	s.stat("Size", sizeText(a.Size))
	s.stat("SHA-256 verified", a.SHA256)
	s.stat("Download duration", durationText(time.Since(start)))
	return nil
}

// placeFile writes the downloaded file of an artifact that was published as one file, under its
// own name in base/rel, with no extraction. It returns 1, or 0 when itemPattern drops the file.
func (s *stepRun) placeFile(src *os.File, a protocol.ResolvedArtifact, base, rel string, own bool, keep func(string) bool) (int, error) {
	if a.File == "" || a.File == "." || a.File == ".." || strings.ContainsAny(a.File, `/\:`) {
		return 0, fmt.Errorf("the artifact %s names the file %q, which is not a plain file name", a.Name, a.File)
	}
	if !keep(a.File) {
		return 0, nil
	}
	root, err := openDest(base, rel, own)
	if err != nil {
		return 0, fmt.Errorf("the folder of the artifact %s: %w", a.Name, err)
	}
	defer root.Close()
	// Remove first, so a link left at the name is replaced and never written through.
	if err := root.Remove(a.File); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, fmt.Errorf("replace %s: %w", a.File, err)
	}
	out, err := root.OpenFile(a.File, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, fmt.Errorf("write %s: %w", a.File, err)
	}
	if _, err := src.Seek(0, io.SeekStart); err == nil {
		_, err = io.Copy(out, src)
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, fmt.Errorf("write %s: %w", a.File, err)
	}
	return 1, nil
}

// openDest opens base/rel as a root that refuses escapes, through links already on disk too.
// When the folder is the artifact's own, it may not be a link and is emptied first (R41).
func openDest(base, rel string, own bool) (*os.Root, error) {
	if err := os.MkdirAll(base, 0o755); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(base)
	if err != nil || rel == "" {
		return root, err
	}
	defer root.Close()
	if own {
		if fi, err := root.Lstat(rel); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s is a link", filepath.Join(base, rel))
		}
		if err := root.RemoveAll(rel); err != nil {
			return nil, err
		}
	}
	if err := root.MkdirAll(rel, 0o755); err != nil {
		return nil, err
	}
	return root.OpenRoot(rel)
}
