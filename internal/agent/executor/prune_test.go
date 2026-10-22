// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package executor

import (
	"testing"
	"time"
)

func treeCount(j *jobProcs) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.trees)
}

func TestFinishedStepTreeIsPruned(t *testing.T) {
	var j jobProcs
	p, _ := startSh(t, &j, "true")
	if r := p.wait(); r.exitCode != 0 {
		t.Fatalf("result %+v", r)
	}
	if n := treeCount(&j); n != 0 || !p.tree.gone.Load() {
		t.Fatalf("trees %d, gone %v after a step without children", n, p.tree.gone.Load())
	}
}

func TestTreeWithBackgroundChildKeptUntilKillAll(t *testing.T) {
	var j jobProcs
	p, lines := startSh(t, &j, "sleep 300 & echo $!")
	child := readPid(t, lines)
	if r := p.wait(); r.exitCode != 0 {
		t.Fatalf("result %+v", r)
	}
	if n := treeCount(&j); n != 1 {
		t.Fatalf("trees %d with a live background child", n)
	}
	j.killAll()
	waitGone(t, child, procKillGrace+time.Second)
	if n := treeCount(&j); n != 0 {
		t.Fatalf("trees %d after killAll", n)
	}
}
