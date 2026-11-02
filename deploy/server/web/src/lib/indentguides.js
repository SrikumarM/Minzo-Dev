// SPDX-License-Identifier: Apache-2.0
//
// Indent guides of the code editor: the thin vertical lines at each indent level. guideLevels says
// how many guides each line has, activeGuide which guide and which lines are the block the caret
// sits in. Pure: no DOM, so node --test loads it.

// guideLevels returns, for each of lines, how many indent levels of `unit` columns it starts with.
// A blank line takes the smaller count of the nearest text lines above and below, so a guide runs
// through a gap inside a block and stops at the block's end.
export function guideLevels(lines, unit = 2) {
  const own = lines.map((l) => (l.trim() === '' ? -1 : Math.floor((l.length - l.trimStart().length) / unit)));
  const out = own.slice();
  let prev = 0;
  for (let i = 0; i < out.length; i++) {
    if (own[i] >= 0) {
      prev = own[i];
      continue;
    }
    let j = i + 1;
    while (j < own.length && own[j] < 0) j++;
    out[i] = j < own.length ? Math.min(prev, own[j]) : 0;
  }
  return out;
}

// activeGuide returns {guide, from, to} for the caret on line `line` (0-based): guide is the
// column index of the block's guide and from..to the lines it spans, or null when the caret is at the
// top level of a block with no children. A line that opens a block (the next text line is deeper) owns
// the guide of its children; any other line owns the guide just left of its text.
export function activeGuide(levels, line, lines) {
  let next = line + 1;
  while (next < lines.length && lines[next].trim() === '') next++;
  const opens = lines[line].trim() !== '' && next < lines.length && levels[next] > levels[line];
  const guide = opens ? levels[line] : levels[line] - 1;
  if (guide < 0) return null;
  let from = opens ? line + 1 : line;
  let to = from;
  while (from > 0 && levels[from - 1] > guide) from--;
  while (to < levels.length - 1 && levels[to + 1] > guide) to++;
  return { guide, from, to };
}
