// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { folderPaths, folderTree, passRate, recent, runTitle } from './pipelines.js';

const run = (createdAt, over = {}) => ({ id: 1, buildNumber: '20261023.1', sourceMessage: '', createdAt, ...over });
const pipe = (name, folder, lastRun = null) => ({ id: name, name, folder, lastRun });

// shape keeps a tree's folder names and pipeline names only.
const shape = (n) => ({ folders: n.folders.map((f) => [f.name, f.path, shape(f)]), pipelines: n.pipelines.map((p) => p.name) });

test('AE16: folderTree holds web > frontend > site, api under web and tools at the root', () => {
  const tree = folderTree([pipe('tools', ''), pipe('api', 'web'), pipe('site', 'web/frontend')]);
  assert.deepEqual(shape(tree), {
    folders: [['web', 'web', { folders: [['frontend', 'web/frontend', { folders: [], pipelines: ['site'] }]], pipelines: ['api'] }]],
    pipelines: ['tools'],
  });
});

test('folderTree sorts folders and pipelines by name and shows only folders that hold a pipeline', () => {
  const tree = folderTree([pipe('b', 'z'), pipe('a', 'z'), pipe('c', 'm/n'), pipe('root', '')]);
  assert.deepEqual(shape(tree), {
    folders: [
      ['m', 'm', { folders: [['n', 'm/n', { folders: [], pipelines: ['c'] }]], pipelines: [] }],
      ['z', 'z', { folders: [], pipelines: ['a', 'b'] }],
    ],
    pipelines: ['root'],
  });
  assert.deepEqual(shape(folderTree([])), { folders: [], pipelines: [] });
});

test('recent sorts pipelines with runs by newest run and leaves out pipelines without runs', () => {
  const list = [
    pipe('old', '', run('2026-10-21T09:00:00Z')),
    pipe('never', 'x'),
    pipe('new', 'web', run('2026-10-23T09:00:00Z')),
    pipe('mid', '', run('2026-10-22T09:00:00Z')),
  ];
  assert.deepEqual(recent(list).map((p) => p.name), ['new', 'mid', 'old']);
});

test('folderPaths lists every folder with its parents once, sorted', () => {
  assert.deepEqual(folderPaths([pipe('a', 'web/frontend'), pipe('b', 'web'), pipe('c', ''), pipe('d', 'tools/qa/nightly')]), [
    'tools',
    'tools/qa',
    'tools/qa/nightly',
    'web',
    'web/frontend',
  ]);
});

test('AE17: runTitle is "build number • commit message", or the build number alone without a message', () => {
  assert.equal(runTitle(run('', { buildNumber: '20261023.2', sourceMessage: 'Fix the build' })), '20261023.2 • Fix the build');
  assert.equal(runTitle(run('', { buildNumber: '20261023.3', sourceMessage: '' })), '20261023.3');
});

test('passRate counts Succeeded and SucceededWithIssues over completed runs', () => {
  assert.equal(passRate({ completed: 8, succeeded: 5, succeededWithIssues: 1 }), '75%');
  assert.equal(passRate({ completed: 3, succeeded: 1, succeededWithIssues: 0 }), '33%');
  assert.equal(passRate({ completed: 0, succeeded: 0, succeededWithIssues: 0 }), null);
});
