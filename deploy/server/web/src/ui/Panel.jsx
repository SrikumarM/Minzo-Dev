// SPDX-License-Identifier: Apache-2.0
//
// Panel: one section of a screen with its heading, which loads, fails and empties on its own.
// Its list sits on the canvas under the heading; sections are spaced, never boxed in cards.
// Props: title, count (number beside the title), actions (node at the heading's right),
// poll ({data, error, loading, reload} from usePoll; leave out for static content),
// empty (data => true when there is nothing to show), emptyText, emptyAction (node, when permitted),
// shape ("table" draws table rows while it loads; the default draws list rows),
// className (layout utilities), children (data => node, or a node).
import { useId } from 'react';
import { Empty } from './Empty.jsx';
import { ListSkeleton, TableSkeleton } from './Skeleton.jsx';

export const H3 = 'mb-2 text-[14.5px] font-bold';
export const H2 = 'text-lg font-bold tracking-[-0.005em] font-stretch-[112%]';

export function Panel({ title, count, actions, poll, empty, emptyText, emptyAction, shape, scroll, className = '', children }) {
  const id = useId();
  const { data, error, reload } = poll ?? {};
  let body;
  if (error) {
    body = (
      <p className="border-t-2 border-ink py-4 text-bad" role="alert">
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
  } else if (poll && data === undefined) {
    body = shape === 'table' ? <TableSkeleton /> : <ListSkeleton />;
  } else if (empty?.(data)) {
    body = (
      <div className="border-t-2 border-ink">
        <Empty action={emptyAction}>{emptyText}</Empty>
      </div>
    );
  } else {
    body = typeof children === 'function' ? children(data) : children;
  }
  return (
    <section className={`min-w-0 ${className}`} aria-labelledby={title ? id : undefined} aria-busy={poll && data === undefined && !error}>
      {(title || actions) && (
        <header className="mb-2.5 flex flex-wrap items-baseline justify-between gap-3">
          {title && (
            <h2 id={id} className={H2}>
              {title}
              {count != null && <span className="ml-2 text-base font-semibold text-ink-2 tabular-nums font-stretch-100%">{count}</span>}
            </h2>
          )}
          {actions}
        </header>
      )}
      {/* scroll: a long list scrolls inside the panel, under a header that stays put, not the whole page */}
      {scroll ? (
        <div className="max-h-[440px] overflow-y-auto overscroll-contain [&_thead_th]:sticky [&_thead_th]:top-0 [&_thead_th]:z-[1] [&_thead_th]:bg-paper" tabIndex={0} aria-label={title ? `${title}, scrolls` : undefined}>
          {body}
        </div>
      ) : (
        body
      )}
    </section>
  );
}
