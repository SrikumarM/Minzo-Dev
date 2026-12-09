// SPDX-License-Identifier: Apache-2.0
//
// Chip: a status chip, the lamp and a word on the status's tint, so colour is never the only
// signal. Props: lamp (a lamp name of Icon.jsx: succeeded, failed, waiting, disabled...),
// children (the word, sentence case: "Active", "Expired").
import { Icon } from './Icon.jsx';

// FILL: the lamp's own colour on a 12% wash of it.
const FILL = {
  succeeded: 'bg-st-succeeded/12 text-st-succeeded',
  issues: 'bg-st-issues/12 text-st-issues',
  failed: 'bg-st-failed/12 text-st-failed',
  canceled: 'bg-st-canceled/12 text-st-canceled',
  running: 'bg-st-running/12 text-st-running',
  queued: 'bg-st-queued/12 text-st-queued',
  held: 'bg-st-held/12 text-st-held',
  waiting: 'bg-st-waiting/12 text-st-waiting',
  skipped: 'bg-st-skipped/12 text-st-skipped',
  idle: 'bg-st-idle/12 text-st-idle',
  busy: 'bg-st-busy/12 text-st-busy',
  offline: 'bg-st-offline/12 text-st-offline',
  disabled: 'bg-st-disabled/12 text-st-disabled',
  unknown: 'bg-st-unknown/12 text-st-unknown',
};

export function Chip({ lamp, children }) {
  return (
    <span className={`inline-flex items-center gap-1.5 rounded-chip px-[7px] py-px text-xs font-semibold whitespace-nowrap ${FILL[lamp] ?? FILL.unknown}`}>
      <Icon name={lamp} size={13} />
      {children}
    </span>
  );
}
