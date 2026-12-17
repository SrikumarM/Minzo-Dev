// SPDX-License-Identifier: Apache-2.0
//
// Panel: one section of a screen with its heading, which loads, fails and empties on its own.
// The heading stands on the canvas; everything under it sits in one card (RULE), so whichever body
// shows - the error, the skeleton, the empty state or the content - is framed the same way.
// Props: title, count (number beside the title), actions (node at the heading's right),
// poll ({data, error, loading, reload} from usePoll; leave out for static content),
// empty (data => true when there is nothing to show), emptyText, emptyAction (node, when permitted),
// shape ("table" draws table rows while it loads; the default draws list rows),
// plain (the body draws its own cards, so this one would box a box),
// className (layout utilities), children (data => node, or a node).
import { useId } from 'react';
import { Empty } from './Empty.jsx';
import { ListSkeleton, TableSkeleton } from './Skeleton.jsx';
import { RULE } from './Table.jsx';

export const H3 = 'mb-2 text-[14.5px] font-bold';
export const H2 = 'text-lg font-bold tracking-[-0.005em]';

export function Panel({ title, count, actions, poll, empty, emptyText, emptyAction, shape, scroll, plain, className = '', children }) {
  const id = useId();
  const { data, error, reload } = poll ?? {};
  let body;
  // a failed refresh that may pass (a lost connection, a restart) stands above what was read before
  const kept = error?.retry && data !== undefined;
  const failed = error && (
    <p className={`text-bad ${kept ? 'mb-2.5' : ''}`} role="alert">
      {error.message}
      {error.retry && (
        <>
          {' '}
          <button type="button" className="text" onClick={reload}>
            Retry
          </button>
        </>
      )}
    </p>
  );
  if (error && !kept) {
    body = failed;
  } else if (poll && data === undefined) {
    body = shape === 'table' ? <TableSkeleton /> : <ListSkeleton />;
  } else if (empty?.(data)) {
    body = <Empty action={emptyAction}>{emptyText}</Empty>;
  } else {
    body = typeof children === 'function' ? children(data) : children;
  }
  // scroll: a long list scrolls inside the card, under a header that stays put, not the whole page;
  // that header is stuck to the card, so it takes the card's fill, not the canvas's
  if (scroll)
    body = (
      <div className="max-h-[440px] overflow-y-auto [&_thead_th]:sticky [&_thead_th]:top-0 [&_thead_th]:z-[1] [&_thead_th]:bg-panel" tabIndex={0} aria-label={title ? `${title}, scrolls` : undefined}>
        {body}
      </div>
    );
  return (
    <section className={`min-w-0 ${className}`} aria-labelledby={title ? id : undefined} aria-busy={poll && data === undefined && !error}>
      {(title || actions) && (
        <header className="mb-2.5 flex flex-wrap items-baseline justify-between gap-3">
          {title && (
            <h2 id={id} className={H2}>
              {title}
              {count != null && <span className="ml-2 text-base font-semibold text-ink-2 tabular-nums">{count}</span>}
            </h2>
          )}
          {actions}
        </header>
      )}
      {kept && failed}
      {/* one card around whichever body shows; a panel with nothing to show draws no empty box */}
      {body != null && body !== false && !plain ? <div className={RULE}>{body}</div> : body}
    </section>
  );
}
