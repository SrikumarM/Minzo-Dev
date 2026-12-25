// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// The audit bits of a subcategory, as AuditQuerySystemPolicy returns them.
const (
	auditSuccess = 0x1
	auditFailure = 0x2
)

// policy reads and writes the system audit policy by subcategory GUID, written {XXXXXXXX-...} in upper case.
// Set is the only call that changes anything.
type policy interface {
	// Subcategories lists the subcategories Windows has in a category.
	Subcategories(category string) ([]string, error)
	// Get returns the audit bits of a subcategory.
	Get(sub string) (uint32, error)
	// Set gives a subcategory exactly the audit bits; 0 stops its auditing.
	Set(sub string, bits uint32) error
	// Name is Windows' own (possibly translated) name of a subcategory, or "" when it has none.
	Name(sub string) string
}

type opener func() (policy, error)

// subcat is one subcategory of the table: its GUID and its English names (the first is the one logged).
type subcat struct {
	guid  string
	names []string
}

// category is one audit category of the table.
type category struct {
	guid  string
	names []string
	subs  []subcat
}

// g is the GUID of subcategory n: they all end the same and differ in the first group.
func g(n string) string { return "{0CCE" + n + "-69AE-11D9-BED3-505054503030}" }

// c is the GUID of category n, as g is for subcategories.
func c(n string) string { return "{6997984" + n + "-797A-11D9-BED3-505054503030}" }

// categories are Windows' audit categories and subcategories by GUID. The GUIDs are the same on every
// Windows language; the names are the English ones, so a pipeline works on a translated Windows too.
var categories = []category{
	{c("8"), []string{"System"}, []subcat{
		{g("9210"), []string{"Security State Change"}}, {g("9211"), []string{"Security System Extension"}},
		{g("9212"), []string{"System Integrity"}}, {g("9213"), []string{"IPsec Driver"}}, {g("9214"), []string{"Other System Events"}}}},
	{c("9"), []string{"Logon/Logoff"}, []subcat{
		{g("9215"), []string{"Logon"}}, {g("9216"), []string{"Logoff"}}, {g("9217"), []string{"Account Lockout"}},
		{g("9218"), []string{"IPsec Main Mode"}}, {g("9219"), []string{"IPsec Quick Mode"}}, {g("921A"), []string{"IPsec Extended Mode"}},
		{g("921B"), []string{"Special Logon"}}, {g("921C"), []string{"Other Logon/Logoff Events"}},
		{g("9243"), []string{"Network Policy Server"}}, {g("9247"), []string{"User / Device Claims"}}, {g("9249"), []string{"Group Membership"}}}},
	{c("A"), []string{"Object Access"}, []subcat{
		{g("921D"), []string{"File System"}}, {g("921E"), []string{"Registry"}}, {g("921F"), []string{"Kernel Object"}},
		{g("9220"), []string{"SAM"}}, {g("9221"), []string{"Certification Services"}}, {g("9222"), []string{"Application Generated"}},
		{g("9223"), []string{"Handle Manipulation"}}, {g("9224"), []string{"File Share"}},
		{g("9225"), []string{"Filtering Platform Packet Drop"}}, {g("9226"), []string{"Filtering Platform Connection"}},
		{g("9227"), []string{"Other Object Access Events"}}, {g("9244"), []string{"Detailed File Share"}},
		{g("9245"), []string{"Removable Storage"}}, {g("9246"), []string{"Central Policy Staging", "Central Access Policy Staging"}}}},
	{c("B"), []string{"Privilege Use"}, []subcat{
		{g("9228"), []string{"Sensitive Privilege Use"}}, {g("9229"), []string{"Non Sensitive Privilege Use"}},
		{g("922A"), []string{"Other Privilege Use Events"}}}},
	{c("C"), []string{"Detailed Tracking"}, []subcat{
		{g("922B"), []string{"Process Creation"}}, {g("922C"), []string{"Process Termination"}}, {g("922D"), []string{"DPAPI Activity"}},
		{g("922E"), []string{"RPC Events"}}, {g("9248"), []string{"Plug and Play Events", "PNP Activity"}},
		{g("924A"), []string{"Token Right Adjusted Events"}}}},
	{c("D"), []string{"Policy Change"}, []subcat{
		{g("922F"), []string{"Audit Policy Change"}}, {g("9230"), []string{"Authentication Policy Change"}},
		{g("9231"), []string{"Authorization Policy Change"}}, {g("9232"), []string{"MPSSVC Rule-Level Policy Change"}},
		{g("9233"), []string{"Filtering Platform Policy Change"}}, {g("9234"), []string{"Other Policy Change Events"}}}},
	{c("E"), []string{"Account Management"}, []subcat{
		{g("9235"), []string{"User Account Management"}}, {g("9236"), []string{"Computer Account Management"}},
		{g("9237"), []string{"Security Group Management"}}, {g("9238"), []string{"Distribution Group Management"}},
		{g("9239"), []string{"Application Group Management"}}, {g("923A"), []string{"Other Account Management Events"}}}},
	{c("F"), []string{"DS Access"}, []subcat{
		{g("923B"), []string{"Directory Service Access"}}, {g("923C"), []string{"Directory Service Changes"}},
		{g("923D"), []string{"Directory Service Replication"}}, {g("923E"), []string{"Detailed Directory Service Replication"}}}},
	{"{69979850-797A-11D9-BED3-505054503030}", []string{"Account Logon"}, []subcat{
		{g("923F"), []string{"Credential Validation"}}, {g("9240"), []string{"Kerberos Service Ticket Operations"}},
		{g("9241"), []string{"Other Account Logon Events"}}, {g("9242"), []string{"Kerberos Authentication Service"}}}},
}

var guidRe = regexp.MustCompile(`^\{?[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\}?$`)

// fold makes names compare without case or spaces, so "User/Device Claims" finds "User / Device Claims".
func fold(s string) string { return strings.ToLower(strings.ReplaceAll(s, " ", "")) }

// lookup turns the value of input into a GUID: a GUID with or without braces, or an English name of the table.
func lookup(input, v string, isCategory bool) (string, error) {
	if guidRe.MatchString(v) {
		if (v[0] == '{') != (v[len(v)-1] == '}') {
			return "", fmt.Errorf("the input %s is %q; write a GUID with both braces or none", input, v)
		}
		return "{" + strings.ToUpper(strings.Trim(v, "{}")) + "}", nil
	}
	want := fold(v)
	for _, cat := range categories {
		if isCategory {
			for _, n := range cat.names {
				if fold(n) == want {
					return cat.guid, nil
				}
			}
			continue
		}
		for _, s := range cat.subs {
			for _, n := range s.names {
				if fold(n) == want {
					return s.guid, nil
				}
			}
		}
	}
	what := "subcategory, such as Logon, Credential Validation or File System,"
	if isCategory {
		what = "category, such as Logon/Logoff, Account Logon or Object Access,"
	}
	return "", fmt.Errorf("the input %s is %q, which is not an audit %s nor a GUID such as {0CCE9215-69AE-11D9-BED3-505054503030}", input, v, what)
}

// nameOf is the English name of a subcategory, else Windows' name, else its GUID.
func nameOf(p policy, sub string) string {
	for _, cat := range categories {
		for _, s := range cat.subs {
			if s.guid == sub {
				return s.names[0]
			}
		}
	}
	if n := p.Name(sub); n != "" {
		return n
	}
	return sub
}

// describe is the audit bits as words.
func describe(bits uint32) string {
	switch bits & (auditSuccess | auditFailure) {
	case auditSuccess:
		return "success"
	case auditFailure:
		return "failure"
	case auditSuccess | auditFailure:
		return "success and failure"
	}
	return "no auditing"
}

// parseAuditType reads auditType into audit bits.
func parseAuditType() (uint32, error) {
	items := task.List("auditType")
	if len(items) == 0 {
		return 0, errors.New("the input auditType is required: success, failure, both, or none")
	}
	var bits uint32
	none := false
	for _, it := range items {
		switch strings.ToLower(it) {
		case "success":
			bits |= auditSuccess
		case "failure":
			bits |= auditFailure
		case "none":
			none = true
		default:
			return 0, fmt.Errorf("the input auditType holds %q, not one of success, failure or none", it)
		}
	}
	if none && bits != 0 {
		return 0, errors.New("the input auditType cannot hold none with success or failure")
	}
	return bits, nil
}

func run(r *task.Run, open opener) error {
	cat, sub := task.Input("category"), task.Input("subcategory")
	for name, v := range map[string]string{"category": cat, "subcategory": sub} {
		if err := check.Line(name, v); err != nil {
			return err
		}
		if len(v) > 256 {
			return fmt.Errorf("the input %s is %d characters long; an audit name is far shorter", name, len(v))
		}
	}
	if (cat == "") == (sub == "") {
		return errors.New("give the input category or the input subcategory, one of them")
	}
	want, err := parseAuditType()
	if err != nil {
		return err
	}
	var guid string
	if cat != "" {
		guid, err = lookup("category", cat, true)
	} else {
		guid, err = lookup("subcategory", sub, false)
	}
	if err != nil {
		return err
	}

	p, err := open()
	if err != nil {
		return err
	}
	subs := []string{guid}
	if cat != "" {
		if subs, err = p.Subcategories(guid); err != nil {
			return fmt.Errorf("the input category %q: %w", cat, err)
		}
		if len(subs) == 0 {
			return fmt.Errorf("the input category %q has no subcategories on this machine", cat)
		}
	}
	after := map[string]string{}
	for _, s := range subs {
		name := nameOf(p, s)
		cur, err := p.Get(s)
		if err != nil {
			return fmt.Errorf("read the audit policy of %s: %w", name, err)
		}
		cur &= auditSuccess | auditFailure
		after[name] = describe(want)
		if cur == want {
			task.Log("The audit policy of %s is already %s", name, describe(want))
			continue
		}
		if err := r.Change(fmt.Sprintf("set the audit policy of %s from %s to %s", name, describe(cur), describe(want)),
			func() error { return p.Set(s, want) }); err != nil {
			after[name] = describe(cur)
			setOutput(after)
			return err
		}
	}
	setOutput(after)
	return nil
}

// setOutput sets currentAuditPolicy: each subcategory's audit policy after the run (in checkOnly, as a real run would leave it).
func setOutput(m map[string]string) {
	b, _ := json.Marshal(m)
	task.SetOutput("currentAuditPolicy", string(b))
}
