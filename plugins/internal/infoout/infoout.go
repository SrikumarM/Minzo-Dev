// SPDX-License-Identifier: Apache-2.0

// Package infoout writes the result of an info or facts task: the full JSON in a file under MZ_TEMP,
// and output variables small enough for the agent's limits.
//
// The agent's limits on outputs (deploy/client/internal/protocol):
//   - One logging command line is at most 32 KiB after escaping. A longer task.setvariable is not
//     applied and the step gets an error, so json is set only up to JSONMax.
//   - All output variables of a job together, as JSON, are at most 64 KiB when the job completes.
//     Over that, the agent drops every output of the job, changed included, with a warning. Later
//     steps of the same job still read them. Four info steps with a full json output each can pass
//     the cap, so a job that runs many should read resultFile instead.
//   - MZ_TEMP is emptied when the next job starts, so resultFile is for later steps of the same job.
package infoout

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// JSONMax is the largest json output, counted after escaping for the logging command.
const JSONMax = 16 << 10

// Main runs an info task: fn cannot record a change, so changed is false and checkOnly works the
// same as a normal run. fn calls Write with its result.
func Main(fn func() error) { task.Main(func(*task.Run) error { return fn() }) }

// Write writes result as JSON to a new file in MZ_TEMP named after name, then sets the output
// resultFile to its path, each of scalars (such as exists or count), and json when it fits JSONMax.
// Nothing is set when the file cannot be written.
func Write(name string, result any, scalars map[string]string) error {
	dir := os.Getenv("MZ_TEMP")
	if dir == "" {
		return fmt.Errorf("MZ_TEMP is not set: run this task on an agent")
	}
	b, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("encode the result: %w", err)
	}
	// A unique name, so two steps with the same name do not overwrite each other's file.
	f, err := os.CreateTemp(dir, SafeName(name)+"-*.json")
	if err != nil {
		return fmt.Errorf("write the result file: %w", err)
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return fmt.Errorf("write the result file: %w", err)
	}
	task.SetOutput("resultFile", f.Name())
	for _, k := range slices.Sorted(maps.Keys(scalars)) {
		task.SetOutput(k, scalars[k])
	}
	if n := len(task.Escape(string(b))); n <= JSONMax {
		task.SetOutput("json", string(b))
	} else {
		task.Log("The result is %d bytes, over the %d bytes of the json output, so it is only in resultFile %s", n, JSONMax, f.Name())
	}
	return nil
}

// SafeName makes name usable as the start of a file name on Linux and Windows: bytes outside
// A-Z, a-z, 0-9, '.', '-' and '_' become '_', at most 64 bytes, "result" when nothing is left.
func SafeName(name string) string {
	b := []byte(name)
	for i, c := range b {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '.' || c == '-' || c == '_') {
			b[i] = '_'
		}
	}
	s := strings.Trim(string(b[:min(len(b), 64)]), "._-")
	if s == "" {
		return "result"
	}
	// Windows refuses these device names as a file name's first part, whatever follows.
	base, _, _ := strings.Cut(strings.ToUpper(s), ".")
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return "_" + s
	}
	if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && '0' <= base[3] && base[3] <= '9' {
		return "_" + s
	}
	return s
}
