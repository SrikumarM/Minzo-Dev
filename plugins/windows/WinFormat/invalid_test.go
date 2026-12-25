// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every case fails on its inputs before the volumes are read. Volume E is RAW, so a case
// that got through would format it.
func TestInvalidInputs(t *testing.T) {
	e := func(k, v string) map[string]string {
		return map[string]string{"driveLetter": "E", "fileSystem": "ntfs", k: v}
	}
	cases := []checktest.Case{
		{"nothing given", map[string]string{}, "give exactly one of the inputs driveLetter, path and label"},
		{"file system only", map[string]string{"fileSystem": "ntfs"}, "give exactly one"},
		{"spaces only", map[string]string{"driveLetter": "  ", "label": "\t", "fileSystem": "ntfs"}, "give exactly one"},
		{"newline only", map[string]string{"driveLetter": "\n", "fileSystem": "ntfs"}, "give exactly one"},
		{"letter and path", map[string]string{"driveLetter": "E", "path": guid('e'), "fileSystem": "ntfs"}, "give exactly one"},
		{"letter and label", map[string]string{"driveLetter": "E", "label": "x", "fileSystem": "ntfs"}, "give exactly one"},
		{"no file system", map[string]string{"driveLetter": "E"}, "the input fileSystem is required"},
		{"file system spaces", map[string]string{"driveLetter": "E", "fileSystem": "  "}, "the input fileSystem is required"},
		{"file system unknown", e("fileSystem", "ext4"), "the input fileSystem"},
		{"file system raw", e("fileSystem", "raw"), "the input fileSystem"},
		{"letter two", e("driveLetter", "EF"), "the input driveLetter"},
		{"letter digit", e("driveLetter", "1"), "the input driveLetter"},
		{"letter path", e("driveLetter", `E:\`), "the input driveLetter"},
		{"letter relative", e("driveLetter", `..\E`), "the input driveLetter"},
		{"letter UNC", e("driveLetter", `\\server\share`), "the input driveLetter"},
		{"letter non-ASCII", e("driveLetter", "É"), "the input driveLetter"},
		{"path drive root", map[string]string{"path": `E:\`, "fileSystem": "ntfs"}, "the input path"},
		{"path relative", map[string]string{"path": `Volume{00000000-0000-0000-0000-000000000000}\`, "fileSystem": "ntfs"}, "the input path"},
		{"path dot device", map[string]string{"path": `\\.\Volume{00000000-0000-0000-0000-000000000000}\`, "fileSystem": "ntfs"}, "the input path"},
		{"path short GUID", map[string]string{"path": `\\?\Volume{0000-0000}\`, "fileSystem": "ntfs"}, "the input path"},
		{"path with a folder", map[string]string{"path": `\\?\Volume{00000000-0000-0000-0000-000000000000}\x`, "fileSystem": "ntfs"}, "the input path"},
		{"path dotdot", map[string]string{"path": `\\?\Volume{00000000-0000-0000-0000-000000000000}\..\`, "fileSystem": "ntfs"}, "the input path"},
		{"path wildcard", map[string]string{"path": `\\?\Volume{*}\`, "fileSystem": "ntfs"}, "the input path"},
		{"path disk", map[string]string{"path": `\\?\scsi#disk&ven_a#1`, "fileSystem": "ntfs"}, "the input path"},
		{"path newline", map[string]string{"path": "\\\\?\\Volume{00000000-0000-0000-0000-000000000000}\\\nx", "fileSystem": "ntfs"}, "the input path"},
		{"label newline", map[string]string{"label": "a\nb", "fileSystem": "ntfs"}, "the input label"},
		{"label dash", map[string]string{"label": "-x", "fileSystem": "ntfs"}, "the input label"},
		{"label too long", map[string]string{"label": strings.Repeat("a", 33), "fileSystem": "ntfs"}, "the input label"},
		{"new label too long", e("newLabel", strings.Repeat("a", 33)), "the input newLabel"},
		{"new label too long for fat32", map[string]string{"driveLetter": "E", "fileSystem": "fat32", "newLabel": "TWELVE_CHARS"}, "the input newLabel"},
		{"new label too long for exfat", map[string]string{"driveLetter": "E", "fileSystem": "exfat", "newLabel": strings.Repeat("a", 16)}, "the input newLabel"},
		{"new label dot on fat", map[string]string{"driveLetter": "E", "fileSystem": "fat", "newLabel": "a.b"}, "the input newLabel"},
		{"new label newline", e("newLabel", "a\nb"), "the input newLabel"},
		{"new label tab", e("newLabel", "a\tb"), "the input newLabel"},
		{"new label backslash", e("newLabel", `a\b`), "the input newLabel"},
		{"unit abc", e("allocationUnitSize", "abc"), "the input allocationUnitSize"},
		{"unit -1", e("allocationUnitSize", "-1"), "the input allocationUnitSize"},
		{"unit 0", e("allocationUnitSize", "0"), "the input allocationUnitSize"},
		{"unit 256", e("allocationUnitSize", "256"), "the input allocationUnitSize"},
		{"unit not a power of two", e("allocationUnitSize", "3000"), "the input allocationUnitSize"},
		{"unit 64 MiB", e("allocationUnitSize", "67108864"), "the input allocationUnitSize"},
		{"unit huge", e("allocationUnitSize", "99999999999999999999"), "the input allocationUnitSize"},
		{"unit with a unit", e("allocationUnitSize", "4K"), "the input allocationUnitSize"},
		{"largeFrs yes", e("largeFrs", "yes"), "the input largeFrs"},
		{"compress 1", e("compress", "1"), "the input compress"},
		{"integrityStreams on", map[string]string{"driveLetter": "E", "fileSystem": "refs", "integrityStreams": "on"}, "the input integrityStreams"},
		{"full no", e("full", "no"), "the input full"},
		{"force y", e("force", "y"), "the input force"},
		{"largeFrs on refs", map[string]string{"driveLetter": "E", "fileSystem": "refs", "largeFrs": "true"}, "the input largeFrs is true, but large file records are for NTFS"},
		{"compress on fat32", map[string]string{"driveLetter": "E", "fileSystem": "fat32", "compress": "true"}, "the input compress is true"},
		{"integrityStreams on ntfs", map[string]string{"driveLetter": "E", "fileSystem": "ntfs", "integrityStreams": "false"}, "the input integrityStreams is for ReFS"},
	}
	for _, p := range append(checktest.Injections, "x;echo INJECTED", "$(echo INJECTED)", "`", `'`, `"`, "|", "&", "-E", "--") {
		cases = append(cases,
			checktest.Case{Name: "driveLetter " + p, Inputs: e("driveLetter", p), Want: "the input driveLetter"},
			checktest.Case{Name: "path " + p, Inputs: map[string]string{"path": p, "fileSystem": "ntfs"}, Want: "the input path"},
			checktest.Case{Name: "path suffix " + p, Inputs: map[string]string{"path": guid('e') + p, "fileSystem": "ntfs"}, Want: "the input path"},
			checktest.Case{Name: "fileSystem " + p, Inputs: e("fileSystem", p), Want: "the input fileSystem"},
			checktest.Case{Name: "allocationUnitSize " + p, Inputs: e("allocationUnitSize", p), Want: "the input allocationUnitSize"},
			checktest.Case{Name: "force " + p, Inputs: e("force", p), Want: "the input force"},
			checktest.Case{Name: "newLabel on fat " + p, Inputs: map[string]string{"driveLetter": "E", "fileSystem": "fat", "newLabel": "a" + p}, Want: "the input newLabel"},
		)
	}
	// A label is data for Format-Volume, never a command line: on NTFS most of these marks are fine in one,
	// and on FAT only the reserved characters are refused; the cases left are those a label cannot hold.
	kept := cases[:0]
	for _, c := range cases {
		if strings.HasPrefix(c.Name, "newLabel on fat ") && !strings.ContainsAny(c.Inputs["newLabel"], `*?/\|:<>".,;+=[]`) {
			continue
		}
		kept = append(kept, c)
	}
	checktest.Run(t, kept, func(r *task.Run) ([]string, error) {
		f := machine()
		err := run(r, f)
		if err != nil && f.reads > 0 {
			f.calls = append(f.calls, "read before the input checks failed")
		}
		return f.calls, err
	})
}

// FuzzInputs: any inputs either succeed or fail; after a failure no changing call was made; protected
// volumes and volumes with a file system are never formatted without force.
func FuzzInputs(f *testing.F) {
	f.Add("E", "", "", "ntfs", "Logs", "", "", "", "", "", "", false)
	f.Add("", guid('b'), "", "refs", "", "65536", "", "", "true", "true", "", false)
	f.Add("", "", "Data", "ntfs", "Backup", "", "", "", "", "", "", false)
	f.Add("F", "", "", "refs", "", "", "", "", "", "", "true", false)
	f.Add("C", "", "", "refs", "", "", "", "", "", "", "true", false)
	f.Add("", "", "agent", "fat32", "", "", "", "", "", "", "true", true)
	f.Add("", "", "", "", "", "", "", "", "", "", "", false)
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "-x", "ext4", "a\nb", "3000", "yes", "1", "on", "no", "y", false)
	f.Add("E", "", "", "fat", "a.b", "256", "true", "true", "false", "", "", false)
	f.Fuzz(func(t *testing.T, letter, path, label, fs, newLabel, unit, frs, compress, integrity, full, force string, checkOnly bool) {
		in := map[string]string{"driveLetter": letter, "path": path, "label": label, "fileSystem": fs, "newLabel": newLabel, "allocationUnitSize": unit,
			"largeFrs": frs, "compress": compress, "integrityStreams": integrity, "full": full, "force": force}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL")
			}
		}
		task.Out = io.Discard
		setInputs(t, in)
		fk := machine()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk)
		if err != nil && len(fk.calls) > 0 {
			t.Fatalf("error %v after changing calls %q", err, fk.calls)
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		forced := strings.EqualFold(strings.TrimSpace(force), "true")
		for i, v := range fk.vols {
			o := machine().vols[i]
			if i < 3 && v != o {
				t.Fatalf("a protected volume changed: %+v", v)
			}
			if o.FileSystem != "" && o.FileSystem != "RAW" && v.FileSystem != o.FileSystem && !forced {
				t.Fatalf("volume %s formatted without force", name(o))
			}
		}
	})
}
