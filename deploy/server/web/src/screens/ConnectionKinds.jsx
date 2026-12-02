// SPDX-License-Identifier: Apache-2.0
//
// Connection kinds (docs/web-ui.md section 11): the reference the Connections dialog links to in a
// new tab, where the kinds no longer fit. One entry per kind, in the dialog's two groups, with its
// label, the line the picker shows and the longer note. Everything comes from
// GET /api/connection-kinds, so this page holds no kind label and no host name (ADR 0026) and a
// kind added to the server appears here on its own.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { filterKinds, kindGroups } from '../lib/admin.js';
import { usePoll } from '../hooks.js';
import { Empty } from '../ui/Empty.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';

export default function ConnectionKinds() {
  const list = usePoll(() => api('/api/connection-kinds'));
  const [search, setSearch] = useState('');
  return (
    <>
      <PageHeader title="Connection kinds" description="What each kind of connection connects to, and what pipelines use it for. The kind is chosen once, when the connection is created." />
      {/* plain: the groups below draw their own cards */}
      <Panel plain poll={list} empty={(d) => d.items.length === 0} emptyText="No connection kinds in this build.">
        {(d) => {
          const shown = filterKinds(d.items, search);
          return (
            <>
              <Toolbar searchLabel="Search kinds" search={search} onSearch={setSearch} count={`${shown.length} of ${d.items.length} kinds`} />
              {shown.length === 0 && <Empty>No kind matches {search.trim()}.</Empty>}
              {kindGroups(shown).map(
                ([group, kinds]) =>
                  kinds.length > 0 && (
                    <Panel key={group} title={group} count={kinds.length} className="mb-[34px]">
                      <dl>
                        {kinds.map((k) => (
                          <div key={k.kind} className="border-b border-rule px-1.5 py-3.5 last:border-b-0">
                            <dt className="flex flex-wrap items-baseline gap-x-2.5">
                              <span className="text-lg font-semibold">{k.label}</span>
                              {/* the stored kind, which the YAML and the API use */}
                              <span className="font-mono text-xs text-ink-2">{k.kind}</span>
                            </dt>
                            <dd className="mt-1 max-w-[76ch]">
                              {k.description}
                              <span className="mt-1 block text-ink-2">{k.details}</span>
                            </dd>
                          </div>
                        ))}
                      </dl>
                    </Panel>
                  ),
              )}
            </>
          );
        }}
      </Panel>
    </>
  );
}
