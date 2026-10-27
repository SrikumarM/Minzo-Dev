// SPDX-License-Identifier: Apache-2.0
//
// Chip: a status chip, the lamp and a word on the status's tint, so colour is never the only
// signal. Props: lamp (a lamp name of Icon.jsx: succeeded, failed, waiting, disabled...),
// children (the word, sentence case: "Active", "Expired").
import { Icon, TONE } from './Icon.jsx';

const FILL = {
  ok: 'bg-ok-tint text-ok',
  warn: 'bg-warn-tint text-warn',
  bad: 'bg-bad-tint text-bad',
  wait: 'bg-wait-tint text-wait',
  live: 'bg-live-tint text-live',
  idle: 'bg-tint text-ink-2',
};

export function Chip({ lamp, children }) {
  return (
    <span className={`inline-flex items-center gap-1.5 rounded-chip px-[7px] py-px text-xs font-semibold whitespace-nowrap ${FILL[TONE[lamp] ?? 'idle']}`}>
      <Icon name={lamp} size={13} />
      {children}
    </span>
  );
}
