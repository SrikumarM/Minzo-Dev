// SPDX-License-Identifier: Apache-2.0

// PlayPing checks that a task runs on the agent's machine: it sets the output ping to the input data
// and changes nothing. The data crash fails the step on purpose.
package main

import (
	"errors"

	"minzo.dev/plugins/internal/task"
)

func main() { task.Main(run) }

func run(r *task.Run) error {
	data := task.Input("data")
	if data == "" {
		data = "pong"
	}
	if data == "crash" {
		return errors.New("the input data is crash, so the step fails on purpose")
	}
	task.Log("Ping: %s", data)
	task.SetOutput("ping", data)
	return nil
}
