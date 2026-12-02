// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { api, configure } from './api.js';

// stub replaces fetch with one answer and records each call.
function stub(answer) {
  const calls = [];
  globalThis.fetch = async (url, init) => {
    calls.push({ url, init });
    if (answer instanceof Error) throw answer;
    return new Response(answer.body === undefined ? null : JSON.stringify(answer.body), { status: answer.status });
  };
  return calls;
}

test('every call sends X-Requested-With: minzo, a GET and a POST', async () => {
  const calls = stub({ status: 200, body: { items: [] } });
  assert.deepEqual(await api('/api/projects'), { items: [] });
  await api('/api/me/tokens', { method: 'POST', body: { name: 'ci' } });
  assert.equal(calls[0].init.headers['X-Requested-With'], 'minzo');
  assert.equal(calls[1].init.headers['X-Requested-With'], 'minzo');
  assert.equal(calls[1].init.method, 'POST');
  assert.equal(calls[1].init.body, '{"name":"ci"}');
});

test('a 422 body becomes the error message and its diagnostics', async () => {
  stub({ status: 422, body: { error: { code: 'unprocessable', message: 'pipeline did not compile', diagnostics: [
    { severity: 'error', file: 'pipeline.yml', line: 14, col: 5, message: "'pool.vmImage' is not supported" },
  ] } } });
  const err = await api('/api/projects/web/pipelines/1/runs', { method: 'POST', body: {} }).catch((e) => e);
  assert.equal(err.status, 422);
  assert.equal(err.message, 'Pipeline did not compile.');
  assert.equal(err.retry, false);
  assert.deepEqual(err.diagnostics, [{ severity: 'error', file: 'pipeline.yml', line: 14, col: 5, message: "'pool.vmImage' is not supported" }]);
});

test('a network failure is status 0 with Retry, a 5xx offers Retry too', async () => {
  stub(new TypeError('failed to fetch'));
  const err = await api('/api/projects').catch((e) => e);
  assert.equal(err.status, 0);
  assert.equal(err.retry, true);
  stub({ status: 502 });
  const bad = await api('/api/projects').catch((e) => e);
  assert.equal(bad.status, 502);
  assert.equal(bad.retry, true);
});

test('a 401 navigates to /login?next= with the current page, except on the login call', async () => {
  const went = [];
  configure({ navigate: (p) => went.push(p), here: () => '/runs/12' });
  stub({ status: 401, body: { error: { code: 'unauthorized', message: 'sign in first' } } });
  assert.equal((await api('/api/runs/12').catch((e) => e)).status, 401);
  assert.deepEqual(went, ['/login?next=%2Fruns%2F12']);
  await api('/api/auth/login', { method: 'POST', body: {} }).catch(() => {});
  assert.equal(went.length, 1);
});

test('a 401 on the setup screen stays there: a fresh install answers it to GET /api/me', async () => {
  const went = [];
  configure({ navigate: (p) => went.push(p), here: () => '/signup' });
  stub({ status: 401, body: { error: { code: 'unauthorized', message: 'sign in first' } } });
  assert.equal((await api('/api/me').catch((e) => e)).status, 401);
  // a wrong setup token is a refused credential, not a lost session, wherever it is sent from
  configure({ here: () => '/login' });
  stub({ status: 401, body: { error: { code: 'bad_token', message: 'that is not the setup token' } } });
  assert.equal((await api('/api/setup/verify', { method: 'POST', body: {} }).catch((e) => e)).code, 'bad_token');
  assert.deepEqual(went, []);
});

test('a 403 password_change_required asks for a new password', async () => {
  let due = 0;
  configure({ passwordDue: () => due++ });
  stub({ status: 403, body: { error: { code: 'password_change_required', message: 'change your one-time password first' } } });
  await api('/api/projects').catch(() => {});
  assert.equal(due, 1);
});

test('a signal is forwarded to fetch and an AbortError is not wrapped as a network error', async () => {
  const calls = stub({ status: 200, body: { items: [] } });
  const controller = new AbortController();
  await api('/api/projects', { signal: controller.signal });
  assert.equal(calls[0].init.signal, controller.signal, 'the signal reaches fetch');
  // an aborted fetch throws a DOMException named AbortError; api() must rethrow it unchanged
  const abort = new DOMException('aborted', 'AbortError');
  stub(abort);
  const err = await api('/api/projects', { signal: controller.signal }).catch((e) => e);
  assert.equal(err, abort, 'the AbortError passes through, not an ApiError(0, network)');
});
