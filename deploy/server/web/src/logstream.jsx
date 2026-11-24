// SPDX-License-Identifier: Apache-2.0
//
// useDispatchLog: one dispatch's log lines by step (KTD7, docs/web-ui.md section 6). A dispatch
// that was completed when it opened reads one step at a time, 1,000 lines a page, when a step is
// first asked for (ensure) and on more; any other streams over SSE, every step at once, and
// resumes after the last line received when the stream drops, or stops with a notice once the log
// is gone (R26). Lines are only ever read as text (AE8).
// Mount it with key={dispatch.id}. It returns {paged, phase (live, reconnecting, ended or
// unavailable), streaming, dropped, steps (the stream's step records by seq), step(seq) ({lines,
// cursor, busy, error}; cursor undefined: not read yet, null: all read), complete(seq), ensure(seq)
// and more(seq)}.
import { useRef, useEffect, useState } from 'react';
import { api } from './lib/api.js';
import { capLines, pageGate } from './lib/logs.js';
import { after } from './lib/run.js';

// shortcut: the log viewer keeps only the newest 10,000 lines of a step, streaming or paged; page or window the list when longer logs must stay readable in full (TD-90)
const CAP = 10000;

const EMPTY = { lines: [], cursor: undefined, busy: false, error: null, dropped: false };

export function useDispatchLog(dispatch) {
  const id = dispatch.id;
  const [paged] = useState(dispatch.status === 'completed');
  const [store, setStore] = useState({});
  const [steps, setSteps] = useState({});
  const [phase, setPhase] = useState('live');
  const [dropped, setDropped] = useState(false);
  const latest = useRef(store);
  latest.current = store;
  const asked = useRef(new Set());
  const gate = useRef(pageGate());

  const patch = (seq, f) => setStore((s) => ({ ...s, [seq]: f(s[seq] ?? EMPTY) }));
  const load = async (seq, cursor) => {
    if (!gate.current.take(seq, cursor)) return; // C1: this page is already being fetched
    patch(seq, (e) => ({ ...e, busy: true, error: null }));
    try {
      const res = await api(`/api/dispatches/${id}/logs?step=${seq}&limit=1000${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ''}`);
      patch(seq, (e) => {
        const c = capLines(e.lines, res.items, CAP, e.dropped); // keep only the newest CAP lines, as the stream does
        return { lines: c.lines, cursor: res.nextCursor, busy: false, error: null, dropped: c.dropped };
      });
    } catch (error) {
      patch(seq, (e) => ({ ...e, busy: false, error }));
    } finally {
      gate.current.release(seq, cursor);
    }
  };

  useEffect(() => {
    if (paged) return;
    let source = null;
    let timer = null;
    let reopening = false;
    let flushing = null;
    let live = true;
    let last = null; // the id of the last line shown
    let buffer = [];
    const received = new Map();
    // Lines arrive one event each; render them in batches so a long backlog stays fast.
    const flush = () => {
      flushing = null;
      const add = Map.groupBy(buffer, (l) => l.stepSeq);
      buffer = [];
      for (const [seq, ls] of add) {
        received.set(seq, (received.get(seq) ?? 0) + ls.length);
        if (received.get(seq) > CAP) setDropped(true);
      }
      setStore((s) => {
        const n = { ...s };
        for (const [seq, ls] of add) n[seq] = { ...EMPTY, ...n[seq], lines: (n[seq]?.lines ?? []).concat(ls).slice(-CAP), cursor: null };
        return n;
      });
    };
    const open = () => {
      source = new EventSource(`/api/dispatches/${id}/logs?stream=1${last ? `&after=${encodeURIComponent(last)}` : ''}`);
      source.onopen = () => setPhase('live');
      source.addEventListener('log', (e) => {
        // The browser's own reconnect resumes with Last-Event-ID; anything not newer is a repeat.
        if (!after(e.lastEventId, last)) return;
        last = e.lastEventId;
        buffer.push(JSON.parse(e.data));
        flushing ??= setTimeout(flush, 100);
      });
      source.addEventListener('step', (e) => {
        const rec = JSON.parse(e.data);
        setSteps((s) => ({ ...s, [rec.seq]: rec }));
      });
      source.addEventListener('end', () => {
        source.close();
        clearTimeout(flushing);
        flush();
        setPhase('ended');
      });
      source.onerror = () => {
        if (!live) return;
        setPhase('reconnecting');
        if (source.readyState === EventSource.CLOSED) reopen();
      };
    };
    // KTD13: once the session holds, a 404 or a 403 other than password_change_required on the log
    // means it is gone for good; any other answer retries.
    const reopen = async () => {
      // M7: one reopen at a time. A reopen already scheduled (timer) or still probing (reopening)
      // must not start another, or two overlapping ones would each open an EventSource and orphan
      // one. timer is nulled when it fires, so a later reopen after a reconnect is not blocked.
      if (timer || reopening) return;
      reopening = true;
      try {
        await api('/api/me');
        await api(`/api/dispatches/${id}/logs?limit=1`);
      } catch (err) {
        if (err.status === 401) return; // api() went to Login
        if (err.status === 404 || (err.status === 403 && err.code !== 'password_change_required')) {
          if (live) setPhase('unavailable');
          return;
        }
      } finally {
        reopening = false;
      }
      if (live) timer = setTimeout(() => ((timer = null), open()), 5000);
    };
    open();
    return () => {
      live = false;
      source?.close();
      clearTimeout(timer);
      clearTimeout(flushing);
    };
  }, []);

  return {
    paged,
    phase,
    dropped,
    steps,
    streaming: !paged && phase !== 'ended' && phase !== 'unavailable',
    step: (seq) => store[seq] ?? EMPTY,
    complete: (seq) => (paged ? store[seq]?.cursor === null : phase === 'ended' || phase === 'unavailable'),
    ensure(seq) {
      if (!paged || asked.current.has(seq)) return;
      asked.current.add(seq);
      load(seq, null);
    },
    // more reads the next page; it returns true when it started a fetch, so the goal-seek walk can
    // count the pages it has read and stop at its budget (JobPane) instead of walking the whole step.
    more(seq) {
      const e = latest.current[seq];
      if (paged && e && !e.busy && e.cursor !== null) {
        load(seq, e.cursor); // undefined: the first page failed, so retry it
        return true;
      }
      return false;
    },
  };
}
