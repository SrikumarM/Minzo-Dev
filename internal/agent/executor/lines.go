// SPDX-License-Identifier: Apache-2.0

package executor

import "bytes"

// lineWriter splits one output pipe into lines for emit. Unlike bufio.Scanner it never stops on
// a long line: a line longer than limit() bytes is emitted cut at limit(), with cut set, and the
// rest of it, up to the next newline, is dropped (KTD6). A trailing "\r" is removed from every
// line.
type lineWriter struct {
	emit  func(line string, cut bool)
	limit func() int
	buf   []byte
	cut   bool // the current line was emitted cut, so its rest is dropped
}

func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		chunk := p
		if i >= 0 {
			chunk = p[:i]
		}
		if !w.cut {
			room := max(w.limit()-len(w.buf), 0)
			if len(chunk) > room {
				w.buf = append(w.buf, chunk[:room]...)
				w.emitLine(true)
				w.cut = true
			} else {
				w.buf = append(w.buf, chunk...)
			}
		}
		if i < 0 {
			break
		}
		if !w.cut {
			w.emitLine(false)
		}
		w.cut = false
		p = p[i+1:]
	}
	return n, nil
}

// flush emits a last line that has no newline; call it once the pipe is closed.
func (w *lineWriter) flush() {
	if len(w.buf) > 0 && !w.cut {
		w.emitLine(false)
	}
	w.cut = false
}

func (w *lineWriter) emitLine(cut bool) {
	w.emit(string(bytes.TrimSuffix(w.buf, []byte("\r"))), cut)
	w.buf = w.buf[:0]
}
