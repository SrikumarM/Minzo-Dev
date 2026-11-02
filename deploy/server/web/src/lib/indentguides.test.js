// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { activeGuide, guideLevels } from './indentguides.js';

const lines = ['stages:', '  - stage: a', '    jobs:', '      - job: j', '', '      - job: k', '  - stage: b', 'end: 1'];

test('guideLevels counts indent units and lets a blank line take the smaller neighbour', () => {
  assert.deepEqual(guideLevels(lines), [0, 1, 2, 3, 3, 3, 1, 0]);
  assert.deepEqual(guideLevels(['a:', '  b: 1', '', 'c: 2', '    d', '', '']), [0, 1, 0, 0, 2, 0, 0]);
  assert.deepEqual(guideLevels(['    x', '      y'], 4), [1, 1]);
});

test('activeGuide is the block the caret is in', () => {
  const lv = guideLevels(lines);
  // on the block's opening line it is the children's guide
  assert.deepEqual(activeGuide(lv, 0, lines), { guide: 0, from: 1, to: 6 });
  // inside, the guide left of the text, over the lines that are deeper than it
  assert.deepEqual(activeGuide(lv, 3, lines), { guide: 2, from: 3, to: 5 });
  assert.deepEqual(activeGuide(lv, 1, lines), { guide: 1, from: 2, to: 5 });
  assert.deepEqual(activeGuide(lv, 6, lines), { guide: 0, from: 1, to: 6 });
  // a top-level line with no children has none
  assert.equal(activeGuide(lv, 7, lines), null);
});
