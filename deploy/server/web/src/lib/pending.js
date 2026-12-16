// SPDX-License-Identifier: Apache-2.0
//
// The first loads under way, for the line at the top of the window (ui/PageLine.jsx). usePoll counts
// a query from its start to its first answer; the refreshes after that are not counted, so a page
// that polls never starts the line again.
let open = 0;
const subs = new Set();
const changed = () => subs.forEach((fn) => fn());

// loading counts one load and returns its end, which may be called more than once.
export function loading() {
  let on = true;
  open++;
  changed();
  return () => {
    if (!on) return;
    on = false;
    open--;
    changed();
  };
}

// pageLine follows one page change: show() when something still loads after 150 ms, so a fast page
// does not flash, and finish() once nothing has loaded for 60 ms, so a load that starts another is
// one wait. finish() also comes after 30 s: a slow part of the page does not hold the line for good.
// It returns the stop, which calls neither.
export function pageLine(show, finish) {
  let shown = false;
  let quiet;
  const stop = () => {
    subs.delete(check);
    [start, cap, quiet].forEach(clearTimeout);
  };
  const end = () => (stop(), finish());
  const check = () => {
    clearTimeout(quiet);
    if (shown && !open) quiet = setTimeout(end, 60);
  };
  const start = setTimeout(() => {
    if (!open) return end();
    shown = true;
    show();
  }, 150);
  const cap = setTimeout(end, 30000);
  subs.add(check);
  return stop;
}
