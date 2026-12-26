// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { can, canOn, holdsAdmin, scopeOf } from './nav.js';

test('holdsAdmin needs every catalogue permission at All on the global role', () => {
  const cat = [{ id: 'runs.delete', judged: 'project' }, { id: 'backups.restore', judged: 'global' }];
  assert.equal(holdsAdmin(cat, { global: { 'runs.delete': 'all', 'backups.restore': 'all' }, projects: {} }), true);
  assert.equal(holdsAdmin(cat, { global: { 'runs.delete': 'own', 'backups.restore': 'all' }, projects: {} }), false);
  assert.equal(holdsAdmin(cat, { global: { 'backups.restore': 'all' }, projects: { web: { 'runs.delete': 'all' } } }), false, 'a project role does not count');
  assert.equal(holdsAdmin([], { global: {}, projects: {} }), false, 'no catalogue loaded');
});

test('canOn acts at All on any item, at Own only on one the caller owns', () => {
  assert.equal(canOn('all', 'ana', 'ben'), true);
  assert.equal(canOn('all', '', 'ben'), true, 'an item whose owner is gone');
  assert.equal(canOn('own', 'ben', 'ben'), true);
  assert.equal(canOn('own', 'ana', 'ben'), false);
  assert.equal(canOn('own', '', ''), false, 'an owner that is gone is nobody');
  assert.equal(canOn(undefined, 'ben', 'ben'), false, 'not held');
});

test('scopeOf gives the scope a permission is held at, judged like can', () => {
  const cat = [
    { id: 'runs.delete', screen: 'Pipelines', judged: 'project' },
    { id: 'agents.delete', screen: 'Agents', judged: 'global' },
  ];
  const effective = { global: { 'runs.delete': 'all', 'agents.delete': 'own' }, projects: { web: { 'runs.delete': 'own' } } };
  assert.equal(scopeOf(cat, effective, 'runs.delete', 'web'), 'own', "the project's map decides");
  assert.equal(scopeOf(cat, effective, 'runs.delete', 'api'), 'all');
  assert.equal(scopeOf(cat, effective, 'agents.delete'), 'own');
  assert.equal(scopeOf(cat, effective, 'no.such'), undefined);
  assert.equal(scopeOf(cat, { global: {}, projects: {} }, 'runs.delete', 'web'), undefined);
  assert.equal(can(cat, effective, 'runs.delete', 'web'), true);
});
