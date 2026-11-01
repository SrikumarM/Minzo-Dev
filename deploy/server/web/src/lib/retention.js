// SPDX-License-Identifier: Apache-2.0
//
// Retention policy forms (docs/web-ui.md, ADR 0037): the four policy fields as form text and as the
// request body, and the sentences that say what a policy does. Pure: node --test loads it.
import { bytes } from './run.js';

// FIELDS are the policy fields in form order. An empty form value inherits (null in the body); 0 is "no limit".
export const FIELDS = [
  { key: 'keepRuns', label: 'Keep the newest runs', unit: 'runs per pipeline', max: 100000 },
  { key: 'keepDays', label: 'Keep runs for', unit: 'days after they finish', max: 3650 },
  { key: 'cacheDays', label: 'Keep cache entries for', unit: 'days after they are saved', max: 3650 },
  { key: 'cacheMaxMb', label: 'Cache size limit', unit: 'MB per pipeline', max: 10000000 },
];

// toForm is the form text of a policy: '' for a field that inherits.
export const toForm = (policy) => Object.fromEntries(FIELDS.map((f) => [f.key, policy?.[f.key] == null ? '' : String(policy[f.key])]));

// toBody reads the form: {body} with null for an empty field, or {error} naming the first bad field.
export function toBody(form) {
  const body = {};
  for (const f of FIELDS) {
    const text = String(form[f.key] ?? '').trim();
    if (text === '') {
      body[f.key] = null;
      continue;
    }
    const n = Number(text);
    if (!Number.isInteger(n) || n < 0 || n > f.max) return { error: `${f.label} must be a whole number from 0 to ${f.max}, or empty to inherit.` };
    body[f.key] = n;
  }
  return { body };
}

const plural = (n, word) => `${n.toLocaleString('en-US')} ${word}${n === 1 ? '' : 's'}`;

// describe says what the run limits of an effective policy delete.
export function describe(eff) {
  const n = eff.keepRuns ?? 0;
  const d = eff.keepDays ?? 0;
  if (n === 0 && d === 0) return 'Every finished run is kept.';
  if (d === 0) return `A finished run is deleted when it is beyond the newest ${plural(n, 'run')} of its pipeline.`;
  if (n === 0) return `A finished run is deleted ${plural(d, 'day')} after it finishes.`;
  return `A finished run is deleted only when it is beyond the newest ${plural(n, 'run')} of its pipeline and finished more than ${plural(d, 'day')} ago.`;
}

// inheritWord is the placeholder of a field that inherits: "Inherits 30" or "Inherits no limit".
export const inheritWord = (v) => `Inherits ${v === 0 ? 'no limit' : v}`;

// previewSentence is the dry run's result line.
export function previewSentence(p) {
  if (p.count === 0) return 'This policy deletes no run now.';
  const count = p.capped ? `${p.count.toLocaleString('en-US')} or more runs` : plural(p.count, 'run');
  return `This policy deletes ${count} now, freeing ${bytes(p.artifactBytes)} of artifacts.`;
}
