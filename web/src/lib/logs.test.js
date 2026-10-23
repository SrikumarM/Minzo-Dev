// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { parseCursor, lineKind } from './logs.js';

test('parseCursor reads <stepSeq>:<lineNo> and refuses anything else', () => {
  assert.deepEqual(parseCursor('3:41'), { step: 3, line: 41 });
  for (const id of ['3', 'a:1', '-1:2', '3:41:1', '']) assert.equal(parseCursor(id), null, id);
});

test('lineKind classes ##[...] lines and hides the prefix', () => {
  assert.deepEqual(lineKind('##[error]exit code 1'), { kind: 'error', text: 'exit code 1' });
  assert.deepEqual(lineKind('##[section]Deploy to IIS'), { kind: 'section', text: 'Deploy to IIS' });
  assert.deepEqual(lineKind('##[nope]x'), { kind: 'plain', text: '##[nope]x' });
});

test('markup comes back unchanged as text', () => {
  assert.deepEqual(lineKind('<img src=x onerror=alert(1)>'), { kind: 'plain', text: '<img src=x onerror=alert(1)>' });
});
