// SPDX-License-Identifier: Apache-2.0
//
// Skeleton: the loading screen (ADR 0046). Grey blocks shaped like the content that is coming, with
// a slow shimmer from .skeleton in app.css; the reduced-motion rules there stop the shimmer, so the
// blocks are then still. Every group is one status region read as "Loading" by a screen reader; the
// blocks are hidden from it.
// Skeleton({className}): one block, sized by utilities. Loading({label, className, children}): the
// status region around blocks. ListSkeleton({rows}): ruled rows led by a lamp, for a list.
// TableSkeleton({cols, rows}): the head and rows of a table. RunSkeleton(): the run page, with its
// header, tabs, summary, stage cards and log area.
import { RULE } from './Table.jsx';

export function Skeleton({ className = '' }) {
  return <div aria-hidden="true" className={`skeleton ${className}`} />;
}

export function Loading({ label = 'Loading', className = '', children }) {
  return (
    <div role="status" className={className}>
      <span className="sr-only">{label}</span>
      {children}
    </div>
  );
}

// Line widths vary so a column of them does not read as one bar; they repeat by row.
const WIDTHS = ['w-3/5', 'w-4/5', 'w-2/5', 'w-3/4', 'w-1/2'];
const widthOf = (i) => WIDTHS[i % WIDTHS.length];

export function ListSkeleton({ rows = 5, label }) {
  return (
    <Loading label={label} className={RULE}>
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex items-center gap-3.5 border-b border-rule px-1.5 py-3.5">
          <Skeleton className="size-4 shrink-0 rounded-full" />
          <div className="min-w-0 flex-1">
            <Skeleton className={`h-3.5 ${widthOf(i)}`} />
            <Skeleton className={`mt-2 h-3 ${widthOf(i + 2)} max-w-[320px]`} />
          </div>
          <Skeleton className="hidden h-3.5 w-20 shrink-0 sm:block" />
        </div>
      ))}
    </Loading>
  );
}

export function TableSkeleton({ cols = 4, rows = 5, label }) {
  return (
    <Loading label={label} className={RULE}>
      <div className="flex gap-6 border-b border-rule px-1.5 py-2.5">
        {Array.from({ length: cols }, (_, c) => (
          <Skeleton key={c} className="h-3 w-16 flex-1 max-w-[96px]" />
        ))}
      </div>
      {Array.from({ length: rows }, (_, r) => (
        <div key={r} className="flex gap-6 border-b border-rule px-1.5 py-[15px]">
          {Array.from({ length: cols }, (_, c) => (
            <Skeleton key={c} className={`h-3.5 flex-1 ${c === 0 ? '' : 'max-w-[96px]'}`} />
          ))}
        </div>
      ))}
    </Loading>
  );
}

// The log area is dark in both themes, as the real pane is (JobPane.jsx).
function LogBlock() {
  return (
    <div className="rounded-ctl bg-log p-4" aria-hidden="true">
      {Array.from({ length: 9 }, (_, i) => (
        <div key={i} className="flex items-center gap-3 py-1.5">
          <div className="h-3 w-6 shrink-0 rounded-chip bg-log-dim opacity-25" />
          <div className={`h-3 rounded-chip bg-log-dim opacity-25 ${widthOf(i)}`} />
        </div>
      ))}
    </div>
  );
}

export function RunSkeleton({ label = 'Loading run' }) {
  return (
    <Loading label={label}>
      <div className="mb-5">
        <Skeleton className="mb-3 h-4 w-32" />
        <div className="flex items-start gap-3">
          <Skeleton className="size-[38px] shrink-0 rounded-full" />
          <Skeleton className="mt-1 size-[30px] shrink-0 rounded-full" />
          <div className="min-w-0 flex-1">
            <Skeleton className="h-8 w-3/5 max-w-[576px]" />
            <div className="mt-3 flex flex-wrap gap-x-[18px] gap-y-2">
              <Skeleton className="h-4 w-32" />
              <Skeleton className="h-4 w-24" />
              <Skeleton className="h-4 w-20" />
            </div>
          </div>
          <Skeleton className="hidden h-[34px] w-24 shrink-0 sm:block" />
        </div>
      </div>
      <div className="mb-5 flex gap-6 border-b border-rule pb-3">
        <Skeleton className="h-4 w-16" />
        <Skeleton className="h-4 w-12" />
        <Skeleton className="h-4 w-24" />
      </div>
      <div className="grid gap-x-8 gap-y-4 sm:grid-cols-2 lg:grid-cols-4">
        {Array.from({ length: 4 }, (_, i) => (
          <div key={i}>
            <Skeleton className="h-3 w-16" />
            <Skeleton className="mt-2 h-5 w-3/4" />
          </div>
        ))}
      </div>
      <div className="mt-5 rounded-panel border border-rule bg-panel p-5 max-sm:p-3">
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          {Array.from({ length: 4 }, (_, i) => (
            <div key={i} className="rounded-ctl border border-rule p-3.5">
              <div className="flex items-center gap-2.5">
                <Skeleton className="size-4 shrink-0 rounded-full" />
                <Skeleton className={`h-4 ${widthOf(i)}`} />
              </div>
              <Skeleton className="mt-3 h-3 w-2/5" />
              <Skeleton className="mt-2 h-3 w-1/3" />
            </div>
          ))}
        </div>
        <div className="mt-5">
          <LogBlock />
        </div>
      </div>
    </Loading>
  );
}
