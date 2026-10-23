// SPDX-License-Identifier: Apache-2.0
//
// Status: the lamp and its section 2 label; colour is never the only signal (R4).
// Props: status, result, reason (waitingReason); compact hides the label visually and keeps it
// for screen readers and as the hover title (stage strips).
import { statusOf } from '../lib/status.js';
import { Icon } from './Icon.jsx';

export function Status({ status, result, reason, compact = false }) {
  const { label, lamp } = statusOf({ status, result, waitingReason: reason });
  return (
    <span className="status" title={compact ? label : undefined}>
      <Icon name={lamp} />
      <span className={compact ? 'sr-only' : undefined}>{label}</span>
    </span>
  );
}
