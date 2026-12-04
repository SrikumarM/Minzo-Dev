// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  build, checkKey, choose, defaultName, describe, downloadName, editKey, failure, guard, loadEdit, nameError, numbered, parse, reached, repoName,
  listMode, saveAndRunAllowed, saveEdit, filterRepos, statusLine, suggest, yamlPathFor,
} from './wizard.js';

const q = (s) => new URLSearchParams(s);

test('the query is the state: parse and build round-trip, and the first step has no step key', () => {
  const s = parse(q('step=configure&connection=web-git&repo=team%2Fweb&branch=main'));
  assert.deepEqual(s, { step: 'configure', connection: 'web-git', repo: 'team/web', branch: 'main', template: '', path: '', folder: '' });
  assert.equal(build(s), '?step=configure&connection=web-git&repo=team%2Fweb&branch=main');
  assert.equal(build(parse(q(''))), '');
  assert.equal(parse(q('step=nonsense')).step, 'connect');
});

test('guard shows the furthest step what is chosen allows', () => {
  const at = (s) => guard(parse(q(s)));
  assert.equal(at('step=review'), 'connect');
  assert.equal(at('step=review&connection=c'), 'select');
  assert.equal(at('step=review&connection=c&repo=r'), 'select'); // no branch yet
  assert.equal(at('step=review&connection=c&repo=r&branch=main'), 'configure');
  assert.equal(at('step=review&connection=c&repo=r&branch=main&template=go'), 'review');
  assert.equal(at('step=review&connection=c&repo=r&branch=main&template=existing'), 'configure'); // an existing file needs its path
  assert.equal(at('step=review&connection=c&repo=r&branch=main&template=existing&path=ci.yml'), 'review');
  assert.equal(at('step=select&connection=c&repo=r&branch=main&template=go'), 'select'); // asking for less is honoured
  assert.equal(reached(parse(q(''))), 0);
});

test('choosing an earlier value clears what depended on it, a branch keeps the template', () => {
  const s = parse(q('step=review&connection=a&repo=r&branch=main&template=existing&path=x.yml'));
  assert.deepEqual(choose(s, { connection: 'b' }), { step: 'review', connection: 'b', repo: '', branch: '', template: '', path: '', folder: '' });
  assert.deepEqual(choose(s, { repo: 'r2', branch: 'dev' }), { step: 'review', connection: 'a', repo: 'r2', branch: 'dev', template: '', path: '', folder: '' });
  assert.equal(choose(s, { branch: 'dev' }).template, 'existing');
  assert.equal(choose(s, { template: 'go' }).path, '');
  assert.equal(choose(s, { connection: 'a' }).repo, 'r'); // the same value clears nothing
  // folder is carried in the address and never cleared by a connection or repo change.
  const withFolder = parse(q('folder=Platform'));
  assert.equal(withFolder.folder, 'Platform');
  assert.equal(build(withFolder), '?folder=Platform');
  assert.equal(choose(withFolder, { connection: 'b', repo: 'r' }).folder, 'Platform');
});

test('the pipeline name defaults to the repository name, 1 to 100 characters', () => {
  assert.equal(repoName('team/web'), 'web');
  assert.equal(repoName('team/sub/web.git'), 'web');
  assert.equal(defaultName('solo'), 'solo');
  assert.equal([...defaultName('a/' + 'x'.repeat(150))].length, 100);
  assert.equal(nameError('  '), 'Enter a name.');
  assert.equal(nameError('x'.repeat(101)), 'Use at most 100 characters.');
  assert.equal(nameError('x'.repeat(100)), '');
});

test('suggestions filter the candidates in the server order', () => {
  assert.deepEqual(suggest(['pipeline.yml', 'ci/build.yml', '.ci.yml'], 'ci'), ['ci/build.yml', '.ci.yml']);
  assert.deepEqual(suggest(['a.yml'], ''), ['a.yml']);
  assert.deepEqual(suggest(undefined, 'a'), []);
});

test('a starter commits pipeline.yml, an existing file keeps the checked path', () => {
  assert.equal(yamlPathFor('go', 'ignored'), 'pipeline.yml');
  assert.equal(yamlPathFor('existing', 'ci/x.yml'), 'ci/x.yml');
  assert.equal(downloadName('ci/x.yml'), 'x.yml');
});

test('Save and run needs a check for this branch and path that compiles, and the right to queue', () => {
  const key = checkKey('c', 'r', 'main', 'pipeline.yml');
  const ok = { key, ok: true, content: 'x' };
  assert.equal(saveAndRunAllowed(ok, key, true), true);
  assert.equal(saveAndRunAllowed(ok, key, false), false);
  assert.equal(saveAndRunAllowed({ ...ok, ok: false }, key, true), false);
  assert.equal(saveAndRunAllowed(ok, checkKey('c', 'r', 'dev', 'pipeline.yml'), true), false); // stale: the branch changed
  assert.equal(saveAndRunAllowed(null, key, true), false);
});

test('the status line says what the check found', () => {
  const base = { repo: 'team/web', branch: 'main', path: 'pipeline.yml' };
  assert.equal(statusLine({ ...base, template: 'go', check: null }).text, 'Commit this file to team/web@main as pipeline.yml, then Save. The server never writes to your repository.');
  assert.deepEqual(statusLine({ ...base, template: 'go', check: { ok: true, content: 'x' } }), { tone: 'ok', text: 'The file exists and compiles.' });
  assert.equal(statusLine({ ...base, template: 'go', check: { ok: false } }).tone, 'bad');
  assert.equal(statusLine({ ...base, template: 'go', check: { ok: false, content: 'x' } }).text, 'The file exists but does not compile.');
  assert.equal(statusLine({ ...base, template: 'existing', check: { ok: true, content: 'x' } }).text, 'Found at pipeline.yml, compiles.');
  assert.equal(statusLine({ ...base, template: 'existing', check: { ok: false, content: 'x' } }).text, 'Found at pipeline.yml, but it does not compile.');
  assert.equal(statusLine({ ...base, template: 'existing', check: { ok: false } }).text, 'pipeline.yml is not in team/web@main.');
});

test('lines are numbered from 1 and a final newline adds none', () => {
  assert.deepEqual(numbered('a\nb\n'), [{ n: 1, text: 'a' }, { n: 2, text: 'b' }]);
  assert.deepEqual(numbered('a\r\n\r\nb'), [{ n: 1, text: 'a' }, { n: 2, text: '' }, { n: 3, text: 'b' }]);
  assert.deepEqual(numbered(''), [{ n: 1, text: '' }]);
});

test('a connection is described by its kind label and URL host', () => {
  const kinds = [{ kind: 'github', label: 'GitHub' }];
  assert.equal(describe({ kind: 'github', url: 'https://git.example.com/org' }, kinds), 'GitHub at git.example.com');
  assert.equal(describe({ kind: 'github', url: 'nonsense' }, kinds), 'GitHub');
  assert.equal(describe({ kind: 'other', url: 'https://h:8443' }, kinds), 'other at h:8443');
});

test('a 429 reads as try again in a minute, other errors keep their message', () => {
  assert.match(failure({ status: 429, message: 'x' }), /Try again in a minute/);
  assert.equal(failure({ status: 422, message: 'Cannot read.' }), 'Cannot read.');
});

test('edited YAML storage never throws without sessionStorage', () => {
  assert.equal(loadEdit(editKey('web', 'go', 'pipeline.yml')), null);
  assert.doesNotThrow(() => saveEdit('k', 'text'));
});

test('listMode: a host limit stays in the list, other failures and unlistable kinds fall back to typing', () => {
  assert.equal(listMode({ loading: true, listable: true, error: null }), 'list');
  assert.equal(listMode({ loading: false, listable: true, error: null }), 'list');
  assert.equal(listMode({ loading: false, listable: true, error: { status: 429 } }), 'list', '429 keeps the list and offers Retry');
  assert.equal(listMode({ loading: false, listable: false, error: { status: 429 } }), 'list');
  assert.equal(listMode({ loading: false, listable: false, error: { status: 502 } }), 'typed');
  assert.equal(listMode({ loading: false, listable: false, error: new Error('x') }), 'typed');
  assert.equal(listMode({ loading: false, listable: false, error: null }), 'typed');
  assert.match(failure({ status: 429 }), /Try again in a minute/);
  const items = [{ path: 'team/API' }, { path: 'ops/web', description: 'The Storefront' }];
  assert.deepEqual(filterRepos(items, 'api').map((r) => r.path), ['team/API']);
  assert.deepEqual(filterRepos(items, 'store').map((r) => r.path), ['ops/web']);
  assert.equal(filterRepos(items, ''), items);
});
