// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { NAME_HINT, roleSlug, sameName } from './names.js';

test('the hint states the same rule', () => {
  for (const part of ['Letters', 'digits', 'dots', 'underscores', 'hyphens', 'starting with a letter or digit', 'Names ignore case']) assert.ok(NAME_HINT.includes(part), part);
});

test('a role id is the name folded to lower case', () => {
  assert.equal(roleSlug('Deployer'), 'deployer');
  assert.equal(roleSlug(' Release Manager '), 'release_manager');
  assert.equal(roleSlug('2nd line'), 'nd_line');
  assert.equal(roleSlug('QA - night shift (2)'), 'qa_night_shift_2');
  assert.equal(roleSlug('x'.repeat(70)).length, 64);
  assert.equal(roleSlug('***'), '');
});

test('names are the same when only the case differs', () => {
  assert.ok(sameName('Web', 'web'));
  assert.ok(!sameName('web', 'webs'));
});
