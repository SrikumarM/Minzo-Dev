// SPDX-License-Identifier: Apache-2.0
//
// JobPane: the dark pane of the Jobs view (docs/web-ui.md section 6, ADR 0026). For a job it shows
// the dispatch header as numbered lines, its issues and the artifacts it produced; for a step, a
// header with search, View raw log, View task inputs and a menu, the step's errors and warnings,
// and its lines with their groups (StepLog). Mount it with key={dispatch.id}: the dispatch's log is read once here.
// Props: run, job, dispatch, label (the pane's title for a job), seq (the step open, or null for the
// job), line (an anchor's line in that step), target ({message} of an error issue to open at),
// multi (the run has more than one dispatch, so a link names it), onOpen(seq) (open a step of this
// dispatch), onBack (the phone's way back to the list), onLive(dispatchId, steps) (the stream's step
// records, for the list), onArtifacts (to show the run's artifacts).
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Archive, ChevronDown, ChevronUp, X } from 'lucide-react';
import { api } from '../../lib/api.js';
import { anchorHash, jobHeader, jobIssues, openByDefault, parseGroups, searchLines, visibleRows, waitLines } from '../../lib/logs.js';
import { targetLine } from '../../lib/run.js';
import { usePageState } from '../../hooks.js';
import { useDispatchLog } from '../../logstream.jsx';
import { useToast } from '../../ui/Toast.jsx';
import { Dialog } from '../../ui/Dialog.jsx';
import { Waiting } from '../../ui/Dots.jsx';
import { Glyph } from '../../ui/Glyph.jsx';
import { OverflowMenu } from '../../ui/OverflowMenu.jsx';
import { Status } from '../../ui/Status.jsx';
import { Table } from '../../ui/Table.jsx';
import { gutter, PlainRow, StepLog } from './StepLog.jsx';
import { settings } from '../../lib/prefs.js';

// How many pages the goal-seek walk may read before it gives up (M1). CAP (10,000) / the 1,000-line
// page: past this the cap starts dropping the walk's own first page, so there is nothing to gain
// from reading further, and a link to a line far down a huge step must not load the whole step.
const GOAL_PAGES = 10;

// the word beside the search box while the server searches the whole step
const SEARCHING = 'Searching';

// a button or link drawn on the log pane
const ON_LOG = 'min-h-8 border-log-dim px-3 text-sm text-log-ink hover:border-log-ink hover:bg-log-ink/10 max-sm:min-h-11';
const ICON = 'icon text-log-dim hover:bg-log-ink/10 hover:text-log-ink';

function Head({ status, result, title, onBack, children }) {
  return (
    <header className="flex min-h-14 items-center gap-3 px-4 py-3">
      {onBack && (
        <button type="button" className={`${ICON} -ml-2 shrink-0 sm:hidden`} aria-label="Back to jobs" onClick={onBack}>
          <Glyph name="back" />
        </button>
      )}
      {/* the lamps keep their dark-theme colours here: the pane is dark in both themes */}
      <span className="log-lamps flex shrink-0">
        <Status status={status} result={result} compact size={26} />
      </span>
      <h2 className="min-w-0 flex-1 text-lg font-bold [overflow-wrap:anywhere] sm:truncate" title={title}>
        {title}
      </h2>
      {children}
    </header>
  );
}

export function JobPane({ run, job, dispatch, label, seq, line, target, multi, onOpen, onBack, onLive, onArtifacts }) {
  const log = useDispatchLog(dispatch);
  useEffect(() => onLive(dispatch.id, log.steps), [log.steps]);
  return (
    <section aria-label="Log" className="log-pane flex h-full min-h-0 min-w-0 flex-col bg-log text-log-ink">
      {seq == null ? (
        <JobSummary run={run} job={job} dispatch={dispatch} label={label} onOpen={onOpen} onBack={onBack} onArtifacts={onArtifacts} />
      ) : (
        <StepPane key={seq} dispatch={dispatch} log={log} seq={seq} line={line} target={target} multi={multi} onBack={onBack} />
      )}
    </section>
  );
}

// the first and last step times of a dispatch, which are its own start and end
function times(dispatch, job) {
  const starts = dispatch.steps.map((s) => s.startedAt).filter(Boolean).sort();
  const ends = dispatch.steps.map((s) => s.finishedAt).filter(Boolean).sort();
  const startedAt = starts[0] ?? job.startedAt;
  return { startedAt, finishedAt: dispatch.status === 'completed' ? (ends.at(-1) ?? job.finishedAt) : null };
}

function JobSummary({ run, job, dispatch, label, onOpen, onBack, onArtifacts }) {
  const { startedAt, finishedAt } = times(dispatch, job);
  // A queued dispatch says why it waits first, so a job held behind another pipeline's work does
  // not look stuck.
  const head = [...(dispatch.status === 'queued' ? waitLines(dispatch.wait) : []), ...jobHeader(dispatch.header ?? { agent: dispatch.agent }, startedAt, finishedAt, undefined, job.startedAt)];
  const issues = jobIssues(job, dispatch);
  const n = dispatch.artifacts ?? 0;
  const tail = issues.length + (n > 0 ? 1 : 0); // after the header: a blank line, the issues, the artifacts
  const total = head.length + (tail ? 1 + tail : 0);
  return (
    <>
      <Head status={dispatch.status === 'canceling' ? 'running' : dispatch.status} result={dispatch.result} title={label} onBack={onBack} />
      <div className="min-h-0 flex-1 overflow-auto py-2 font-mono text-[12.5px] leading-5" style={gutter(String(total).length)} role="region" aria-label="Job details" tabIndex={0}>
        {head.map((t, i) => (
          <PlainRow key={i} no={i + 1}>
            {t}
          </PlainRow>
        ))}
        {tail > 0 && <PlainRow no={head.length + 1} />}
        {issues.map((i, k) => (
          <PlainRow key={k} no={head.length + 2 + k} kind={i.type}>
            {i.seq != null ? (
              <button
                type="button"
                className="min-h-0 justify-start rounded-none border-0 p-0 text-left font-mono text-[12.5px] font-normal whitespace-normal text-log-ink underline hover:bg-transparent"
                onClick={() => onOpen(i.seq)}
              >
                {i.step}: {i.message}
              </button>
            ) : (
              i.message
            )}
          </PlainRow>
        ))}
        {n > 0 && (
          <PlainRow no={total}>
            <span className="inline-flex items-center gap-2">
              <Archive size={14} strokeWidth={1.5} aria-hidden="true" />
              <a className="underline" href={`/runs/${run?.id}#artifacts`} onClick={onArtifacts && ((e) => (e.preventDefault(), onArtifacts()))}>
                {n} {n === 1 ? 'artifact' : 'artifacts'}
              </a>{' '}
              produced
            </span>
          </PlainRow>
        )}
      </div>
    </>
  );
}

function StepPane({ dispatch, log, seq, line, target, multi, onBack }) {
  const toast = useToast();
  const rec = dispatch.steps.find((s) => s.seq === seq);
  const live = log.steps[seq];
  // the stream's record is newer than the timeline's until the timeline says the step is over
  const step = { name: `Step ${seq}`, ...rec, ...(rec?.status === 'completed' ? null : live) };
  const running = step.status === 'running';
  const entry = log.step(seq);
  const lines = entry.lines;
  const complete = log.complete(seq);
  const loading = log.paged && entry.cursor === undefined && !entry.error;

  useEffect(() => log.ensure(seq), []);

  const tree = useMemo(() => parseGroups(lines), [lines]);
  // What the menu and the group headers set holds for every step of the run, also after a reload: all
  // is Expand all (true) or Collapse all (false), folds the groups opened or closed by hand since, by step.
  const [view, setView] = usePageState('log', { ts: settings.logTimestamps, wrap: settings.logWrap, all: null, folds: {} });
  const { ts: showTs, wrap, all } = view;
  const at = `${dispatch.id}:${seq}`;
  const folds = view.folds[at];
  const ctx = { seq, live: running, newest: tree.groups.at(-1) };
  const ctxRef = useRef(ctx);
  ctxRef.current = ctx;
  const isOpen = (g) => folds?.[g.key] ?? all ?? openByDefault(g, ctx);
  const rows = useMemo(() => visibleRows(tree.nodes, isOpen), [tree, folds, all, running]);
  const fold = (v, keys) => ({ ...v, folds: { ...v.folds, [at]: { ...v.folds[at], ...keys } } });
  const toggle = useCallback((g) => setView((v) => fold(v, { [g.key]: !(v.folds[at]?.[g.key] ?? v.all ?? openByDefault(g, ctxRef.current)) })), []);
  const setAll = (open) => setView((v) => ({ ...v, all: open, folds: {} }));

  // the link to a line, or to the step
  const linkTo = (lineNo) => `${location.origin}${location.pathname}${location.search}${anchorHash({ step: seq, line: lineNo, dispatch: multi ? dispatch.id : null })}`;
  const copy = useCallback(
    async (url) => {
      try {
        await navigator.clipboard.writeText(url);
        toast('Link copied');
      } catch {
        toast('The link could not be copied');
      }
    },
    [toast],
  );
  const copyLine = useCallback((lineNo) => copy(linkTo(lineNo)), [copy, seq, dispatch.id, multi]);

  // search: over the lines loaded, or on the server for a step whose lines are not all loaded
  const [searching, setSearching] = useState(false);
  const [query, setQuery] = useState('');
  const [remote, setRemote] = useState(null); // {q, lines, more, error} of the server's answer
  const [idx, setIdx] = useState(0);
  const input = useRef(null);
  const opener = useRef(null);
  const pane = useRef(null);
  // search goes to the server while pages remain (cursor), and also once lines have been dropped
  // from the head (entry.dropped): a local scan would then miss matches in the lines no longer held
  const onServer = log.paged && (entry.cursor !== null || entry.dropped) && !loading;
  useEffect(() => {
    setRemote(null);
    if (!searching || !query || !onServer) return undefined;
    let live = true; // a late answer to an older search is dropped
    const t = setTimeout(async () => {
      try {
        const res = await api(`/api/dispatches/${dispatch.id}/logs?step=${seq}&q=${encodeURIComponent(query)}`);
        if (live) setRemote({ q: query, lines: res.lines, more: res.more });
      } catch (error) {
        if (live) setRemote({ q: query, lines: [], more: false, error });
      }
    }, 250);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [query, searching, onServer]);
  const local = useMemo(() => (searching && !onServer ? searchLines(lines, query) : []), [searching, onServer, lines, query]);
  const matches = onServer ? (remote?.q === query ? remote.lines : []) : local;
  const more = onServer && remote?.q === query && remote.more;

  const goals = useRef(0);
  // where the pane goes next: an anchor's line, an error's line or a search hit
  const [goal, setGoal] = useState(() => (line ? { lineNo: line, mark: true, n: 0 } : target?.message != null ? { message: target.message, mark: true, n: 0 } : null));
  const lastLine = useRef(line);
  useEffect(() => {
    // a link to another line of this step, followed in the same page
    if (line && line !== lastLine.current) setGoal({ lineNo: line, mark: true, n: ++goals.current });
    lastLine.current = line;
  }, [line]);
  const [mark, setMark] = useState(null);
  const [current, setCurrent] = useState(null);
  const [jump, setJump] = useState(null);
  const [missing, setMissing] = useState(false); // the target is not among the lines loaded
  const resolved = useRef(-1);
  const walked = useRef({ n: -1, count: 0 }); // pages the goal-seek walk has read for the current goal
  useEffect(() => {
    if (!goal || resolved.current === goal.n) return;
    let at;
    if (goal.message != null) {
      const t = targetLine(lines, { seq, message: goal.message }, complete);
      at = t == null ? t : Number(t.split(':')[1]);
    } else if (lines.some((l) => l.lineNo >= goal.lineNo) || complete) {
      at = lines.some((l) => l.lineNo === goal.lineNo) ? goal.lineNo : null;
    }
    if (at === undefined) {
      // the target is past the lines loaded: page forward, but at most GOAL_PAGES pages, then give
      // up rather than walking the whole step to the end (M1). Count only pages a fetch started.
      if (walked.current.n !== goal.n) {
        walked.current = { n: goal.n, count: 0 };
        setMissing(false);
      }
      // streaming waits for more SSE lines; a paged step waits while a page is loading or its first
      // page is still unread (cursor undefined). cursor is never null here: that makes the step
      // complete, so the target resolves to a line or to null above rather than to undefined.
      if (!log.paged || entry.busy || entry.cursor === undefined) return;
      if (walked.current.count < GOAL_PAGES && !entry.error) {
        if (log.more(seq)) walked.current.count++;
      } else {
        resolved.current = goal.n; // budget spent, or a page failed: the line is not among those loaded
        setMissing(true);
      }
      return;
    }
    resolved.current = goal.n;
    setMissing(at == null && entry.dropped); // null with a dropped head: the line was in the lines dropped
    if (at == null) return;
    (goal.mark ? setMark : setCurrent)(at);
    if (at) {
      const path = tree.where.get(at) ?? [];
      if (path.length) setView((v) => fold(v, Object.fromEntries(path.map((k) => [k, true]))));
      setJump({ lineNo: at, seq, n: goal.n });
    }
  }, [goal, lines, entry.cursor, entry.busy, entry.error, entry.dropped, complete]);

  const go = (i) => {
    if (!matches.length) return;
    const at = (i + matches.length) % matches.length;
    setIdx(at);
    setGoal({ lineNo: matches[at], mark: false, n: ++goals.current });
  };
  // a new text goes to its first hit as soon as there is one
  const first = matches[0];
  useEffect(() => {
    if (query && first != null) go(0);
  }, [query, first]);
  const closeSearch = () => {
    setSearching(false);
    setQuery('');
    setCurrent(null);
    opener.current?.focus();
  };
  const openSearch = () => {
    setSearching(true);
    setTimeout(() => input.current?.focus());
  };
  // "/" opens search while the pane is on screen and no field or dialog has the keys
  useEffect(() => {
    const key = (e) => {
      if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey || !pane.current?.offsetParent) return;
      if (/^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName) || document.querySelector('dialog[open]')) return;
      e.preventDefault();
      openSearch();
    };
    document.addEventListener('keydown', key);
    return () => document.removeEventListener('keydown', key);
  }, []);

  const [inputs, setInputs] = useState(false);
  const entries = Object.entries(step.inputs ?? {});
  const raw = `/api/dispatches/${dispatch.id}/logs?format=raw&step=${seq}${showTs ? '&ts=1' : ''}`;
  const skipped = step.result === 'Skipped';
  let empty = null;
  if (rows.length === 0 && !loading && !entry.error && log.phase !== 'unavailable') {
    empty = skipped ? 'This step did not run' : log.streaming && step.status !== 'completed' ? 'Waiting for output' : 'This step produced no output';
  }
  const digits = String(lines.at(-1)?.lineNo ?? 0).length;
  const count = !query ? '' : matches.length ? `${idx + 1} of ${matches.length}${more ? '+' : ''}` : remote?.error ? 'Search failed' : onServer && remote?.q !== query ? SEARCHING : 'No matches';

  return (
    <div ref={pane} className="flex min-h-0 flex-1 flex-col">
      <Head status={step.status} result={step.result} title={step.name} onBack={onBack}>
        <button ref={opener} type="button" className={ICON} aria-label="Search this log" aria-expanded={searching} onClick={() => (searching ? input.current?.focus() : openSearch())}>
          <Glyph name="search" />
        </button>
        <a className={`${ON_LOG} inline-flex items-center rounded-ctl border font-semibold whitespace-nowrap no-underline max-sm:hidden`} href={raw} target="_blank" rel="noopener">
          View raw log
        </a>
        <button type="button" className={`${ON_LOG} max-sm:hidden`} disabled={!entries.length} onClick={() => setInputs(true)}>
          View task inputs
        </button>
        <OverflowMenu
          label="Log actions"
          className={ICON}
          items={[
            ...(entries.length ? [{ label: 'View task inputs', onSelect: () => setInputs(true) }] : []),
            { label: 'Copy link', onSelect: () => copy(linkTo(null)) },
            { label: showTs ? 'Hide timestamps' : 'Show timestamps', onSelect: () => setView((v) => ({ ...v, ts: !showTs })) },
            { label: wrap ? 'Do not wrap lines' : 'Wrap lines', onSelect: () => setView((v) => ({ ...v, wrap: !wrap })) },
            { label: 'Expand all groups', onSelect: () => setAll(true) },
            { label: 'Collapse all groups', onSelect: () => setAll(false) },
            { label: 'Download log', href: raw, newTab: true },
          ]}
        />
      </Head>
      {searching && (
        <div className="flex flex-wrap items-center gap-2 px-4 pb-2" role="search">
          <input
            ref={input}
            type="search"
            className="min-h-8 max-w-64 flex-1 border-log-dim bg-log text-log-ink placeholder:text-log-dim"
            aria-label="Search in this log"
            placeholder="Search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                closeSearch();
              } else if (e.key === 'Enter') {
                e.preventDefault();
                go(idx + (e.shiftKey ? -1 : 1));
              }
            }}
          />
          <span className="min-w-20 text-sm text-log-dim tabular-nums" role="status">
            {count === SEARCHING ? <Waiting>{count}</Waiting> : count}
          </span>
          <button type="button" className={`${ICON} max-sm:w-11`} aria-label="Previous match" disabled={!matches.length} onClick={() => go(idx - 1)}>
            <ChevronUp size={16} strokeWidth={1.5} aria-hidden="true" />
          </button>
          <button type="button" className={`${ICON} max-sm:w-11`} aria-label="Next match" disabled={!matches.length} onClick={() => go(idx + 1)}>
            <ChevronDown size={16} strokeWidth={1.5} aria-hidden="true" />
          </button>
          <button type="button" className={`${ICON} max-sm:w-11`} aria-label="Close search" onClick={closeSearch}>
            <X size={16} strokeWidth={1.5} aria-hidden="true" />
          </button>
        </div>
      )}
      <StepLog
        rows={rows}
        digits={digits}
        query={searching ? query : ''}
        current={current}
        mark={mark}
        showTs={showTs}
        wrap={wrap}
        isOpen={isOpen}
        onToggle={toggle}
        onCopy={copyLine}
        streaming={log.streaming}
        jump={jump}
        notice={
          <>
            {/* why the step failed, such as a checkout that could not start git, which no log line says */}
            {(step.issues ?? [])
              .filter((i) => i.type === 'error' || i.type === 'warning')
              .map((i, k) => (
                <p key={k} className={`mx-4 mt-2 border-l-[3px] px-2.5 py-1.5 font-mono text-[12.5px] [overflow-wrap:anywhere] whitespace-pre-wrap ${i.type === 'error' ? 'border-bad bg-bad/20' : 'border-warn bg-warn/20'}`}>
                  {i.message}
                </p>
              ))}
            <p className="px-4 text-sm text-log-dim" role="status">
              {log.phase === 'reconnecting' ? 'Reconnecting' : log.phase === 'unavailable' ? 'This log is not available' : ''}
            </p>
            {(log.dropped || entry.dropped) && (
              // the stream keeps the newest lines; the paged reader keeps the newest it has loaded and dropped earlier ones
              <p className="px-4 text-sm text-log-dim">{log.dropped ? 'Showing the newest 10,000 lines' : 'Earlier lines were dropped; showing the newest 10,000 loaded'}</p>
            )}
            {missing && (
              <p className="px-4 text-sm text-log-dim" role="status">
                {log.paged && entry.cursor ? 'This line has not been loaded yet. Select Load more to continue toward it.' : 'This line is not among the lines loaded.'}
              </p>
            )}
          </>
        }
        empty={empty ?? (loading ? <Waiting>Loading</Waiting> : null)}
        more={log.paged && Boolean(entry.cursor)}
        busy={entry.busy}
        error={entry.error}
        onMore={() => log.more(seq)}
      />
      {inputs && (
        <Dialog title="Task inputs" size="lg" onClose={() => setInputs(false)}>
          <p className="text-ink-2">Secret values show as ***.</p>
          <Table label="Task inputs" head={['Input', 'Value']}>
            {entries.map(([k, v]) => (
              <tr key={k}>
                <th scope="row" className="font-mono text-xs break-all">
                  {k}
                </th>
                <td className="font-mono text-xs break-all whitespace-pre-wrap">{v}</td>
              </tr>
            ))}
          </Table>
        </Dialog>
      )}
    </div>
  );
}
