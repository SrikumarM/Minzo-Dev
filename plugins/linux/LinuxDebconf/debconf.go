// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textdiff"
)

// result is what a program wrote and its exit code.
type result struct {
	out, errOut string
	code        int
}

// runner runs a program with stdin; the error is only for a program that could not start. Tests pass a fake.
type runner func(stdin, name string, args ...string) (result, error)

// system is the machine the task acts on.
type system struct {
	isRoot bool
	has    func(name string) bool // whether a program is on PATH
	run    runner
}

var (
	// validName is a Debian package name, which cannot be read as an option.
	validName = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{0,127}$`)
	// validQuestion is a debconf question name: no blanks (debconf-set-selections splits on them) and no colon
	// (debconf-show ends the name with one).
	validQuestion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./+-]{0,254}$`)
	vtypes        = []string{"boolean", "error", "multiselect", "note", "password", "seen", "select", "string", "text", "title"}
)

// answer is one question as debconf-show lists it.
type answer struct {
	value string
	seen  bool
}

const (
	errRoot     = "setting a debconf answer needs root: run the agent as root"
	hiddenOld   = "(password, not shown)"
	hiddenNew   = "(new password, not shown)"
	notInPATH   = "%s is not on PATH: LinuxDebconf needs the debconf package, found on Debian and Ubuntu"
	maxValueLen = 64 << 10
)

func run(r *task.Run, s *system) error {
	// The password is masked before anything else, so no later message can show it. It is read as given,
	// spaces included, since debconf keeps them.
	secret := ""
	if strings.EqualFold(task.Input("vtype"), "password") {
		secret = os.Getenv("INPUT_" + task.EnvName("value"))
		if strings.TrimSpace(secret) != "" {
			fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(secret))
		}
	}

	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if !validName.MatchString(name) {
		return fmt.Errorf("the input name %q is not a package name: use a-z, 0-9 and + . -, starting with a letter or digit, at most 128", name)
	}
	question := task.Input("question")
	if question != "" && !validQuestion.MatchString(question) {
		return fmt.Errorf("the input question %q is not valid: use letters, digits and _ . / + -, starting with a letter or digit, no blanks", question)
	}
	vtype, err := task.Choice("vtype", vtypes...)
	if err != nil {
		return err
	}
	value := task.Input("value")
	if vtype == "password" {
		value = secret
	}
	unseen, _, err := task.Bool("unseen")
	if err != nil {
		return err
	}
	diff, _, err := task.Bool("diff")
	if err != nil {
		return err
	}
	// The messages below never quote the value: it may be a password.
	switch {
	case question == "" && vtype != "":
		return errors.New("the input vtype needs the input question")
	case question == "" && value != "":
		return errors.New("the input value needs the inputs question and vtype")
	case vtype == "" && value != "":
		return errors.New("the input value needs the input vtype")
	case vtype == "" && unseen:
		return errors.New("the input unseen is used only when an answer is set: give question, vtype and value too")
	}
	if vtype != "" {
		if value, err = checkValue(vtype, value); err != nil {
			return err
		}
	}

	need := []string{"debconf-show"}
	if vtype != "" {
		need = append(need, "debconf-set-selections")
	}
	if vtype == "password" {
		need = append(need, "debconf-communicate")
	}
	for _, p := range need {
		if !s.has(p) {
			return fmt.Errorf(notInPATH, p)
		}
	}

	cur, err := s.show(name)
	if err != nil {
		return err
	}
	task.Log("Package %s has %d debconf answers", name, len(cur))
	if vtype != "" {
		if err := set(r, s, name, question, vtype, value, unseen, diff, cur, secret); err != nil {
			return err
		}
		if r.Changed && !r.CheckOnly {
			if cur, err = s.show(name); err != nil {
				return err
			}
		}
	} else if question != "" {
		if a, ok := cur[question]; ok {
			task.Log("%s: %s", question, a.value)
		} else {
			task.Log("%s has no answer for %s", name, question)
		}
	}

	values := map[string]string{}
	for q, a := range cur {
		values[q] = a.value // debconf-show never shows a password: it prints (password omitted)
	}
	scalars := map[string]string{}
	if question != "" {
		scalars["value"] = values[question]
	}
	return infoout.Write("debconf-"+name, values, scalars)
}

// checkValue checks value for vtype and returns it as debconf stores it.
func checkValue(vtype, value string) (string, error) {
	if len(value) > maxValueLen {
		return "", fmt.Errorf("the input value is longer than %d bytes", maxValueLen)
	}
	for _, c := range value {
		if c < 0x20 && c != '\t' || c == 0x7f {
			// debconf-set-selections reads one answer per line, so a line break would add another answer.
			return "", errors.New("the input value holds a line break or another control character: give the answer on one line")
		}
	}
	switch vtype {
	case "boolean", "seen":
		v := strings.ToLower(value)
		if v != "true" && v != "false" {
			return "", fmt.Errorf("the input value must be true or false with vtype %s", vtype)
		}
		return v, nil
	case "password":
		if strings.TrimSpace(value) == "" {
			return "", errors.New("the input value is required with vtype password: pass the password from a secret variable")
		}
	case "multiselect":
		return strings.Join(choices(value), ", "), nil
	}
	return value, nil
}

// choices splits a multiselect answer into its trimmed, non-empty choices.
func choices(v string) []string {
	var out []string
	for c := range strings.SplitSeq(v, ",") {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	return out
}

// set compares the wanted answer with the current one and sets it when it differs.
func set(r *task.Run, s *system, name, question, vtype, value string, unseen, diff bool, cur map[string]answer, secret string) error {
	have, exists := cur[question]
	var differs bool
	var before, after, what string
	switch vtype {
	case "seen":
		if !exists {
			return fmt.Errorf("%s has no question %s, so its seen flag cannot be set: set an answer first", name, question)
		}
		differs = strconv.FormatBool(have.seen) != value
		before, after = question+" seen: "+strconv.FormatBool(have.seen)+"\n", question+" seen: "+value+"\n"
		what = fmt.Sprintf("set the seen flag of %s (%s) to %s", question, name, value)
	case "password":
		if !s.isRoot {
			task.Warning("Only an agent running as root can read the current password of " + question + ", so it counts as a change")
			differs = true
		} else {
			pw, ok, err := s.password(question)
			if err != nil {
				return err
			}
			differs = !ok || pw != value
			if ok {
				before = question + ": " + hiddenOld + "\n"
			}
		}
		after = question + ": " + hiddenNew + "\n"
		what = fmt.Sprintf("set the password %s (%s)", question, name)
	default:
		if vtype == "multiselect" {
			differs = !exists || !slices.Equal(slices.Sorted(slices.Values(choices(have.value))), slices.Sorted(slices.Values(choices(value))))
		} else {
			differs = !exists || have.value != value
		}
		if exists {
			before = question + ": " + have.value + "\n"
		}
		after = question + ": " + value + "\n"
		what = fmt.Sprintf("set %s (%s) to %q as %s", question, name, value, vtype)
	}
	if !differs {
		switch vtype {
		case "password":
			task.Log("The password %s is already set", question)
		case "seen":
			task.Log("The seen flag of %s is already %s", question, value)
		default:
			task.Log("%s is already %s", question, have.value)
		}
		return nil
	}
	if diff {
		textdiff.Log("debconf "+name, []byte(before), []byte(after))
	}
	if unseen {
		what += ", leaving it unseen"
	}
	// Checked before r.Change, so a run without root does not report a change it never made.
	if !r.CheckOnly && !s.isRoot {
		return errors.New(errRoot)
	}
	return r.Change(what, func() error {
		var args []string
		if unseen {
			args = append(args, "-u")
		}
		res, err := s.run(name+" "+question+" "+vtype+" "+value+"\n", "debconf-set-selections", args...)
		if err != nil {
			return err
		}
		msg := strings.TrimSpace(res.errOut)
		if secret != "" {
			msg = strings.ReplaceAll(msg, secret, "***")
		}
		if res.code != 0 {
			return fmt.Errorf("debconf-set-selections exited with code %d: %s", res.code, msg)
		}
		for l := range strings.Lines(msg) {
			task.Log("%s", strings.TrimRight(l, "\r\n"))
		}
		return nil
	})
}

// show reads the package's answers with debconf-show: one "* question: value" line per question, * when it
// was seen. A package without questions lists nothing; that is not an error.
func (s *system) show(name string) (map[string]answer, error) {
	res, err := s.run("", "debconf-show", "--", name)
	if err != nil {
		return nil, err
	}
	if res.code != 0 {
		return nil, fmt.Errorf("debconf-show %s exited with code %d: %s", name, res.code, strings.TrimSpace(res.errOut))
	}
	return parseShow(res.out), nil
}

func parseShow(out string) map[string]answer {
	m := map[string]answer{}
	for line := range strings.Lines(out) {
		line = strings.TrimSuffix(line, "\n")
		if len(line) < 3 || line[0] != '*' && line[0] != ' ' || line[1] != ' ' {
			continue
		}
		q, v, ok := strings.Cut(line[2:], ":")
		if !ok || !validQuestion.MatchString(q) {
			continue
		}
		m[q] = answer{value: strings.TrimPrefix(v, " "), seen: line[0] == '*'}
	}
	return m
}

// password reads a password answer through debconf-communicate, which answers "0 <value>", or code 10 when the
// question does not exist. Its output stays in memory: it is never logged or put in an error.
func (s *system) password(question string) (string, bool, error) {
	res, err := s.run("GET "+question+"\n", "debconf-communicate")
	if err != nil {
		return "", false, err
	}
	switch res.code {
	case 0:
		line := strings.TrimSuffix(res.out, "\n")
		if v, ok := strings.CutPrefix(line, "0 "); ok {
			return v, true, nil
		}
		if line == "0" {
			return "", true, nil
		}
		return "", false, fmt.Errorf("debconf-communicate gave an answer for %s that is not understood", question)
	case 10:
		return "", false, nil
	}
	return "", false, fmt.Errorf("debconf-communicate could not read %s: it exited with code %d: %s", question, res.code, lastLine(res.errOut))
}

// lastLine is the last line of a program's messages, which says why it failed.
func lastLine(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(l[len(l)-1])
}
