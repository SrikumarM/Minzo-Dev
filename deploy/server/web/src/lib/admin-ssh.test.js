// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { AUTH, connectionBody } from './admin.js';

const form = (over) => ({ kind: 'ssh', name: 'web1', url: 'ssh://web1.example:2222', username: 'deploy', password: 'pw', privateKey: 'KEY',
  passphrase: '', knownHosts: '', token: 't', ...over });

test('an ssh connection sends a key or a password, never both', () => {
  assert.deepEqual(AUTH.ssh, ['sshkey', 'basic']);
  assert.deepEqual(connectionBody(null, form({ method: 'sshkey' }), 'p').auth, { username: 'deploy', privateKey: 'KEY' });
  assert.deepEqual(connectionBody(null, form({ method: 'sshkey', passphrase: 'pp', knownHosts: 'h ssh-ed25519 AAAA' }), 'p').auth,
    { username: 'deploy', privateKey: 'KEY', passphrase: 'pp', knownHosts: 'h ssh-ed25519 AAAA' });
  assert.deepEqual(connectionBody(null, form({ method: 'basic', knownHosts: 'h k' }), 'p').auth, { username: 'deploy', password: 'pw', knownHosts: 'h k' });
  assert.deepEqual(connectionBody(null, form({ kind: 'registry', method: 'basic', knownHosts: 'h k' }), 'p').auth, { username: 'deploy', password: 'pw' });
  const body = connectionBody(null, form({ method: 'sshkey' }), 'p');
  assert.equal(body.triggerMode, undefined);
});
