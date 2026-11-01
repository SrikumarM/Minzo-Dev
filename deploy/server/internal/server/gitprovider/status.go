// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// HostStatus is one status as a host takes it (docs/git-hosts.md section 6).
type HostStatus struct {
	SHA string
	// Pull is the pull request an ms-git-repos pull request target goes to; 0: the commit.
	Pull int
	// Name is the pipeline's statusName. The hosts show agenthall/<Name>.
	Name string
	// State is the host's own state (hostStates).
	State       string
	Description string
	Link        string // the run page; "": none, as for a neutral pass
	Ref         string // gitlab: the source branch; "": none
}

// PostError is a host's answer other than 2xx to a status post.
type PostError struct {
	Code int
	// Until is when the host allows the next call: after Retry-After, or at the rate-limit reset
	// when Limited (rateLimit). Zero: the host did not say.
	Until time.Time
	// Limited is set when the host refused the call for the token's rate limit.
	Limited bool
	// Body is the start of the answer.
	Body string
	msg  string
}

func (e *PostError) Error() string { return e.msg }

// post sends body as JSON to u with header h. An answer other than 2xx is a *PostError.
func post(ctx context.Context, hc *http.Client, u string, h http.Header, body any) error {
	b, _ := json.Marshal(body) // a struct of strings always marshals
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header = h
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// The status code decides; the body only explains a refusal, so a short read still serves.
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	until, limited := rateLimit(resp, time.Now())
	return &PostError{Code: resp.StatusCode, Until: until, Limited: limited, Body: string(msg),
		msg: fmt.Sprintf("POST %s: %s", req.URL, resp.Status)}
}
