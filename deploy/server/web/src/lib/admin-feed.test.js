// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { AUTH, connectionBody } from './admin.js';

const blank = { name: 'npm-internal', url: 'https://feeds.example.internal/npm/', method: 'token', token: 't', username: '', password: '',
  replaceAuth: false, webhookSecret: 's', replaceSecret: false, triggerMode: 'webhook', pollIntervalSeconds: '60', reportStatus: true };

test('a package-feed connection takes a token or a user name and password, and no git fields', () => {
  assert.deepEqual(AUTH['package-feed'], ['token', 'basic']);
  assert.deepEqual(connectionBody(null, { ...blank, kind: 'package-feed' }, 'platform'), {
    project: 'platform', kind: 'package-feed', name: 'npm-internal', url: 'https://feeds.example.internal/npm/', auth: { token: 't' },
  });
  assert.deepEqual(connectionBody(null, { ...blank, kind: 'package-feed', method: 'basic', username: 'u', password: 'p' }, 'platform'), {
    project: 'platform', kind: 'package-feed', name: 'npm-internal', url: 'https://feeds.example.internal/npm/', auth: { username: 'u', password: 'p' },
  });
});
