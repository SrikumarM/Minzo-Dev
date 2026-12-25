// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// runFact runs a real script from its folder and stops it at the timeout.
func TestRunFact(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := runFact(ctx, write("ok.fact", `echo "{\"dir\": \"$(pwd)\"}"`))
	if err != nil || strings.TrimSpace(string(out)) != `{"dir": "`+dir+`"}` {
		t.Fatalf("out %q err %v", out, err)
	}
	if _, err := runFact(ctx, write("fail.fact", "echo oops >&2; exit 3\n")); err == nil || !strings.Contains(err.Error(), "oops") {
		t.Fatalf("err %v", err)
	}
	short, cancel2 := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel2()
	start := time.Now()
	if _, err := runFact(short, write("slow.fact", "sleep 5\n")); err == nil || !strings.Contains(err.Error(), "gatherTimeout") || time.Since(start) > 3*time.Second {
		t.Fatalf("err %v after %s", err, time.Since(start))
	}
}

// The real calls answer on Linux: uname, statfs of /, the interfaces with lo.
func TestRealCalls(t *testing.T) {
	u, err := uname()
	if err != nil || u.sysname != "Linux" || u.release == "" || u.machine == "" {
		t.Fatalf("uname %+v %v", u, err)
	}
	if s, err := statfs("/"); err != nil || s.blocks == 0 || s.bsize == 0 {
		t.Fatalf("statfs %+v %v", s, err)
	}
	list, err := interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range list {
		if i.loopback && len(i.addrs) > 0 {
			return
		}
	}
	t.Fatalf("no loopback with addresses in %+v", list)
}
