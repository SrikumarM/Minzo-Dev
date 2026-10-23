// SPDX-License-Identifier: Apache-2.0
//
// LogViewer: one dispatch's log (KTD7). A dispatch that was completed when it opened loads stored
// lines 1,000 a page; any other streams over SSE, with Follow on, and resumes after the last line
// received when the stream drops, or stops with a notice once the log is gone (R26). Lines are
// React text children only, never HTML (AE8).
// Props: dispatch (a timeline dispatch; mount it with key={dispatch.id}), path (where the log is,
// "stage > job > step"), target ({seq, message, at} of a step or error issue the user picked, or null).
import { memo, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { api } from './lib/api.js';
import { lineKind } from './lib/logs.js';
import { after, targetLine } from './lib/run.js';
import { useAction } from './hooks.js';

// shortcut: the log viewer keeps only the newest 10,000 lines while streaming; page or window the list when longer live logs must stay readable in full (TD-90)
const CAP = 10000;

export function LogViewer({ dispatch, path, target }) {
  const id = dispatch.id;
  const [paged] = useState(dispatch.status === 'completed');
  const [lines, setLines] = useState([]);
  const [cursor, setCursor] = useState(undefined); // paged: next page, null once the last is read
  const [phase, setPhase] = useState('live'); // streaming: live, reconnecting, ended or unavailable
  const [dropped, setDropped] = useState(false);
  const [follow, setFollow] = useState(!paged);
  const [mark, setMark] = useState(undefined);
  const frame = useRef(null);
  const page = useAction();
  const head = useId();

  const loadPage = (c) =>
    page.run(async () => {
      const res = await api(`/api/dispatches/${id}/logs?limit=1000${c ? `&cursor=${encodeURIComponent(c)}` : ''}`);
      setLines((ls) => [...ls, ...res.items]);
      setCursor(res.nextCursor);
    });

  useEffect(() => {
    if (paged) return void loadPage(null);
    let source = null;
    let timer = null;
    let flushing = null;
    let live = true;
    let last = null; // the id of the last line shown
    let received = 0;
    let buffer = [];
    // Lines arrive one event each; render them in batches so a long backlog stays fast.
    const flush = () => {
      flushing = null;
      const add = buffer;
      buffer = [];
      received += add.length;
      if (received > CAP) setDropped(true);
      setLines((ls) => ls.concat(add).slice(-CAP));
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
      try {
        await api('/api/me');
        await api(`/api/dispatches/${id}/logs?limit=1`);
      } catch (err) {
        if (err.status === 401) return; // api() went to Login
        if (err.status === 404 || (err.status === 403 && err.code !== 'password_change_required')) {
          if (live) setPhase('unavailable');
          return;
        }
      }
      if (live) timer = setTimeout(open, 5000);
    };
    open();
    return () => {
      live = false;
      source?.close();
      clearTimeout(timer);
      clearTimeout(flushing);
    };
  }, []);

  // Open at the picked step or error line, loading pages until it is there.
  const want = target ? `${target.seq}|${target.message ?? ''}|${target.at}` : '';
  const done = useRef('');
  const over = phase === 'ended' || phase === 'unavailable';
  const exhausted = paged ? cursor === null : over;
  useEffect(() => {
    if (!target || target.seq == null || done.current === want) return;
    const t = targetLine(lines, target, exhausted);
    if (t === undefined) {
      if (paged && cursor && !page.busy && !page.error) loadPage(cursor);
      return;
    }
    done.current = want;
    setMark(t);
    if (!t) return;
    setFollow(false);
    const f = frame.current;
    const el = f.querySelector(`[data-line="${t}"]`);
    f.scrollTop = el.offsetTop - f.clientHeight / 3;
    f.scrollIntoView({ block: 'nearest' });
  }, [want, lines, cursor, exhausted]);

  useLayoutEffect(() => {
    if (follow) frame.current.scrollTop = frame.current.scrollHeight;
  }, [lines, follow]);

  const scrolled = () => {
    const f = frame.current;
    if (follow && f.scrollHeight - f.scrollTop - f.clientHeight > 4) setFollow(false);
  };

  const step = target && dispatch.steps.find((s) => s.seq === target.seq);
  const skipped = (step ?? dispatch).result === 'Skipped';
  const streaming = !paged && !over;
  let empty = null;
  if (lines.length === 0 && !(paged && cursor === undefined)) {
    empty = skipped ? 'This step did not run' : streaming ? 'Waiting for output' : 'This step produced no output';
  } else if (mark === null) {
    empty = skipped ? 'This step did not run' : 'This step produced no output';
  }
  const names = new Map(dispatch.steps.map((s) => [s.seq, s.name]));

  return (
    <section className="panel log-panel" aria-labelledby={head}>
      <header className="panel-head">
        <h2 id={head}>Log</h2>
        {streaming && (
          <button type="button" aria-pressed={follow} onClick={() => setFollow(!follow)}>
            Follow
          </button>
        )}
      </header>
      <p className="meta log-path">{path}</p>
      <p className="meta" role="status">
        {phase === 'reconnecting' ? 'Reconnecting' : phase === 'unavailable' ? 'This log is not available' : ''}
      </p>
      {dropped && <p className="meta">Showing the newest 10,000 lines</p>}
      {page.error && (
        <p className="error-text" role="alert">
          {page.error.message}{' '}
          <button type="button" className="text" onClick={() => loadPage(cursor ?? null)}>
            Retry
          </button>
        </p>
      )}
      {empty && phase !== 'unavailable' && <p className="log-empty muted">{empty}</p>}
      <div ref={frame} className="log" role="region" aria-label="Log lines" tabIndex={0} onScroll={scrolled}>
        {paged && cursor === undefined && !page.error && <p className="log-empty muted">Loading</p>}
        {lines.map((l, i) => (
          <Line key={`${l.stepSeq}:${l.lineNo}`} l={l} step={i === 0 || lines[i - 1].stepSeq !== l.stepSeq ? (names.get(l.stepSeq) ?? `Step ${l.stepSeq}`) : null} mark={mark === `${l.stepSeq}:${l.lineNo}`} />
        ))}
      </div>
      {paged && cursor && (
        <div className="actions">
          <button type="button" onClick={() => loadPage(cursor)} disabled={page.busy}>
            Load more lines
          </button>
        </div>
      )}
    </section>
  );
}

// Line is one log line as text; lineKind picks its class and hides the ##[...] prefix. step is the
// step's name on the first line of each step.
const Line = memo(function Line({ l, step, mark }) {
  const { kind, text } = lineKind(l.text);
  return (
    <>
      {step && <p className="log-step">{step}</p>}
      <div className={`log-line log-${kind}${mark ? ' log-mark' : ''}`} data-line={`${l.stepSeq}:${l.lineNo}`}>
        <span className="log-no">{l.lineNo}</span>
        <span className="log-text">{text}</span>
      </div>
    </>
  );
});
