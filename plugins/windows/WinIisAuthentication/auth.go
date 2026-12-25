// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/ready"
)

// query names one authentication section of one website or application, as the scripts take it.
type query struct {
	Site     string `json:"site"`
	Path     string `json:"path"`     // the application's path, such as / or /shop/admin
	Location string `json:"location"` // the applicationHost.config location, such as Default Web Site/shop
	Section  string `json:"section"`
	Module   string `json:"module"` // the IIS module that does this kind of authentication
	Windows  bool   `json:"windows"`
}

// settings are an authentication section's values. Providers, TokenChecking and UseKernelMode are read
// for Windows authentication only.
type settings struct {
	Enabled       bool     `json:"enabled"`
	Providers     []string `json:"providers"`
	TokenChecking string   `json:"tokenChecking"`
	UseKernelMode bool     `json:"useKernelMode"`
}

// state is what the read script reports. Effective is what the website serves with, web.config files
// included; Host is applicationHost.config alone, where the task writes.
type state struct {
	Site      bool      `json:"site"`
	App       bool      `json:"app"`
	SiteName  string    `json:"siteName"` // as IIS spells them
	AppPath   string    `json:"appPath"`
	Installed bool      `json:"installed"`
	Effective *settings `json:"effective"`
	Host      *settings `json:"host"`
}

// change holds only the values to write.
type change struct {
	Enabled       *bool    `json:"enabled,omitempty"`
	Providers     []string `json:"providers,omitempty"`
	TokenChecking string   `json:"tokenChecking,omitempty"`
	UseKernelMode *bool    `json:"useKernelMode,omitempty"`
}

// server is the IIS of this machine.
type server interface {
	Role() error
	Read(q query) (*state, error)
	Apply(q query, c change) error
	// Ready fails when the agent cannot make a change; it is checked before a change, so a refused step reports none.
	Ready() error
}

// method is one authType: its section name and the module and role service it needs.
type method struct{ section, module, feature string }

var methods = map[string]method{
	"AnonymousAuthentication":                {"anonymousAuthentication", "AnonymousAuthenticationModule", "Web Server (Web-Server)"},
	"BasicAuthentication":                    {"basicAuthentication", "BasicAuthenticationModule", "Basic Authentication (Web-Basic-Auth)"},
	"WindowsAuthentication":                  {"windowsAuthentication", "WindowsAuthenticationModule", "Windows Authentication (Web-Windows-Auth)"},
	"DigestAuthentication":                   {"digestAuthentication", "DigestAuthenticationModule", "Digest Authentication (Web-Digest-Auth)"},
	"ClientCertificateMappingAuthentication": {"clientCertificateMappingAuthentication", "CertificateMappingAuthenticationModule", "Client Certificate Mapping Authentication (Web-Client-Auth)"},
}

type inputs struct {
	q               query
	authType        string
	enabled, kernel *bool
	providers       []string
	tokenChecking   string
}

func run(r *task.Run, s server) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	if err := s.Role(); err != nil {
		return err
	}
	st, err := s.Read(in.q)
	if err != nil {
		return err
	}
	if st != nil {
		in.q = canonical(in.q, st.SiteName, st.AppPath)
	}
	c, what, err := plan(in, st)
	if err != nil {
		return err
	}
	e := st.Effective
	task.Log("%s of %s: enabled %t", in.authType, in.q.Location, e.Enabled)
	if in.q.Windows {
		task.Log("Providers %s, extended protection %s, kernel mode %t", strings.Join(e.Providers, ","), e.TokenChecking, e.UseKernelMode)
	}
	final := *st.Effective
	if what != "" {
		err = ready.Change(r, what, s.Ready, func() error {
			if err := s.Apply(in.q, c); err != nil {
				return err
			}
			// A web.config can set the value again after applicationHost.config; then the write did nothing.
			now, err := s.Read(in.q)
			if err != nil {
				return err
			}
			if _, left, err := plan(in, now); err != nil || left != "" {
				return fmt.Errorf("IIS still has other values for %s; a web.config of %s sets them, so change them there", in.authType, in.q.Location)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if c.Enabled != nil {
			final.Enabled = *c.Enabled
		}
	}
	task.SetOutput("enabled", strconv.FormatBool(final.Enabled))
	return nil
}

// readInputs reads and checks every input, before IIS is read.
func readInputs() (inputs, error) {
	var in inputs
	site, err := task.Required("site")
	if err != nil {
		return in, err
	}
	if err := name("site", site); err != nil {
		return in, err
	}
	app, err := appPath(task.Input("application"))
	if err != nil {
		return in, err
	}
	if task.Input("authType") == "" {
		return in, fmt.Errorf("the input authType is required")
	}
	names := []string{"AnonymousAuthentication", "BasicAuthentication", "WindowsAuthentication", "DigestAuthentication", "ClientCertificateMappingAuthentication"}
	if in.authType, err = task.Choice("authType", names...); err != nil {
		return in, err
	}
	if in.enabled, err = optBool("enabled"); err != nil {
		return in, err
	}
	if in.kernel, err = optBool("useKernelMode"); err != nil {
		return in, err
	}
	if in.tokenChecking, err = task.Choice("tokenChecking", "None", "Allow", "Require"); err != nil {
		return in, err
	}
	for _, p := range task.List("providers") {
		if !providerRe.MatchString(p) {
			return in, fmt.Errorf("the input providers holds %q; a provider is a name such as Negotiate, NTLM or Negotiate:Kerberos", p)
		}
		if slices.ContainsFunc(in.providers, func(o string) bool { return strings.EqualFold(o, p) }) {
			return in, fmt.Errorf("the input providers holds %s twice", p)
		}
		in.providers = append(in.providers, p)
	}
	if task.Input("providers") != "" && len(in.providers) == 0 {
		return in, fmt.Errorf("the input providers holds no provider; give at least one, such as Negotiate,NTLM")
	}
	win := in.authType == "WindowsAuthentication"
	for _, extra := range []struct {
		input string
		set   bool
	}{{"providers", in.providers != nil}, {"tokenChecking", in.tokenChecking != ""}, {"useKernelMode", in.kernel != nil}} {
		if extra.set && !win {
			return in, fmt.Errorf("the input %s is for WindowsAuthentication only, not %s", extra.input, in.authType)
		}
	}
	m := methods[in.authType]
	in.q = query{Site: site, Path: "/" + app, Location: site, Section: "system.webServer/security/authentication/" + m.section, Module: m.module, Windows: win}
	if app != "" {
		in.q.Location += "/" + app
	}
	return in, nil
}

// plan compares the effective settings with the inputs. It returns the values to write and a text of the
// change, empty when nothing differs. Every error comes before a change.
func plan(in inputs, st *state) (change, string, error) {
	var c change
	switch {
	case st == nil || !st.Site:
		return c, "", fmt.Errorf("the website %s does not exist in IIS", in.q.Site)
	case !st.App:
		return c, "", fmt.Errorf("the website %s has no application %s", in.q.Site, strings.TrimPrefix(in.q.Path, "/"))
	case st.Effective == nil || st.Host == nil:
		return c, "", fmt.Errorf("IIS gave no %s settings for %s", in.authType, in.q.Location)
	}
	e, h := st.Effective, st.Host
	var parts []string
	// differs reports a wanted value; a web.config that holds the other value makes it an error, as writing
	// applicationHost.config would not change what IIS uses.
	differs := func(input string, effective, host, want any) (bool, error) {
		if fmt.Sprint(effective) == fmt.Sprint(want) {
			return false, nil
		}
		if fmt.Sprint(effective) != fmt.Sprint(host) {
			return false, fmt.Errorf("the input %s: a web.config of %s sets this %s value itself, which overrides applicationHost.config; change it in that web.config", input, in.q.Location, in.authType)
		}
		return true, nil
	}
	if in.enabled != nil {
		d, err := differs("enabled", e.Enabled, h.Enabled, *in.enabled)
		if err != nil {
			return c, "", err
		}
		if d {
			if *in.enabled && !st.Installed {
				return c, "", fmt.Errorf("turning on %s needs the IIS role service %s; install it first", in.authType, methods[in.authType].feature)
			}
			c.Enabled = in.enabled
			parts = append(parts, "enabled "+strconv.FormatBool(*in.enabled))
		}
	}
	if in.providers != nil {
		d, err := differs("providers", strings.Join(e.Providers, ","), strings.Join(h.Providers, ","), strings.Join(in.providers, ","))
		if err != nil {
			return c, "", err
		}
		if d {
			c.Providers = in.providers
			parts = append(parts, "providers "+strings.Join(in.providers, ","))
		}
	}
	if in.tokenChecking != "" {
		d, err := differs("tokenChecking", strings.ToLower(e.TokenChecking), strings.ToLower(h.TokenChecking), strings.ToLower(in.tokenChecking))
		if err != nil {
			return c, "", err
		}
		if d {
			c.TokenChecking = in.tokenChecking
			parts = append(parts, "extended protection "+in.tokenChecking)
		}
	}
	if in.kernel != nil {
		d, err := differs("useKernelMode", e.UseKernelMode, h.UseKernelMode, *in.kernel)
		if err != nil {
			return c, "", err
		}
		if d {
			c.UseKernelMode = in.kernel
			parts = append(parts, "kernel mode "+strconv.FormatBool(*in.kernel))
		}
	}
	if len(parts) == 0 {
		return c, "", nil
	}
	return c, fmt.Sprintf("set %s of %s: %s", in.authType, in.q.Location, strings.Join(parts, ", ")), nil
}

// canonical returns q with the site name and application path as IIS spells them, so a write goes into
// the location IIS already has rather than a second one differing only in case.
func canonical(q query, site, path string) query {
	if site == "" || path == "" {
		return q
	}
	q.Site, q.Path, q.Location = site, path, site
	if path != "/" {
		q.Location += path
	}
	return q
}

var providerRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._]{0,63}$`)

// optBool reads a boolean input; nil when it is empty.
func optBool(input string) (*bool, error) {
	v, set, err := task.Bool(input)
	if err != nil || !set {
		return nil, err
	}
	return &v, nil
}

// badName holds what a site or application name may not hold: path, wildcard and quote characters, and
// the signs PowerShell or a shell treat specially. The values reach PowerShell only as data; this keeps
// names plain.
const badName = "\\/?*[]:;@&=+$,|\"<>%'`"

// name fails when v, a site name or one segment of an application path, is not a plain name.
func name(input, v string) error {
	if err := check.Line(input, v); err != nil {
		return err
	}
	if strings.HasPrefix(v, "-") || strings.ContainsAny(v, badName) || len(v) > 255 || strings.Trim(v, ". ") == "" {
		return fmt.Errorf("the input %s holds %q; a name cannot start with -, be only dots and spaces, be longer than 255 characters or hold any of %s", input, v, badName)
	}
	return nil
}

// appPath checks an application path, such as shop/admin, and returns it without leading or trailing slashes.
func appPath(v string) (string, error) {
	v = strings.Trim(v, "/")
	if v == "" {
		return "", nil
	}
	for _, seg := range strings.Split(v, "/") {
		if err := name("application", seg); err != nil {
			return "", err
		}
	}
	return v, nil
}
