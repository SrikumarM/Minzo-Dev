// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"minzo.dev/minzo/internal/protocol"
)

// xformOpts are what ConfigTransform, and IISSiteDeploy through it, ask of transformFolder.
type xformOpts struct {
	rules     string // xmlTransformationRules; empty runs no XDT transform
	jsonFiles string // jsonTargetFiles patterns
	xmlFiles  string // xmlTargetFiles patterns
	strict    bool   // errorOnInvalidSubstitution
}

// runConfigTransform applies XDT transforms and then variable substitution in each folder or
// zip folderPath matches (R7 to R11, KTD4).
func runConfigTransform(_ context.Context, s *stepRun) (string, error) {
	o := xformOpts{jsonFiles: s.inputs["jsonTargetFiles"], xmlFiles: s.inputs["xmlTargetFiles"],
		strict: boolInput(s, "errorOnInvalidSubstitution", false)}
	if boolInput(s, "enableXmlTransform", true) {
		o.rules = inputOr(s, "xmlTransformationRules", `-transform **\*.Release.config -xml **\*.config`)
	}
	folders, err := globFind(s.workDir, inputOr(s, "folderPath", "$(System.DefaultWorkingDirectory)/**/*.zip"), true, true)
	if err != nil {
		return "", err
	}
	if len(folders) == 0 {
		return "", fmt.Errorf("no folder or zip matches 'folderPath'")
	}
	s.setOutput("changed", "false")
	for _, f := range folders {
		changed, err := transformFolder(s, f, o)
		if err != nil {
			return "", err
		}
		if changed {
			s.setOutput("changed", "true")
		}
	}
	return protocol.Succeeded, nil
}

// transformFolder runs the transforms and substitutions of o in folder, a folder or a zip
// package (R9), and reports whether a file changed. A file is written only when its content
// changes. A zip is extracted to the temp folder, and written back over its path, its entry order
// kept, only when a file in it changed.
func transformFolder(s *stepRun, folder string, o xformOpts) (bool, error) {
	fi, err := os.Stat(folder)
	if err != nil {
		return false, err
	}
	if fi.IsDir() {
		changed, err := transformDir(s, folder, o)
		return len(changed) > 0, err
	}
	f, err := os.Open(folder)
	if err != nil {
		return false, err
	}
	kind, err := sniffArchive(f)
	f.Close()
	if err != nil {
		return false, err
	}
	if kind != "zip" {
		return false, fmt.Errorf("%s is neither a folder nor a zip package", folder)
	}
	tmp, err := os.MkdirTemp(s.temp, "transform-*")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(tmp)
	root, err := os.OpenRoot(tmp)
	if err != nil {
		return false, err
	}
	_, err = extractInto(s.ctx, s, folder, root, true)
	root.Close()
	if err != nil {
		return false, fmt.Errorf("extract %s: %w", folder, err)
	}
	changed, err := transformDir(s, tmp, o)
	if err != nil || len(changed) == 0 {
		return false, err
	}
	s.log("Writing the changed files back to " + folder)
	return true, writeShared(folder, func(w io.Writer) error {
		zr, err := zip.OpenReader(folder)
		if err != nil {
			return err
		}
		defer zr.Close()
		zw := zip.NewWriter(w)
		put := func(h *zip.FileHeader, name string) error {
			fw, err := zw.CreateHeader(h)
			if err != nil {
				return err
			}
			b, err := os.ReadFile(filepath.Join(tmp, filepath.FromSlash(name)))
			if err == nil {
				_, err = fw.Write(b)
			}
			return err
		}
		for _, zf := range zr.File {
			name := strings.ReplaceAll(zf.Name, `\`, "/")
			if !changed[name] {
				if err := zw.Copy(zf); err != nil {
					return err
				}
				continue
			}
			delete(changed, name)
			h := zf.FileHeader
			h.Method = zip.Deflate
			if err := put(&h, name); err != nil {
				return err
			}
		}
		for _, name := range slices.Sorted(maps.Keys(changed)) { // files a -result rule created
			if err := put(&zip.FileHeader{Name: name, Method: zip.Deflate}, name); err != nil {
				return err
			}
		}
		return zw.Close()
	})
}

// transformDir runs the transforms and substitutions of o in dir and returns the files it
// changed, by slash path relative to dir.
func transformDir(s *stepRun, dir string, o xformOpts) (map[string]bool, error) {
	changed := map[string]bool{}
	type before struct {
		data, last []byte
		time       time.Time
	}
	was := map[string]*before{} // the files written, as they were before the first write
	write := func(p string, b []byte) error {
		old, err := os.ReadFile(p)
		if err == nil && bytes.Equal(old, b) {
			return nil
		}
		if was[p] == nil {
			w := &before{data: old}
			if fi, err := os.Stat(p); err == nil {
				w.time = fi.ModTime()
			}
			was[p] = w
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return err
		}
		was[p].last = b
		rel, _ := filepath.Rel(dir, p)
		changed[filepath.ToSlash(rel)] = true
		return nil
	}
	for _, line := range strings.Split(o.rules, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		pairs, err := xdtPairs(dir, line)
		if err != nil {
			return nil, err
		}
		for _, p := range pairs {
			out, err := xdtFile(s, p[0], p[1])
			if err != nil {
				return nil, err
			}
			if err := write(p[2], out); err != nil {
				return nil, err
			}
			s.log("Applied " + p[1] + " to " + p[0])
		}
	}
	vars := substitutionVars(s)
	invalid := func(msg string) error {
		if o.strict {
			return fmt.Errorf("%s, and errorOnInvalidSubstitution is set", msg)
		}
		s.warn(msg)
		return nil
	}
	for _, kind := range []string{"json", "xml"} {
		pats := o.jsonFiles
		if kind == "xml" {
			pats = o.xmlFiles
		}
		files, err := globFind(dir, pats, false, true)
		if err != nil {
			return nil, err
		}
		for _, p := range files {
			data, err := os.ReadFile(p)
			if err != nil {
				return nil, err
			}
			if len(bytes.TrimSpace(bytes.TrimPrefix(data, utf8BOM))) == 0 {
				if err := invalid("the file " + p + " is empty, so nothing was substituted in it"); err != nil {
					return nil, err
				}
				continue
			}
			var out []byte
			var done, bad []string
			if kind == "json" {
				out, done, bad, err = substituteJSON(data, vars)
			} else {
				out, done, err = substituteXMLFile(data, vars, strings.EqualFold(filepath.Base(p), "parameters.xml"))
			}
			if err != nil {
				return nil, fmt.Errorf("the file %s cannot be read as %s: %w", p, strings.ToUpper(kind), err)
			}
			for _, b := range bad {
				if err := invalid("the variable " + b + " names an object or array in " + p + ", which cannot take a value"); err != nil {
					return nil, err
				}
			}
			if len(done) > 0 {
				s.log("Substituted " + strings.Join(done, ", ") + " in " + p)
			}
			if err := write(p, out); err != nil {
				return nil, err
			}
		}
	}
	// A substitution can put back what a transform changed, as on a second run over the same
	// files; such a file gets its modification time back and does not count as changed.
	for p, w := range was {
		if !w.time.IsZero() && bytes.Equal(w.data, w.last) && os.Chtimes(p, time.Time{}, w.time) == nil {
			rel, _ := filepath.Rel(dir, p)
			delete(changed, filepath.ToSlash(rel))
		}
	}
	return changed, nil
}

// xdtPairs reads the rule "-transform <pattern> -xml <pattern> [-result <path>]" and pairs each
// transform file <name>.<x>.<ext> with the file <name>.<ext> in its folder that the -xml pattern
// matches (R11): config, transform and output paths.
func xdtPairs(dir, rule string) ([][3]string, error) {
	words, err := splitArgs(rule)
	if err != nil {
		return nil, err
	}
	opt := map[string]string{}
	for i := 0; i < len(words); i += 2 {
		k := strings.ToLower(words[i])
		if i+1 >= len(words) || k != "-transform" && k != "-xml" && k != "-result" {
			return nil, fmt.Errorf("the transformation rule '%s' is not of the form -transform <pattern> -xml <pattern> [-result <path>]", rule)
		}
		opt[k] = words[i+1]
	}
	if opt["-transform"] == "" || opt["-xml"] == "" {
		return nil, fmt.Errorf("the transformation rule '%s' needs -transform and -xml", rule)
	}
	transforms, err := globFind(dir, opt["-transform"], false, true)
	if err != nil {
		return nil, err
	}
	configs, err := globFind(dir, opt["-xml"], false, true)
	if err != nil {
		return nil, err
	}
	byName := map[string]string{}
	for _, c := range configs {
		byName[foldCase(c)] = c
	}
	var out [][3]string
	for _, t := range transforms {
		base := filepath.Base(t)
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		i := strings.LastIndex(stem, ".")
		if i <= 0 {
			continue
		}
		cfg, ok := byName[foldCase(filepath.Join(filepath.Dir(t), stem[:i]+ext))]
		if !ok {
			continue
		}
		res := cfg
		if r := opt["-result"]; r != "" {
			res = filepath.Join(dir, r)
			if filepath.IsAbs(r) {
				res = r
			}
		}
		out = append(out, [3]string{cfg, t, res})
	}
	return out, nil
}

var utf8BOM = []byte("\ufeff")

// keepForm gives out the byte order mark and the CRLF line ends of the file orig (KTD4).
func keepForm(orig, out []byte) []byte {
	if bytes.Contains(orig, []byte("\r\n")) {
		out = bytes.ReplaceAll(bytes.ReplaceAll(out, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
	}
	if bytes.HasPrefix(orig, utf8BOM) {
		out = append(slices.Clip(utf8BOM), out...)
	}
	return out
}

// xdtFile applies the transform file tfile to the config file cfg and returns the result.
// Operations that found nothing are warnings.
func xdtFile(s *stepRun, cfg, tfile string) ([]byte, error) {
	data, err := os.ReadFile(cfg)
	if err != nil {
		return nil, err
	}
	tdata, err := os.ReadFile(tfile)
	if err != nil {
		return nil, err
	}
	doc, err := parseXML(bytes.TrimPrefix(data, utf8BOM))
	if err != nil {
		return nil, fmt.Errorf("the file %s cannot be read as XML: %w", cfg, err)
	}
	xf, err := parseXML(bytes.TrimPrefix(tdata, utf8BOM))
	if err != nil {
		return nil, fmt.Errorf("the transform %s cannot be read as XML: %w", tfile, err)
	}
	warnings, err := applyXDT(doc, xf)
	if err != nil {
		return nil, fmt.Errorf("apply %s to %s: %w", tfile, cfg, err)
	}
	for _, w := range warnings {
		s.warn(w + " in " + tfile)
	}
	return keepForm(data, doc.bytes()), nil
}

// substituteXMLFile is substituteXML on the bytes of a file.
func substituteXMLFile(data []byte, vars map[string]string, parameters bool) ([]byte, []string, error) {
	doc, err := parseXML(bytes.TrimPrefix(data, utf8BOM))
	if err != nil {
		return nil, nil, err
	}
	done := substituteXML(doc, vars, parameters)
	if len(done) == 0 {
		return data, nil, nil
	}
	return keepForm(data, doc.bytes()), done, nil
}

// substitutionVars are the job's variables by lower-cased name, without the predefined ones
// (R8): secrets are in, and their values never reach the log.
func substitutionVars(s *stepRun) map[string]string {
	out := map[string]string{}
	for k, v := range s.j.vars {
		if !strings.HasPrefix(k, "task.") && !slices.ContainsFunc(predefinedPrefixes, func(p string) bool { return strings.HasPrefix(k, p) }) {
			out[k] = v.value
		}
	}
	return out
}

// substituteJSON replaces the value of each key whose dotted path (array items by index) names
// a variable (R7). Each value is replaced at its byte span, found from the decoder's offsets,
// so key order, white space and every other byte stay as they were (KTD4). It returns the
// file, the variables it substituted, and those that name an object or an array.
func substituteJSON(data []byte, vars map[string]string) (out []byte, done, bad []string, err error) {
	body := bytes.TrimPrefix(data, utf8BOM)
	off := len(data) - len(body)
	type frame struct {
		arr, wantKey bool
		key, path    string
		idx          int
	}
	var stack []*frame
	child := func() string {
		if len(stack) == 0 {
			return ""
		}
		f := stack[len(stack)-1]
		k := f.key
		if f.arr {
			k = fmt.Sprint(f.idx)
		}
		if f.path == "" {
			return k
		}
		return f.path + "." + k
	}
	next := func() {
		if len(stack) > 0 {
			if f := stack[len(stack)-1]; f.arr {
				f.idx++
			} else {
				f.wantKey = true
			}
		}
	}
	out = slices.Clone(data)
	shift := 0
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	for {
		prev := d.InputOffset()
		tok, err := d.Token()
		if err == io.EOF {
			return out, done, bad, nil
		}
		if err != nil {
			return nil, nil, nil, err
		}
		end := int(d.InputOffset())
		if delim, ok := tok.(json.Delim); ok && (delim == '}' || delim == ']') {
			stack = stack[:len(stack)-1]
			next()
			continue
		}
		if n := len(stack); n > 0 && stack[n-1].wantKey {
			stack[n-1].key, stack[n-1].wantKey = tok.(string), false
			continue
		}
		path := child()
		v, named := vars[strings.ToLower(path)]
		named = named && path != ""
		if delim, ok := tok.(json.Delim); ok {
			if named {
				bad = append(bad, path)
			}
			stack = append(stack, &frame{arr: delim == '[', wantKey: delim == '{', path: path})
			continue
		}
		next()
		if !named {
			continue
		}
		start := int(prev)
		for start < end && strings.IndexByte(" \t\r\n,:", body[start]) >= 0 {
			start++
		}
		text := jsonValue(tok, v)
		out = slices.Concat(out[:off+start+shift], text, out[off+end+shift:])
		shift += len(text) - (end - start)
		done = append(done, path)
	}
}

// jsonValue is the JSON text of the value v for a key that held tok: a string stays a string,
// and a number, true, false or null takes v as written when v is one too.
func jsonValue(tok json.Token, v string) []byte {
	if _, isString := tok.(string); !isString {
		if v == "true" || v == "false" || v == "null" {
			return []byte(v)
		}
		var n json.Number
		if json.Unmarshal([]byte(v), &n) == nil && v != "" && v[0] != '"' {
			return []byte(v)
		}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}
