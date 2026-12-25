// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { AUTH, connectionBody } from './admin.js';

const form = (over) => ({ kind: 'winrm', method: 'basic', name: 'app03', url: 'winrm://app03.example', username: '.\\deploy', password: 'pw',
  winrmAuth: 'Negotiate', useHttps: true, thumbprint: '', knownHosts: 'h k', token: 't', ...over });

test('a winrm connection sends its account, authentication, transport and pin', () => {
  assert.deepEqual(AUTH.winrm, ['basic']);
  assert.deepEqual(connectionBody(null, form(), 'p').auth, { username: '.\\deploy', password: 'pw', authentication: 'Negotiate', useHttps: true });
  assert.deepEqual(connectionBody(null, form({ winrmAuth: 'Kerberos', thumbprint: ' AB12 ' }), 'p').auth,
    { username: '.\\deploy', password: 'pw', authentication: 'Kerberos', useHttps: true, thumbprint: 'AB12' });
  // Over HTTP a thumbprint left in the form is not sent: it pins an HTTPS certificate.
  assert.deepEqual(connectionBody(null, form({ useHttps: false, thumbprint: 'AB12' }), 'p').auth,
    { username: '.\\deploy', password: 'pw', authentication: 'Negotiate', useHttps: false });
  const body = connectionBody(null, form(), 'p');
  assert.equal(body.url, 'winrm://app03.example');
  assert.equal(body.triggerMode, undefined);
  assert.equal(connectionBody({ id: 1, name: 'app03', url: 'winrm://app03.example' }, form({ replaceAuth: false }), 'p').auth, undefined);
});
