// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/task"
)

// runner runs a program with args and stdin; tests pass a fake.
type runner func(stdin, name string, args ...string) error

// ready says why a change that runs tools cannot be made: the agent is not root, or a tool is not on PATH.
// main sets the real check; tests keep this one or replace it.
var ready = func(tools ...string) error { return nil }

// change is r.Change for a change that runs tools. ready is checked first, so a run that cannot make the
// change fails without reporting one.
func change(r *task.Run, what string, apply func() error, tools ...string) error {
	if !r.CheckOnly {
		if err := ready(tools...); err != nil {
			return err
		}
	}
	return r.Change(what, apply)
}

var (
	// validName keeps names that the shadow tools accept and that cannot be read as an option.
	validName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}$`)
	// seName is an SELinux user such as staff_u.
	seName    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.]{0,63}$`)
	validMask = regexp.MustCompile(`^[0-7]{3,4}$`)
	homeMode  = regexp.MustCompile(`(?m)^[ \t]*HOME_MODE[ \t]`)
)

// account is a user's line in /etc/passwd.
type account struct {
	uid, gid             int
	comment, home, shell string
}

// groupDB is /etc/group: each group's id and members.
type groupDB struct {
	gid     map[string]int
	members map[string][]string
}

// ageing is a password ageing input, the chage flag that sets it and its field in /etc/shadow.
type ageing struct {
	input, flag string
	field       int
	want        int // -1 clears the field
	set         bool
}

// sshKey is what generateSshKey makes.
type sshKey struct {
	typ, file, comment, passphrase string
	bits                           int
	force                          bool
}

func run(r *task.Run, root string, cmd runner) error {
	name, err := task.Required("name")
	if err != nil {
		return err
	}
	if !validName.MatchString(name) {
		return fmt.Errorf("the user name %q is not valid: use letters, digits, _, . and -, at most 32, not starting with - or .", name)
	}
	hash, passphrase := task.Input("passwordHash"), task.Input("sshKeyPassphrase")
	for _, s := range []string{hash, passphrase} {
		if s != "" {
			fmt.Fprintf(task.Out, "##mz[task.setsecret]%s\n", task.Escape(s))
		}
	}
	state, err := task.Choice("state", "present", "absent")
	if err != nil {
		return err
	}
	updatePassword, err := task.Choice("updatePassword", "always", "onCreate")
	if err != nil {
		return err
	}
	keyType, err := task.Choice("sshKeyType", "rsa", "ecdsa", "ed25519")
	if err != nil {
		return err
	}
	ints := map[string]int{}
	for _, in := range []struct {
		name     string
		min, max int
	}{{"uid", 0, math.MaxInt32}, {"uidMin", 0, math.MaxInt32}, {"uidMax", 0, math.MaxInt32}, {"sshKeyBits", 1, 16384}} {
		v, err := task.Int(in.name, -1)
		if err != nil {
			return err
		}
		if task.Input(in.name) != "" && (v < in.min || v > in.max) {
			return fmt.Errorf("the input %s is %d, not from %d to %d", in.name, v, in.min, in.max)
		}
		ints[in.name] = v
	}
	uid := ints["uid"]
	if ints["uidMin"] >= 0 && ints["uidMax"] >= 0 && ints["uidMin"] > ints["uidMax"] {
		return fmt.Errorf("the input uidMin (%d) is more than uidMax (%d)", ints["uidMin"], ints["uidMax"])
	}
	ages := []ageing{{input: "passwordExpireMin", flag: "-m", field: 3}, {input: "passwordExpireMax", flag: "-M", field: 4},
		{input: "passwordExpireWarn", flag: "-W", field: 5}, {input: "passwordExpireAccountDisable", flag: "-I", field: 6}}
	for i, a := range ages {
		v, err := task.Int(a.input, -1)
		if err != nil {
			return err
		}
		if v < -1 || v > math.MaxInt32 {
			return fmt.Errorf("the input %s is %d, not -1 (none) or a number of days", a.input, v)
		}
		ages[i].want, ages[i].set = v, task.Input(a.input) != ""
	}
	if v := task.Input("expires"); v != "" {
		sec, err := strconv.ParseFloat(v, 64)
		// 253402300799 is the last second of the year 9999.
		if err != nil || math.IsNaN(sec) || sec > 253402300799 {
			return fmt.Errorf("the input expires is %q, not seconds since 1970 or -1", v)
		}
		days := -1 // a negative time removes the expiry date
		if sec >= 0 {
			days = int(sec / 86400)
		}
		ages = append(ages, ageing{input: "expires", flag: "-E", field: 7, want: days, set: true})
	}
	bools := map[string]bool{}
	for _, b := range []struct {
		name string
		def  bool
	}{{"appendGroups", true}, {"createHome", true}, {"system", false}, {"removeHome", false}, {"moveHome", false},
		{"force", false}, {"nonUnique", false}, {"generateSshKey", false}} {
		v, set, err := task.Bool(b.name)
		if err != nil {
			return err
		}
		bools[b.name] = v || !set && b.def
	}
	lock, lockSet, err := task.Bool("passwordLock")
	if err != nil {
		return err
	}
	group, shell, home, comment := task.Input("group"), task.Input("shell"), task.Input("home"), task.Input("comment")
	seuser, skeleton, umask := task.Input("seuser"), task.Input("skeleton"), task.Input("umask")
	key := sshKey{typ: keyType, file: task.Input("sshKeyFile"), comment: task.Input("sshKeyComment"), passphrase: passphrase,
		bits: ints["sshKeyBits"], force: bools["force"]}
	if key.typ == "" {
		key.typ = "rsa"
	}
	groups := task.List("groups")
	for in, v := range map[string]string{"group": group, "shell": shell, "home": home, "comment": comment, "passwordHash": hash} {
		if strings.ContainsAny(v, ":\n\r") {
			return fmt.Errorf("the input %s may not hold a colon or a line break", in)
		}
	}
	for in, v := range map[string]string{"skeleton": skeleton, "sshKeyFile": key.file, "sshKeyComment": key.comment, "sshKeyPassphrase": passphrase} {
		if strings.ContainsAny(v, "\n\r") {
			return fmt.Errorf("the input %s may not hold a line break", in)
		}
	}
	for in, v := range map[string]string{"shell": shell, "home": home, "skeleton": skeleton} {
		if v != "" && (!path.IsAbs(v) || slices.Contains(strings.Split(v, "/"), "..")) {
			return fmt.Errorf("the input %s %q must be an absolute path without .. parts", in, v)
		}
	}
	switch {
	case slices.Contains(strings.Split(key.file, "/"), ".."):
		return fmt.Errorf("the input sshKeyFile %q may not hold .. parts", key.file)
	case key.file != "" && strings.HasSuffix(key.file, "/"):
		return fmt.Errorf("the input sshKeyFile %q names a folder, not a file", key.file)
	case passphrase != "" && len(passphrase) < 5:
		return errors.New("the input sshKeyPassphrase is too short: ssh-keygen needs at least 5 characters")
	case seuser != "" && !seName.MatchString(seuser):
		return fmt.Errorf("the input seuser %q is not an SELinux user name such as staff_u", seuser)
	case umask != "" && !validMask.MatchString(umask):
		return fmt.Errorf("the input umask %q is not 3 or 4 octal digits such as 027", umask)
	case key.bits > 0 && keyType == "ecdsa" && !slices.Contains([]int{256, 384, 521}, key.bits):
		return fmt.Errorf("the input sshKeyBits is %d: an ecdsa key has 256, 384 or 521 bits", key.bits)
	case key.bits > 0 && keyType != "ecdsa" && keyType != "ed25519" && key.bits < 1024:
		return fmt.Errorf("the input sshKeyBits is %d: an rsa key needs at least 1024 bits", key.bits)
	case skeleton != "" && !bools["createHome"]:
		return errors.New("the input skeleton needs createHome true: the skeleton is copied into the new home folder")
	}
	if key.file == "" {
		key.file = ".ssh/id_" + key.typ
	}

	// shortcut: reads the local /etc files only, so LDAP or NIS accounts count as missing; use getent if those are needed.
	cur, found, err := readAccount(root, name)
	if err != nil {
		return err
	}
	if state == "absent" {
		if !found {
			task.Log("User %s does not exist", name)
			return nil
		}
		args := []string{}
		if bools["force"] {
			args = append(args, "-f")
		}
		if bools["removeHome"] {
			args = append(args, "-r")
		}
		return change(r, "remove user "+name, func() error { return cmd("", "userdel", append(args, "--", name)...) }, "userdel")
	}

	db, err := readGroups(root)
	if err != nil {
		return err
	}
	gid := -1
	if group != "" {
		if gid, err = db.resolve(group); err != nil {
			return err
		}
	}
	for _, g := range groups {
		if _, ok := db.gid[g]; !ok {
			return fmt.Errorf("the group %s does not exist", g)
		}
	}

	created := false
	if !found {
		if _, err := os.Stat(filepath.Join(root, "sys/fs/selinux")); seuser != "" && err != nil {
			return errors.New("the input seuser needs SELinux, which is not enabled on this machine")
		}
		args := []string{}
		if uid >= 0 {
			args = append(args, "-u", strconv.Itoa(uid))
			if bools["nonUnique"] {
				args = append(args, "-o")
			}
		}
		if gid >= 0 {
			args = append(args, "-g", strconv.Itoa(gid))
		}
		if len(groups) > 0 {
			args = append(args, "-G", strings.Join(groups, ","))
		}
		for _, o := range [][2]string{{"-s", shell}, {"-d", home}, {"-c", comment}} {
			if o[1] != "" {
				args = append(args, o[0], o[1])
			}
		}
		// Debian's useradd creates no home unless told, so say it either way.
		if bools["createHome"] {
			args = append(args, "-m")
			if skeleton != "" {
				args = append(args, "-k", skeleton)
			}
		} else {
			args = append(args, "-M")
		}
		if bools["system"] {
			args = append(args, "-r")
		}
		if seuser != "" {
			args = append(args, "-Z", seuser)
		}
		if umask != "" {
			args = append(args, "-K", "UMASK="+umask)
			// HOME_MODE in login.defs wins over UMASK for the home folder; older useradd does not know the key, so pass it only when set.
			if defs, _ := os.ReadFile(filepath.Join(root, "etc/login.defs")); homeMode.Match(defs) {
				m, _ := strconv.ParseUint(umask, 8, 32)
				args = append(args, "-K", fmt.Sprintf("HOME_MODE=%04o", 0o777&^m))
			}
		}
		prefix := map[bool]string{true: "SYS_"}[bools["system"]] // useradd -r takes ids from SYS_UID_MIN to SYS_UID_MAX
		for _, k := range []string{"uidMin", "uidMax"} {
			if ints[k] >= 0 {
				args = append(args, "-K", prefix+"UID_"+strings.ToUpper(k[3:])+"="+strconv.Itoa(ints[k]))
			}
		}
		if err := change(r, "create user "+name, func() error { return cmd("", "useradd", append(args, "--", name)...) }, "useradd"); err != nil {
			return err
		}
		if r.CheckOnly {
			if bools["generateSshKey"] {
				task.Log("Would generate an SSH key %s for %s (checkOnly)", key.file, name)
			}
			return nil
		}
		// Read the new account back for its id and home, then bring the rest to the wanted state.
		if cur, found, err = readAccount(root, name); err != nil {
			return err
		} else if !found {
			return fmt.Errorf("useradd ran, but /etc/passwd has no user %s", name)
		}
		created = true
	} else {
		task.Log("User %s exists: uid %d, gid %d, home %s, shell %s", name, cur.uid, cur.gid, cur.home, cur.shell)
		if err := modify(r, cmd, name, &cur, db, uid, gid, shell, home, comment, groups, bools); err != nil {
			return err
		}
	}

	setHash := hash != "" && (created || updatePassword != "onCreate")
	ageSet := slices.ContainsFunc(ages, func(a ageing) bool { return a.set })
	if setHash || ageSet || lockSet {
		if err := shadow(r, root, cmd, name, hash, setHash, ages, lock, lockSet); err != nil {
			return err
		}
	}
	if bools["generateSshKey"] {
		if err := key.make(r, root, cmd, cur); err != nil {
			return err
		}
	}
	task.SetOutput("uid", strconv.Itoa(cur.uid))
	task.SetOutput("home", cur.home)
	return nil
}

// modify changes an existing account where it differs and updates cur to match.
func modify(r *task.Run, cmd runner, name string, cur *account, db *groupDB, uid, gid int, shell, home, comment string, groups []string, bools map[string]bool) error {
	usermod := func(what string, args ...string) error {
		return change(r, "user "+name+": "+what, func() error { return cmd("", "usermod", append(args, "--", name)...) }, "usermod")
	}
	if uid >= 0 && uid != cur.uid {
		args := []string{"-u", strconv.Itoa(uid)}
		if bools["nonUnique"] {
			args = append(args, "-o")
		}
		if err := usermod(fmt.Sprintf("change the id from %d to %d", cur.uid, uid), args...); err != nil {
			return err
		}
		cur.uid = uid
	}
	if gid >= 0 && gid != cur.gid {
		if err := usermod(fmt.Sprintf("change the primary group from %d to %d", cur.gid, gid), "-g", strconv.Itoa(gid)); err != nil {
			return err
		}
		cur.gid = gid
	}
	if home != "" && home != cur.home {
		what, args := "change the home folder", []string{"-d", home}
		if bools["moveHome"] {
			what, args = "move the home folder", []string{"-m", "-d", home}
		}
		if err := usermod(fmt.Sprintf("%s from %q to %q", what, cur.home, home), args...); err != nil {
			return err
		}
		cur.home = home
	}
	for _, c := range []struct{ what, flag, want, have string }{
		{"change the shell", "-s", shell, cur.shell},
		{"change the comment", "-c", comment, cur.comment},
	} {
		if c.want != "" && c.want != c.have {
			if err := usermod(fmt.Sprintf("%s from %q to %q", c.what, c.have, c.want), c.flag, c.want); err != nil {
				return err
			}
		}
	}
	if len(groups) == 0 {
		return nil
	}
	have := db.memberOf(name)
	if bools["appendGroups"] {
		var missing []string
		for _, g := range groups {
			if !slices.Contains(have, g) {
				missing = append(missing, g)
			}
		}
		if len(missing) > 0 {
			return usermod("add the groups "+strings.Join(missing, ", "), "-a", "-G", strings.Join(missing, ","))
		}
	} else if want := slices.Compact(slices.Sorted(slices.Values(groups))); !slices.Equal(want, have) {
		return usermod(fmt.Sprintf("set the groups to %s (were %s)", strings.Join(want, ", "), strings.Join(have, ", ")), "-G", strings.Join(want, ","))
	}
	return nil
}

// shadow sets the password hash, the ageing fields and the lock where /etc/shadow differs.
func shadow(r *task.Run, root string, cmd runner, name, hash string, setHash bool, ages []ageing, lock, lockSet bool) error {
	f, err := readShadow(root, name)
	if err != nil {
		return err
	}
	// A locked account's hash starts with !, so compare without it, as usermod -L and -U only add or drop it.
	if setHash && strings.TrimLeft(f[1], "!") != strings.TrimLeft(hash, "!") {
		if err := change(r, "user "+name+": set the password", func() error { return cmd(name+":"+hash+"\n", "chpasswd", "-e") }, "chpasswd"); err != nil {
			return err
		}
		f[1] = hash
	}
	var args, what []string
	for _, a := range ages {
		have := -1
		if f[a.field] != "" {
			if have, err = strconv.Atoi(f[a.field]); err != nil {
				return fmt.Errorf("/etc/shadow has a bad field %d for %s", a.field+1, name)
			}
		}
		if a.set && a.want != have {
			args = append(args, a.flag, strconv.Itoa(a.want))
			what = append(what, fmt.Sprintf("%s from %d to %d", a.input, have, a.want))
		}
	}
	if len(args) > 0 {
		if err := change(r, "user "+name+": set "+strings.Join(what, ", "), func() error { return cmd("", "chage", append(args, "--", name)...) }, "chage"); err != nil {
			return err
		}
	}
	if !lockSet {
		return nil
	}
	locked := strings.HasPrefix(f[1], "!")
	switch {
	case lock && !locked:
		return change(r, "user "+name+": lock the password", func() error { return cmd("", "usermod", "-L", "--", name) }, "usermod")
	case !lock && locked && strings.TrimLeft(f[1], "!") == "":
		// usermod -U refuses this: unlocking would leave an account with no password.
		task.Warning("user " + name + " has no password, so it stays locked; set passwordHash to unlock it")
	case !lock && locked:
		return change(r, "user "+name+": unlock the password", func() error { return cmd("", "usermod", "-U", "--", name) }, "usermod")
	}
	return nil
}

// make generates the SSH key unless the file exists (force replaces it) and sets the key outputs.
func (k sshKey) make(r *task.Run, root string, cmd runner, cur account) error {
	p := k.file
	if !path.IsAbs(p) {
		p = path.Join(cur.home, p)
	}
	if !path.IsAbs(p) {
		return fmt.Errorf("the key file %s is not an absolute path: the user's home %q is not one", p, cur.home)
	}
	task.SetOutput("sshKeyFile", p)
	// The user owns the home: root never follows a link they placed in it.
	for d := path.Dir(p); strings.HasPrefix(d, cur.home+"/"); d = path.Dir(d) {
		if fi, err := os.Lstat(filepath.Join(root, d)); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is not a folder (a link is not followed)", d)
		}
	}
	_, err := os.Lstat(filepath.Join(root, p))
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if exists && !k.force {
		task.Log("The SSH key %s exists already", p)
		return keyOutputs(root, p)
	}
	owner := strconv.Itoa(cur.uid) + ":" + strconv.Itoa(cur.gid)
	dir := path.Dir(p)
	fi, err := os.Lstat(filepath.Join(root, dir))
	switch {
	case err == nil && !fi.IsDir():
		return fmt.Errorf("%s is not a folder (a link is not followed)", dir)
	case errors.Is(err, fs.ErrNotExist):
		if _, err := os.Stat(filepath.Join(root, path.Dir(dir))); err != nil {
			return fmt.Errorf("the folder %s for the SSH key cannot be made: %s does not exist", dir, path.Dir(dir))
		}
		// ssh-keygen and chown are checked here too, so a missing ssh-keygen fails before the folder is made.
		if err := change(r, "create the folder "+dir, func() error {
			return cmd("", "install", "-d", "-m", "700", "-o", strconv.Itoa(cur.uid), "-g", strconv.Itoa(cur.gid), "--", dir)
		}, "install", "ssh-keygen", "chown"); err != nil {
			return err
		}
	case err != nil:
		return err
	}
	args := []string{"-q", "-t", k.typ}
	if k.bits > 0 && k.typ != "ed25519" {
		args = append(args, "-b", strconv.Itoa(k.bits))
	}
	if k.comment != "" {
		args = append(args, "-C", k.comment)
	}
	args = append(args, "-f", p)
	if k.passphrase == "" {
		args = append(args, "-N", "")
	}
	what := "generate the SSH key " + p
	if exists {
		what = "replace the SSH key " + p
	}
	err = change(r, what, func() error {
		if exists {
			if err := cmd("", "rm", "-f", "--", p, p+".pub"); err != nil {
				return err
			}
		}
		// The passphrase goes in as stdin, never as an argument; command hands it to ssh-keygen privately.
		if err := cmd(k.passphrase, "ssh-keygen", args...); err != nil {
			return err
		}
		return cmd("", "chown", "-h", owner, "--", p, p+".pub")
	}, "rm", "ssh-keygen", "chown")
	if err != nil || r.CheckOnly {
		return err
	}
	return keyOutputs(root, p)
}

// keyOutputs sets sshPublicKey and sshFingerprint from the key's .pub file, when it is a plain file holding a key.
func keyOutputs(root, p string) error {
	host := filepath.Join(root, p+".pub")
	fi, err := os.Lstat(host)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 64<<10 {
		task.Log("No public key file %s.pub to read", p)
		return nil
	}
	data, err := os.ReadFile(host)
	if err != nil {
		return err
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(data)), "\n")
	f := strings.Fields(line)
	if len(f) < 2 {
		return fmt.Errorf("%s.pub does not hold a public key", p)
	}
	blob, err := base64.StdEncoding.DecodeString(f[1])
	if err != nil {
		return fmt.Errorf("%s.pub does not hold a public key", p)
	}
	sum := sha256.Sum256(blob)
	task.SetOutput("sshPublicKey", line)
	task.SetOutput("sshFingerprint", "SHA256:"+base64.RawStdEncoding.EncodeToString(sum[:]))
	return nil
}

// readDB reads root/etc/<file> as lines of colon-separated fields.
func readDB(root, file string) ([][]string, error) {
	data, err := os.ReadFile(filepath.Join(root, "etc", file))
	if err != nil {
		return nil, fmt.Errorf("read /etc/%s: %w", file, err)
	}
	var rows [][]string
	for line := range strings.Lines(string(data)) {
		if line = strings.TrimRight(line, "\r\n"); line != "" {
			rows = append(rows, strings.Split(line, ":"))
		}
	}
	return rows, nil
}

func readAccount(root, name string) (account, bool, error) {
	rows, err := readDB(root, "passwd")
	if err != nil {
		return account{}, false, err
	}
	for _, f := range rows {
		if len(f) < 7 || f[0] != name {
			continue
		}
		uid, err1 := strconv.Atoi(f[2])
		gid, err2 := strconv.Atoi(f[3])
		if err1 != nil || err2 != nil {
			return account{}, false, fmt.Errorf("/etc/passwd has a bad uid or gid for %s", name)
		}
		return account{uid: uid, gid: gid, comment: f[4], home: f[5], shell: f[6]}, true, nil
	}
	return account{}, false, nil
}

func readGroups(root string) (*groupDB, error) {
	rows, err := readDB(root, "group")
	if err != nil {
		return nil, err
	}
	db := &groupDB{gid: map[string]int{}, members: map[string][]string{}}
	for _, f := range rows {
		if len(f) < 4 {
			continue
		}
		gid, err := strconv.Atoi(f[2])
		if err != nil {
			return nil, fmt.Errorf("/etc/group has a bad gid for %s", f[0])
		}
		db.gid[f[0]] = gid
		if f[3] != "" {
			db.members[f[0]] = strings.Split(f[3], ",")
		}
	}
	return db, nil
}

// resolve turns a group name or id into an id that exists.
func (db *groupDB) resolve(group string) (int, error) {
	if gid, ok := db.gid[group]; ok {
		return gid, nil
	}
	if gid, err := strconv.Atoi(group); err == nil {
		for _, g := range db.gid {
			if g == gid {
				return gid, nil
			}
		}
	}
	return 0, fmt.Errorf("the group %s does not exist", group)
}

// memberOf lists the groups that name the user as a member, sorted.
func (db *groupDB) memberOf(user string) []string {
	var out []string
	for g, m := range db.members {
		if slices.Contains(m, user) {
			out = append(out, g)
		}
	}
	slices.Sort(out)
	return out
}

// readShadow returns the user's /etc/shadow fields, always 9 of them; reading /etc/shadow needs root.
func readShadow(root, name string) ([]string, error) {
	rows, err := readDB(root, "shadow")
	if err != nil {
		return nil, fmt.Errorf("%w (comparing passwordHash, passwordLock, expires or passwordExpire* needs root rights)", err)
	}
	for _, f := range rows {
		if len(f) >= 2 && f[0] == name {
			return append(f, make([]string, 9)...)[:9], nil
		}
	}
	return append([]string{name}, make([]string, 8)...), nil
}
