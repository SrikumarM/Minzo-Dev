// SPDX-License-Identifier: Apache-2.0

// PlayFail always fails the step with the input msg, also in a check-only run, and changes nothing.
package main

import (
	"errors"

	"minzo.dev/plugins/internal/task"
)

func main() { task.Main(run) }

func run(r *task.Run) error {
	msg := task.Input("msg")
	if msg == "" {
		msg = "The step failed as asked"
	}
	return errors.New(msg)
}
