// SPDX-License-Identifier: Apache-2.0
//
// Icon: a 16px status lamp from docs/web-ui.md section 19, drawn inline (no image request).
// Props: name, a lamp from lib/status.js (succeeded, issues, failed, canceled, running, queued,
// held, waiting, skipped, idle, busy, offline, disabled, unknown). Decorative: the label is beside it.

const MARKS = {
  check: 'M4.75 8.25l2.25 2.25 4.25-4.5',
  cross: 'M5.5 5.5l5 5M10.5 5.5l-5 5',
  slash: 'M4.75 11.25l6.5-6.5',
  bars: 'M6.25 5v6M9.75 5v6',
  dash: 'M5 8h6',
};

const LAMPS = {
  succeeded: ['disc', 'check'],
  issues: ['ring', 'check'],
  failed: ['disc', 'cross'],
  canceled: ['ring', 'slash'],
  running: ['ring', 'half'],
  queued: ['dashed'],
  held: ['disc', 'bars'],
  waiting: ['ring', 'bars'],
  skipped: ['ring', 'dash'],
  idle: ['disc'],
  busy: ['ring', 'half'],
  offline: ['ring', 'cross'],
  disabled: ['ring', 'dash'],
  unknown: ['ring'],
};

export function Icon({ name }) {
  const [base, mark] = LAMPS[name] ?? LAMPS.unknown;
  return (
    <svg className={`lamp lamp-${name}`} viewBox="0 0 16 16" width="16" height="16" aria-hidden="true" focusable="false">
      {base === 'disc' ? <circle cx="8" cy="8" r="7" className="fill" /> : <circle cx="8" cy="8" r="6.25" className={base} />}
      {mark === 'half' && <path d="M8 1.75a6.25 6.25 0 0 1 0 12.5z" className="fill" />}
      {MARKS[mark] && <path d={MARKS[mark]} className={base === 'disc' ? 'mark knock' : 'mark'} />}
    </svg>
  );
}
