// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	machine "minzo.dev/plugins/internal/restart"
	"minzo.dev/plugins/internal/task"
)

const (
	maxDelay   = 3600 // seconds, the agent's limit
	maxMsg     = 200  // characters
	defaultMsg = "Restart requested by the pipeline"
)

// restart is what the task asks the agent for.
type restart struct {
	pre, post int
	msg       string
}

// inputs reads and checks every input.
func inputs() (restart, error) {
	var q restart
	for _, d := range []struct {
		name string
		dst  *int
	}{{"preRebootDelay", &q.pre}, {"postRebootDelay", &q.post}} {
		n, err := task.Int(d.name, 0)
		if err != nil {
			return q, err
		}
		if n < 0 || n > maxDelay {
			return q, fmt.Errorf("the input %s is %d; give 0 to %d seconds", d.name, n, maxDelay)
		}
		*d.dst = n
	}
	q.msg = task.Input("msg")
	switch {
	case q.msg == "":
		q.msg = defaultMsg
	case !utf8.ValidString(q.msg) || strings.ContainsFunc(q.msg, unicode.IsControl):
		return q, fmt.Errorf("the input msg is %q; give one line of text, without control characters", q.msg)
	case utf8.RuneCountInString(q.msg) > maxMsg:
		return q, fmt.Errorf("the input msg has %d characters; give at most %d", utf8.RuneCountInString(q.msg), maxMsg)
	}
	return q, nil
}

func run(r *task.Run) error {
	q, err := inputs()
	if err != nil {
		return err
	}
	return r.Change(fmt.Sprintf("restart the machine %d s after this job ends, waiting %d s after it before the next job", q.pre, q.post), func() error {
		machine.Ask(q.pre, q.post, q.msg)
		return nil
	})
}
