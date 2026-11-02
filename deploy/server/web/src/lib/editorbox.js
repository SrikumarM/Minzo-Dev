// SPDX-License-Identifier: Apache-2.0
//
// The rectangle of a keyboard column selection (Alt+Shift+Arrow, Ctrl+Shift+Alt+Arrow), as numbers.
// A box is {aLine, aCol, hLine, hCol}: the anchor and the head, lines and columns counted from 0.
// The head's column may lie past a short line's end, so Up and Down keep the column they started
// from. Pure: no DOM, so node --test loads it.

// boxMove moves the head of box one step ('Left', 'Right', 'Up' or 'Down'); lens holds the length of
// every line. Right stops at the longest line the box covers, Up and Down at the first and last line.
export function boxMove(box, dir, lens) {
  const b = { ...box };
  if (dir === 'Up') b.hLine = Math.max(0, b.hLine - 1);
  else if (dir === 'Down') b.hLine = Math.min(lens.length - 1, b.hLine + 1);
  else if (dir === 'Left') b.hCol = Math.max(0, b.hCol - 1);
  else {
    const longest = Math.max(...lens.slice(Math.min(b.aLine, b.hLine), Math.max(b.aLine, b.hLine) + 1));
    b.hCol = Math.max(b.hCol, Math.min(longest, b.hCol + 1));
  }
  return b;
}

// boxRanges lists the selected span of each line of box, top to bottom, as {line, anchor, head}
// columns cut to the line's length. A box dragged leftwards keeps its direction (head left of anchor).
export function boxRanges(box, lens) {
  const lo = Math.min(box.aCol, box.hCol);
  const hi = Math.max(box.aCol, box.hCol);
  const back = box.hCol < box.aCol;
  const out = [];
  for (let line = Math.min(box.aLine, box.hLine); line <= Math.max(box.aLine, box.hLine); line++) {
    const from = Math.min(lo, lens[line]);
    const to = Math.min(hi, lens[line]);
    out.push({ line, anchor: back ? to : from, head: back ? from : to });
  }
  return out;
}
