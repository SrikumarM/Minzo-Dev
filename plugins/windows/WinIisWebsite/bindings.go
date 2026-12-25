// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/yamlite"
)

// binding is one site binding as IIS keeps it. Info is IIS's bindingInformation, ip:port:hostname, with
// * for every address and IPv6 in brackets. SslFlags bit 1 is SNI, bit 2 the central certificate store.
type binding struct {
	Protocol             string `json:"protocol"`
	Info                 string `json:"bindingInformation"`
	SslFlags             int    `json:"sslFlags"`
	CertificateHash      string `json:"certificateHash"`
	CertificateStoreName string `json:"certificateStoreName"`
}

const (
	flagSni = 1
	flagCcs = 2
)

// bindingsIn is the bindings input: add and remove change the bindings named, set replaces them all.
type bindingsIn struct {
	add, set []binding
	remove   []string // keys
	hasSet   bool
}

func (b bindingsIn) empty() bool { return len(b.add) == 0 && len(b.remove) == 0 && !b.hasSet }

// fold matches a key without case and _, so certificate_hash and certificateHash are the same.
func fold(k string) string { return strings.ToLower(strings.ReplaceAll(k, "_", "")) }

const maxBindings = 64

// readBindings parses the bindings input, a mapping with add, remove and set lists.
func readBindings(input string) (bindingsIn, error) {
	var out bindingsIn
	v := task.Input(input)
	if v == "" {
		return out, nil
	}
	doc, err := yamlite.Parse([]byte(v))
	if err != nil {
		return out, fmt.Errorf("the input %s is not a YAML or JSON mapping: %v", input, err)
	}
	m, ok := doc.(map[string]any)
	if !ok {
		return out, fmt.Errorf("the input %s must be a mapping with add, remove or set lists", input)
	}
	seen := map[string]bool{}
	for k, raw := range m {
		key := fold(k)
		if key != "add" && key != "remove" && key != "set" {
			return out, fmt.Errorf("the input %s has the key %q; use add, remove or set", input, k)
		}
		if seen[key] {
			return out, fmt.Errorf("the input %s gives %s twice", input, key)
		}
		seen[key] = true
		list, ok := raw.([]any)
		if raw == nil && key == "set" {
			return out, fmt.Errorf("the input %s gives set no list; set replaces every binding, so give the bindings, or [] for none", input)
		}
		if raw != nil && !ok {
			return out, fmt.Errorf("the input %s: %s must be a list of bindings", input, key)
		}
		if len(list) > maxBindings {
			return out, fmt.Errorf("the input %s: %s holds %d bindings; at most %d are taken", input, key, len(list), maxBindings)
		}
		for i, e := range list {
			item, ok := e.(map[string]any)
			if !ok {
				return out, fmt.Errorf("the input %s: %s item %d must be a mapping, such as {port: 8080}", input, key, i+1)
			}
			where := fmt.Sprintf("the input %s: %s item %d", input, key, i+1)
			if key == "remove" {
				k, err := removeKey(where, item)
				if err != nil {
					return out, err
				}
				out.remove = append(out.remove, k)
				continue
			}
			b, err := readBinding(where, item)
			if err != nil {
				return out, err
			}
			if key == "add" {
				out.add = append(out.add, b)
			} else {
				out.set = append(out.set, b)
			}
		}
		if key == "set" {
			out.hasSet = true
		}
	}
	if out.hasSet && (seen["add"] || seen["remove"]) {
		return out, fmt.Errorf("the input %s gives set with add or remove; set replaces every binding, so give it alone", input)
	}
	for _, l := range [][]binding{out.add, out.set} {
		for i := range l {
			for j := range i {
				if key(l[i].Info) == key(l[j].Info) {
					return out, fmt.Errorf("the input %s lists the binding %s twice", input, l[i].Info)
				}
			}
		}
	}
	return out, nil
}

var hostRe = regexp.MustCompile(`^(\*\.)?[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?(\.[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?)*$`)
var hashRe = regexp.MustCompile(`^[0-9A-Fa-f]{40}$`)
var storeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _-]{0,63}$`)

// readBinding reads one add or set item.
func readBinding(where string, item map[string]any) (binding, error) {
	f := map[string]any{}
	for k, v := range item {
		switch fk := fold(k); fk {
		case "protocol", "ip", "port", "hostname", "certificatehash", "certificatestorename", "useccs", "usesni":
			f[fk] = v
		default:
			return binding{}, fmt.Errorf("%s has the key %q; a binding takes protocol, ip, port, hostname, certificateHash, certificateStoreName, useSni and useCcs", where, k)
		}
	}
	proto, err := text(where, "protocol", f["protocol"])
	if err != nil {
		return binding{}, err
	}
	proto = strings.ToLower(proto)
	if proto == "" {
		proto = "http"
	}
	if proto != "http" && proto != "https" {
		return binding{}, fmt.Errorf("%s has the protocol %q; give http or https", where, proto)
	}
	def := 80
	if proto == "https" {
		def = 443
	}
	ip, port, host, err := addr(where, f, def)
	if err != nil {
		return binding{}, err
	}
	b := binding{Protocol: proto, Info: ip + ":" + strconv.Itoa(port) + ":" + host}
	if b.CertificateHash, err = text(where, "certificateHash", f["certificatehash"]); err != nil {
		return binding{}, err
	}
	if b.CertificateHash != "" && !hashRe.MatchString(b.CertificateHash) {
		return binding{}, fmt.Errorf("%s has the certificateHash %q; give the certificate's thumbprint, 40 hex digits", where, b.CertificateHash)
	}
	b.CertificateHash = strings.ToUpper(b.CertificateHash)
	store, err := text(where, "certificateStoreName", f["certificatestorename"])
	if err != nil {
		return binding{}, err
	}
	if store != "" && !storeRe.MatchString(store) {
		return binding{}, fmt.Errorf("%s has the certificateStoreName %q; give a store name such as My or WebHosting", where, store)
	}
	sni, err := flag(where, "useSni", f["usesni"])
	if err != nil {
		return binding{}, err
	}
	ccs, err := flag(where, "useCcs", f["useccs"])
	if err != nil {
		return binding{}, err
	}
	switch {
	case proto != "https" && (b.CertificateHash != "" || store != "" || sni || ccs):
		return binding{}, fmt.Errorf("%s: certificateHash, certificateStoreName, useSni and useCcs are for https bindings", where)
	case (sni || ccs) && host == "":
		return binding{}, fmt.Errorf("%s: useSni and useCcs need a hostname", where)
	case ccs && (b.CertificateHash != "" || store != ""):
		return binding{}, fmt.Errorf("%s: useCcs takes the certificate from the central store; leave certificateHash and certificateStoreName out", where)
	}
	if b.CertificateHash != "" {
		b.CertificateStoreName = "My"
		if store != "" {
			b.CertificateStoreName = store
		}
	}
	if sni {
		b.SslFlags |= flagSni
	}
	if ccs {
		b.SslFlags |= flagCcs
	}
	return b, nil
}

// removeKey reads one remove item, which names a binding by ip, port and hostname.
func removeKey(where string, item map[string]any) (string, error) {
	f := map[string]any{}
	for k, v := range item {
		switch fk := fold(k); fk {
		case "ip", "port", "hostname":
			f[fk] = v
		default:
			return "", fmt.Errorf("%s has the key %q; a binding to remove is named by ip, port and hostname", where, k)
		}
	}
	if f["port"] == nil {
		return "", fmt.Errorf("%s needs a port", where)
	}
	ip, port, host, err := addr(where, f, 0)
	if err != nil {
		return "", err
	}
	return key(ip + ":" + strconv.Itoa(port) + ":" + host), nil
}

// addr reads ip, port and hostname; def is the port when none is given.
func addr(where string, f map[string]any, def int) (string, int, string, error) {
	ipText, err := text(where, "ip", f["ip"])
	if err != nil {
		return "", 0, "", err
	}
	ip, ok := normIP(ipText)
	if !ok {
		return "", 0, "", fmt.Errorf("%s has the ip %q; give an IP address, or * or leave it out for every address", where, ipText)
	}
	port := def
	if v := f["port"]; v != nil {
		s, err := text(where, "port", v)
		if err != nil {
			return "", 0, "", err
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 65535 {
			return "", 0, "", fmt.Errorf("%s has the port %q; give a number from 1 to 65535", where, s)
		}
		port = n
	}
	host, err := text(where, "hostname", f["hostname"])
	if err != nil {
		return "", 0, "", err
	}
	if host != "" && (len(host) > 253 || !hostRe.MatchString(host)) {
		return "", 0, "", fmt.Errorf("%s has the hostname %q; give a host name such as www.example.com or *.example.com", where, host)
	}
	return ip, port, strings.ToLower(host), nil
}

// text reads a scalar YAML value as text.
func text(where, name string, v any) (string, error) {
	switch x := v.(type) {
	case nil:
		return "", nil
	case string:
		if strings.ContainsFunc(x, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return "", fmt.Errorf("%s has a %s with a control character", where, name)
		}
		return strings.TrimSpace(x), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case bool:
		return strconv.FormatBool(x), nil
	}
	return "", fmt.Errorf("%s has a %s that is not text or a number", where, name)
}

func flag(where, name string, v any) (bool, error) {
	s, err := text(where, name, v)
	switch strings.ToLower(s) {
	case "", "false":
		return false, err
	case "true":
		return true, err
	}
	return false, fmt.Errorf("%s has %s %q; give true or false", where, name, s)
}

// normIP writes an address one way: * for every address, IPv6 in brackets.
func normIP(s string) (string, bool) {
	t := strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")
	if t == "" || t == "*" || strings.EqualFold(t, "All Unassigned") {
		return "*", true
	}
	ip := net.ParseIP(t)
	if ip == nil {
		return "", false
	}
	if ip.To4() != nil {
		return ip.String(), true
	}
	return "[" + ip.String() + "]", true
}

// key is a binding's ip:port:hostname written one way, or the information as it is when it is not in that form.
func key(info string) string {
	h := strings.LastIndex(info, ":")
	if h < 0 {
		return info
	}
	p := strings.LastIndex(info[:h], ":")
	if p < 0 {
		return info
	}
	ip, ok := normIP(info[:p])
	if !ok {
		return strings.ToLower(info)
	}
	return ip + ":" + info[p+1:h] + ":" + strings.ToLower(info[h+1:])
}

func same(a, b binding) bool {
	return strings.EqualFold(a.Protocol, b.Protocol) && key(a.Info) == key(b.Info) && a.SslFlags == b.SslFlags &&
		strings.EqualFold(a.CertificateHash, b.CertificateHash) &&
		(a.CertificateHash == "" || strings.EqualFold(a.CertificateStoreName, b.CertificateStoreName))
}

// merge keeps what an input binding leaves out from the binding it replaces: the certificate of an https
// binding given no hash, and the ssl flags other than SNI and the central store.
func merge(old, b binding) binding {
	if b.Protocol == "https" && strings.EqualFold(old.Protocol, "https") {
		if b.CertificateHash == "" && b.SslFlags&flagCcs == 0 {
			b.CertificateHash, b.CertificateStoreName = old.CertificateHash, old.CertificateStoreName
		}
		b.SslFlags |= old.SslFlags &^ (flagSni | flagCcs)
	}
	return b
}

// planBindings returns the bindings the site should have.
func planBindings(in bindingsIn, cur []binding) []binding {
	find := func(l []binding, k string) int {
		return slices.IndexFunc(l, func(b binding) bool { return key(b.Info) == k })
	}
	var want []binding
	items := in.add
	if in.hasSet {
		items = in.set
	} else {
		for _, b := range cur {
			if !slices.Contains(in.remove, key(b.Info)) {
				want = append(want, b)
			}
		}
	}
	for _, b := range items {
		k := key(b.Info)
		if i := find(cur, k); i >= 0 {
			b = merge(cur[i], b)
		}
		if i := find(want, k); i >= 0 {
			want[i] = b
		} else {
			want = append(want, b)
		}
	}
	return want
}

// diffBindings returns the bindings to remove and to add to turn cur into want.
func diffBindings(cur, want []binding) (remove, add []binding) {
	for _, c := range cur {
		if !slices.ContainsFunc(want, func(w binding) bool { return same(c, w) }) {
			remove = append(remove, c)
		}
	}
	for _, w := range want {
		if !slices.ContainsFunc(cur, func(c binding) bool { return same(c, w) }) {
			add = append(add, w)
		}
	}
	return remove, add
}

func describeBindings(l []binding) string {
	var s []string
	for _, b := range l {
		t := b.Protocol + " " + b.Info
		if b.CertificateHash != "" {
			t += " certificate " + b.CertificateHash
		}
		if b.SslFlags&flagSni != 0 {
			t += " SNI"
		}
		if b.SslFlags&flagCcs != 0 {
			t += " central store"
		}
		s = append(s, t)
	}
	return strings.Join(s, ", ")
}
