// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { EditorState } from '@codemirror/state';
import { duplicate, insertLine, newline, tab } from './editorcommands.js';

// run applies cmd to text, where | marks the cursor or [ and ] a selection, and returns the text marked the same way.
function run(cmd, text, readOnly = false) {
  const anchor = text.search(/[|[]/);
  const head = text.includes('|') ? anchor : text.indexOf(']') - 1;
  let state = EditorState.create({ doc: text.replace(/[|[\]]/g, ''), selection: { anchor, head }, extensions: [EditorState.tabSize.of(2), EditorState.readOnly.of(readOnly)] });
  const handled = cmd({ state, dispatch: (tr) => (state = tr.state) });
  const { from, to } = state.selection.main;
  const doc = state.doc.toString();
  return [handled, from === to ? `${doc.slice(0, from)}|${doc.slice(from)}` : `${doc.slice(0, from)}[${doc.slice(from, to)}]${doc.slice(to)}`];
}

test('Enter starts the next line where the current one starts', () => {
  for (const [from, to] of [
    ['a:\n  - task: X@1|', 'a:\n  - task: X@1\n  |'],
    ['steps:|', 'steps:\n|'],
    ['    script: |\n    x', '    script: \n    |\n    x'],
    ['  ab|cd', '  ab\n  |cd'],
    ['|  ab', '\n|  ab'],
    [' |  ab', ' \n |  ab'],
    ['  a[b\n  c]d', '  a\n  |d'],
  ]) assert.deepEqual(run(newline, from), [true, to]);
  assert.deepEqual(run(newline, '  a|', true), [false, '  a|']);
});

test('a new line above or below takes the indentation', () => {
  assert.deepEqual(run(insertLine(true), '  a|b\nc'), [true, '  ab\n  |\nc']);
  assert.deepEqual(run(insertLine(false), '  a|b'), [true, '  |\n  ab']);
});

test('Tab fills up to the next stop at the cursor, and indents a selection', () => {
  assert.deepEqual(run(tab, 'a|b'), [true, 'a |b']);
  assert.deepEqual(run(tab, 'ab|'), [true, 'ab  |']);
  assert.deepEqual(run(tab, '[a\nb]'), [true, '  [a\n  b]']);
});

test('Ctrl+D repeats the line or the selection and leaves the cursor', () => {
  assert.deepEqual(run(duplicate, '  a|b\nc'), [true, '  a|b\n  ab\nc']);
  assert.deepEqual(run(duplicate, 'x[ab]y'), [true, 'x[ab]aby']);
});
