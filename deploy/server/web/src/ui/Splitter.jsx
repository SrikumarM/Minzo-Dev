// SPDX-License-Identifier: Apache-2.0
//
// Splitter: the bar between two panes that a drag or the left and right arrow keys move; a double
// click puts the first width back. Put it at the left edge of the right pane (which is relative),
// inside a box marked data-split whose columns read the CSS variable --split (a percentage, unset by
// default) and clamp it. The width is kept in this browser under name. It works in shares of the
// box, so the page zoom of Text size does not matter.
// Props: name (the storage key), label (read to screen readers).
import { useLayoutEffect, useRef, useState } from 'react';
import { read, write } from '../lib/storage.js';

const MIN = 10;
const MAX = 80;
const valid = (n) => (typeof n === 'number' && n >= MIN && n <= MAX ? n : null);

export function Splitter({ name, label }) {
  const bar = useRef(null);
  const [share, setShare] = useState(() => valid(read(name))); // null: the box's own default width
  const box = () => bar.current.closest('[data-split]');
  const at = (x) => {
    const b = box().getBoundingClientRect();
    return Math.min(MAX, Math.max(MIN, ((x - b.left) / b.width) * 100));
  };
  useLayoutEffect(() => {
    if (share == null) box().style.removeProperty('--split');
    else box().style.setProperty('--split', `${share}%`);
  }, [share]);
  const move = (next) => {
    setShare(next);
    write(name, next);
  };
  const keys = (e) => {
    const step = { ArrowLeft: -2, ArrowRight: 2 }[e.key];
    if (!step) return;
    e.preventDefault();
    move(Math.min(MAX, Math.max(MIN, at(bar.current.getBoundingClientRect().left) + step))); // from where the bar is, clamped or not
  };
  return (
    <div
      ref={bar}
      role="separator"
      tabIndex={0}
      aria-orientation="vertical"
      aria-label={label}
      aria-valuemin={MIN}
      aria-valuemax={MAX}
      aria-valuenow={Math.round(share ?? 30)}
      title="Drag to change the width. Double-click to reset."
      className="absolute inset-y-0 left-0 z-10 w-2 cursor-col-resize touch-none select-none hover:bg-brand active:bg-brand focus-visible:-outline-offset-2 max-sm:hidden"
      onPointerDown={(e) => e.button === 0 && e.currentTarget.setPointerCapture(e.pointerId)}
      onPointerMove={(e) => e.currentTarget.hasPointerCapture(e.pointerId) && move(at(e.clientX))}
      onDoubleClick={() => move(null)}
      onKeyDown={keys}
    />
  );
}
