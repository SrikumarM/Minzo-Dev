// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { compareVersions, MAX_UPLOAD, newestFirst, parseName, uploadError, VERSION_MAX } from './agentVersions.js';

// The same table internal/server/api/agentnames_test.go runs, so a name the browser lets through
// and the server refuses, or the other way round, fails here.
test('parseName accepts the five names', () => {
  assert.deepEqual(parseName('minzo-client-linux-amd64-1.4.0'), {
    version: '1.4.0',
    kind: 'binary',
    os: 'linux',
    arch: 'amd64',
    name: 'minzo-client-linux-amd64',
  });
  assert.equal(parseName('minzo-client-linux-amd64-2').version, '2');
  assert.equal(parseName('minzo-client-linux-amd64-1.2.3.4').version, '1.2.3.4');
  assert.equal(parseName('minzo-client-linux-amd64-1.4.0-rc1').version, '1.4.0-rc1');
  assert.equal(parseName('minzo-client-windows-amd64-1.4.0.exe').os, 'windows');
  assert.equal(parseName('minzo-client-linux-amd64-1.4.0.tar.gz').kind, 'package');
  assert.equal(parseName('install-agent-1.4.0.sh').kind, 'script');
  assert.equal(parseName('install-agent-1.4.0.ps1').os, 'windows');
});

test('parseName refuses everything else', () => {
  for (const name of [
    '',
    '..',
    'minzo-client-linux-amd64-..',
    'minzo-client-linux-amd64-1.4.0/..',
    'minzo-client-linux-amd64-%2e%2e',
    'minzo-client-linux-amd64-1%2e4%2e0',
    'minzo-client-linux-amd64-1.4.0/evil',
    '../minzo-client-linux-amd64-1.4.0',
    'minzo-client-linux-amd64-1.4.0\\evil',
    // Two readings with a dot allowed in the suffix; neither is accepted.
    'minzo-client-linux-amd64-1.4.0-rc.1.tar.gz',
    'minzo-client-linux-amd64-1.4.0-rc.1',
    'minzo-client-linux-amd64',
    'minzo-client-linux-amd64-',
    'minzo-client-linux-amd64-v1.4.0',
    'minzo-client-linux-amd64-1.4.0.deb',
    'minzo-client-darwin-arm64-1.4.0',
    'minzo-client-linux-amd64-1.4.0.exe',
    'minzo-client-windows-amd64-1.4.0',
    'install-agent-1.4.0.sh.sh',
    'install-agent-1.4.0.bat',
    'minzo-client-linux-amd64-1.2.3.4.5',
    'minzo-client-linux-amd64-1.4.0-rc1-2',
    'minzo-client-linux-amd64-' + '1'.repeat(VERSION_MAX + 1),
  ]) {
    assert.equal(parseName(name), null, `${name} was accepted`);
  }
});

test('compareVersions orders by the leading numbers', () => {
  assert.ok(compareVersions('1.2.9', '1.2.10') < 0);
  assert.ok(compareVersions('1.2.10', '1.2.9') > 0);
  assert.equal(compareVersions('1.0.0', '1.0.0'), 0);
  assert.equal(compareVersions('1.0', '1.0.0'), 0);
  assert.ok(compareVersions('1.0', '1.0.1') < 0);
  assert.ok(compareVersions('dev', '1.0.0') < 0);
  assert.ok(compareVersions('2.0.0', '1.9.9') > 0);
  // A release candidate compares by its number, as the server's own comparison does.
  assert.equal(compareVersions('1.2.3-rc1', '1.2.3'), 0);
  assert.ok(compareVersions('1.2.2-rc1', '1.2.3') < 0);
});

test('uploadError names the reason a file cannot be uploaded', () => {
  assert.equal(uploadError({ name: 'minzo-client-linux-amd64-1.4.0', size: 10 }), null);
  assert.match(uploadError({ name: 'minzo-server', size: 10 }), /is not one of/);
  assert.match(uploadError({ name: 'minzo-client-linux-amd64-1.4.0', size: 0 }), /is empty/);
  assert.match(uploadError({ name: 'minzo-client-linux-amd64-1.4.0', size: MAX_UPLOAD + 1 }), /larger than 256 MiB/);
});

test('newestFirst orders by version, not by upload time', () => {
  // The API returns newest upload first; 1.4.1 was uploaded after 1.5.0 but is not newer.
  const items = [{ version: '1.4.1' }, { version: '1.5.0' }, { version: '1.10.0' }];
  assert.deepEqual(newestFirst(items).map((v) => v.version), ['1.10.0', '1.5.0', '1.4.1']);
  // Versions that compare equal keep the order they came in, which is the tie the server breaks
  // by created_at, so the dialog's default and the server's choice agree.
  const tied = [{ version: '1.4.0' }, { version: '1.4.0-rc1' }];
  assert.deepEqual(newestFirst(tied).map((v) => v.version), ['1.4.0', '1.4.0-rc1']);
  assert.deepEqual(newestFirst(undefined), []);
});
