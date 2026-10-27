// SPDX-License-Identifier: Apache-2.0
//
// The rule for the names a person types for a project, pool, environment or folder segment
// (ADR 0025 "Names that ignore case"): letters, digits, dots, underscores and hyphens, starting with
// a letter or digit, up to 64 characters. The server keeps the case typed and compares without it.

export const NAME_RE = /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/;
export const NAME_HINT = 'Letters, digits, dots, underscores and hyphens, starting with a letter or digit. Names ignore case.';
export const validName = (s) => NAME_RE.test(s);

// roleSlug proposes the immutable id for a role name: lower case, runs of other characters as one
// '_', starting with a letter, at most 64 characters (the server folds a role id to lower case and
// keeps ^[a-z][a-z0-9_]{0,63}$).
export const roleSlug = (name) =>
  name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^[^a-z]+/, '')
    .slice(0, 64)
    .replace(/_+$/, '');

// sameName compares two names the way the server does, ignoring case.
export const sameName = (a, b) => a.toLowerCase() === b.toLowerCase();
