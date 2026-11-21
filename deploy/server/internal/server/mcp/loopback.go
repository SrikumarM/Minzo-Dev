// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
)

// recorder collects one loopback answer. Only the status and the body are read back; the header
// is kept because a handler writes to it, not because anything here reads it. It stands in for
// httptest.ResponseRecorder, which must not be imported into production code.
type recorder struct {
	code int
	hdr  http.Header
	body bytes.Buffer
}

func (w *recorder) Header() http.Header {
	if w.hdr == nil {
		w.hdr = http.Header{}
	}
	return w.hdr
}

func (w *recorder) Write(p []byte) (int, error) { return w.body.Write(p) }

func (w *recorder) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}

// loopback runs one REST call through rest and returns its status and body. The request is the
// one a curl with the same token would send to the same route, so rbac.Require, the handler's own
// access() rules, Own-scope hiding, project canonicalisation and the handler's audit row all
// apply unchanged -- MCP cannot widen a token, because MCP is REST (ADR 0059).
//
// Only the credential and the client address are copied from src. The session cookie is
// deliberately not copied, so a tool can never act as a browser session, and no header the MCP
// client chose reaches the REST handler.
func loopback(rest http.Handler, src *http.Request, method, path string, q url.Values, body []byte) (int, []byte) {
	u := &url.URL{Path: path}
	if len(q) > 0 {
		u.RawQuery = q.Encode()
	}
	r := &http.Request{
		Method:        method,
		URL:           u,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        http.Header{},
		Host:          src.Host,
		RemoteAddr:    src.RemoteAddr,
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
	}
	r.Header.Set("X-Requested-With", "minzo")
	if v := src.Header.Get("Authorization"); v != "" {
		r.Header.Set("Authorization", v)
	}
	for _, v := range src.Header.Values("X-Forwarded-For") {
		r.Header.Add("X-Forwarded-For", v)
	}
	if len(body) > 0 {
		r.Header.Set("Content-Type", "application/json")
	}
	w := &recorder{}
	rest.ServeHTTP(w, r.WithContext(src.Context()))
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.code, w.body.Bytes()
}
