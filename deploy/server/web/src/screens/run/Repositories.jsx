// SPDX-License-Identifier: Apache-2.0
//
// Repositories: the table of what the run pinned (design 5): Resource name (self first), Repository
// (path, with the connection it is reached by under it), Branch/Tag, Version (10 characters, with a
// copy button) and Related ("None", or the run a pipeline resource was resolved from). Below 640px
// each row stacks its cells under their column names. Props: run (GET /api/runs/{id}).
import { useState } from 'react';
import { Check, Copy } from 'lucide-react';
import { repositoryRows } from '../../lib/run.js';
import { Glyph } from '../../ui/Glyph.jsx';

const CELL = 'px-4 py-3 align-top max-sm:flex max-sm:gap-3 max-sm:px-4 max-sm:py-1.5 max-sm:before:w-24 max-sm:before:shrink-0 max-sm:before:font-semibold max-sm:before:text-ink-2 max-sm:before:content-[attr(data-label)]';

export function Repositories({ run }) {
  const rows = repositoryRows(run);
  return (
    <section id="resources" aria-labelledby="resources-title" className="mt-5 scroll-mt-4 overflow-hidden rounded-panel border border-rule bg-panel shadow-card">
      <h2 id="resources-title" className="px-4 pt-4 pb-3 text-lg font-bold font-stretch-[112%]">
        Repositories
        <span className="ml-2 text-base font-semibold text-ink-2 tabular-nums font-stretch-100%">{rows.length}</span>
      </h2>
      {rows.length === 0 ? (
        <p className="border-t border-rule px-4 py-4 text-ink-2">This run pinned no repository.</p>
      ) : (
        <div role="region" aria-label="Repositories" tabIndex={0} className="overflow-x-auto">
          <table className="w-full border-collapse text-left max-sm:block [&_tbody]:max-sm:block [&_thead]:max-sm:hidden">
            <thead>
              <tr>
                {['Resource name', 'Repository', 'Branch/Tag', 'Version', 'Related'].map((h) => (
                  <th key={h} scope="col" className="border-y border-rule px-4 py-2.5 text-xs font-semibold whitespace-nowrap text-ink-2">
                    {h}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.alias} className="border-b border-rule last:border-b-0 max-sm:block max-sm:py-2.5">
                  <th scope="row" data-label="Resource name" className={`${CELL} font-semibold [overflow-wrap:anywhere]`}>
                    {r.alias}
                  </th>
                  <td data-label="Repository" className={CELL}>
                    <div className="min-w-0 [overflow-wrap:anywhere]">
                      <p>{r.path || <span className="text-ink-2">-</span>}</p>
                      {r.connection && <p className="text-sm text-ink-2">{r.connection}</p>}
                    </div>
                  </td>
                  <td data-label="Branch/Tag" className={CELL}>
                    {r.ref ? (
                      <span className="inline-flex items-center gap-1.5 [overflow-wrap:anywhere]">
                        <Glyph name="branch" size={15} />
                        {r.ref}
                      </span>
                    ) : (
                      <span className="text-ink-2">-</span>
                    )}
                  </td>
                  <td data-label="Version" className={CELL}>
                    {r.sha ? <Version sha={r.sha} /> : <span className="text-ink-2">-</span>}
                  </td>
                  <td data-label="Related" className={CELL}>
                    {r.related ? <a href={`/runs/${r.related}`}>Run {r.related}</a> : <span className="text-ink-2">None</span>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

// Version is the 10-character sha with its full value on hover and a button that copies it.
function Version({ sha }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(sha);
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    } catch {
      // no clipboard (plain http): the full sha is on hover
    }
  };
  return (
    <span className="inline-flex items-center gap-1">
      <span className="font-mono text-[12.5px]" title={sha}>
        {sha.slice(0, 10)}
      </span>
      <button type="button" className="icon h-7 min-h-7 w-7" aria-label={`Copy version ${sha.slice(0, 10)}`} onClick={copy}>
        {copied ? <Check size={14} strokeWidth={1.75} aria-hidden="true" /> : <Copy size={14} strokeWidth={1.75} aria-hidden="true" />}
      </button>
      <span role="status" className="sr-only">
        {copied ? 'Copied' : ''}
      </span>
    </span>
  );
}
