// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { EVENTS, channelBody, deliveryLine, eventLabel, recipientsOf, subscriptionBody, testResult } from './notifications.js';
import { sidebar } from './nav.js';
import { match } from './router.js';

test('recipients split on commas, semicolons, spaces and lines', () => {
  assert.deepEqual(recipientsOf('a@x.io, b@x.io;c@x.io\nd@x.io  \n'), ['a@x.io', 'b@x.io', 'c@x.io', 'd@x.io']);
  assert.deepEqual(recipientsOf(''), []);
});

test('a new slack channel sends its kind and URL; an edit sends the URL only when replaced', () => {
  const f = { kind: 'slack', name: ' Chat ', url: ' https://hooks.slack.com/x ', chatId: '', replaceUrl: true, recipients: '', enabled: true };
  assert.deepEqual(channelBody(null, f), { name: 'Chat', enabled: true, kind: 'slack', url: 'https://hooks.slack.com/x' });
  const edit = channelBody({ id: 1 }, { ...f, replaceUrl: false, url: '' });
  assert.deepEqual(edit, { name: 'Chat', enabled: true });
  assert.equal('kind' in edit, false, 'the kind never changes');
});

test('a telegram channel sends its bot token as botToken, and its chat id', () => {
  const f = { kind: 'telegram', name: 'TG', url: ' 1:abc ', chatId: ' -100 ', replaceUrl: true, recipients: '', enabled: true };
  assert.deepEqual(channelBody(null, f), { name: 'TG', enabled: true, kind: 'telegram', chatId: '-100', botToken: '1:abc' });
  assert.deepEqual(channelBody({ id: 1 }, { ...f, replaceUrl: false }), { name: 'TG', enabled: true, chatId: '-100' });
});

test('an email channel sends its recipients and no URL; a personal one its events in order', () => {
  const f = { kind: 'email', name: 'Mail', url: 'https://x', chatId: '', replaceUrl: true, recipients: 'a@x.io\nb@x.io', enabled: false };
  assert.deepEqual(channelBody(null, f), { name: 'Mail', enabled: false, kind: 'email', recipients: ['a@x.io', 'b@x.io'] });
  assert.deepEqual(channelBody(null, { ...f, events: ['approval.waiting', 'run.failed'] }).events, ['run.failed', 'approval.waiting']);
});

test('a subscription keeps the order of the events and null for the whole project', () => {
  const body = subscriptionBody({ channelId: '3', pipelineId: '', events: ['agent.offline', 'run.failed'] });
  assert.deepEqual(body, { channelId: 3, pipelineId: null, events: ['run.failed', 'agent.offline'] });
  assert.equal(subscriptionBody({ channelId: '3', pipelineId: '9', events: [] }).pipelineId, 9);
});

test('every event has a label and a hint, and the labels are the words the screen uses', () => {
  assert.deepEqual(
    EVENTS.map((e) => e.id),
    ['run.failed', 'run.succeeded', 'approval.waiting', 'deployment.finished', 'agent.offline'],
  );
  assert.ok(EVENTS.every((e) => e.label && e.hint));
  assert.equal(eventLabel('run.failed'), 'Run failed');
  assert.equal(eventLabel('run.exploded'), 'run.exploded');
});

test('the delivery line says what happened to the last message', () => {
  assert.deepEqual(deliveryLine({ delivery: { pending: 0, lastOk: null } }), { lamp: null, label: 'Nothing sent yet', waiting: '' });
  assert.equal(deliveryLine({ delivery: { pending: 2, lastOk: true, lastAt: 'T' } }).waiting, '2 waiting to be sent');
  const failed = deliveryLine({ delivery: { pending: 0, lastOk: false, lastError: 'the webhook answered 404' } });
  assert.deepEqual([failed.lamp, failed.label, failed.detail], ['failed', 'Last message failed', 'the webhook answered 404']);
});

test('a test result is its sentence or the receiver error', () => {
  assert.deepEqual(testResult({ ok: true }), { ok: true, text: 'Test message sent.' });
  assert.deepEqual(testResult({ ok: false, error: 'the webhook answered 400' }), { ok: false, text: 'the webhook answered 400' });
  assert.equal(testResult({ ok: false }).ok, false);
});

test('Notifications sits in Project settings after Library, for a caller who can view it', () => {
  const catalogue = [
    { id: 'connections.view', screen: 'Connections', judged: 'project' },
    { id: 'variablegroups.view', screen: 'Library', judged: 'project' },
    { id: 'notifications.view', screen: 'Notifications', judged: 'project' },
  ];
  const all = { global: { 'connections.view': 'all', 'variablegroups.view': 'all', 'notifications.view': 'all' }, projects: {} };
  const items = sidebar(catalogue, all, 'web').groups.find((g) => g.id === 'settings').items;
  assert.deepEqual(
    items.map((i) => [i.label, i.href]),
    [['Connections', '/p/web/connections'], ['Library', '/p/web/library'], ['Notifications', '/p/web/notifications']],
  );
  const without = { global: { 'connections.view': 'all' }, projects: {} };
  assert.equal(sidebar(catalogue, without, 'web').groups.find((g) => g.id === 'settings').items.length, 1);
  assert.deepEqual(match('/p/web/notifications'), { name: 'notifications', params: { project: 'web' } });
});
