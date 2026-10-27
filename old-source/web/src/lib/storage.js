// SPDX-License-Identifier: Apache-2.0
//
// The one door to localStorage (docs/web-ui.md "Sidebar state"): read and write never throw, so a
// page still renders when browser storage is blocked, full or holds bad JSON. read returns the
// stored value parsed, or null when there is none or it cannot be read.

export function read(key, store) {
  try {
    return JSON.parse((store ?? localStorage).getItem(key));
  } catch {
    return null;
  }
}

export function write(key, value, store) {
  try {
    (store ?? localStorage).setItem(key, JSON.stringify(value));
  } catch {
    // blocked or full: the state lasts until the page is closed
  }
}
