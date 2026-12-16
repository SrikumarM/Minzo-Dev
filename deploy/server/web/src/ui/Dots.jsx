// SPDX-License-Identifier: Apache-2.0
//
// Dots: three dots that grow in turn, "wait a moment" (app.css .dots). It goes before the words of
// what waits: in a button whose call runs, beside a waiting text. A running job is not this but the
// chasing dots of Icon.jsx. Decorative: the words beside it say what happens. Under reduced motion
// the dots stand still. Props: size (px, default 16).
export function Dots({ size = 16 }) {
  return (
    <svg className="dots shrink-0" viewBox="0 0 24 24" width={size} height={size} fill="currentColor" aria-hidden="true" focusable="false">
      <circle cx="4.5" cy="12" r="3.4" />
      <circle cx="12" cy="12" r="3.4" />
      <circle cx="19.5" cy="12" r="3.4" />
    </svg>
  );
}

// Waiting: the dots with the words of what is awaited, on one line.
export const Waiting = ({ children }) => (
  <span className="inline-flex items-center gap-1.5">
    <Dots />
    {children}
  </span>
);
