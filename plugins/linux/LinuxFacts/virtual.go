// SPDX-License-Identifier: Apache-2.0

package main

import (
	"slices"
	"strings"
)

// vmVendors maps a word of the DMI product name or vendor to the virtualization type.
var vmVendors = [][2]string{{"KVM", "kvm"}, {"QEMU", "kvm"}, {"Amazon EC2", "kvm"}, {"Google", "kvm"},
	{"OpenStack", "openstack"}, {"VMware", "VMware"}, {"VirtualBox", "virtualbox"}, {"innotek", "virtualbox"},
	{"Parallels", "parallels"}, {"Xen", "xen"}, {"BHYVE", "bhyve"}, {"Bochs", "kvm"}, {"RHEV", "RHEV"}}

// virtual guesses whether the machine is a container or a virtual machine guest, or a host for them.
// Containers come first: a container in a VM reports the container.
func virtual(h host, _ inputs, f map[string]any) {
	var guest, hostTech []string
	add := func(l *[]string, t string) {
		if !slices.Contains(*l, t) {
			*l = append(*l, t)
		}
	}
	environ := strings.ReplaceAll(h.read("/proc/1/environ"), "\x00", "\n")
	cgroup := h.read("/proc/1/cgroup")
	switch {
	case h.exists("/.dockerenv") || strings.Contains(cgroup, "/docker"):
		add(&guest, "docker")
	case h.exists("/run/.containerenv") || strings.Contains(environ, "container=podman"):
		add(&guest, "podman")
	case strings.Contains(environ, "container=lxc") || strings.Contains(cgroup, "/lxc"):
		add(&guest, "lxc")
	case strings.Contains(cgroup, "kubepods") || strings.Contains(cgroup, "containerd"):
		add(&guest, "containerd")
	case h.read("/run/systemd/container") != "":
		add(&guest, h.read("/run/systemd/container"))
	}
	dmi := h.read("/sys/class/dmi/id/product_name") + " " + h.read("/sys/class/dmi/id/sys_vendor") + " " + h.read("/sys/class/dmi/id/bios_vendor")
	for _, v := range vmVendors {
		if strings.Contains(dmi, v[0]) {
			add(&guest, v[1])
			break
		}
	}
	if strings.Contains(dmi, "Microsoft Corporation") && strings.Contains(dmi, "Virtual Machine") {
		add(&guest, "VirtualPC")
	}
	if h.exists("/proc/xen") && !strings.Contains(h.read("/proc/xen/capabilities"), "control_d") {
		add(&guest, "xen")
	}
	for _, line := range strings.Split(h.read("/proc/modules"), "\n") {
		if strings.HasPrefix(line, "kvm ") {
			add(&hostTech, "kvm")
		}
		if strings.HasPrefix(line, "vboxdrv ") {
			add(&hostTech, "virtualbox")
		}
	}
	if strings.Contains(h.read("/proc/xen/capabilities"), "control_d") {
		add(&hostTech, "xen")
	}
	typ, role := "NA", "NA"
	switch {
	case len(guest) > 0:
		typ, role = guest[0], "guest"
	case len(hostTech) > 0:
		typ, role = hostTech[0], "host"
	}
	if guest == nil {
		guest = []string{}
	}
	if hostTech == nil {
		hostTech = []string{}
	}
	f["virtualization_type"], f["virtualization_role"] = typ, role
	f["virtualization_tech_guest"], f["virtualization_tech_host"] = guest, hostTech
}
