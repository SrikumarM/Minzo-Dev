// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/web"
)

// writeFile saves the answer at dest, keeping an existing file's ACL, owner and links; tests record it.
var writeFile = textfile.Write

func run(r *task.Run) error {
	opts, err := web.Options()
	if err != nil {
		return err
	}
	u, err := web.URL("url", true)
	if err != nil {
		return err
	}
	if opts.Method, err = web.Method("method"); err != nil {
		return err
	}
	// Kept as written: a body's spaces may matter. Only the final line break is dropped.
	opts.Body = textfile.Input("body")
	if ct := task.Input("contentType"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err != nil || !strings.Contains(mt, "/") || check.Line("contentType", ct) != nil {
			return fmt.Errorf("the input contentType is %q; give a media type such as application/json", ct)
		}
		if opts.Header.Get("Content-Type") != "" {
			return errors.New("the input contentType and a Content-Type line in the input headers both set the type; keep one")
		}
		opts.Header.Set("Content-Type", ct)
	}
	for _, s := range task.List("statusCode") {
		c, err := strconv.Atoi(s)
		if err != nil || c < 100 || c > 599 {
			return fmt.Errorf("the input statusCode holds %q, not a status code from 100 to 599", s)
		}
		opts.Status = append(opts.Status, c)
	}
	returnContent, _, err := task.Bool("returnContent")
	if err != nil {
		return err
	}
	paths := map[string]string{}
	for _, in := range []string{"dest", "creates", "removes"} {
		if p := task.Input(in); p != "" {
			if err := check.Path(in, p); err != nil {
				return err
			}
			paths[in] = p
		}
	}
	dest := paths["dest"]
	if fi, err := os.Stat(dest); dest != "" && err == nil && fi.IsDir() {
		return fmt.Errorf("the input dest is %q, a folder; give the path of a file", dest)
	}

	// Every input is checked.
	if p := paths["creates"]; p != "" && exists(p) {
		task.Log("%s exists, so the request is not sent", p)
		return nil
	}
	if p := paths["removes"]; p != "" && !exists(p) {
		task.Log("%s does not exist, so the request is not sent", p)
		return nil
	}
	what := "send " + opts.Method + " " + u.Redacted()
	var resp *http.Response
	start := time.Now()
	send := func() (err error) {
		resp, err = httpget.Do(u.String(), opts)
		return err
	}
	if web.SafeMethod(opts.Method) {
		err = send()
	} else {
		// A method that may change the server is a change: a checkOnly run does not send it.
		err = r.Change(what, send)
	}
	if resp == nil {
		return err
	}
	defer resp.Body.Close()
	var data []byte
	var rerr error
	if returnContent || dest != "" {
		// shortcut: the whole answer is read into memory; use WinGetUrl for large files.
		data, rerr = io.ReadAll(resp.Body)
	}
	task.SetOutput("status", strconv.Itoa(resp.StatusCode))
	task.SetOutput("elapsed", fmt.Sprintf("%.3f", time.Since(start).Seconds()))
	task.SetOutput("location", resp.Header.Get("Location"))
	if rerr != nil {
		return fmt.Errorf("read the answer to %s: %w", what, rerr)
	}
	if returnContent {
		if cerr := content(data, resp.Header.Get("Content-Type")); cerr != nil && err == nil {
			err = cerr
		}
	}
	if err != nil {
		return err // a status not in statusCode: the outputs above are set for a later step
	}
	if dest == "" {
		return nil
	}
	old, err := os.ReadFile(dest)
	switch {
	case err == nil && bytes.Equal(old, data):
		task.Log("%s already holds the answer", dest)
		return nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	}
	return r.Change("save the answer of "+u.Redacted()+" as "+dest, func() error { return writeFile(dest, data) })
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// content sets json with resultFile when the answer is JSON, else the content output. Only one of the two, so a
// job of several steps stays under the agent's limit on all its outputs. Text too large for an output is left
// out with a warning.
func content(data []byte, ctype string) error {
	mt, _, _ := mime.ParseMediaType(ctype)
	if (mt == "application/json" || strings.HasSuffix(mt, "+json")) && json.Valid(data) {
		return infoout.Write("WinUri", json.RawMessage(data), nil)
	}
	switch n := len(task.Escape(string(data))); {
	case !utf8.Valid(data):
		task.Warning("the answer is not UTF-8 text, so the content output is not set; use dest to save it")
	case n > infoout.JSONMax:
		task.Warning(fmt.Sprintf("the answer is %d bytes, over the %d bytes of the content output, so it is not set; use dest to save it", n, infoout.JSONMax))
	default:
		task.SetOutput("content", string(data))
	}
	return nil
}
