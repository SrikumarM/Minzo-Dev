// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { ancestors, buildTree, emptyFolders, folderProblem, moveFolder, parentOf, removeFolder, rows } from './filetree.js';
import { clash, pathProblem } from './templates.js';

// shape prints a tree as indented lines, "/" after a folder.
const shape = (node, depth = 0) =>
  node.children.flatMap((c) => [
    '  '.repeat(depth) + c.name + (c.kind === 'folder' ? '/' : ''),
    ...(c.kind === 'folder' ? shape(c, depth + 1) : []),
  ]);

test('buildTree puts folders first, then files, each by name without regard to case', () => {
  const tree = buildTree(['steps/test.yml', 'steps/test/tst.yml', 'B.yml', 'a.yml', 'Steps2/x.yml', 'steps/Alpha.yaml'], ['empty', 'steps/test/deep']);
  assert.deepEqual(shape(tree), [
    'empty/',
    'steps/',
    '  test/',
    '    deep/',
    '    tst.yml',
    '  Alpha.yaml',
    '  test.yml',
    'Steps2/',
    '  x.yml',
    'a.yml',
    'B.yml',
  ]);
  assert.equal(tree.children[1].children[0].path, 'steps/test');
  assert.deepEqual(shape(buildTree([])), []);
});

test('rows lists only what open folders show, with level, parent and position', () => {
  const tree = buildTree(['steps/test.yml', 'steps/test/tst.yml', 'a.yml']);
  const flat = (open) => rows(tree, new Set(open)).map((r) => `${r.level}:${r.node.path}:${r.parent}:${r.pos}/${r.size}`);
  assert.deepEqual(flat([]), ['1:steps::1/2', '1:a.yml::2/2']);
  assert.deepEqual(flat(['steps', 'steps/test']), ['1:steps::1/2', '2:steps/test:steps:1/2', '3:steps/test/tst.yml:steps/test:1/1', '2:steps/test.yml:steps:2/2', '1:a.yml::2/2']);
  // A closed folder hides what is under it, even an open folder.
  assert.deepEqual(flat(['steps/test']), ['1:steps::1/2', '1:a.yml::2/2']);
});

test('parentOf and ancestors walk up the folders', () => {
  assert.equal(parentOf('a/b/c.yml'), 'a/b');
  assert.equal(parentOf('c.yml'), '');
  assert.deepEqual([...ancestors(['a/b/c.yml', 'a/d.yml', 'e.yml'])].sort(), ['a', 'a/b']);
});

test('moveFolder renames every path under a folder and refuses a path that exists', () => {
  const files = { 'steps/a.yml': 'A', 'steps/sub/b.yml': 'B', 'stepsx/c.yml': 'C', 'other/a.yml': 'O' };
  const moved = moveFolder(files, ['steps/empty', 'keep'], 'steps', 'jobs/steps');
  assert.deepEqual(moved.files, { 'jobs/steps/a.yml': 'A', 'jobs/steps/sub/b.yml': 'B', 'stepsx/c.yml': 'C', 'other/a.yml': 'O' });
  assert.deepEqual(moved.folders, ['jobs/steps/empty', 'keep']);
  // Merging into an existing folder is allowed while no file collides.
  assert.deepEqual(moveFolder(files, [], 'stepsx', 'other').files, { 'steps/a.yml': 'A', 'steps/sub/b.yml': 'B', 'other/c.yml': 'C', 'other/a.yml': 'O' });
  assert.deepEqual(moveFolder(files, [], 'steps', 'other'), { error: 'other/a.yml exists.' });
  assert.deepEqual(moveFolder(files, [], 'steps', 'steps/inner'), { error: 'steps/inner is inside steps.' });
  // The input is never changed.
  assert.equal(Object.keys(files).length, 4);
});

test('removeFolder drops a folder with every file and folder under it', () => {
  const out = removeFolder({ 'steps/a.yml': 'A', 'steps/sub/b.yml': 'B', 'stepsx/c.yml': 'C' }, ['steps/e', 'x'], 'steps');
  assert.deepEqual(out, { files: { 'stepsx/c.yml': 'C' }, folders: ['x'] });
});

test('folderProblem checks the server path rule and existing names; emptyFolders keeps the unsaved ones', () => {
  const files = { 'steps/a.yml': 'A' };
  assert.equal(folderProblem('steps/deploy', files), '');
  assert.equal(folderProblem('steps', files), 'steps exists.');
  assert.equal(folderProblem('e', files, ['e']), 'e exists.');
  for (const bad of ['', 'a b', '../x', 'a//b', 'a/./b']) assert.match(folderProblem(bad, files), /letters, digits/);
  assert.deepEqual(emptyFolders(files, ['steps', 'steps/x', 'new']), ['steps/x', 'new']);
});

test('a path is a file or a folder, never both: clash, pathProblem, folderProblem and moveFolder refuse the other', () => {
  const files = { 'a.yml': 'A', 'x.yml/b.yml': 'B', 'steps/c.yml': 'C' };
  assert.equal(clash('a.yml/d.yml', files), 'a.yml is a file, so it cannot hold a.yml/d.yml.');
  assert.equal(clash('x.yml', files), 'x.yml is a folder.');
  assert.equal(clash('steps/d.yml', files), '');
  assert.equal(pathProblem('a.yml/deep/d.yml', files), 'a.yml is a file, so it cannot hold a.yml/deep/d.yml.');
  assert.equal(pathProblem('x.yml', files), 'x.yml is a folder.');
  assert.equal(pathProblem('a.yml', files), 'a.yml exists.');
  assert.equal(pathProblem('steps/d.yml', files), '');
  assert.equal(folderProblem('a.yml/sub', files), 'a.yml is a file, so it cannot hold a.yml/sub.');
  assert.equal(folderProblem('a.yml', files), 'a.yml exists.');
  assert.deepEqual(moveFolder(files, [], 'steps', 'a.yml'), { error: 'a.yml is a file, so it cannot hold a.yml/c.yml.' });
  assert.deepEqual(moveFolder(files, [], 'steps', 'a.yml/in'), { error: 'a.yml is a file, so it cannot hold a.yml/in/c.yml.' });
  assert.deepEqual(moveFolder(files, [], 'steps', 'x.yml').files, { 'a.yml': 'A', 'x.yml/b.yml': 'B', 'x.yml/c.yml': 'C' });
});
