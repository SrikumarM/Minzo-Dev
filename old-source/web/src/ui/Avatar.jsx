// SPDX-License-Identifier: Apache-2.0
//
// Avatar: the initials of a name in a circle, tinted by a stable hash of the name from the status
// tones, so one person keeps one colour. No image assets. Props: name, size (px, default 20).
import { avatarTone, initials } from '../lib/pipelines.js';

const FILL = {
  live: 'bg-live-tint text-live',
  ok: 'bg-ok-tint text-ok',
  wait: 'bg-wait-tint text-wait',
  warn: 'bg-warn-tint text-warn',
  bad: 'bg-bad-tint text-bad',
  idle: 'bg-tint text-ink-2',
};

export function Avatar({ name, size = 20 }) {
  return (
    <span
      aria-hidden="true"
      title={name}
      style={{ width: size, height: size, fontSize: Math.max(9, Math.round(size * 0.45)) }}
      className={`inline-grid shrink-0 place-items-center rounded-full font-semibold leading-none ${FILL[avatarTone(name)]}`}
    >
      {initials(name)}
    </span>
  );
}
