// SPDX-License-Identifier: Apache-2.0
//
// React glue shared by every screen: navigation on the history API, the current route, the
// session context, polling (ADR 0021 "Polling elsewhere"), dismissing what is open (useDismiss) and
// the busy/error state of an action.
import { createContext, useContext, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { loading } from './lib/pending.js';
import { match } from './lib/router.js';

const MOVED = 'ci:navigate';

let guarded = null; // the address of the page on screen while its edits are saved nowhere (useUnsaved)
const leaves = (pathname) => !guarded || pathname === guarded.pathname || confirm('Leave this page? Your unsaved edits will be lost.');

// Back and Forward. This listener is the first one for popstate, so the router does not see a move the
// user refused. The address has already changed by then, so staying puts this page's address back.
addEventListener('popstate', (e) => {
  if (leaves(location.pathname)) return;
  e.stopImmediatePropagation();
  history.pushState(null, '', guarded.href);
});

// navigate shows path without a page load; replace keeps the history entry count.
export function navigate(path, { replace = false } = {}) {
  if (!replace && !leaves(new URL(path, location.href).pathname)) return;
  history[replace ? 'replaceState' : 'pushState'](null, '', path);
  dispatchEvent(new Event(MOVED));
}

function subscribe(changed) {
  addEventListener('popstate', changed);
  addEventListener(MOVED, changed);
  return () => {
    removeEventListener('popstate', changed);
    removeEventListener(MOVED, changed);
  };
}

const here = () => location.pathname + location.search;

// useRoute is the current route: {name, params, path, query}.
export function useRoute() {
  const href = useSyncExternalStore(subscribe, here);
  const url = new URL(href, location.origin);
  return { ...match(url.pathname), path: url.pathname, query: url.searchParams };
}

// useUnsaved asks before the user leaves a page while on is true: by a link, by Back or Forward, and
// by closing or reloading the tab. A move within the page (the same path) does not ask.
export function useUnsaved(on) {
  useEffect(() => {
    if (!on) return undefined;
    guarded = new URL(location.href);
    const close = (e) => e.preventDefault();
    addEventListener('beforeunload', close);
    return () => {
      guarded = null;
      removeEventListener('beforeunload', close);
    };
  }, [on]);
}

// usePageState is useState kept in the browser's history entry: it survives a reload and Back, and is
// gone once the user goes to another page. key is the page's own name for it.
export function usePageState(key, initial) {
  const [value, set] = useState(() => history.state?.[key] ?? initial);
  const changed = useRef(false);
  useEffect(() => {
    if (changed.current) history.replaceState({ ...history.state, [key]: value }, '');
    changed.current = true;
  }, [value]);
  return [value, set];
}

// SessionContext carries {me, roles, projects, catalogue, can(perm, project?)}; see app.jsx.
export const SessionContext = createContext(null);
export const useSession = () => useContext(SessionContext);

// ApprovalsContext carries the one shared poll of the approvals the user may decide
// (/api/approvals?decidable=true), so the sidebar badge, the Dashboard and the Overview read one
// poll instead of three (P5). The value is a usePoll result; data is the items array, or null when
// the user may decide no approval anywhere. The provider is in app.jsx Shell.
export const ApprovalsContext = createContext(null);
export const useApprovals = () => useContext(ApprovalsContext);

// usePoll calls fn(signal) now and every ms (no ms: once), the next call only after the previous
// one settles. It stops while the tab is hidden and calls once when the tab is visible again.
// fn receives an AbortSignal that is aborted when the effect is cleaned up (a dep change or
// unmount), so a superseded or abandoned fetch can cancel (M4); fn forwards it to api() to benefit.
export function usePoll(fn, ms, deps = []) {
  const [state, setState] = useState({ data: undefined, error: null, loading: true });
  const [tick, setTick] = useState(0);
  const fnRef = useRef(fn);
  fnRef.current = fn;
  const prevDeps = useRef(null);
  useEffect(() => {
    // Clear to a skeleton only for a new query - when deps changed. A re-run triggered only by a
    // reload (tick) or an interval change (ms, e.g. the Run page backing off, P5) keeps the data
    // drawn, so Panel does not flash a skeleton on every post-action refresh (M5).
    const sameQuery = prevDeps.current !== null && prevDeps.current.length === deps.length && prevDeps.current.every((v, i) => Object.is(v, deps[i]));
    prevDeps.current = deps;
    let live = true;
    let busy = false;
    let timer = null;
    const controller = new AbortController();
    const answered = sameQuery ? null : loading(); // a new query holds the line at the top until its first answer
    setState((s) => (sameQuery ? { data: s.data, error: s.error, loading: true } : { data: undefined, error: null, loading: true }));
    const run = async () => {
      busy = true;
      try {
        const data = await fnRef.current(controller.signal);
        if (live) setState({ data, error: null, loading: false });
      } catch (error) {
        // the abort is an efficiency fix, not an error: the live flag already discards its result
        if (error?.name === 'AbortError') return;
        if (live) setState((s) => ({ data: s.data, error, loading: false }));
      } finally {
        busy = false;
        answered?.();
      }
      if (live && ms && !document.hidden) timer = setTimeout(() => ((timer = null), document.hidden || run()), ms);
    };
    const shown = () => ms && !document.hidden && !busy && !timer && run();
    document.addEventListener('visibilitychange', shown);
    run();
    return () => {
      live = false;
      answered?.();
      controller.abort();
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', shown);
    };
  }, [...deps, ms, tick]);
  return { ...state, reload: () => setTick((t) => t + 1) };
}

// useRunEvents opens the run's event stream (GET /api/runs/{id}/events) and calls onChange when the
// server says the run changed, and again on every reconnect, since changes made while the stream
// was down sent nothing. It returns whether the stream is open, so the caller can poll only as a
// backstop meanwhile. The browser reconnects a dropped stream by itself; one the server refused
// (closed for good) is tried again after 15 s, and polling covers the gap.
export function useRunEvents(id, onChange) {
  const [open, setOpen] = useState(false);
  const cb = useRef(onChange);
  cb.current = onChange;
  useEffect(() => {
    if (typeof EventSource === 'undefined') return undefined;
    let live = true;
    let source = null;
    let timer = null;
    let opened = false;
    const connect = () => {
      source = new EventSource(`/api/runs/${id}/events`);
      source.onopen = () => {
        if (!live) return;
        setOpen(true);
        if (opened) cb.current(); // a reconnect: catch up on what changed while away
        opened = true;
      };
      source.addEventListener('changed', () => live && cb.current());
      source.onerror = () => {
        if (!live) return;
        setOpen(false);
        if (source.readyState === EventSource.CLOSED && !timer) timer = setTimeout(() => ((timer = null), live && connect()), 15000);
      };
    };
    connect();
    return () => {
      live = false;
      source?.close();
      clearTimeout(timer);
    };
  }, [id]);
  return open;
}

// useDismiss closes what is open (close(why)) on a pointer-down outside every ref, when focus moves
// outside them, on Escape and when the user navigates (ADR 0025 "Overlay layer"). The trigger is
// one of the refs, so its own click is its toggle. Escape is stopped here, so a dialog around an
// open list stays open; the pointer-down listener runs in the capture phase, so it sees clicks that
// a part stops. why is 'outside', 'focus', 'escape' or 'navigate'.
export function useDismiss(open, close, refs) {
  const closeRef = useRef(close);
  closeRef.current = close;
  const refsRef = useRef(refs);
  refsRef.current = refs;
  useEffect(() => {
    if (!open) return;
    const outside = (e) => !refsRef.current.some((r) => r.current?.contains(e.target));
    const down = (e) => outside(e) && closeRef.current('outside');
    const focus = (e) => outside(e) && closeRef.current('focus');
    const key = (e) => {
      if (e.key !== 'Escape') return;
      e.preventDefault();
      e.stopPropagation();
      closeRef.current('escape');
    };
    const leave = () => closeRef.current('navigate');
    document.addEventListener('pointerdown', down, true);
    document.addEventListener('focusin', focus);
    document.addEventListener('keydown', key, true);
    addEventListener('popstate', leave);
    addEventListener(MOVED, leave);
    return () => {
      document.removeEventListener('pointerdown', down, true);
      document.removeEventListener('focusin', focus);
      document.removeEventListener('keydown', key, true);
      removeEventListener('popstate', leave);
      removeEventListener(MOVED, leave);
    };
  }, [open]);
}

// useAction runs one call at a time for a form or button: run(fn) resolves to {value} on success
// and to null on failure, with the error kept for the Diagnostics slot. Where several buttons share
// one action, run(fn, name) makes busy that name, so only the pressed one shows its Dots.
export function useAction() {
  const [state, setState] = useState({ busy: false, error: null });
  const run = async (fn, name = true) => {
    setState({ busy: name, error: null });
    try {
      const value = await fn();
      setState({ busy: false, error: null });
      return { value };
    } catch (error) {
      setState({ busy: false, error });
      return null;
    }
  };
  return { ...state, run, clear: () => setState({ busy: false, error: null }) };
}
