// SPDX-License-Identifier: Apache-2.0
//
// The code editor's text size in px: a per-browser view preference (localStorage, not synced to the
// server), so a cramped screen can zoom the editor without zooming the whole page. Pure helpers, so
// the clamp and step are tested without React; CodeEditor holds the React state and drives the
// --cm-font-size CSS variable from it.
export const ZOOM_MIN = 9;
export const ZOOM_MAX = 24;
export const ZOOM_DEFAULT = 12.5;
const KEY = 'mz.editorZoom';

export const clampZoom = (px) => Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, px));
// One step is 1px, rounded to a whole px so repeated zooms stay on clean sizes, kept in range.
export const stepZoom = (px, dir) => clampZoom(Math.round(px) + dir);

export function loadZoom() {
  try {
    const n = parseFloat(localStorage.getItem(KEY));
    return Number.isFinite(n) ? clampZoom(n) : ZOOM_DEFAULT;
  } catch {
    return ZOOM_DEFAULT;
  }
}

export function saveZoom(px) {
  try {
    localStorage.setItem(KEY, String(px));
  } catch {
    // Storage blocked (private mode, or disabled): zoom still works for this session.
  }
}
