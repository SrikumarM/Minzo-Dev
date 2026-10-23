// SPDX-License-Identifier: Apache-2.0
//
// React glue shared by every screen: navigation on the history API, the current route, the
// session context, polling (ADR 0021 "Polling elsewhere") and the busy/error state of an action.
import { createContext, useContext, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { match } from './lib/router.js';

const MOVED = 'ci:navigate';

// navigate shows path without a page load; replace keeps the history entry count.
export function navigate(path, { replace = false } = {}) {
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

// SessionContext carries {me, roles, projects, catalogue, can(perm, project?)}; see app.jsx.
export const SessionContext = createContext(null);
export const useSession = () => useContext(SessionContext);

// usePoll calls fn now and every ms (no ms: once), the next call only after the previous one
// settles. It stops while the tab is hidden and calls once when the tab is visible again.
export function usePoll(fn, ms, deps = []) {
  const [state, setState] = useState({ data: undefined, error: null, loading: true });
  const [tick, setTick] = useState(0);
  const fnRef = useRef(fn);
  fnRef.current = fn;
  useEffect(() => {
    let live = true;
    let busy = false;
    let timer = null;
    setState({ data: undefined, error: null, loading: true });
    const run = async () => {
      busy = true;
      try {
        const data = await fnRef.current();
        if (live) setState({ data, error: null, loading: false });
      } catch (error) {
        if (live) setState((s) => ({ data: s.data, error, loading: false }));
      }
      busy = false;
      if (live && ms && !document.hidden) timer = setTimeout(() => ((timer = null), document.hidden || run()), ms);
    };
    const shown = () => ms && !document.hidden && !busy && !timer && run();
    document.addEventListener('visibilitychange', shown);
    run();
    return () => {
      live = false;
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', shown);
    };
  }, [...deps, ms, tick]);
  return { ...state, reload: () => setTick((t) => t + 1) };
}

// useAction runs one call at a time for a form or button: run(fn) resolves to {value} on success
// and to null on failure, with the error kept for the Diagnostics slot.
export function useAction() {
  const [state, setState] = useState({ busy: false, error: null });
  const run = async (fn) => {
    setState({ busy: true, error: null });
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
