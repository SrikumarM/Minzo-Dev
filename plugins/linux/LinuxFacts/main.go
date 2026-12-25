// SPDX-License-Identifier: Apache-2.0

// LinuxFacts gathers facts about the agent's machine into a JSON result and changes nothing.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"minzo.dev/plugins/internal/infoout"
)

func main() {
	infoout.Main(func() error {
		return run(host{uname: uname, statfs: statfs, ifaces: interfaces, now: time.Now, environ: os.Environ,
			ids:  func() (int, int, int, int) { return os.Getuid(), os.Geteuid(), os.Getgid(), os.Getegid() },
			fqdn: lookupFQDN, exec: runFact, nproc: runtime.NumCPU})
	})
}

func interfaces() ([]iface, error) {
	list, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []iface
	for _, n := range list {
		i := iface{name: n.Name, mtu: n.MTU, mac: n.HardwareAddr.String(), up: n.Flags&net.FlagUp != 0,
			loopback: n.Flags&net.FlagLoopback != 0}
		addrs, _ := n.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				ip, _ := netip.AddrFromSlice(ipn.IP)
				ones, _ := ipn.Mask.Size()
				out := netip.PrefixFrom(ip, ones)
				if ip.Is4In6() {
					out = netip.PrefixFrom(ip.Unmap(), ones)
				}
				i.addrs = append(i.addrs, out)
			}
		}
		out = append(out, i)
	}
	return out, nil
}

// lookupFQDN is the first name with a dot among the node name and the names its addresses map back to.
func lookupFQDN(ctx context.Context, node string) string {
	if strings.Contains(node, ".") {
		return node
	}
	addrs, err := net.DefaultResolver.LookupHost(ctx, node)
	if err != nil {
		return node
	}
	for _, a := range addrs {
		names, _ := net.DefaultResolver.LookupAddr(ctx, a)
		for _, n := range names {
			if n = strings.TrimSuffix(n, "."); strings.Contains(n, ".") {
				return n
			}
		}
	}
	return node
}

// runFact runs an executable fact file with no arguments, from its folder, and returns its stdout.
func runFact(ctx context.Context, path string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path)
	cmd.Dir = filepath.Dir(path)
	cmd.WaitDelay = time.Second // a child left holding stdout does not keep the task waiting
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("it ran longer than gatherTimeout")
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return nil, fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), err
}
