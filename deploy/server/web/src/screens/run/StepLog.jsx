// SPDX-License-Identifier: Apache-2.0
//
// StepLog: the lines of one step on the dark log pane (docs/web-ui.md section 6, ADR 0026). A row is
// a line-number gutter and the text, which is only ever a React text child (AE8). A group is a
// header row that folds the rows under it. Follow is implicit: while the log streams and the
// reader sits at the end, the pane stays at the end; scrolling up lets go, and "Jump to latest" takes
// it back. Props: rows (the visible nodes of lib/logs.js parseGroups), digits (the widest line
// number), query (search text to highlight), current (the line of the open search hit), mark (the
// line an anchor or an error opened at), showTs, wrap, isOpen(group), onToggle(group), onCopy(lineNo),
// streaming, jump ({lineNo, seq, n}: scroll to that line once, n tells jumps apart), notice (node
// above the lines), empty (a sentence in place of the lines), more (load more lines is offered),
// busy, error, onMore.
import { memo, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { ArrowDownToLine, ChevronRight } from 'lucide-react';
import { clock, splitHits } from '../../lib/logs.js';
import { Dots } from '../../ui/Dots.jsx';

// each kind's look; an error or warning line is barred and tinted (a line that only reads as one,
// lib/logs.js lineKind, more lightly), a command is coloured, a section or group line is bold
// (colour only for warning, error and command, ADR 0024)
const KIND = {
  error: 'border-bad bg-bad/20',
  warning: 'border-warn bg-warn/20',
  'error-like': 'border-bad bg-bad/10',
  'warning-like': 'border-warn bg-warn/10',
  section: 'mt-1 border-transparent bg-log-ink/5 font-sans font-semibold',
  group: 'border-transparent font-sans font-semibold',
  command: 'border-transparent text-log-cmd',
  debug: 'border-transparent text-log-dim',
  cap: 'border-transparent text-log-dim italic',
};

const ROW = 'group/row relative grid grid-cols-[var(--gw)_minmax(0,1fr)] gap-x-3 border-l-[3px] pr-4';
// the number is the line's copy-link button; it looks like a number until the row is hovered
const NUMBER =
  'min-h-0 w-full justify-end gap-1 rounded-none border-0 p-0 text-right font-mono text-[length:var(--log-size,12.5px)] font-normal text-log-dim tabular-nums hover:bg-transparent hover:text-log-ink group-hover/row:text-log-ink focus-visible:text-log-ink';

export const gutter = (digits) => ({ '--gw': `${Math.max(3, digits)}ch` });

// PlainRow: a numbered line that is not part of a log (the job header and its issues).
export function PlainRow({ no, kind = 'plain', children }) {
  return (
    <div className={`${ROW} ${KIND[kind] ?? 'border-transparent'}`}>
      <span className="text-right text-log-dim tabular-nums select-none">{no}</span>
      <span className="[overflow-wrap:anywhere] whitespace-pre-wrap">{children}</span>
    </div>
  );
}

const Row = memo(function Row({ n, open, query, mark, current, showTs, wrap, onToggle, onCopy }) {
  const group = n.type === 'group';
  const l = n.line;
  const kind = group ? 'group' : n.kind;
  const text = group ? n.title : n.text;
  const shown = query ? splitHits(text, query).map((p, i) => (p.hit ? <mark key={i} className="rounded-[2px] bg-log-hit text-log">{p.text}</mark> : p.text)) : text;
  return (
    <div
      className={`${ROW} ${KIND[kind] ?? 'border-transparent'}${current ? ' bg-log-hit-now/25' : ''}${mark ? ' outline -outline-offset-1 outline-log-dim' : ''}`}
      data-line={`${l.stepSeq}:${l.lineNo}`}
      data-kind={kind}
      aria-current={mark ? 'true' : undefined}
    >
      <span className="text-right text-log-dim tabular-nums select-none">
        {/* shortcut: line copy-link buttons are out of the tab order (ten thousand tab stops help nobody), the menu's Copy link is the keyboard's way, use a roving tabindex in the log region when keyboard users ask (TD-138) */}
        <button type="button" className={NUMBER} tabIndex={mark ? 0 : -1} title={`Copy link to line ${l.lineNo}`} onClick={() => onCopy(l.lineNo)}>
          {l.lineNo}
        </button>
      </span>
      <span className={`min-w-0 ${wrap ? '[overflow-wrap:anywhere] whitespace-pre-wrap' : 'whitespace-pre'}`} style={n.depth ? { paddingLeft: `${n.depth * 16}px` } : undefined}>
        {showTs && <time className="mr-3 font-mono text-log-dim tabular-nums" dateTime={l.ts}>{clock(l.ts)}</time>}
        {group ? (
          <button
            type="button"
            className="min-h-0 justify-start gap-1.5 rounded-none border-0 p-0 text-left font-sans font-semibold whitespace-normal text-log-ink hover:bg-transparent hover:text-log-ink"
            aria-expanded={open}
            onClick={() => onToggle(n)}
          >
            <ChevronRight size={14} strokeWidth={2} aria-hidden="true" className={`shrink-0 transition-transform ${open ? 'rotate-90' : ''}`} />
            <span>{shown}</span>
            {!open && <span className="font-normal text-log-dim">{n.count} lines</span>}
          </button>
        ) : (
          shown
        )}
      </span>
    </div>
  );
});

export function StepLog({ rows, digits, query, current, mark, showTs, wrap, isOpen, onToggle, onCopy, streaming, jump, notice, empty, more, busy, error, onMore }) {
  const frame = useRef(null);
  const [follow, setFollow] = useState(streaming && !jump);
  const done = useRef(null);

  useLayoutEffect(() => {
    if (follow && frame.current) frame.current.scrollTop = frame.current.scrollHeight;
  }, [rows.length, follow]);

  useEffect(() => {
    if (!jump || done.current === jump.n || !frame.current) return;
    const el = frame.current.querySelector(`[data-line="${jump.seq}:${jump.lineNo}"]`);
    if (!el) return;
    done.current = jump.n;
    setFollow(false);
    frame.current.scrollTop = el.offsetTop - frame.current.clientHeight / 3;
    frame.current.scrollIntoView({ block: 'nearest' });
  }, [jump, rows]);

  const scrolled = () => {
    const f = frame.current;
    if (streaming) setFollow(f.scrollHeight - f.scrollTop - f.clientHeight <= 24);
  };

  return (
    <div className="relative flex min-h-0 flex-1 flex-col">
      {notice}
      {empty && <p className="px-4 py-10 text-log-dim">{empty}</p>}
      {error && (
        <p className="mx-4 mt-2 rounded-ctl bg-bad-tint px-2.5 py-1.5 text-sm text-bad" role="alert">
          {error.message}{' '}
          <button type="button" className="text" onClick={onMore}>
            Retry
          </button>
        </p>
      )}
      {/* relative: the frame is the rows' offsetParent, so a scroll to a line lands */}
      {rows.length > 0 && (
        <div
          ref={frame}
          className="relative min-h-0 flex-1 overflow-auto py-2 font-mono text-[length:var(--log-size,12.5px)] leading-5 focus-visible:-outline-offset-2"
          style={gutter(digits)}
          role="region"
          aria-label="Log lines"
          tabIndex={0}
          onScroll={scrolled}
        >
          <div className={wrap ? '' : 'w-max min-w-full'}>
            {rows.map((n) => (
              <Row
                key={n.type === 'group' ? `g${n.key}` : n.line.lineNo}
                n={n}
                open={n.type === 'group' ? isOpen(n) : undefined}
                query={query}
                mark={mark === n.line.lineNo}
                current={current === n.line.lineNo}
                showTs={showTs}
                wrap={wrap}
                onToggle={onToggle}
                onCopy={onCopy}
              />
            ))}
          </div>
        </div>
      )}
      {more && (
        <div className="border-t border-log-dim/30 px-4 py-2.5">
          <button type="button" className="min-h-7 border-log-dim px-2.5 text-sm text-log-ink hover:border-log-ink hover:bg-log-ink/10 max-sm:min-h-11" onClick={onMore} disabled={busy}>
            {busy && <Dots />}
            Load more lines
          </button>
        </div>
      )}
      {streaming && !follow && rows.length > 0 && (
        <button
          type="button"
          className="absolute right-4 bottom-3 min-h-8 gap-1.5 border-log-dim bg-log px-3 text-sm text-log-ink shadow-toast hover:border-log-ink hover:bg-log max-sm:min-h-11"
          onClick={() => {
            setFollow(true);
            frame.current.scrollTop = frame.current.scrollHeight;
          }}
        >
          <ArrowDownToLine size={14} strokeWidth={2} aria-hidden="true" />
          Jump to latest
        </button>
      )}
    </div>
  );
}
