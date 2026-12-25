// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// dmiFiles are the fact names of /sys/class/dmi/id files; system_vendor is read from sys_vendor.
var dmiFiles = []string{"bios_date", "bios_vendor", "bios_version", "board_asset_tag", "board_name", "board_serial",
	"board_vendor", "board_version", "chassis_asset_tag", "chassis_serial", "chassis_vendor", "chassis_version",
	"product_name", "product_serial", "product_uuid", "product_version", "system_vendor"}

// hardware gathers memory, processors, uptime and the DMI (firmware) strings.
func hardware(h host, _ inputs, f map[string]any) {
	mem := map[string]int{}
	for _, line := range strings.Split(h.read("/proc/meminfo"), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if w := strings.Fields(v); ok && len(w) > 0 {
			if n, err := strconv.Atoi(w[0]); err == nil {
				mem[k] = n / 1024 // kB to MB
			}
		}
	}
	if len(mem) > 0 {
		total, free := mem["MemTotal"], mem["MemFree"]
		nocache := free + mem["Buffers"] + mem["Cached"]
		f["memtotal_mb"], f["memfree_mb"], f["swaptotal_mb"], f["swapfree_mb"] = total, free, mem["SwapTotal"], mem["SwapFree"]
		f["memory_mb"] = map[string]any{
			"real":    map[string]int{"total": total, "free": free, "used": total - free},
			"nocache": map[string]int{"free": nocache, "used": total - nocache},
			"swap":    map[string]int{"total": mem["SwapTotal"], "free": mem["SwapFree"], "used": mem["SwapTotal"] - mem["SwapFree"], "cached": mem["SwapCached"]},
		}
	}

	var list []string
	sockets := map[string]bool{}
	vcpus, cores, siblings := 0, 0, 0
	for _, block := range strings.Split(h.read("/proc/cpuinfo"), "\n\n") {
		kv := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			if k, v, ok := strings.Cut(line, ":"); ok {
				kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		if _, ok := kv["processor"]; !ok {
			continue
		}
		list = append(list, kv["processor"])
		for _, k := range []string{"vendor_id", "model name"} {
			if kv[k] != "" {
				list = append(list, kv[k])
			}
		}
		vcpus++
		if id, ok := kv["physical id"]; ok {
			sockets[id] = true
		}
		if n, err := strconv.Atoi(kv["cpu cores"]); err == nil && cores == 0 {
			cores = n
		}
		if n, err := strconv.Atoi(kv["siblings"]); err == nil && siblings == 0 {
			siblings = n
		}
	}
	if vcpus > 0 {
		count := len(sockets)
		if count == 0 {
			count = vcpus
		}
		threads := 1
		if cores > 0 && siblings >= cores {
			threads = siblings / cores
		}
		if cores == 0 {
			cores = 1
		}
		f["processor"], f["processor_count"], f["processor_cores"] = list, count, cores
		f["processor_threads_per_core"], f["processor_vcpus"] = threads, vcpus
	}
	f["processor_nproc"] = h.nproc()

	if w := strings.Fields(h.read("/proc/uptime")); len(w) > 0 {
		if s, err := strconv.ParseFloat(w[0], 64); err == nil {
			f["uptime_seconds"] = int64(s)
		}
	}
	for _, k := range dmiFiles {
		v := h.read("/sys/class/dmi/id/" + strings.Replace(k, "system_vendor", "sys_vendor", 1))
		if v == "" {
			v = "NA" // missing, or readable by root only
		}
		f[k] = v
	}
}

// skipFS are file system types with no storage of their own.
var skipFS = map[string]bool{"proc": true, "sysfs": true, "devtmpfs": true, "devpts": true, "tmpfs": true,
	"cgroup": true, "cgroup2": true, "securityfs": true, "debugfs": true, "tracefs": true, "mqueue": true,
	"hugetlbfs": true, "pstore": true, "bpf": true, "configfs": true, "fusectl": true, "binfmt_misc": true,
	"autofs": true, "rpc_pipefs": true, "nsfs": true, "efivarfs": true, "selinuxfs": true, "ramfs": true,
	"squashfs": true, "fuse.gvfsd-fuse": true, "fuse.portal": true}

// unescapeMount turns the \040 style octal escapes of /proc/self/mounts back into bytes.
func unescapeMount(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// mounts lists the mounted file systems that hold storage, with their sizes from statfs.
func mounts(h host, in inputs, f map[string]any) {
	uuids := map[string]string{}
	links, _ := os.ReadDir(h.root + "/dev/disk/by-uuid")
	for _, l := range links {
		if dev, err := filepath.EvalSymlinks(filepath.Join(h.root+"/dev/disk/by-uuid", l.Name())); err == nil {
			uuids[strings.TrimPrefix(dev, h.root)] = l.Name()
		}
	}
	list := []map[string]any{}
	for _, line := range strings.Split(h.read("/proc/self/mounts"), "\n") {
		w := strings.Fields(line)
		if len(w) < 4 || skipFS[w[2]] {
			continue
		}
		dev, mnt := unescapeMount(w[0]), unescapeMount(w[1])
		m := map[string]any{"device": dev, "mount": mnt, "fstype": w[2], "options": w[3], "uuid": "N/A"}
		if u, ok := uuids[dev]; ok {
			m["uuid"] = u
		}
		type res struct {
			s   fsStat
			err error
		}
		r, ok := withTimeout(in.timeout, func() res { s, err := h.statfs(h.root + mnt); return res{s, err} })
		switch {
		case !ok:
			task.Warning(fmt.Sprintf("The size of %s took over %s: it is left out", mnt, in.timeout))
		case r.err == nil:
			s := r.s
			m["block_size"], m["block_total"], m["block_available"], m["block_used"] = s.bsize, s.blocks, s.bavail, s.blocks-s.bfree
			m["size_total"], m["size_available"] = s.bsize*s.blocks, s.bsize*s.bavail
			m["inode_total"], m["inode_available"], m["inode_used"] = s.files, s.ffree, s.files-s.ffree
		}
		list = append(list, m)
	}
	f["mounts"] = list
}
