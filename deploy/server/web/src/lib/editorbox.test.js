// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { boxMove, boxRanges } from './editorbox.js';

const lens = [10, 2, 0, 6];

test('boxMove steps the head and stops at the edges', () => {
  const b = { aLine: 0, aCol: 3, hLine: 0, hCol: 3 };
  assert.deepEqual(boxMove(b, 'Down', lens), { aLine: 0, aCol: 3, hLine: 1, hCol: 3 });
  assert.equal(boxMove(b, 'Up', lens).hLine, 0);
  assert.equal(boxMove({ ...b, hLine: 3 }, 'Down', lens).hLine, 3);
  assert.equal(boxMove({ ...b, hCol: 0 }, 'Left', lens).hCol, 0);
  assert.equal(boxMove(b, 'Right', lens).hCol, 4);
  // Right stops at the longest covered line: lines 0 to 1 reach column 10 at most
  assert.equal(boxMove({ ...b, hCol: 10 }, 'Right', lens).hCol, 10);
  assert.equal(boxMove({ aLine: 1, aCol: 0, hLine: 2, hCol: 2 }, 'Right', lens).hCol, 2);
});

test('boxRanges cuts each line to its length and keeps the direction', () => {
  assert.deepEqual(boxRanges({ aLine: 0, aCol: 2, hLine: 3, hCol: 5 }, lens), [
    { line: 0, anchor: 2, head: 5 },
    { line: 1, anchor: 2, head: 2 },
    { line: 2, anchor: 0, head: 0 },
    { line: 3, anchor: 2, head: 5 },
  ]);
  assert.deepEqual(boxRanges({ aLine: 1, aCol: 4, hLine: 0, hCol: 1 }, lens), [
    { line: 0, anchor: 4, head: 1 },
    { line: 1, anchor: 2, head: 1 },
  ]);
});
