// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/httptask"
	"github.com/batikair/pipelines/internal/pipeline/expr"
	"github.com/batikair/pipelines/internal/protocol"
)

// runHTTPRequest sends the HttpRequest@1 request of the step from the agent, retrying in process
// every retryIntervalSeconds (default 10) up to retries more times, each attempt within
// timeoutSeconds (default 20) (R19, R21, KTD9). The base URL comes from the generic connection
// that connectionType selects, or from url. Each response sets the statusCode output and logs its
// status and up to the first 4 KiB of its body through the masker.
func runHTTPRequest(ctx context.Context, s *stepRun) (string, error) {
	c, err := s.connection(httptask.ConnectionInput(s.inputs), "generic")
	if err != nil {
		return "", err
	}
	var conn *httptask.Connection
	if c != nil {
		conn = &httptask.Connection{URL: c.URL, Token: c.Auth.Token, Username: c.Auth.Username, Password: c.Auth.Password}
	}
	retries, err := wholeInput(s, "retries", 0)
	if err != nil {
		return "", err
	}
	interval, err := wholeInput(s, "retryIntervalSeconds", 10)
	if err != nil {
		return "", err
	}
	timeout, err := wholeInput(s, "timeoutSeconds", 20)
	if err != nil {
		return "", err
	}
	in := maps.Clone(s.inputs)
	if strings.TrimSpace(in["headers"]) == "" {
		in["headers"] = expr.ExpandMacros(httptask.DefaultHeaders, s.j.vars.get)
	}
	s.stat("Request", requestText(in, conn))
	for attempt := 0; ; attempt++ {
		actx, cancel := context.WithTimeout(ctx, time.Duration(max(timeout, 1))*time.Second)
		sent := time.Now()
		r, err := httptask.Do(actx, in, conn)
		cancel()
		why := ""
		if err != nil {
			why = err.Error()
			s.log(fmt.Sprintf("Attempt %d: no response: %s", attempt+1, why))
		} else {
			why = r.Message
			s.setOutput("statusCode", strconv.Itoa(r.Status))
			s.log(fmt.Sprintf("Attempt %d: %s", attempt+1, r.Message))
			s.stat("Status", strconv.Itoa(r.Status))
			s.stat("Request duration", durationText(time.Since(sent)))
			for _, line := range strings.Split(r.Excerpt(s.m), "\n") {
				s.log(line)
			}
			if r.Passed {
				return protocol.Succeeded, nil
			}
		}
		if attempt >= retries {
			return "", fmt.Errorf("the request failed after %d attempts: %s", attempt+1, why)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Duration(interval) * time.Second):
		}
	}
}

// requestText is "METHOD URL" for the log: the method and URL as httptask sends them (POST when the
// method is empty), with the query masked as ***, and the password of any user info too.
func requestText(in map[string]string, conn *httptask.Connection) string {
	method := strings.ToUpper(in["method"])
	if method == "" {
		method = "POST"
	}
	base := in["url"]
	if conn != nil {
		base = conn.URL
	}
	suffix := in["urlSuffix"]
	if strings.HasSuffix(base, "/") && strings.HasPrefix(suffix, "/") {
		suffix = suffix[1:]
	}
	text := base + suffix
	u, err := url.Parse(text)
	if err != nil {
		text, _, _ = strings.Cut(text, "?")
		return method + " " + text
	}
	if u.RawQuery != "" {
		u.RawQuery = "***"
	}
	return method + " " + u.Redacted()
}
