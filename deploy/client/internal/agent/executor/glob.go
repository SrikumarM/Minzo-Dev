// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// globFind returns the sorted paths that the pattern lines of text match, for the file tasks
// (R2, KTD2). Lines apply in order: a line adds what it matches, and a line that starts with !
// removes what it matches from the earlier lines. A relative line is matched under root, an
// absolute or UNC one from its own folder. \ is read as /, so Windows-style patterns work on
// every agent, and a Windows agent ignores case. ** takes any number of folders, * and ? stay
// within a name, and [] holds a literal glob character. Folders match only with dirs, and a
// wildcard matches a name that starts with . only with dots. Folder links are matched as
// items and never walked into. Every match is found before the caller writes anything.
func globFind(root, text string, dirs, dots bool) ([]string, error) {
	found := map[string]bool{}
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		neg := strings.HasPrefix(l, "!")
		if l = strings.TrimPrefix(l, "!"); l == "" {
			continue
		}
		pat := filepath.FromSlash(strings.ReplaceAll(l, `\`, "/"))
		if filepath.IsAbs(pat) {
			pat = filepath.Clean(pat)
		} else {
			pat = filepath.Join(root, pat)
		}
		pat = filepath.ToSlash(pat)
		segs := strings.Split(foldCase(pat), "/")
		if neg {
			for p := range found {
				if globSegs(segs, strings.Split(foldCase(filepath.ToSlash(p)), "/"), dots) {
					delete(found, p)
				}
			}
			continue
		}
		base := globBase(pat)
		if base == pat { // a literal path names one item
			p := filepath.FromSlash(pat)
			if fi, err := os.Lstat(p); err == nil && (dirs || !fi.IsDir()) {
				found[p] = true
			}
			continue
		}
		// Without dots, nothing under a folder named .x can match unless a pattern name starts with .
		skipDots := !dots && !slices.ContainsFunc(segs, func(s string) bool { return strings.HasPrefix(s, ".") })
		err := filepath.WalkDir(filepath.FromSlash(base), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if skipDots && d.IsDir() && p != filepath.FromSlash(base) && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			if d.IsDir() && !dirs || p == filepath.FromSlash(base) {
				return nil
			}
			if globSegs(segs, strings.Split(foldCase(filepath.ToSlash(p)), "/"), dots) {
				found[p] = true
			}
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	out := make([]string, 0, len(found))
	for p := range found {
		out = append(out, p)
	}
	slices.Sort(out)
	return out, nil
}

// globBase is the folder to walk for the absolute slash pattern pat: its folders before the
// first glob character, or pat itself when it has none.
func globBase(pat string) string {
	i := strings.IndexAny(pat, "*?[")
	if i < 0 {
		return pat
	}
	base := pat[:strings.LastIndex(pat[:i], "/")+1]
	if t := strings.TrimSuffix(base, "/"); t != "" && !strings.HasSuffix(t, ":") && strings.Trim(t, "/") != "" {
		base = t
	}
	return base
}

// foldCase lower-cases a path on Windows, whose file names ignore case.
func foldCase(p string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}

// globSegs matches the names of a path against pat, both split at /: ** takes any number of
// names, and without dots no wildcard takes a name that starts with . (KTD2).
func globSegs(pat, name []string, dots bool) bool {
	for len(pat) > 0 && pat[0] != "**" {
		if len(name) == 0 {
			return false
		}
		if !dots && strings.HasPrefix(name[0], ".") && !strings.HasPrefix(pat[0], ".") {
			return false
		}
		if ok, _ := path.Match(pat[0], name[0]); !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	if len(pat) == 0 {
		return len(name) == 0
	}
	for i := 0; i <= len(name); i++ {
		if globSegs(pat[1:], name[i:], dots) {
			return true
		}
		if i < len(name) && !dots && strings.HasPrefix(name[i], ".") {
			return false
		}
	}
	return false
}
