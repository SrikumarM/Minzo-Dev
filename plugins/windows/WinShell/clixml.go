// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/xml"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
)

// clixmlText turns the CLIXML that Windows PowerShell can write on stderr for an encoded command into
// plain text: the text of each stream record, such as errors and warnings, with progress records left
// out. Text that is not CLIXML, or that does not parse, is returned as it is.
func clixmlText(s string) string {
	if !strings.HasPrefix(s, "#< CLIXML") {
		return s
	}
	var b strings.Builder
	// Each write may start its own document with the marker line; the decoder takes one root at a time.
	for _, doc := range strings.Split(s, "#< CLIXML")[1:] {
		if !clixmlRecords(&b, doc) {
			return s
		}
	}
	return strings.TrimRight(unescapeXMLName(b.String()), "\r\n")
}

// clixmlRecords adds the text of the stream records of one CLIXML document to b; false when it does not parse.
func clixmlRecords(b *strings.Builder, doc string) bool {
	d := xml.NewDecoder(strings.NewReader(doc))
	depth, inRecord := 0, false
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return depth == 0
		}
		if err != nil {
			return false
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			// A stream record is an S element with an S attribute, right under Objs.
			if depth == 2 && t.Name.Local == "S" {
				for _, a := range t.Attr {
					inRecord = inRecord || a.Name.Local == "S"
				}
			}
		case xml.EndElement:
			if depth == 2 {
				inRecord = false
			}
			depth--
		case xml.CharData:
			if inRecord {
				b.Write(t)
			}
		}
	}
}

// unescapeXMLName turns each _xHHHH_ back into the UTF-16 unit it stands for, as PowerShell writes
// line breaks and other characters that way in CLIXML strings.
func unescapeXMLName(s string) string {
	var out strings.Builder
	var units []uint16
	flush := func() {
		out.WriteString(string(utf16.Decode(units)))
		units = units[:0]
	}
	for i := 0; i < len(s); {
		if len(s)-i >= 7 && s[i] == '_' && s[i+1] == 'x' && s[i+6] == '_' {
			if v, err := strconv.ParseUint(s[i+2:i+6], 16, 16); err == nil {
				units = append(units, uint16(v))
				i += 7
				continue
			}
		}
		flush()
		out.WriteByte(s[i])
		i++
	}
	flush()
	return out.String()
}
