// SPDX-License-Identifier: Apache-2.0
//
// The large uploads, agent files and task bundles, which go on while the user works on other pages.
// They live here, outside any screen: a popup calls startUploads and closes, ui/UploadCard.jsx shows
// uploads(), and a list reads itself again when finished(kind) moves. Files go one after another.
// XMLHttpRequest sends them, because fetch does not report how much of a body has been sent.
// An item is {id, kind ('agent' or 'task'), name, size, sent, state, error, result} and the url, type,
// file and version it was started with. Its state goes waiting, sending, checking (all bytes are sent,
// the server has not answered), then done or failed.
import { ApiError, sentence } from './api.js';

let items = [];
let count = { agent: 0, task: 0 };
let nextId = 0;
let current = null; // the XMLHttpRequest under way
const subs = new Set();

export const subscribe = (fn) => (subs.add(fn), () => subs.delete(fn));
export const uploads = () => items;
// finished is how many files of a kind the server has taken since the page was opened.
export const finished = (kind) => count[kind];

const active = (i) => i.state !== 'done' && i.state !== 'failed';
export const isActive = (list) => list.some(active);

// leaving asks before a reload or a closed tab, which would break the upload off.
const leaving = (e) => e.preventDefault();

function set(next) {
  const was = isActive(items);
  items = next;
  const now = isActive(items);
  if (now !== was) globalThis[now ? 'addEventListener' : 'removeEventListener']?.('beforeunload', leaving);
  for (const fn of subs) fn();
}
const patch = (id, p) => set(items.map((i) => (i.id === id ? { ...i, ...p } : i)));

// startUploads adds files to what is under way. After a finished batch only its failures stay on the
// card, and not the ones sent again now.
export function startUploads(files) {
  const again = new Set(files.map((f) => f.name));
  const kept = isActive(items) ? items : items.filter((i) => i.state === 'failed' && !again.has(i.name));
  set([...kept, ...files.map((f) => ({ ...f, id: ++nextId, sent: 0, state: 'waiting', error: null, result: null }))]);
  next();
}

// clearUploads empties the card and breaks off what is under way: Close, and the end of the session.
export function clearUploads() {
  const xhr = current;
  current = null;
  set([]);
  xhr?.abort();
}

function next() {
  const item = !current && items.find((i) => i.state === 'waiting');
  if (!item) return;
  const xhr = (current = new XMLHttpRequest());
  const end = (p) => {
    if (current !== xhr) return; // broken off by clearUploads
    current = null;
    if (p.state === 'done') count = { ...count, [item.kind]: count[item.kind] + 1 };
    patch(item.id, p);
    next();
  };
  const fail = (status, code, message) => end({ state: 'failed', error: new ApiError(status, code, message) });
  xhr.upload.onprogress = (e) => current === xhr && patch(item.id, { sent: Math.min(e.loaded, item.size) });
  xhr.upload.onload = () => current === xhr && patch(item.id, { sent: item.size, state: 'checking' });
  xhr.onerror = () => fail(0, 'network', 'Could not reach the server. Check the connection, then upload the file again.');
  xhr.onload = () => {
    let data = null;
    try {
      data = JSON.parse(xhr.responseText);
    } catch {
      // a proxy's page, not the server's answer: the status says enough
    }
    if (xhr.status >= 200 && xhr.status < 300) return end({ state: 'done', sent: item.size, result: data });
    fail(xhr.status, data?.error?.code ?? '', data?.error?.message ? sentence(data.error.message) : `The server answered HTTP ${xhr.status}.`);
  };
  patch(item.id, { state: 'sending' });
  xhr.open('POST', item.url);
  xhr.setRequestHeader('X-Requested-With', 'minzo');
  xhr.setRequestHeader('Content-Type', item.type);
  xhr.send(item.file);
}

// titleOf says in a few words what the card holds.
export function titleOf(list) {
  const n = list.length;
  const tasks = list.every((i) => i.kind === 'task');
  const versions = new Set(list.map((i) => i.version));
  const version = !tasks && list.every((i) => i.kind === 'agent') && versions.size === 1 ? [...versions][0] : null;
  if (isActive(list)) {
    if (tasks) return n === 1 ? 'Importing a task' : `Importing ${n} tasks`;
    return version ? `Uploading version ${version}` : `Uploading ${n} files`;
  }
  const bad = list.filter((i) => i.state === 'failed').length;
  if (bad) return n > 1 ? `${n - bad} of ${n} files uploaded` : tasks ? 'The task was not imported' : 'The file was not uploaded';
  if (tasks && n === 1) return `Task ${list[0].result?.name ?? list[0].name} ${list[0].result?.version ?? ''} imported`.replace('  ', ' ');
  return version ? `Version ${version} uploaded` : `${n} files uploaded`;
}

// wordOf is one file's status beside its name.
export function wordOf(i) {
  if (i.state === 'sending') return `${percentOf(i)}%`;
  if (i.state === 'failed') return i.error.retry ? 'Failed' : 'Refused';
  return { waiting: 'Waiting', checking: 'Checking', done: i.kind === 'task' ? 'Imported' : 'Uploaded' }[i.state];
}
// 100 is for a file the server has in full: one still going out reads 99 at most.
export const percentOf = (i) => (i.state === 'sending' ? Math.min(99, Math.floor((i.sent / Math.max(1, i.size)) * 100)) : i.state === 'waiting' ? 0 : 100);
