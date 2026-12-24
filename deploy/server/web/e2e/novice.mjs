// SPDX-License-Identifier: Apache-2.0
//
// Helpers for the novice flows only (flows/novice-mistakes.spec.js, flows/novice-chaos.spec.js):
// a zip builder, an API client signed in as a seeded user, and the page checks a confused user's
// every step must pass. It sits outside flows/ so Playwright does not collect it.
import { crc32 } from 'node:zlib';
import { seed } from './setup.mjs';

// ALL_4XX lets a flow make the server refuse things: Chromium logs every 4xx as a console error.
export const ALL_4XX = ['400 ', '401 ', '403 ', '404 ', '405 ', '409 ', '410 ', '413 ', '415 ', '422 ', '429 '];

// zip builds a stored (uncompressed) zip of {name: text}, every file at its root (as tasks.spec.js).
export function zip(files) {
  const locals = [];
  const centrals = [];
  let offset = 0;
  for (const [name, text] of Object.entries(files)) {
    const data = Buffer.from(text);
    const n = Buffer.from(name);
    const crc = crc32(data);
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4);
    local.writeUInt16LE(0x21, 12);
    local.writeUInt32LE(crc, 14);
    local.writeUInt32LE(data.length, 18);
    local.writeUInt32LE(data.length, 22);
    local.writeUInt16LE(n.length, 26);
    const central = Buffer.alloc(46);
    central.writeUInt32LE(0x02014b50, 0);
    central.writeUInt16LE(20, 4);
    central.writeUInt16LE(20, 6);
    central.writeUInt16LE(0x21, 14);
    central.writeUInt32LE(crc, 16);
    central.writeUInt32LE(data.length, 20);
    central.writeUInt32LE(data.length, 24);
    central.writeUInt16LE(n.length, 28);
    central.writeUInt32LE(offset, 42);
    locals.push(local, n, data);
    centrals.push(central, n);
    offset += 30 + n.length + data.length;
  }
  const dir = Buffer.concat(centrals);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(centrals.length / 2, 8);
  end.writeUInt16LE(centrals.length / 2, 10);
  end.writeUInt32LE(dir.length, 12);
  end.writeUInt32LE(offset, 16);
  return Buffer.concat([...locals, dir, end]);
}

// PNG is a real 1x1 picture, for "a picture renamed to .zip".
export const PNG = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==', 'base64');

// api is a request context signed in as user with the session the harness made, to check what the
// server stored without trusting the page.
export function api(playwright, user = 'admin') {
  const { sessions, sessionCookie } = seed();
  const headers = { 'X-Requested-With': 'minzo', Cookie: `${sessionCookie}=${sessions[user]}` };
  return playwright.request.newContext({ baseURL: 'http://localhost:8080', extraHTTPHeaders: headers });
}

// MARKUP and TEMPLATE are harmless strings a careless paste could carry; neither may take effect.
export const MARKUP = '<b>zqx</b>';
export const TEMPLATE = 'zq${7*7}zq';

// pageProblems returns what is wrong with the page as a user sees it: an empty app root, a stray
// "undefined", "NaN" or "[object Object]", a raw stack trace, typed markup that rendered, or a
// template that ran. Text in inputs, code and pre blocks is left out: the Guide documents code.
export function pageProblems(page) {
  return page.evaluate(() => {
    const out = [];
    const root = document.getElementById('root');
    if (!root || root.children.length === 0 || !root.innerText.trim()) out.push('the app root is empty');
    const skip = (el) => el.closest('pre, code, textarea, input, script, style, [contenteditable], .cm-editor');
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    for (let n = walker.nextNode(); n; n = walker.nextNode()) {
      const t = n.nodeValue;
      if (!t.trim() || !n.parentElement || skip(n.parentElement)) continue;
      if (!n.parentElement.getClientRects().length) continue;
      if (/\bundefined\b/.test(t)) out.push(`shows "undefined": ${t.trim().slice(0, 80)}`);
      if (/\bNaN\b/.test(t)) out.push(`shows "NaN": ${t.trim().slice(0, 80)}`);
      if (t.includes('[object Object]')) out.push(`shows "[object Object]": ${t.trim().slice(0, 80)}`);
      if (/\n\s+at \S+ \(|\bat \S+ \((https?:|webpack|\/assets\/)/.test(t)) out.push(`shows a stack trace: ${t.trim().slice(0, 80)}`);
      if (t.includes('zq49zq')) out.push(`a typed template ran: ${t.trim().slice(0, 80)}`);
    }
    for (const b of document.querySelectorAll('b')) if (b.textContent === 'zqx') out.push('typed <b> markup rendered as bold');
    return out;
  });
}

// watch collects page errors and console errors that are not a 4xx network log, for checks after
// each step.
export function watch(page) {
  const errors = [];
  page.on('pageerror', (e) => errors.push(`pageerror: ${e.message}`));
  page.on('console', (m) => {
    if (m.type() !== 'error') return;
    if (/status of 4\d\d/.test(m.text())) return;
    errors.push(`console: ${m.text()}`);
  });
  return errors;
}
