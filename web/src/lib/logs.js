// SPDX-License-Identifier: Apache-2.0
//
// Log-line logic for the log viewer. A line is only ever rendered as text.

// parseCursor reads an SSE event id "<stepSeq>:<lineNo>", or returns null.
export function parseCursor(id) {
  const m = /^(\d+):(\d+)$/.exec(id);
  return m ? { step: Number(m[1]), line: Number(m[2]) } : null;
}

const KINDS = new Set(['error', 'warning', 'section', 'command', 'debug', 'group', 'endgroup']);

// lineKind picks a line's class from its ##[kind] prefix and drops the prefix; others are plain.
export function lineKind(text) {
  const m = /^##\[([a-z]+)\]/.exec(text);
  return m && KINDS.has(m[1]) ? { kind: m[1], text: text.slice(m[0].length) } : { kind: 'plain', text };
}
