// SPDX-License-Identifier: Apache-2.0
//
// Chip: a status chip, the lamp and a word on the status's pale tint, so colour is never the only
// signal (R6). Props: lamp (a lamp name of Icon.jsx: succeeded, failed, waiting, disabled...),
// children (the word, sentence case: "Active", "Expired").
import { Icon } from './Icon.jsx';

const TONE = { succeeded: 'green', idle: 'green', issues: 'amber', held: 'amber', waiting: 'amber', failed: 'red', offline: 'red' };

export function Chip({ lamp, children }) {
  return (
    <span className={`chip chip-${TONE[lamp] ?? 'neutral'}`}>
      <Icon name={lamp} />
      {children}
    </span>
  );
}
