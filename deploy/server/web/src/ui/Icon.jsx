// SPDX-License-Identifier: Apache-2.0
//
// Icon: a status lamp, drawn inline (no image request). A filled disc with a knocked-out mark is
// a settled state; a ring is a state still open; three dots that chase each other are running, under
// reduced motion too (app.css .lamp-spin).
// Props: name, a lamp from lib/status.js (succeeded, issues, failed, canceled, running, queued,
// held, waiting, skipped, idle, busy, offline, disabled, unknown); size (px, default 16).
// Decorative: the label is beside it. data-lamp names the lamp for the stage graph and the flows.
// TEXT gives each lamp its own colour (app.css --st-*), for Status and Chip.

const MARKS = {
  check: 'M4.6 8.2l2.4 2.4 4.4-4.8',
  cross: 'M5.3 5.3l5.4 5.4M10.7 5.3l-5.4 5.4',
  bang: 'M8 4.4v4.2M8 11.4v.1',
  bars: 'M6.2 5v6M9.8 5v6',
  slash: 'M4.4 11.6l7.2-7.2',
  dash: 'M5 8h6',
};

const LAMPS = {
  succeeded: ['disc', 'check'],
  issues: ['disc', 'bang'],
  failed: ['disc', 'cross'],
  canceled: ['ring', 'slash'],
  running: ['dots'],
  queued: ['dashed'],
  held: ['disc', 'bars'],
  waiting: ['ring', 'bars'],
  skipped: ['ring', 'dash'],
  idle: ['disc', 'check'],
  busy: ['dots'],
  offline: ['disc', 'cross'],
  disabled: ['ring', 'dash'],
  unknown: ['ring'],
};

export const TEXT = {
  succeeded: 'text-st-succeeded',
  issues: 'text-st-issues',
  failed: 'text-st-failed',
  canceled: 'text-st-canceled',
  running: 'text-st-running',
  queued: 'text-st-queued',
  held: 'text-st-held',
  waiting: 'text-st-waiting',
  skipped: 'text-st-skipped',
  idle: 'text-st-idle',
  busy: 'text-st-busy',
  offline: 'text-st-offline',
  disabled: 'text-st-disabled',
  unknown: 'text-st-unknown',
};

export function Icon({ name, size = 16 }) {
  const [base, mark] = LAMPS[name] ?? LAMPS.unknown;
  const knock = base === 'disc';
  return (
    <svg
      data-lamp={name}
      className={`shrink-0 ${TEXT[name] ?? TEXT.unknown}`}
      viewBox="0 0 16 16"
      width={size}
      height={size}
      aria-hidden="true"
      focusable="false"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      {knock && <circle cx="8" cy="8" r="7" fill="currentColor" stroke="none" />}
      {base === 'ring' && <circle cx="8" cy="8" r="6.2" />}
      {base === 'dashed' && <circle cx="8" cy="8" r="6.2" strokeDasharray="2.6 2.4" />}
      {base === 'dots' &&
        (size < 20 ? (
          // too small for dots that bunch up: thicker ones turn together, a fixed distance apart
          <g className="lamp-spin" fill="currentColor" stroke="none">
            <circle cx="8" cy="2.7" r="2.45" />
            <circle cx="8" cy="2.7" r="1.95" transform="rotate(-56 8 8)" />
            <circle cx="8" cy="2.7" r="1.45" transform="rotate(-112 8 8)" />
          </g>
        ) : (
          [1.87, 1.47, 1.07].map((r) => <circle key={r} className="lamp-spin" cx="8" cy="2.4" r={r} fill="currentColor" stroke="none" />)
        ))}
      {MARKS[mark] && <path d={MARKS[mark]} className={knock ? 'stroke-on-ink' : undefined} />}
    </svg>
  );
}
