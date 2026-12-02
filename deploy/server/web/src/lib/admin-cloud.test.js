// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { AUTH, connectionBody } from './admin.js';

const form = (over) => ({
  kind: 'cloud',
  name: 'prod-aws',
  provider: 'aws',
  defaultRegion: '',
  ambient: false,
  accessKeyId: 'AKIA',
  secretAccessKey: 's',
  sessionToken: '',
  roleArn: '',
  externalId: '',
  tenantId: 't',
  clientId: 'c',
  clientSecret: 'cs',
  subscriptionId: '',
  userOcid: 'u',
  tenancyOcid: 'tn',
  fingerprint: 'fp',
  privateKey: 'KEY',
  ...over,
});

test('cloud is a kind with a single method', () => {
  assert.deepEqual(AUTH.cloud, ['cloud']);
});

test('a new aws connection sends provider and only the non-empty aws fields', () => {
  const body = connectionBody(null, form(), 'p');
  assert.equal(body.kind, 'cloud');
  assert.equal(body.provider, 'aws');
  assert.equal(body.url, undefined); // cloud has no URL
  assert.deepEqual(body.auth, { cloud: { accessKeyId: 'AKIA', secretAccessKey: 's' } });
});

test('a default region is trimmed and sent; empty is omitted', () => {
  assert.equal(connectionBody(null, form({ defaultRegion: '  ap-southeast-1 ' }), 'p').defaultRegion, 'ap-southeast-1');
  assert.equal(connectionBody(null, form(), 'p').defaultRegion, undefined);
});

test('azure sends only azure fields; oci sends only oci fields', () => {
  assert.deepEqual(connectionBody(null, form({ provider: 'azure' }), 'p').auth, { cloud: { tenantId: 't', clientId: 'c', clientSecret: 'cs' } });
  assert.deepEqual(connectionBody(null, form({ provider: 'oci' }), 'p').auth, {
    cloud: { userOcid: 'u', tenancyOcid: 'tn', fingerprint: 'fp', privateKey: 'KEY' },
  });
});

test('ambient stores no credentials', () => {
  assert.deepEqual(connectionBody(null, form({ ambient: true }), 'p').auth, { cloud: { ambient: true } });
});

test('an edit never resends the provider and sends the region only when it changed', () => {
  const conn = { name: 'prod-aws', provider: 'aws', defaultRegion: 'ap-southeast-1' };
  const unchanged = connectionBody(conn, form({ defaultRegion: 'ap-southeast-1', replaceAuth: false }), 'p');
  assert.equal(unchanged.provider, undefined);
  assert.equal(unchanged.defaultRegion, undefined);
  const changed = connectionBody(conn, form({ defaultRegion: 'us-east-1', replaceAuth: false }), 'p');
  assert.equal(changed.defaultRegion, 'us-east-1');
  assert.equal(changed.provider, undefined);
});
