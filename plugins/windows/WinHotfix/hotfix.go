// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
	"minzo.dev/plugins/windows/internal/dism"
)

// hotfixSystem is dism.exe plus expand.exe, which takes the .cab packages out of an .msu file.
type hotfixSystem interface {
	dism.System
	// Expand copies the .cab packages of an .msu, without its WSUSSCAN.cab, into a new temporary folder
	// and returns their paths; cleanup removes the folder.
	Expand(msu string) (cabs []string, cleanup func(), err error)
}

var (
	// packageID is a DISM package identity, such as Package_for_KB5034441~31bf3856ad364e35~amd64~~19041.3920.1.0.
	packageID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.~-]{0,399}$`)
	kbInput   = regexp.MustCompile(`^(?i:kb)?([0-9]{1,10})$`)
	kbInText  = regexp.MustCompile(`(?i)KB([0-9]+)`)
	kbInLink  = regexp.MustCompile(`(?i)kbid=([0-9]+)`)
)

// pkg is one DISM package: its identity, state and, when known, its KB.
type pkg struct{ id, state, kb string }

// Package states, in lower case. Superseded means a later update replaced it, so there is nothing to install.
func (p pkg) installed() bool {
	s := strings.ToLower(p.state)
	return s == "installed" || s == "install pending"
}
func (p pkg) pending() bool { return strings.HasSuffix(strings.ToLower(p.state), "pending") }
func (p pkg) present() bool { return p.installed() || strings.EqualFold(p.state, "superseded") }

func run(r *task.Run, open func() (hotfixSystem, error)) error {
	id := task.Input("hotfixIdentifier")
	if id != "" && !packageID.MatchString(id) {
		return fmt.Errorf("the input hotfixIdentifier is %q, which is not a DISM package name: letters, digits, '_', '.', '~' and '-', starting with a letter or digit", id)
	}
	kb := task.Input("hotfixKb")
	if kb != "" {
		m := kbInput.FindStringSubmatch(kb)
		if m == nil {
			return fmt.Errorf("the input hotfixKb is %q, not a KB number such as KB5034441", kb)
		}
		kb = "KB" + m[1]
	}
	source := task.Input("source")
	if source != "" {
		if err := check.Path("source", source); err != nil {
			return err
		}
		if ext := strings.ToLower(filepath.Ext(source)); ext != ".msu" && ext != ".cab" {
			return fmt.Errorf("the input source is %q; give an .msu or .cab update file", source)
		}
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	if state == "" {
		state = "present"
	}
	if state == "present" && source == "" {
		return errors.New("the input source is required when state is present: the .msu or .cab file to install")
	}
	if state == "absent" && id == "" && kb == "" {
		return errors.New("the input hotfixIdentifier or hotfixKb is required when state is absent")
	}
	s, err := open()
	if err != nil {
		return err
	}
	if !s.Elevated() {
		return dism.ErrNotElevated
	}
	h := &hotfix{r: r, s: s, id: id, kb: kb, source: source}
	if state == "present" {
		err = h.present()
	} else {
		err = h.absent()
	}
	if h.reboot {
		task.Warning("A restart is needed to finish the change; this task never restarts the machine")
	}
	task.SetOutput("rebootRequired", strconv.FormatBool(h.reboot))
	return err
}

type hotfix struct {
	r              *task.Run
	s              hotfixSystem
	id, kb, source string
	reboot         bool
}

func (h *hotfix) present() error {
	// Given a name, the installed state is known without opening the file, which may be gone by now.
	if h.id != "" || h.kb != "" {
		found, err := h.find()
		if err != nil {
			return err
		}
		for _, p := range found {
			if p.present() {
				task.Log("Hotfix %s: %s", p.id, p.state)
				h.reboot = p.pending()
				h.outputs([]pkg{p})
				return nil
			}
		}
	}
	if _, err := os.Stat(h.source); err != nil {
		return fmt.Errorf("the input source names %s, which cannot be read: %w", h.source, err)
	}
	inFile, err := h.readFile()
	if err != nil {
		return err
	}
	if len(inFile) == 0 && h.id == "" && h.kb == "" {
		return fmt.Errorf("the input source names %s, which holds no .cab package to read the hotfix from; give hotfixIdentifier or hotfixKb", h.source)
	}
	if err := h.matches(inFile); err != nil {
		return err
	}
	if len(inFile) == 0 {
		inFile = []pkg{{id: h.id, kb: h.kb}}
	}
	h.outputs(inFile)
	todo := false
	for _, p := range inFile {
		if p.state != "" {
			task.Log("Hotfix %s: %s", p.id, p.state)
		}
		h.reboot = h.reboot || p.pending()
		todo = todo || !p.present()
	}
	if !todo {
		return nil
	}
	return h.r.Change("install the update "+h.source, func() error {
		_, restart, err := dism.Run(h.s, "/Add-Package", "/PackagePath:"+h.source, "/NoRestart")
		h.reboot = h.reboot || restart
		return err
	})
}

// matches fails when a hotfixIdentifier or hotfixKb is given and the file does not hold it.
func (h *hotfix) matches(inFile []pkg) error {
	if len(inFile) == 0 {
		return nil
	}
	var ids, kbs []string
	idOK, kbOK := h.id == "", h.kb == ""
	for _, p := range inFile {
		ids, kbs = append(ids, p.id), append(kbs, p.kb)
		idOK = idOK || strings.EqualFold(p.id, h.id)
		kbOK = kbOK || strings.EqualFold(p.kb, h.kb)
	}
	if !idOK {
		return fmt.Errorf("the input hotfixIdentifier is %s, but %s holds %s", h.id, h.source, strings.Join(ids, ", "))
	}
	if !kbOK {
		return fmt.Errorf("the input hotfixKb is %s, but %s holds %s", h.kb, h.source, strings.Join(kbs, ", "))
	}
	return nil
}

func (h *hotfix) absent() error {
	found, err := h.find()
	if err != nil {
		return err
	}
	if len(found) == 0 {
		if h.id == "" {
			task.Log("No installed package names %s. A cumulative update may not carry its KB in its package name: give hotfixIdentifier to be sure", h.kb)
		}
		h.outputs([]pkg{{id: h.id, kb: h.kb}})
		return nil
	}
	h.outputs(found)
	for _, p := range found {
		task.Log("Hotfix %s: %s", p.id, p.state)
		h.reboot = h.reboot || p.pending()
		if !p.installed() {
			continue
		}
		err := h.r.Change("remove the package "+p.id, func() error {
			_, restart, err := dism.Run(h.s, "/Remove-Package", "/PackageName:"+p.id, "/NoRestart")
			h.reboot = h.reboot || restart
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// find returns the machine's packages named by hotfixIdentifier, or else holding hotfixKb.
func (h *hotfix) find() ([]pkg, error) {
	out, _, err := dism.Run(h.s, "/Get-Packages", "/Format:Table")
	if err != nil {
		return nil, fmt.Errorf("read the installed packages: %w", err)
	}
	var all []pkg
	for _, row := range dism.Table(out) {
		if len(row) >= 2 {
			p := pkg{id: row[0], state: row[1]}
			if m := kbInText.FindStringSubmatch(p.id); m != nil {
				p.kb = "KB" + m[1]
			}
			all = append(all, p)
		}
	}
	if len(all) == 0 {
		return nil, errors.New("read the installed packages: dism.exe listed none")
	}
	var found []pkg
	for _, p := range all {
		if h.id != "" && strings.EqualFold(p.id, h.id) || h.id == "" && strings.EqualFold(p.kb, h.kb) {
			found = append(found, p)
		}
	}
	if len(found) > 0 || h.id != "" {
		return found, nil
	}
	// Cumulative and servicing stack updates are named Package_for_RollupFix and the like, without their KB:
	// ask DISM for the KB of each installed one.
	for _, p := range all {
		if p.kb != "" || !p.installed() || !strings.HasPrefix(strings.ToLower(p.id), "package_for_") {
			continue
		}
		info, _, err := dism.Run(h.s, "/Get-PackageInfo", "/PackageName:"+p.id)
		if err != nil {
			return nil, fmt.Errorf("read the package %s: %w", p.id, err)
		}
		if p.kb = kbOf(dism.Fields(info)); strings.EqualFold(p.kb, h.kb) {
			found = append(found, p)
		}
	}
	return found, nil
}

// readFile returns the packages an update file holds, with their state on this machine.
func (h *hotfix) readFile() ([]pkg, error) {
	cabs := []string{h.source}
	if strings.EqualFold(filepath.Ext(h.source), ".msu") {
		var cleanup func()
		var err error
		if cabs, cleanup, err = h.s.Expand(h.source); err != nil {
			return nil, fmt.Errorf("the input source names %s, which cannot be opened: %w", h.source, err)
		}
		defer cleanup()
	}
	var out []pkg
	for _, c := range cabs {
		info, _, err := dism.Run(h.s, "/Get-PackageInfo", "/PackagePath:"+c)
		if err != nil {
			return nil, fmt.Errorf("read the package %s of %s: %w", filepath.Base(c), h.source, err)
		}
		f := dism.Fields(info)
		if f["package identity"] == "" {
			return nil, fmt.Errorf("read the package %s of %s: dism.exe gave no package identity", filepath.Base(c), h.source)
		}
		out = append(out, pkg{id: f["package identity"], state: f["state"], kb: kbOf(f)})
	}
	return out, nil
}

// kbOf is the KB of a package from its info: the kbid of its support link, or a KB in its description or name.
func kbOf(f map[string]string) string {
	for _, m := range [][]string{kbInLink.FindStringSubmatch(f["support information"]), kbInText.FindStringSubmatch(f["description"]),
		kbInText.FindStringSubmatch(f["package identity"])} {
		if m != nil {
			return "KB" + m[1]
		}
	}
	return ""
}

func (h *hotfix) outputs(ps []pkg) {
	var ids, kbs []string
	for _, p := range ps {
		if p.id != "" {
			ids = append(ids, p.id)
		}
		if p.kb == "" {
			p.kb = h.kb
		}
		if p.kb != "" {
			kbs = append(kbs, p.kb)
		}
	}
	first := func(l []string) string {
		if len(l) == 0 {
			return ""
		}
		return l[0]
	}
	task.SetOutput("identifier", first(ids))
	task.SetOutput("identifiers", strings.Join(ids, ","))
	task.SetOutput("kb", first(kbs))
	task.SetOutput("kbs", strings.Join(kbs, ","))
}
