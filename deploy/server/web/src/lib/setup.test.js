// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { accountIssue, claimBody, setupError, setupOver, tokenReady } from './setup.js';
import { safeNext } from './router.js';

const form = (over) => ({ username: 'first.admin', email: 'admin@example.internal', displayName: 'First Admin', password: 'a-long-enough-password', confirm: 'a-long-enough-password', ...over });

test('tokenReady accepts a typed token and refuses blank', () => {
  assert.equal(tokenReady('mzt_abc'), true);
  assert.equal(tokenReady('  mzt_abc  '), true);
  assert.equal(tokenReady('   '), false);
  assert.equal(tokenReady(''), false);
  assert.equal(tokenReady(undefined), false);
});

test('accountIssue passes a filled form and names the one thing wrong', () => {
  assert.equal(accountIssue(form()), null);
  assert.equal(accountIssue(form({ email: '', displayName: '' })), null, 'only the username and password are required');
  assert.match(accountIssue(form({ username: '' })), /username/);
  assert.match(accountIssue(form({ username: 'not a name' })), /username/);
  assert.match(accountIssue(form({ username: 'a'.repeat(65) })), /username/);
  assert.equal(accountIssue(form({ username: 'a'.repeat(64) })), null);
  assert.equal(accountIssue(form({ username: '.hidden-but-allowed' })), null);
  assert.match(accountIssue(form({ email: 'a'.repeat(250) + '@example.internal' })), /email/);
  assert.match(accountIssue(form({ displayName: 'n'.repeat(101) })), /display name/);
  assert.match(accountIssue(form({ password: '', confirm: '' })), /password/);
  assert.match(accountIssue(form({ confirm: 'something-else' })), /not the same/);
});

test('claimBody trims every field but the password and carries the token again', () => {
  assert.deepEqual(claimBody(' mzt_abc ', form({ username: ' first.admin ', email: ' admin@example.internal ', displayName: ' First Admin ', password: ' pad ded ', confirm: ' pad ded ' })), {
    token: 'mzt_abc',
    username: 'first.admin',
    email: 'admin@example.internal',
    displayName: 'First Admin',
    password: ' pad ded ',
  });
});

test('setupError words the refusals, and a 404 means the window shut', () => {
  assert.match(setupError({ status: 404, code: 'not_found' }), /already been set up/);
  assert.match(setupError({ status: 401, code: 'bad_token' }), /not the setup token/);
  assert.match(setupError({ status: 429, code: 'rate_limited' }), /Wait one minute/);
  assert.match(setupError({ status: 409, code: 'conflict' }), /taken/);
  const other = { status: 400, code: 'bad_request', message: 'Password must be 16 to 256 characters.' };
  assert.equal(setupError(other), other, 'the server wording is better than any guess here');
  assert.equal(setupError(null), null);
  assert.equal(setupOver({ status: 404 }), true);
  assert.equal(setupOver({ status: 401 }), false);
});

test('safeNext still refuses /signup as a landing target, as it refuses /login', () => {
  assert.equal(safeNext('/signup'), null);
  assert.equal(safeNext('/signup?token=x'), null);
  assert.equal(safeNext('/login'), null);
  assert.equal(safeNext('/p/web/pipelines'), '/p/web/pipelines');
});
