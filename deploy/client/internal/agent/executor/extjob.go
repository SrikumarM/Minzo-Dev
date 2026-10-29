// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
)

// ExternalJobQueue@1 (docs/tasks/ExternalJobQueue.md, batch T3-5) queues a job on an external CI
// server through its REST API, with the URL and credentials of a generic connection.
// ExternalJobArtifactDownload@1 (extjobartifacts.go) uses the same API.
func init() {
	taskRunners["ExternalJobQueue@1"] = runExternalJobQueue
}

// extJobPoll is how often the tasks ask the server about a queue item, console output, a result
// or a downstream job; extJobDownstreamWait is how long a downstream job may take to show up in
// the server's queue or builds after its upstream ended. Tests shorten both.
var (
	extJobPoll           = 5 * time.Second
	extJobDownstreamWait = 2 * time.Minute
)

// extCI is the REST API of the external CI server behind a generic connection.
type extCI struct {
	base    *url.URL // the server's URL, without a trailing slash
	auth    string   // the Authorization value, empty for none
	name    string   // the connection's name
	client  *http.Client
	retries int
	delay   time.Duration
	crumb   [2]string // the CSRF crumb header and value for a POST, empty when the server has none
	s       *stepRun
}

// newExtCI returns the API of the generic connection that input names. A user name goes with
// the password, or the token, as Basic auth (the server's API tokens work so); a token alone goes
// as a bearer token.
func newExtCI(s *stepRun, input string) (*extCI, error) {
	c, err := s.connection(input, "generic")
	if err == nil && c == nil {
		err = fmt.Errorf("the input %s is required", input)
	}
	if err != nil {
		return nil, err
	}
	name := s.inputs[input]
	base, err := url.Parse(strings.TrimSuffix(c.URL, "/"))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return nil, fmt.Errorf("connection '%s' has no http or https URL", name)
	}
	base.User, base.RawQuery, base.Fragment = nil, "", ""
	e := &extCI{base: base, name: name, s: s}
	if pass := cmp.Or(c.Auth.Password, c.Auth.Token); c.Auth.Username != "" {
		s.m.Add(c.Auth.Username + ":" + pass) // with its base64 form, the Basic auth value
		e.auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(c.Auth.Username+":"+pass))
	} else if c.Auth.Token != "" {
		e.auth = "Bearer " + c.Auth.Token
	}
	// A crumb is valid only in the session it was issued in, so the client keeps cookies. No
	// overall timeout: an artifact may take long; the step's timeout ends a stalled transfer.
	jar, _ := cookiejar.New(nil)
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 2 * time.Minute
	e.client = &http.Client{Jar: jar, Transport: tr, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if req.URL.Scheme != base.Scheme || !strings.EqualFold(req.URL.Host, base.Host) {
			req.Header.Del("Authorization")
		}
		return nil
	}}
	return e, nil
}

// jobPath is the URL path of job name under the server: /job/<segment> for each folder and the
// job, each segment escaped.
func jobPath(name string) string {
	var b strings.Builder
	for _, seg := range strings.Split(name, "/") {
		if seg = strings.TrimSpace(seg); seg != "" {
			b.WriteString("/job/" + url.PathEscape(seg))
		}
	}
	return b.String()
}

// treeQuery is the query that limits a JSON answer to the fields tree names.
func treeQuery(tree string) string { return "?tree=" + url.QueryEscape(tree) }

// send sends method to path (escaped, under the server's URL) with form as its body when it is not
// nil, and returns the 2xx answer, whose body the caller closes. For a GET, a network error or a
// 5xx answer is tried again e.retries times, e.delay apart. A POST is never tried again, as the
// server may have queued the job already. A POST carries the crumb.
func (e *extCI) send(ctx context.Context, method, path string, form url.Values) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req, err := http.NewRequestWithContext(ctx, method, e.base.String()+path, body)
		if err != nil {
			return nil, err
		}
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if e.auth != "" {
			req.Header.Set("Authorization", e.auth)
		}
		if method == http.MethodPost && e.crumb[0] != "" {
			req.Header.Set(e.crumb[0], e.crumb[1])
		}
		resp, err := e.client.Do(req)
		var why error
		switch {
		case err != nil && ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil:
			why = err
		case resp.StatusCode >= 500:
			why = e.answerError(req, resp)
		case resp.StatusCode < 200 || resp.StatusCode > 299:
			return nil, e.answerError(req, resp)
		default:
			return resp, nil
		}
		if attempt >= e.retries || method != http.MethodGet {
			return nil, why
		}
		e.s.log(fmt.Sprintf("%s; trying again in %s (retry %d of %d)", e.s.m.Mask(why.Error()), e.delay, attempt+1, e.retries))
		if err := sleepCtx(ctx, e.delay); err != nil {
			return nil, err
		}
	}
}

// answerError is a *hostError for an answer other than 2xx, naming the start of its body; a
// refusal of the credentials names the connection.
func (e *extCI) answerError(req *http.Request, resp *http.Response) error {
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	msg := fmt.Sprintf("%s %s answered %s: %s", req.Method, redactURL(req.URL.String()), resp.Status,
		e.s.m.Mask(strings.Join(strings.Fields(string(b)), " ")))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		msg = fmt.Sprintf("the external CI server refused the credentials of connection '%s': %s", e.name, msg)
	}
	return &hostError{resp.StatusCode, msg}
}

// getJSON GETs path and decodes the JSON answer into out.
func (e *extCI) getJSON(ctx context.Context, path string, out any) error {
	resp, err := e.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(out); err != nil {
		return fmt.Errorf("GET %s: read the answer: %w", redactURL(resp.Request.URL.String()), err)
	}
	return nil
}

// fetchCrumb asks the server for a CSRF crumb, which every POST then carries. A server that
// answers 404 has CSRF protection off.
func (e *extCI) fetchCrumb(ctx context.Context) error {
	var c struct {
		Crumb string `json:"crumb"`
		Field string `json:"crumbRequestField"`
	}
	err := e.getJSON(ctx, "/crumbIssuer/api/json", &c)
	if isHostCode(err, http.StatusNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if c.Field != "" && c.Crumb != "" {
		e.crumb = [2]string{c.Field, c.Crumb}
	}
	return nil
}

// sleepCtx waits d, or until ctx ends.
func sleepCtx(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// extBuild is one build of a job on the server: the job's URL path and full name, and the build
// number.
type extBuild struct {
	path, name string
	n          int
}

func (b extBuild) String() string { return fmt.Sprintf("%s #%d", b.name, b.n) }

// runExternalJobQueue queues jobName, waits for it to leave the server's queue and sets
// EXTERNAL_JOB_ID to its build number. With captureConsole it streams the console output of the
// build, and with capturePipeline of its downstream builds, and takes the worst result.
func runExternalJobQueue(ctx context.Context, s *stepRun) (string, error) {
	e, err := newExtCI(s, "serverEndpoint")
	if err != nil {
		return "", err
	}
	job := strings.Trim(strings.TrimSpace(s.inputs["jobName"]), "/")
	if job == "" {
		return "", errors.New("the input jobName is required")
	}
	if e.retries, err = wholeInput(s, "retryCount", 3); err != nil {
		return "", err
	}
	delay, err := wholeInput(s, "delayBetweenRetries", 60)
	if err != nil {
		return "", err
	}
	e.delay = time.Duration(delay) * time.Second
	top := extBuild{path: jobPath(job), name: job}
	if boolInput(s, "isMultibranchJob", false) {
		branch := strings.TrimSpace(s.inputs["multibranchPipelineBranch"])
		if branch == "" {
			return "", errors.New("the input multibranchPipelineBranch is required when isMultibranchJob = true")
		}
		// The server names a branch's job after the branch with '%' and '/' escaped once more.
		top.path += "/job/" + url.PathEscape(strings.NewReplacer("%", "%25", "/", "%2F").Replace(branch))
		top.name += "/" + branch
	}
	verb, form := "/build", url.Values{}
	if boolInput(s, "isParameterizedJob", false) {
		verb = "/buildWithParameters"
		for i, l := range strings.Split(s.inputs["jobParameters"], "\n") {
			if l = strings.TrimRight(l, "\r"); strings.TrimSpace(l) == "" {
				continue
			}
			name, value, ok := strings.Cut(l, "=")
			if name = strings.TrimSpace(name); !ok || name == "" {
				return "", fmt.Errorf("line %d of jobParameters is not name=value", i+1)
			}
			form.Add(name, value)
		}
	}
	if err := e.fetchCrumb(ctx); err != nil {
		return "", err
	}
	s.stat("Queue", redactURL(e.base.String()+top.path+verb))
	resp, err := e.send(ctx, http.MethodPost, top.path+verb, form)
	if err != nil {
		if isHostCode(err, http.StatusNotFound) {
			return "", fmt.Errorf("the external CI server has no job '%s', or the connection cannot see it: %w", top.name, err)
		}
		return "", err
	}
	loc := resp.Header.Get("Location")
	resp.Body.Close()
	// The queue item goes under the connection's URL, whatever host the server thinks it has.
	i := strings.Index(loc, "/queue/item/")
	if i < 0 {
		return "", fmt.Errorf("the external CI server queued the job but named no queue item (Location '%s')", loc)
	}
	item, _, _ := strings.Cut(strings.TrimSuffix(loc[i:], "/"), "?")
	if top.n, err = e.waitQueue(ctx, strings.TrimSuffix(item, "/")); err != nil {
		return "", err
	}
	s.setOutput("EXTERNAL_JOB_ID", strconv.Itoa(top.n))
	s.stat("External job", top.String()+" at "+redactURL(fmt.Sprintf("%s%s/%d/", e.base, top.path, top.n)))
	if !boolInput(s, "captureConsole", true) {
		return protocol.Succeeded, nil
	}
	return e.follow(ctx, top, boolInput(s, "capturePipeline", true), boolInput(s, "failOnUnstableResult", false))
}

// waitQueue polls the queue item until the server starts its build, and returns the build
// number.
func (e *extCI) waitQueue(ctx context.Context, item string) (int, error) {
	said := ""
	for {
		var q struct {
			Cancelled  bool   `json:"cancelled"`
			Why        string `json:"why"`
			Executable *struct {
				Number int `json:"number"`
			} `json:"executable"`
		}
		if err := e.getJSON(ctx, item+"/api/json", &q); err != nil {
			if isHostCode(err, http.StatusNotFound) {
				return 0, fmt.Errorf("the queue item %s is gone from the external CI server: %w", item, err)
			}
			return 0, err
		}
		switch {
		case q.Cancelled:
			return 0, errors.New("the job was cancelled in the external CI server's queue")
		case q.Executable != nil && q.Executable.Number > 0:
			return q.Executable.Number, nil
		case q.Why != "" && q.Why != said:
			e.s.log("Waiting in the queue: " + q.Why)
			said = q.Why
		}
		if err := sleepCtx(ctx, extJobPoll); err != nil {
			return 0, err
		}
	}
}

// follow streams the console output of top and waits for its result, then, with pipeline, does
// the same for each downstream build it started, and theirs. The step fails on any result other
// than SUCCESS and UNSTABLE, and on UNSTABLE with failOnUnstable; UNSTABLE alone passes with a
// warning.
func (e *extCI) follow(ctx context.Context, top extBuild, pipeline, failOnUnstable bool) (string, error) {
	var unstable, failed []string
	seen := map[string]bool{}
	for todo := []extBuild{top}; len(todo) > 0; todo = todo[1:] {
		b := todo[0]
		if seen[b.String()] {
			continue
		}
		seen[b.String()] = true
		build := fmt.Sprintf("%s/%d", b.path, b.n)
		e.s.group("Console output of " + b.String())
		err := e.console(ctx, build)
		e.s.endgroup()
		if err != nil {
			return "", err
		}
		r, err := e.result(ctx, build)
		if err != nil {
			return "", err
		}
		e.s.stat("Result of "+b.String(), r)
		switch r {
		case "SUCCESS":
		case "UNSTABLE":
			unstable = append(unstable, b.String())
		default:
			failed = append(failed, b.String()+" ended with "+r)
			continue // a failed build starts no downstream job
		}
		if pipeline {
			next, err := e.downstream(ctx, b)
			if err != nil {
				return "", err
			}
			todo = append(todo, next...)
		}
	}
	switch {
	case len(failed) > 0:
		return "", errors.New(strings.Join(failed, "; "))
	case len(unstable) > 0 && failOnUnstable:
		return "", fmt.Errorf("%s ended UNSTABLE, and failOnUnstableResult is true", strings.Join(unstable, ", "))
	case len(unstable) > 0:
		e.s.warn(strings.Join(unstable, ", ") + " ended UNSTABLE")
		return protocol.SucceededWithIssues, nil
	}
	return protocol.Succeeded, nil
}

// console streams the console output of build to the step's log, through the masker, until the
// server says no more is coming.
func (e *extCI) console(ctx context.Context, build string) error {
	var start int64
	partial := ""
	for {
		resp, err := e.send(ctx, http.MethodGet, fmt.Sprintf("%s/logText/progressiveText?start=%d", build, start), nil)
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("read the console output: %w", err)
		}
		lines := strings.Split(partial+string(b), "\n")
		partial = lines[len(lines)-1]
		for _, l := range lines[:len(lines)-1] {
			e.s.log(consoleLine(l))
		}
		if n, err := strconv.ParseInt(resp.Header.Get("X-Text-Size"), 10, 64); err == nil {
			start = n
		} else {
			start += int64(len(b))
		}
		if !strings.EqualFold(resp.Header.Get("X-More-Data"), "true") {
			if partial != "" {
				e.s.log(consoleLine(partial))
			}
			return nil
		}
		if err := sleepCtx(ctx, extJobPoll); err != nil {
			return err
		}
	}
}

// consoleNote is the hidden markup the server embeds in console text, ESC[8mha:<base64>ESC[0m,
// which its own web page renders as links.
var consoleNote = regexp.MustCompile(`\x1b\[8mha:[^\x1b]*\x1b\[0m`)

// consoleLine is a console line without its trailing CR and its hidden markup.
func consoleLine(l string) string {
	return consoleNote.ReplaceAllString(strings.TrimRight(l, "\r"), "")
}

// result waits until build has ended and returns its result, such as SUCCESS or FAILURE.
func (e *extCI) result(ctx context.Context, build string) (string, error) {
	for {
		var b struct {
			Building bool   `json:"building"`
			Result   string `json:"result"`
		}
		if err := e.getJSON(ctx, build+"/api/json"+treeQuery("building,result"), &b); err != nil {
			return "", err
		}
		if !b.Building && b.Result != "" {
			return b.Result, nil
		}
		if err := sleepCtx(ctx, extJobPoll); err != nil {
			return "", err
		}
	}
}

// extCauses are the causes of a build or queue item, as the server lists them.
type extCauses []struct {
	Causes []struct {
		UpstreamProject string `json:"upstreamProject"`
		UpstreamBuild   int    `json:"upstreamBuild"`
	} `json:"causes"`
}

// startedBy reports whether a cause names build n of job up.
func (a extCauses) startedBy(up string, n int) bool {
	for _, x := range a {
		for _, c := range x.Causes {
			if c.UpstreamProject == up && c.UpstreamBuild == n {
				return true
			}
		}
	}
	return false
}

// downstream returns the builds of b's downstream jobs that b started.
// shortcut: only jobs the server lists as downstream projects are followed, and one that is
// neither queued nor started within extJobDownstreamWait of its upstream's end is skipped; read
// the console's "Starting building" lines when pipelines start jobs from a script (TD-198)
func (e *extCI) downstream(ctx context.Context, b extBuild) ([]extBuild, error) {
	var j struct {
		FullName   string `json:"fullName"`
		Downstream []struct {
			FullName string `json:"fullName"`
		} `json:"downstreamProjects"`
	}
	if err := e.getJSON(ctx, b.path+"/api/json"+treeQuery("fullName,downstreamProjects[fullName]"), &j); err != nil {
		return nil, err
	}
	var out []extBuild
	for _, d := range j.Downstream {
		next := extBuild{path: jobPath(d.FullName), name: d.FullName}
		n, err := e.startedBuild(ctx, next.path, d.FullName, j.FullName, b.n)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			e.s.log(fmt.Sprintf("The downstream job %s did not start within %s of %s, so it is not followed", d.FullName, extJobDownstreamWait, b))
			continue
		}
		next.n = n
		out = append(out, next)
	}
	return out, nil
}

// startedBuild returns the number of the newest build of the job at path, named name, that build
// n of job up started, waiting for it while the server's queue holds it; 0 when none starts in
// time.
func (e *extCI) startedBuild(ctx context.Context, path, name, up string, n int) (int, error) {
	deadline := time.Now().Add(extJobDownstreamWait)
	for {
		var j struct {
			Builds []struct {
				Number  int       `json:"number"`
				Actions extCauses `json:"actions"`
			} `json:"builds"`
		}
		if err := e.getJSON(ctx, path+"/api/json"+treeQuery("builds[number,actions[causes[upstreamProject,upstreamBuild]]]{0,20}"), &j); err != nil {
			return 0, err
		}
		for _, b := range j.Builds {
			if b.Actions.startedBy(up, n) {
				return b.Number, nil
			}
		}
		var q struct {
			Items []struct {
				Task struct {
					FullName string `json:"fullName"`
				} `json:"task"`
				Actions extCauses `json:"actions"`
			} `json:"items"`
		}
		if err := e.getJSON(ctx, "/queue/api/json"+treeQuery("items[task[fullName],actions[causes[upstreamProject,upstreamBuild]]]"), &q); err != nil {
			return 0, err
		}
		for _, it := range q.Items {
			if it.Task.FullName == name && it.Actions.startedBy(up, n) {
				deadline = time.Now().Add(extJobDownstreamWait) // queued: it will start
			}
		}
		if time.Now().After(deadline) {
			return 0, nil
		}
		if err := sleepCtx(ctx, extJobPoll); err != nil {
			return 0, err
		}
	}
}
