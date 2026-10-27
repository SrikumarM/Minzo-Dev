// SPDX-License-Identifier: Apache-2.0

package gitproxy

import (
	"errors"
	"fmt"
	"strconv"
)

// The special packets of git's pkt-line format (gitprotocol-common, gitprotocol-v2).
const (
	flushPkt       = "0000"
	delimPkt       = "0001"
	responseEndPkt = "0002"
)

// maxPkt is the longest pkt-line, its four length characters included.
const maxPkt = 65520

// pkt is one pkt-line: a data line, or a special packet whose four-character code is its data.
type pkt struct {
	data    string
	special bool
}

// readPkts splits b into pkt-lines. Besides data lines it accepts the flush (0000), delim (0001)
// and response-end (0002) packets; any other length below 4 or above maxPkt, or past the end of b,
// is an error.
func readPkts(b []byte) ([]pkt, error) {
	var out []pkt
	for len(b) > 0 {
		if len(b) < 4 {
			return nil, errors.New("truncated pkt-line length")
		}
		n, err := strconv.ParseUint(string(b[:4]), 16, 16)
		switch {
		case err != nil || n == 3 || n > maxPkt:
			return nil, fmt.Errorf("invalid pkt-line length %q", b[:4])
		case n < 3:
			out = append(out, pkt{data: string(b[:4]), special: true})
			n = 4
		case int(n) > len(b):
			return nil, errors.New("truncated pkt-line")
		default:
			out = append(out, pkt{data: string(b[4:n])})
		}
		b = b[n:]
	}
	return out, nil
}

// writePkts encodes ps as pkt-lines. Data lines must be shorter than maxPkt-4.
func writePkts(ps []pkt) []byte {
	var b []byte
	for _, p := range ps {
		if !p.special {
			b = fmt.Appendf(b, "%04x", len(p.data)+4)
		}
		b = append(b, p.data...)
	}
	return b
}
