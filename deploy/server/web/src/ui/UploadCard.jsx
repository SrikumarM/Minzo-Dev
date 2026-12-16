// SPDX-License-Identifier: Apache-2.0
//
// UploadCard: the large uploads (lib/uploads.js) in the corner of the window, on every page, so the
// user works on while they go. One row a file: its name, its status, a bar and how much is sent. When
// every file is in, the card closes itself after 8 s; with a failure it stays, with the reason, until
// Close. useFinished(kind, fn) calls fn each time the server has taken a file of that kind.
import { useEffect, useRef, useSyncExternalStore } from 'react';
import { clearUploads, finished, isActive, percentOf, subscribe, titleOf, uploads, wordOf } from '../lib/uploads.js';
import { sizeText } from '../lib/downloads.js';
import { Dots } from './Dots.jsx';
import { Glyph } from './Glyph.jsx';
import { Icon } from './Icon.jsx';

export function useFinished(kind, fn) {
  const n = useSyncExternalStore(subscribe, () => finished(kind));
  const seen = useRef(n);
  useEffect(() => {
    if (seen.current === n) return;
    seen.current = n;
    fn();
  }, [n]);
}

const BAR = { done: 'bg-ok', failed: 'bg-bad' };
const WORD = { done: 'text-ok', failed: 'text-bad' };

export function UploadCard() {
  const items = useSyncExternalStore(subscribe, uploads);
  const busy = isActive(items);
  const failed = items.some((i) => i.state === 'failed');
  useEffect(() => {
    if (busy || failed || !items.length) return;
    const t = setTimeout(clearUploads, 8000);
    return () => clearTimeout(t);
  }, [busy, failed, items]);
  if (!items.length) return null;
  return (
    <section aria-label="Uploads" className="pointer-events-auto w-[min(340px,100%)] rounded-panel border border-edge bg-panel px-4 py-3 text-ink shadow-toast">
      <header className="flex min-h-[30px] items-center gap-2.5">
        {busy ? <Dots size={18} /> : <Icon name={failed ? 'failed' : 'succeeded'} size={18} />}
        <p role="status" className="min-w-0 flex-1 font-bold [overflow-wrap:anywhere]">
          {titleOf(items)}
        </p>
        {!busy && (
          <button type="button" className="icon -mr-2" aria-label="Close uploads" title="Close" onClick={clearUploads}>
            <Glyph name="close" />
          </button>
        )}
      </header>
      <ul className="max-h-[calc(50vh/var(--zoom))] overflow-y-auto">
        {items.map((i) => (
          <li key={i.id} className="border-t border-rule py-2.5 first:border-0 last:pb-0.5">
            <div className="flex items-baseline justify-between gap-3">
              <span className="min-w-0 font-semibold [overflow-wrap:anywhere]">{i.name}</span>
              <span className={`shrink-0 text-sm tabular-nums ${WORD[i.state] ?? 'text-ink-2'}`}>{wordOf(i)}</span>
            </div>
            <div role="progressbar" aria-label={i.name} aria-valuemin={0} aria-valuemax={100} aria-valuenow={percentOf(i)} className="my-1.5 h-1.5 overflow-hidden rounded-full bg-rule">
              <div className={`h-full rounded-full ${BAR[i.state] ?? 'bg-live'}`} style={{ width: `${percentOf(i)}%` }} />
            </div>
            {i.error ? (
              <p role="alert" className="text-sm text-bad">
                {i.error.message}
              </p>
            ) : (
              <p className="text-sm text-ink-2 tabular-nums">
                {sizeText(i.sent)} of {sizeText(i.size)}
              </p>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
