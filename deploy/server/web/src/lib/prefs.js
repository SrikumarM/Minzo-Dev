// SPDX-License-Identifier: Apache-2.0
//
// A user's preferences (ADR 0045, GET/PUT /api/me/preferences) and where the rest of the SPA reads
// them: `settings` is the one live copy, set when the session loads and when Preferences saves.
// Pure but for apply(), which writes the root element's attributes; node --test loads the rest.
import { read, write } from './storage.js';
import { fontFamily } from './branding.js';

export const DEFAULTS = {
  theme: 'system',
  font: 'org',
  textSize: 'default',
  motion: 'system',
  timeZone: '',
  timeFormat: 'auto',
  timestamps: 'relative',
  dateFormat: 'medium',
  landingPage: 'dashboard',
  defaultProject: '',
  logWrap: true,
  logTimestamps: false,
  logFontSize: 'normal',
  sidebarCollapsed: false,
  pageSize: 10,
};

// The values each choice may take; the server refuses any other, and normalize drops one it meets.
export const CHOICES = {
  theme: ['system', 'light', 'dark'],
  font: ['org', 'geist', 'montserrat', 'system'],
  // The effective value is resolved against the org default on the server, so it is always concrete
  // here (no 'org' sentinel), like theme.
  textSize: ['xsmall', 'small', 'compact', 'default', 'large'],
  motion: ['system', 'reduce', 'full'],
  timeFormat: ['auto', '12h', '24h'],
  timestamps: ['relative', 'absolute'],
  dateFormat: ['medium', 'iso', 'dmy', 'mdy'],
  landingPage: ['dashboard', 'pipelines', 'overview'],
  logFontSize: ['small', 'normal', 'large'],
  pageSize: [10, 50, 100],
};

const LOG_PX = { small: '11.5px', normal: '12.5px', large: '14.5px' };
// Text size zooms the whole page (text, spacing, fields, icons) like the browser's own zoom, on
// its steps: Small looks like the browser at 75%.
const UI_ZOOM = { xsmall: '0.67', small: '0.75', compact: '0.9', default: '1', large: '1.1' };
const KEY = 'ci.prefs';

// normalize returns raw as a complete preferences object: a missing, mistyped or unknown value is
// the default.
export function normalize(raw) {
  const o = raw && typeof raw === 'object' ? raw : {};
  const out = {};
  for (const [k, d] of Object.entries(DEFAULTS)) {
    const v = o[k];
    const ok = typeof v === typeof d && (!CHOICES[k] || CHOICES[k].includes(v));
    out[k] = ok ? v : d;
  }
  return out;
}

// settings is what Time, the log view, the run lists and the landing page read.
export const settings = { ...DEFAULTS };

// use makes p the live preferences, applies the look to the page and keeps a copy for the next
// first paint; it returns the normalized object.
export function use(p) {
  Object.assign(settings, normalize(p));
  apply(settings);
  write(KEY, settings);
  return { ...settings };
}

// cached applies the copy the last visit kept, before the server answers, so the page does not
// flash the wrong theme.
export function cached() {
  const c = read(KEY);
  if (c) {
    Object.assign(settings, normalize(c));
    apply(settings);
  }
}

// attrs are the root element's data attributes for p: "system" leaves the attribute off, so the
// operating system decides in app.css.
export function attrs(p) {
  return { 'data-theme': p.theme === 'system' ? null : p.theme, 'data-motion': p.motion === 'system' ? null : p.motion };
}

function apply(p) {
  if (typeof document === 'undefined') return;
  const root = document.documentElement;
  for (const [k, v] of Object.entries(attrs(p))) {
    if (v) root.setAttribute(k, v);
    else root.removeAttribute(k);
  }
  root.style.setProperty('--log-size', LOG_PX[p.logFontSize]);
  const zoom = UI_ZOOM[p.textSize] || '1';
  root.style.zoom = zoom;
  root.style.setProperty('--zoom', zoom);
  // A personal font overrides the branding's; "org" (the default) leaves the branding font in place.
  const fam = p.font && p.font !== 'org' ? fontFamily(p.font) : null;
  if (fam) root.style.setProperty('--font-sans', fam);
  else root.style.removeProperty('--font-sans');
}
