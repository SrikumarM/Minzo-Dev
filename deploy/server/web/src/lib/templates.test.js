// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { applyChoices, changes, fileDiffs, lineDiff, pathProblem, withChanges } from './templates.js';

test('applyChoices offers the projects with pipelines.edit and those applied already, and All only at All', () => {
  const grants = { global: { 'templates.edit': 'all' }, web: { 'pipelines.edit': 'own' } };
  const scope = (perm, project) => (project ? grants[project]?.[perm] : grants.global[perm]);
  const was = { allProjects: false, projects: ['API'] };
  assert.deepEqual(applyChoices(['web', 'api', 'ops'], was, scope, 'templates.edit'), { projects: ['web', 'api'], all: false });
  grants.global['pipelines.edit'] = 'all';
  assert.equal(applyChoices([], was, scope, 'templates.edit').all, true);
  assert.equal(applyChoices([], was, scope, 'templates.create').all, false, 'templates.create is not held');
  assert.deepEqual(applyChoices(['web', 'ops'], { allProjects: true, projects: [] }, () => undefined, 'templates.edit'), { projects: ['web', 'ops'], all: true }, 'already every project: narrowed to any');
});

test('pathProblem follows the server rule', () => {
  assert.equal(pathProblem('steps/build.yml'), '');
  assert.equal(pathProblem('a.yaml'), '');
  for (const bad of ['../x.yml', '/x.yml', 'a/./x.yml', 'x.txt', 'a b.yml', 'x.yml/']) assert.notEqual(pathProblem(bad), '', bad);
  assert.equal(pathProblem('a.yml', { 'a.yml': '' }), 'a.yml exists.');
});

test('changes lists new, changed and deleted files only', () => {
  assert.deepEqual(changes({ 'a.yml': '1', 'b.yml': '2', 'c.yml': '3' }, { 'a.yml': '1', 'b.yml': '22', 'd.yml': '4' }), {
    'b.yml': '22',
    'd.yml': '4',
    'c.yml': null,
  });
  assert.deepEqual(changes({ 'a.yml': '1' }, { 'a.yml': '1' }), {});
});

test('withChanges applies a draft to a newer head without touching its other files', () => {
  const draft = changes({ 'a.yml': '1', 'b.yml': '2' }, { 'a.yml': '11', 'n.yml': '3' });
  assert.deepEqual(withChanges({ 'a.yml': '1', 'b.yml': '2', 'theirs.yml': '9' }, draft), { 'a.yml': '11', 'n.yml': '3', 'theirs.yml': '9' });
});

test('lineDiff keeps common lines and marks the rest', () => {
  assert.deepEqual(lineDiff('a\nb\nc\n', 'a\nx\nc\n'), [
    { op: ' ', text: 'a' },
    { op: '-', text: 'b' },
    { op: '+', text: 'x' },
    { op: ' ', text: 'c' },
  ]);
  assert.deepEqual(lineDiff('', 'a\n'), [{ op: '+', text: 'a' }]);
  assert.deepEqual(lineDiff('a\n', ''), [{ op: '-', text: 'a' }]);
});

test('fileDiffs names added, deleted and changed files', () => {
  const d = fileDiffs({ 'a.yml': 'x\n', 'b.yml': 'y\n' }, { 'a.yml': 'x\n', 'b.yml': 'z\n', 'c.yml': 'w\n' });
  assert.deepEqual(
    d.map((f) => [f.path, f.status]),
    [
      ['b.yml', 'changed'],
      ['c.yml', 'added'],
    ],
  );
});
