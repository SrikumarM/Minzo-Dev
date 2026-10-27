// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { activeFilters, avatarTone, filterQuery, folderPaths, folderTree, initials, keepPending, myPin, passRate, recent, requesterOf, runTitle, shortSha, starFirst, triggerGlyph, triggerLabel } from './pipelines.js';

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

test('folderTree shows an empty record, adds each parent once and marks the nodes records back', () => {
  const tree = folderTree([], [{ path: 'web/frontend' }, { path: 'web/frontend/api' }, { path: 'tools' }]);
  assert.deepEqual(shape(tree), {
    folders: [
      ['tools', 'tools', { folders: [], pipelines: [] }],
      ['web', 'web', { folders: [['frontend', 'web/frontend', { folders: [['api', 'web/frontend/api', { folders: [], pipelines: [] }]], pipelines: [] }]], pipelines: [] }],
    ],
    pipelines: [],
  });
  const [tools, web] = tree.folders;
  assert.deepEqual([tools.record, web.record, web.folders[0].record, web.folders[0].folders[0].record], [true, false, true, true]);
});

test('AE13: Web and web are one node and the first spelling wins, records before pipelines', () => {
  const tree = folderTree([pipe('a', 'web/Frontend'), pipe('b', 'WEB')], [{ path: 'Web/frontend' }]);
  assert.deepEqual(shape(tree), {
    folders: [['Web', 'Web', { folders: [['frontend', 'Web/frontend', { folders: [], pipelines: ['a'] }]], pipelines: ['b'] }]],
    pipelines: [],
  });
  // with no record, the first pipeline found sets the spelling
  assert.deepEqual(folderPaths([pipe('a', 'Web/api'), pipe('b', 'web')]), ['Web', 'Web/api']);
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

test('folderPaths lists records too, an empty one included, without repeating a folder', () => {
  assert.deepEqual(folderPaths([pipe('a', 'web')], [{ path: 'Web/Frontend' }, { path: 'ops' }]), ['Web', 'Web/Frontend', 'ops']);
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

test('triggerLabel names the trigger by the run reason and leaves an unknown reason as it is', () => {
  assert.equal(triggerLabel('Manual'), 'Manually run by');
  assert.equal(triggerLabel('IndividualCI'), 'Individual CI for');
  assert.equal(triggerLabel('Schedule'), 'Scheduled');
  assert.equal(triggerLabel('Other'), 'Other');
});

test('initials and avatarTone are stable for a name', () => {
  assert.equal(initials('Alice Developer'), 'AD');
  assert.equal(initials('dev.tan'), 'DT');
  assert.equal(initials('admin'), 'AD');
  assert.equal(initials(''), '?');
  assert.equal(avatarTone('Alice Developer'), avatarTone('alice developer'));
});

test('triggerGlyph picks a glyph by reason and falls back to the CI one', () => {
  assert.equal(triggerGlyph('Manual'), 'user');
  assert.equal(triggerGlyph('Schedule'), 'clock');
  assert.equal(triggerGlyph('PullRequest'), 'pr');
  assert.equal(triggerGlyph('IndividualCI'), 'zap');
  assert.equal(triggerGlyph(undefined), 'zap');
});

test('requesterOf prefers the host user of a CI run, then who queued it', () => {
  assert.equal(requesterOf({ requestedFor: 'Sam N', requestedBy: 'ci-bot' }), 'Sam N');
  assert.equal(requesterOf({ requestedFor: '', requestedBy: 'admin' }), 'admin');
  assert.equal(requesterOf({}), '');
});

test('shortSha keeps 8 characters', () => {
  assert.equal(shortSha('2b13e6ecaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'), '2b13e6ec');
  assert.equal(shortSha('abc'), 'abc');
  assert.equal(shortSha(undefined), '');
});

test('starFirst puts the starred pipelines first and leaves them out of the rest', () => {
  const fav = (p, f) => ({ ...p, favourite: f });
  const list = [
    fav(pipe('old', '', run('2026-10-21T09:00:00Z')), true),
    fav(pipe('new', '', run('2026-10-23T09:00:00Z')), false),
    fav(pipe('never', ''), true),
    fav(pipe('mid', '', run('2026-10-22T09:00:00Z')), true),
    fav(pipe('idle', ''), false),
  ];
  const got = starFirst(list);
  assert.deepEqual(got.starred.map((p) => p.name), ['mid', 'old', 'never']);
  assert.deepEqual(got.others.map((p) => p.name), ['new']);
  // an unconfirmed toggle counts: the caller's override decides
  assert.deepEqual(starFirst(list, (p) => p.name === 'new').starred.map((p) => p.name), ['new']);
});

test('filterQuery sends only the filters that are set, trimmed and escaped', () => {
  assert.equal(filterQuery({}), '');
  assert.equal(filterQuery({ q: ' #12 ', state: 'failed', branch: 'feat/a b', repository: '', requestedFor: '  ' }), '&q=%2312&state=failed&branch=feat%2Fa%20b');
  assert.equal(activeFilters({ q: 'x', state: '', branch: 'main' }), 2);
  assert.equal(activeFilters({}), 0);
});

test('myPin finds the caller own releasable pin and nothing else', () => {
  const pin = (id, by, userId, releasable) => ({ id, kind: 'pin', createdBy: by, createdByUserId: userId, releasable });
  const leases = { items: [pin(1, 'Sam N', 11, true), pin(2, 'Alice Developer', 12, true), { id: null, kind: 'recent', createdBy: null, releasable: false }, pin(3, 'admin', 13, false)] };
  assert.equal(myPin(leases, { id: 12, displayName: 'Alice Developer', username: 'dev' }).id, 2);
  assert.equal(myPin(leases, { id: 11, displayName: '', username: 'Sam N' }).id, 1);
  assert.equal(myPin(leases, { id: 13, displayName: 'admin', username: 'admin' }), null); // not releasable
  assert.equal(myPin({ items: [] }, { id: 1, username: 'x' }), null);
  // two users with the same display name: only the creator's id matches
  assert.equal(myPin({ items: [pin(5, 'Sam N', 99, true)] }, { id: 11, displayName: 'Sam N', username: 'sam' }), null);
});

test('keepPending: a poll drops answered star flips and keeps the ones still in flight', () => {
  const flips = { 1: true, 2: false, 3: true };
  const inFlight = new Map([[1, 1], [2, 0], [3, 2]]);
  assert.deepEqual(keepPending(flips, inFlight), { 1: true, 3: true });
  assert.deepEqual(keepPending(flips, new Map()), {});
  assert.deepEqual(keepPending({}, inFlight), {});
});
