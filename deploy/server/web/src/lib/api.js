// SPDX-License-Identifier: Apache-2.0
//
// The one fetch wrapper (KTD4). Every call sends X-Requested-With: minzo and rides on the session
// cookie. A failure throws ApiError; retry is true only for a network error or a 5xx.

import { noteServerTime } from './clock.js';

const handlers = { navigate() {}, passwordDue() {}, mfaDue() {}, here: () => '/' };

// configure sets how a 401 navigates, where the user is now, and what a password_change_required or
// mfa_enrolment_required does.
export function configure(h) {
  Object.assign(handlers, h);
}

// maintenance tells the shell, by the event minzo:maintenance, when the server starts or stops
// answering 503 maintenance during a database restore (ADR 0047), so it shows or hides its banner.
let inMaintenance = false;
function maintenance(on) {
  if (on === inMaintenance || typeof window === 'undefined') return;
  inMaintenance = on;
  window.dispatchEvent(new CustomEvent('minzo:maintenance', { detail: on }));
}

export class ApiError extends Error {
  constructor(status, code, message, diagnostics = []) {
    super(message);
    this.status = status;
    this.code = code;
    this.diagnostics = diagnostics;
    this.retry = status === 0 || status >= 500;
  }
}

// sentence turns a server message ("missing permission x") into UI copy ("Missing permission x.").
export const sentence = (m) => m.charAt(0).toUpperCase() + m.slice(1) + (/[.!?]$/.test(m) ? '' : '.');

// api sends body as JSON; a FormData or a File goes as it is, and the browser names its content type.
export async function api(path, { method = 'GET', body, signal } = {}) {
  const headers = { 'X-Requested-With': 'minzo' };
  const raw = body === undefined || body instanceof FormData || body instanceof Blob;
  if (!raw) headers['Content-Type'] = 'application/json';
  let res;
  const sentAt = Date.now();
  try {
    res = await fetch(path, { method, headers, body: raw ? body : JSON.stringify(body), signal });
  } catch (e) {
    // A caller (usePoll on cleanup) aborted this request: let the AbortError through so the poll
    // swallows it quietly, rather than reporting it as a lost connection and offering Retry.
    if (e?.name === 'AbortError' || signal?.aborted) throw e;
    throw new ApiError(0, 'network', 'Could not reach the server. Check the connection, then retry.');
  }
  const date = res.headers?.get?.('Date');
  if (date) noteServerTime(date, sentAt);
  const data = res.status === 204 ? null : await res.json().catch(() => null);
  if (res.ok) {
    maintenance(false);
    // The server did not make the change: other people must approve it first (ADR 0071).
    if (res.status === 202 && data?.approvalRequest) {
      const err = new ApiError(202, 'approval_needed', 'Sent for approval. It happens once another person approves it under Approval requests.');
      err.request = data.approvalRequest;
      throw err;
    }
    return data;
  }
  const e = data?.error ?? {};
  const message = e.message ? sentence(e.message) : `The server answered HTTP ${res.status}. Retry in a moment.`;
  const err = new ApiError(res.status, e.code ?? '', message, e.diagnostics ?? []);
  const here = handlers.here();
  // the sign-in calls answer 401 for a wrong password or code, which is not a lost session, and
  // neither is a wrong first-run setup token (ADR 0062)
  const signingIn = /^\/api\/(auth\/(login|mfa|sso|oidc\/)|setup)/.test(path);
  // /signup is the other screen a 401 is expected on: a fresh install answers it to GET /api/me,
  // and navigating away would replace the setup screen the install instructions point at.
  if (res.status === 401 && !signingIn && !here.startsWith('/login') && !here.startsWith('/signup')) {
    handlers.navigate('/login?next=' + encodeURIComponent(here));
  }
  if (res.status === 403 && err.code === 'password_change_required') handlers.passwordDue();
  if (res.status === 403 && err.code === 'mfa_enrolment_required') handlers.mfaDue();
  if (res.status === 503 && err.code === 'maintenance') maintenance(true);
  throw err;
}
