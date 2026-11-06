// SPDX-License-Identifier: Apache-2.0
//
// QrCode draws text as a QR code (lib/qr.js): one SVG path, black on white in either theme so any
// camera reads it, with the four-module quiet zone. No image URL, so the page's CSP holds.
// Props: text, label (the accessible name), size (px, default 196).
import { useMemo } from 'react';
import { encode, path } from '../lib/qr.js';

export function QrCode({ text, label, size = 196 }) {
  const m = useMemo(() => encode(text), [text]);
  const n = m.length + 8;
  return (
    <svg role="img" aria-label={label} width={size} height={size} viewBox={`0 0 ${n} ${n}`} shapeRendering="crispEdges" className="rounded-ctl border border-rule">
      <rect width={n} height={n} fill="#fff" />
      <path d={path(m)} fill="#000" />
    </svg>
  );
}
