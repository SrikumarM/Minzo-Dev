// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"strings"
	"testing"
)

// A removed task names its replacement, in any case, and the replacement itself resolves.
func TestResolveRemovedTask(t *testing.T) {
	c := load(t)
	for old, use := range removed {
		_, err := c.Resolve(strings.ToLower(old) + "@1")
		if err == nil || !strings.Contains(err.Error(), old+"@1 was removed; use "+use) {
			t.Errorf("%s@1: error %v, want a removal message naming %s", old, err, use)
		}
		name, _, _ := strings.Cut(use, "@")
		if c.HasName(old) || !c.HasName(name) {
			t.Errorf("%s: HasName(old) = %v, HasName(%s) = %v", old, c.HasName(old), name, c.HasName(name))
		}
	}
	if _, err := c.Resolve("NoSuchTask@1"); err == nil || strings.Contains(err.Error(), "removed") {
		t.Errorf("unknown task: %v", err)
	}
}

// A renamed task resolves, in any case, to the task it is now; the old name is no task of its own.
func TestResolveRenamedTask(t *testing.T) {
	c := load(t)
	for old, cur := range renamed {
		task, err := c.Resolve(strings.ToLower(old) + "@1")
		if err != nil || task.Name != cur {
			t.Errorf("%s@1: %v, %v; want %s", old, task, err, cur)
		}
		if c.HasName(old) {
			t.Errorf("%s: HasName = true", old)
		}
	}
}
