// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { NAME_HINT, roleSlug, sameName, validName } from './names.js';

test('a name may be typed in any case from letters, digits, dots, underscores and hyphens', () => {
  assert.ok(validName('Mixed-Case'));
  assert.ok(validName('a.b_c-1'));
  assert.ok(validName('9lives'));
  assert.ok(validName('x'.repeat(64)));
});

test('a name cannot start with a dot, hold a space or pass 64 characters', () => {
  assert.ok(!validName('.hidden'));
  assert.ok(!validName('-dash'));
  assert.ok(!validName('two words'));
  assert.ok(!validName('x'.repeat(65)));
  assert.ok(!validName(''));
});

test('the hint states the same rule', () => {
  for (const part of ['Letters', 'digits', 'dots', 'underscores', 'hyphens', 'starting with a letter or digit', 'Names ignore case']) assert.ok(NAME_HINT.includes(part), part);
});

test('a role id is the name folded to lower case', () => {
  assert.equal(roleSlug('Deployer'), 'deployer');
  assert.equal(roleSlug(' Release Manager '), 'release_manager');
  assert.equal(roleSlug('2nd line'), 'nd_line');
});

test('names are the same when only the case differs', () => {
  assert.ok(sameName('Web', 'web'));
  assert.ok(!sameName('web', 'webs'));
});
