// SPDX-License-Identifier: Apache-2.0
//
// JobsTable: the Jobs tab of an agent and of a pool (docs/web-ui.md section 9), the jobs a machine
// ran or runs, newest first, 50 to a page with Load more. A row shows the job's status, its name with
// the run's build number and pipeline, the project, when it was queued, how long it waited and how
// long it ran (live while it runs); a pool adds the Agent column. The job opens its run on the log.
// Jobs of projects the viewer may not see are not listed (the server leaves them out).
// Props: path (GET route of the jobs), pool (adds the Agent column).
import { useState } from 'react';
import { api } from '../lib/api.js';
import { jobHref, jobName, startOf, waitedText } from '../lib/agentJobs.js';
import { useAction, usePoll } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Duration, Time } from '../ui/Time.jsx';
import { settings } from '../lib/prefs.js';

export function JobsTable({ path, pool = false }) {
  const base = `${path}?limit=${settings.pageSize}`;
  const poll = usePoll(() => api(base), 10000, [base]);
  const [older, setOlder] = useState({ base, items: [], cursor: undefined });
  const more = useAction();
  const mine = older.base === base ? older : { items: [], cursor: undefined };
  const next = mine.cursor === undefined ? poll.data?.nextCursor : mine.cursor;
  const loadMore = () =>
    more.run(async () => {
      const page = await api(`${base}&cursor=${encodeURIComponent(next)}`);
      setOlder({ base, items: [...mine.items, ...page.items], cursor: page.nextCursor });
    });
  const rows = (d) => {
    const seen = new Set();
    return [...d.items, ...mine.items].filter((j) => !seen.has(j.dispatchId) && seen.add(j.dispatchId));
  };
  return (
    <Panel poll={poll} empty={(d) => d.items.length === 0} emptyText={pool ? 'No job has been queued for this pool yet.' : 'This agent has not run a job yet.'}>
      {(d) => (
        <>
          <Table label="Jobs" head={['Status', 'Job', 'Project', 'Queued', 'Waited', 'Duration', ...(pool ? ['Agent'] : [])]}>
            {rows(d).map((j) => (
              <tr key={j.dispatchId}>
                <td>
                  <Status status={j.status} result={j.result} compact />
                </td>
                <td className="min-w-0 [overflow-wrap:anywhere]">
                  <a className="font-semibold" href={jobHref(j)}>
                    {jobName(j)}
                  </a>
                  <div className="text-[12.5px] text-ink-2">{`#${j.buildNumber} • ${j.pipeline}`}</div>
                </td>
                <td>{j.project}</td>
                <td className="whitespace-nowrap text-sm">
                  <Time iso={j.queuedAt} />
                </td>
                <td className="whitespace-nowrap text-sm tabular-nums">{waitedText(j)}</td>
                <td className="whitespace-nowrap text-sm">
                  <Duration start={startOf(j)} end={j.finishedAt} />
                </td>
                {pool && <td className="text-sm">{j.agent ?? <span className="text-ink-2">-</span>}</td>}
              </tr>
            ))}
          </Table>
          {next && (
            <div className="my-3.5">
              <button type="button" onClick={loadMore} disabled={more.busy}>
                Load more
              </button>
            </div>
          )}
          <Diagnostics error={more.error} />
        </>
      )}
    </Panel>
  );
}
