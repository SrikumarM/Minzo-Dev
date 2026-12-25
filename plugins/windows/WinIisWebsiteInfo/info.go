// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/iis"
)

// binding is one site binding; the script fills Protocol to CertificateStoreName, run the rest.
type binding struct {
	Protocol             string `json:"protocol"`
	Info                 string `json:"bindingInformation"`
	SslFlags             int    `json:"sslFlags"`
	CertificateHash      string `json:"certificateHash"`
	CertificateStoreName string `json:"certificateStoreName"`
	IP                   string `json:"ip"`
	Port                 int    `json:"port"`
	Hostname             string `json:"hostname"`
	UseSni               bool   `json:"useSni"`
	UseCcs               bool   `json:"useCcs"`
}

type site struct {
	Name            string    `json:"name"`
	ID              int64     `json:"id"`
	State           string    `json:"state"`
	PhysicalPath    string    `json:"physicalPath"`
	ApplicationPool string    `json:"applicationPool"`
	PreloadEnabled  bool      `json:"preloadEnabled"`
	ServerAutoStart bool      `json:"serverAutoStart"`
	Bindings        []binding `json:"bindings"`
}

// server is IIS on this machine. Sites returns the sites sorted by name; name "" means every site.
type server interface {
	Role() error
	Sites(name string) ([]site, error)
}

func run(s server) error {
	name := task.Input("name")
	if name != "" {
		if err := iis.CheckName("name", name); err != nil {
			return err
		}
	}
	if err := s.Role(); err != nil {
		return err
	}
	sites, err := s.Sites(name)
	if err != nil {
		return err
	}
	if sites == nil {
		sites = []site{}
	}
	for i := range sites {
		if sites[i].Bindings == nil {
			sites[i].Bindings = []binding{}
		}
		for j := range sites[i].Bindings {
			split(&sites[i].Bindings[j])
		}
	}
	task.Log("Found %d sites", len(sites))
	return infoout.Write("WinIisWebsiteInfo", map[string]any{"exists": len(sites) > 0, "sites": sites},
		map[string]string{"exists": strconv.FormatBool(len(sites) > 0), "count": strconv.Itoa(len(sites))})
}

// split fills ip, port and hostname from an ip:port:hostname binding, and the ssl flag bits. Other forms,
// such as net.tcp's 808:*, keep only bindingInformation.
func split(b *binding) {
	b.UseSni, b.UseCcs = b.SslFlags&1 != 0, b.SslFlags&2 != 0
	h := strings.LastIndex(b.Info, ":")
	if h < 0 {
		return
	}
	p := strings.LastIndex(b.Info[:h], ":")
	if p < 0 {
		return
	}
	port, err := strconv.Atoi(b.Info[p+1 : h])
	if err != nil {
		return
	}
	b.IP, b.Port, b.Hostname = b.Info[:p], port, b.Info[h+1:]
	if b.IP == "" {
		b.IP = "*"
	}
}
