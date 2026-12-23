// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { byCategory, filterTasks, hits, neighbours, outline, plain } from './guide.js';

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

test('a category narrows the search', () => {
  assert.deepEqual(names(filterTasks(TASKS, { category: 'Build' })), ['DotNetCli@1', 'CMakeBuild@1']);
  assert.deepEqual(names(filterTasks(TASKS, { text: 'copies', category: 'Utility' })), ['FileCopy@1', 'RemoteWindowsFileCopy@1']);
  assert.deepEqual(filterTasks(TASKS, { text: 'copy', category: 'Build' }), []);
});

test('hits marks every match in its own letter case and keeps the text whole', () => {
  assert.deepEqual(hits('FileCopy copies', 'COP'), [
    { text: 'File', hit: false },
    { text: 'Cop', hit: true },
    { text: 'y ', hit: false },
    { text: 'cop', hit: true },
    { text: 'ies', hit: false },
  ]);
  assert.deepEqual(hits('FileCopy', ' '), [{ text: 'FileCopy', hit: false }]);
  assert.deepEqual(hits('\u0130 copy', 'copy'), [{ text: '\u0130 copy', hit: false }]);
});

test('outline nests level 3 headings and leaves out the deeper ones and those without an id', () => {
  const h = (level, id) => ({ type: 'heading', level, id, inlines: [{ type: 'text', text: `T ${id}` }] });
  assert.deepEqual(outline([h(3, 'early'), h(2, 'a'), { type: 'paragraph' }, h(3, 'a1'), h(4, 'a11'), h(2, ''), h(2, 'b')]), [
    { id: 'early', text: 'T early', subs: [] },
    { id: 'a', text: 'T a', subs: [{ id: 'a1', text: 'T a1', subs: [] }] },
    { id: 'b', text: 'T b', subs: [] },
  ]);
  assert.deepEqual(outline(undefined), []);
});

test('neighbours stay inside the category, and documentation pages run on across sections', () => {
  const sections = [
    { title: 'Writing pipelines', pages: [{ page: 'variables', title: 'Variables' }, { page: 'expressions', title: 'Expressions' }] },
    { title: 'Deploy', pages: [{ page: 'deployment-strategies', title: 'Deployment strategies' }] },
  ];
  const index = { tasks: TASKS, sections };
  assert.deepEqual(neighbours(index, 'RemoteWindowsFileCopy').map((x) => x?.name), ['FileCopy@1', 'Archive@1']);
  assert.deepEqual(neighbours(index, 'DotNetCli').map((x) => x?.name), [undefined, 'CMakeBuild@1']);
  assert.deepEqual(neighbours(index, 'expressions').map((x) => x?.title), ['Variables', 'Deployment strategies']);
  assert.deepEqual(neighbours(index, 'deployment-strategies').map((x) => x?.title), ['Expressions', undefined]);
  assert.deepEqual(neighbours(index, 'missing'), [undefined, undefined]);
});
