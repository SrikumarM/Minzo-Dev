// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { AUTH, connectionBody } from './admin.js';

const blank = { kind: 'kubernetes', name: 'prod', url: 'https://k8s.example.internal:6443', method: 'kubeconfig', token: '', username: '', password: '',
  kubeconfig: 'apiVersion: v1', caCert: '', insecure: false, replaceAuth: true, webhookSecret: '', replaceSecret: false, triggerMode: 'webhook',
  pollIntervalSeconds: '60', reportStatus: true };
const body = (f) => connectionBody(null, { ...blank, ...f }, 'platform').auth;

test('a kubernetes connection takes a kubeconfig, or a token with a CA certificate or insecure', () => {
  assert.deepEqual(AUTH.kubernetes, ['kubeconfig', 'token']);
  assert.deepEqual(connectionBody(null, blank, 'platform'), {
    project: 'platform', kind: 'kubernetes', name: 'prod', url: 'https://k8s.example.internal:6443', auth: { kubeconfig: 'apiVersion: v1' },
  });
  assert.deepEqual(body({ method: 'token', token: 't' }), { token: 't' });
  assert.deepEqual(body({ method: 'token', token: 't', caCert: 'PEM', insecure: true }), { token: 't', caCert: 'PEM' });
  assert.deepEqual(body({ method: 'token', token: 't', insecure: true }), { token: 't', insecure: true });
  assert.deepEqual(body({ kind: 'generic', method: 'token', token: 't', insecure: true }), { token: 't' });
  assert.deepEqual(connectionBody({ name: 'prod', url: blank.url }, { ...blank, method: 'token', token: 't' }, 'platform'), { auth: { token: 't' } });
});

test('a generic connection sends its headers with any auth, or alone', () => {
  assert.deepEqual(AUTH.generic, ['token', 'basic', 'headers']);
  assert.deepEqual(body({ kind: 'generic', method: 'token', token: 't', headers: 'X-Api-Key: k' }), { token: 't', headers: 'X-Api-Key: k' });
  assert.deepEqual(body({ kind: 'generic', method: 'headers', token: 't', headers: 'X-Api-Key: k' }), { headers: 'X-Api-Key: k' });
  assert.deepEqual(body({ kind: 'generic', method: 'token', token: 't', headers: '  ' }), { token: 't' });
  assert.deepEqual(body({ kind: 'kubernetes', method: 'token', token: 't', headers: 'X-A: b' }), { token: 't' });
});
