// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { byCategory, filterTasks, plain } from './guide.js';

// Rows of GET /api/guide in README order: Utility first, then Build.
const t = (name, category, tier, tierMeaning, available, purpose) => ({ name, page: name.split('@')[0], category, tier, tierMeaning, available, purpose });
const TASKS = [
  t('FileCopy@1', 'Utility', 'T1', 'v1', true, 'Copies the files under a source folder.'),
  t('RemoteWindowsFileCopy@1', 'Utility', 'Gated', 'logs in to remote machines', false, 'Copies a folder to remote Windows machines.'),
  t('DotNetCli@1', 'Build', 'T2', 'after the v1 core', false, 'Runs a dotnet CLI command.'),
  t('Archive@1', 'Utility', 'Dep', 'deprecated at the source', false, 'Packs files; COPY of FileArchive.'),
  t('CMakeBuild@1', 'Build', 'T1', 'v1', true, 'Builds with cmake.'),
];
const names = (list) => list.map((x) => x.name);

test('text search matches name or purpose, ignoring case', () => {
  assert.deepEqual(names(filterTasks(TASKS, { text: 'copy' })), ['FileCopy@1', 'RemoteWindowsFileCopy@1', 'Archive@1']);
  assert.deepEqual(names(filterTasks(TASKS, { text: '  DOTNET ' })), ['DotNetCli@1']);
  assert.deepEqual(names(filterTasks(TASKS, { text: 'cmake' })), ['CMakeBuild@1']);
  assert.deepEqual(filterTasks(TASKS, { text: 'nothing like it' }), []);
});

test('no search keeps every task, and a tier is no longer a filter', () => {
  assert.equal(filterTasks(TASKS, {}).length, 5);
  assert.equal(filterTasks(TASKS, { text: '' }).length, 5);
  // the catalogue shows Task and Purpose only, so a stray tier key must not narrow anything
  assert.equal(filterTasks(TASKS, { tier: 'T1' }).length, 5);
});

test('groups keep the README order of categories and of tasks inside each', () => {
  assert.deepEqual(
    byCategory(TASKS).map((g) => [g.category, names(g.tasks)]),
    [
      ['Utility', ['FileCopy@1', 'RemoteWindowsFileCopy@1', 'Archive@1']],
      ['Build', ['DotNetCli@1', 'CMakeBuild@1']],
    ],
  );
  assert.deepEqual(byCategory([]), []);
});

test('plain is the text of nested inlines without markup', () => {
  const inlines = [
    { type: 'text', text: 'Run ' },
    { type: 'code', text: '<b>x</b>' },
    { type: 'strong', children: [{ type: 'em', children: [{ type: 'text', text: ' now' }] }] },
    { type: 'link', page: 'variables', children: [{ type: 'text', text: '!' }] },
  ];
  assert.equal(plain(inlines), 'Run <b>x</b> now!');
  assert.equal(plain(undefined), '');
});
