// SPDX-License-Identifier: Apache-2.0
//
// Status: the lamp and its section 2 label in the lamp's colour; colour is never the only signal.
// Props: status, result, reason (waitingReason); compact hides the label visually and keeps it
// for screen readers and as the hover title (stage strips); size (lamp px, default 16).
import { statusOf } from '../lib/status.js';
import { Icon, TEXT, TONE } from './Icon.jsx';

export function Status({ status, result, reason, compact = false, size }) {
  const { label, lamp } = statusOf({ status, result, waitingReason: reason });
  return (
    <span className={`inline-flex items-center gap-[7px] font-semibold whitespace-nowrap ${TEXT[TONE[lamp] ?? 'idle']}`} title={compact ? label : undefined}>
      <Icon name={lamp} size={size} />
      <span className={compact ? 'sr-only' : undefined}>{label}</span>
    </span>
  );
}
