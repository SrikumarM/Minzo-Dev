// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { can, scopeOf } from './nav.js';

test('scopeOf gives the scope a permission is held at, judged like can', () => {
  const cat = [
    { id: 'runs.delete', screen: 'Pipelines', judged: 'project' },
    { id: 'agents.delete', screen: 'Agents', judged: 'global' },
  ];
  const effective = { global: { 'runs.delete': 'all', 'agents.delete': 'own' }, projects: { web: { 'runs.delete': 'own' } } };
  assert.equal(scopeOf(cat, effective, 'runs.delete', 'web'), 'own', 'the web role replaces the global one');
  assert.equal(scopeOf(cat, effective, 'runs.delete', 'api'), 'all');
  assert.equal(scopeOf(cat, effective, 'agents.delete'), 'own');
  assert.equal(scopeOf(cat, effective, 'no.such'), undefined);
  assert.equal(scopeOf(cat, { global: {}, projects: {} }, 'runs.delete', 'web'), undefined);
  assert.equal(can(cat, effective, 'runs.delete', 'web'), true);
});
