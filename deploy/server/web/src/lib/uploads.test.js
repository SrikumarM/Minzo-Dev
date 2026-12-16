// SPDX-License-Identifier: Apache-2.0
import test, { beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { clearUploads, finished, isActive, startUploads, titleOf, uploads, wordOf } from './uploads.js';

// A stand-in for the browser's XMLHttpRequest: the test plays the network.
let sent = [];
globalThis.XMLHttpRequest = class {
  upload = {};
  headers = {};
  open(method, url) {
    Object.assign(this, { method, url });
  }
  setRequestHeader(k, v) {
    this.headers[k] = v;
  }
  send(body) {
    this.body = body;
    sent.push(this);
  }
  abort() {
    this.aborted = true;
  }
  answer(status, body) {
    this.status = status;
    this.responseText = typeof body === 'string' ? body : JSON.stringify(body);
    this.upload.onload();
    this.onload();
  }
};
const agent = (name, version = '1.4.2') => ({ kind: 'agent', name, version, size: 1000, url: `/api/agent-versions/${name}`, type: 'application/octet-stream', file: name });
const states = () => uploads().map((i) => i.state);

beforeEach(() => {
  clearUploads();
  sent = [];
});

test('files go one after another, each with its own percent', () => {
  const before = finished('agent');
  startUploads([agent('a'), agent('b')]);
  assert.deepEqual(states(), ['sending', 'waiting']);
  assert.equal(sent.length, 1);
  assert.deepEqual([sent[0].method, sent[0].url, sent[0].headers['X-Requested-With'], sent[0].headers['Content-Type']], ['POST', '/api/agent-versions/a', 'minzo', 'application/octet-stream']);
  sent[0].upload.onprogress({ loaded: 750 });
  assert.equal(wordOf(uploads()[0]), '75%');
  sent[0].upload.onprogress({ loaded: 1000 });
  assert.equal(wordOf(uploads()[0]), '99%'); // not all is done until the server answers
  sent[0].upload.onload();
  assert.equal(wordOf(uploads()[0]), 'Checking');
  sent[0].answer(201, {});
  assert.deepEqual(states(), ['done', 'sending']);
  assert.equal(titleOf(uploads()), 'Uploading version 1.4.2');
  sent[1].answer(201, {});
  assert.equal(isActive(uploads()), false);
  assert.equal(titleOf(uploads()), 'Version 1.4.2 uploaded');
  assert.equal(finished('agent'), before + 2);
});

test('a refused file says why and the next one still goes', () => {
  startUploads([agent('a'), agent('b')]);
  sent[0].answer(422, { error: { code: 'invalid', message: 'the file is not a Linux program' } });
  assert.equal(wordOf(uploads()[0]), 'Refused');
  assert.equal(uploads()[0].error.message, 'The file is not a Linux program.');
  sent[1].answer(201, {});
  assert.equal(titleOf(uploads()), '1 of 2 files uploaded');
  // the same file again takes the place of its failure, and the finished one leaves
  startUploads([agent('a')]);
  assert.deepEqual(uploads().map((i) => [i.name, i.state]), [['a', 'sending']]);
});

test('a lost connection and an answer that is not JSON are failures in words', () => {
  startUploads([agent('a'), agent('b')]);
  sent[0].onerror();
  assert.equal(wordOf(uploads()[0]), 'Failed');
  sent[1].answer(502, '<html>bad gateway</html>');
  assert.equal(uploads()[1].error.message, 'The server answered HTTP 502.');
});

test('files added while one goes join it, and clearing breaks off', () => {
  startUploads([agent('a')]);
  startUploads([{ ...agent('x.zip'), kind: 'task', version: undefined }]);
  assert.deepEqual(states(), ['sending', 'waiting']);
  assert.equal(titleOf(uploads()), 'Uploading 2 files');
  clearUploads();
  assert.deepEqual([uploads().length, sent[0].aborted, sent.length], [0, true, 1]);
  sent[0].onload(); // a late answer changes nothing
  assert.equal(uploads().length, 0);
});

test('a task import names the task', () => {
  const task = { ...agent('deploy.zip'), kind: 'task', version: undefined };
  startUploads([task]);
  assert.equal(titleOf(uploads()), 'Importing a task');
  sent[0].answer(201, { name: 'deploy-iis', version: '1.2.0' });
  assert.equal(titleOf(uploads()), 'Task deploy-iis 1.2.0 imported');
  startUploads([task]);
  sent[1].answer(409, { error: { code: 'exists', message: 'already imported' } });
  assert.equal(titleOf(uploads()), 'The task was not imported');
});
