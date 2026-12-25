// SPDX-License-Identifier: Apache-2.0

// PlayPause waits a set time on the agent and sets the outputs start, stop (UTC, RFC 3339) and delta
// (whole seconds waited). It never changes anything; a check-only run does not wait.
package main

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"minzo.dev/plugins/internal/task"
)

func main() { task.Main(run) }

// Tests replace these.
var (
	sleep = time.Sleep
	now   = time.Now
)

func run(r *task.Run) error {
	seconds, err := task.Int("seconds", 0)
	if err != nil {
		return err
	}
	minutes, err := task.Int("minutes", 0)
	if err != nil {
		return err
	}
	secSet, minSet := task.Input("seconds") != "", task.Input("minutes") != ""
	switch {
	case secSet && minSet:
		return errors.New("the inputs seconds and minutes cannot both be set: give one")
	case !secSet && !minSet:
		return errors.New("the input seconds or minutes is required: a step cannot wait for keyboard input; use a ManualApproval@1 or ManualPause@1 step in a pool: server job")
	case secSet && (seconds < 1 || seconds > 86400):
		return fmt.Errorf("the input seconds is %d; it must be 1 to 86400", seconds)
	case minSet && (minutes < 1 || minutes > 1440):
		return fmt.Errorf("the input minutes is %d; it must be 1 to 1440", minutes)
	}
	d := time.Duration(seconds) * time.Second
	if minSet {
		d = time.Duration(minutes) * time.Minute
	}
	if r.CheckOnly {
		task.Log("Would pause for %s (checkOnly, so no wait)", d)
		return nil
	}
	task.Log("Pausing for %s", d)
	start := now()
	sleep(d)
	stop := now()
	task.Log("Paused for %s", stop.Sub(start).Round(time.Second))
	task.SetOutput("start", start.UTC().Format(time.RFC3339))
	task.SetOutput("stop", stop.UTC().Format(time.RFC3339))
	task.SetOutput("delta", strconv.Itoa(int(stop.Sub(start).Round(time.Second)/time.Second)))
	return nil
}
