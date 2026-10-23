// SPDX-License-Identifier: Apache-2.0
//
// Panel: one region with its heading that loads, fails and empties on its own (KTD4).
// Props: title, count (number beside the title), actions (node at the heading's right),
// poll ({data, error, loading, reload} from usePoll; leave out for static content),
// empty (data => true when there is nothing to show), emptyText, emptyAction (node, when permitted),
// className, children (data => node, or a node).
import { useId } from 'react';

export function Panel({ title, count, actions, poll, empty, emptyText, emptyAction, className = '', children }) {
  const id = useId();
  const { data, error, reload } = poll ?? {};
  let body;
  if (error) {
    body = (
      <p className="panel-state error-text" role="alert">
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
    body = <p className="panel-state muted">Loading</p>;
  } else if (empty?.(data)) {
    body = (
      <div className="panel-empty">
        <p>{emptyText}</p>
        {emptyAction}
      </div>
    );
  } else {
    body = typeof children === 'function' ? children(data) : children;
  }
  return (
    <section className={`panel ${className}`} aria-labelledby={title ? id : undefined} aria-busy={poll && data === undefined && !error}>
      {(title || actions) && (
        <header className="panel-head">
          {title && (
            <h2 id={id}>
              {title}
              {count != null && <span className="count">{count}</span>}
            </h2>
          )}
          {actions}
        </header>
      )}
      {body}
    </section>
  );
}
