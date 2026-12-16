// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { auditCsv, auditDetails, flatten, localInput, matches, pageList, who } from './audit.js';

const ev = (over = {}) => ({ id: 7, at: '2026-11-02T09:05:00Z', actor: 'dev.tan', action: 'pipeline.update', targetType: 'pipeline', targetId: '12', data: { project: 'web' }, ...over });

test('pageList prints every page when few, and elides runs around the current page when many', () => {
  assert.deepEqual(pageList(1, 1), []); // one page: no pager
  assert.deepEqual(pageList(1, 3), [1, 2, 3]);
  assert.deepEqual(pageList(1, 10), [1, 2, '…', 10]);
  assert.deepEqual(pageList(5, 10), [1, '…', 4, 5, 6, '…', 10]);
  assert.deepEqual(pageList(10, 10), [1, '…', 9, 10]);
});

test('flatten gives one leaf per dotted path and keeps lists and empty objects whole', () => {
  assert.deepEqual(flatten({ a: 1, b: { c: 'x', d: [1, 2] }, e: {} }), [
    { path: 'a', value: 1 },
    { path: 'b.c', value: 'x' },
    { path: 'b.d', value: [1, 2] },
    { path: 'e', value: {} },
  ]);
});

test('an old/new pair becomes a diff of the leaves that differ, the rest stay fields', () => {
  const d = auditDetails({
    project: 'web',
    old: { name: 'a', yamlPath: 'ci.yml', branch: 'main' },
    new: { name: 'b', yamlPath: 'ci.yml', extra: true },
  });
  assert.deepEqual(d.diff, [
    { path: 'name', kind: 'changed', before: 'a', after: 'b' },
    { path: 'branch', kind: 'removed', before: 'main', after: undefined },
    { path: 'extra', kind: 'added', before: undefined, after: true },
  ]);
  assert.deepEqual(d.fields, [{ path: 'project', value: 'web' }]);
});

test('two lists are one diff row, and before/after work like old/new', () => {
  assert.deepEqual(auditDetails({ old: [1, 2], new: [1] }).diff, [{ path: 'value', kind: 'changed', before: [1, 2], after: [1] }]);
  assert.equal(auditDetails({ before: 'abc', after: 'abc' }).diff.length, 0);
  assert.equal(auditDetails({ before: 'abc', after: 'abd' }).diff[0].path, 'value');
});

test('data without a pair, and no data, have no diff', () => {
  assert.deepEqual(auditDetails({ role: 'admin', old: 1 }), { diff: null, fields: [{ path: 'role', value: 'admin' }, { path: 'old', value: 1 }] });
  assert.deepEqual(auditDetails(null), { diff: null, fields: [] });
});

test('who names the actor with the username, and the username alone when there is no other name', () => {
  assert.equal(who(ev({ actorName: 'Dev Tan' })), 'Dev Tan (dev.tan)');
  assert.equal(who(ev({ actorName: '' })), 'dev.tan');
  assert.equal(who(ev()), 'dev.tan', 'a backup written without names');
  assert.equal(who(ev({ actor: null, actorName: '' })), 'system');
});

test('localInput writes a datetime-local value in the browser zone', () => {
  assert.equal(localInput(new Date(2026, 10, 2, 9, 5).getTime()), '2026-11-02T09:05');
});

test('CSV quotes what needs it, neutralises formulas and writes system for no actor', () => {
  const csv = auditCsv([ev({ actorName: 'Dev Tan', data: { note: 'a "b", c' } }), ev({ id: 8, actor: '=cmd|x', data: null }), ev({ id: 9, actor: null, targetId: '-1', data: { a: 1 } })]);
  const lines = csv.split('\r\n');
  assert.equal(lines[0], 'id,time,actor,action,targetType,targetId,data,actorName');
  assert.equal(lines[1], '7,2026-11-02T09:05:00Z,dev.tan,pipeline.update,pipeline,12,"{""note"":""a \\""b\\"", c""}",Dev Tan');
  assert.equal(lines[2], "8,2026-11-02T09:05:00Z,'=cmd|x,pipeline.update,pipeline,12,,");
  assert.equal(lines[3], "9,2026-11-02T09:05:00Z,system,pipeline.update,pipeline,'-1,\"{\"\"a\"\":1}\",");
  assert.equal(csv.endsWith('\r\n'), true);
});

test('matches needs every word somewhere in actor, action or target, ignoring case', () => {
  assert.equal(matches(ev(), 'DEV pipeline'), true);
  assert.equal(matches(ev(), 'dev role'), false);
  assert.equal(matches(ev({ actor: null }), 'system 12'), true);
  assert.equal(matches(ev(), '  '), true);
});
