// SPDX-License-Identifier: Apache-2.0
//
// Overview: the Dashboard of every project at once, opened from "All projects" in the project
// switcher. One row per project says what needs a look (pipelines whose newest run failed, runs in
// progress or queued, reviews waiting) and opens that project's Dashboard; below it, the newest
// runs of every project and the reviews the user can decide. It reads only routes the project
// screens read: one pipeline list and one run list per project.
// shortcut: the reads grow with the number of projects (two calls each, in parallel), add an
// all-projects summary route when a server holds hundreds of projects (TD-141).
import { api } from '../lib/api.js';
import { allPages, everyPage, overviewRows } from '../lib/dashboard.js';
import { projectPath } from '../lib/router.js';
import { usePoll } from '../hooks.js';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { Reviews, RunList } from './Dashboard.jsx';

const EVERY = 15000;
// RECENT runs are read from each project; the list shows the newest RECENT * 3 of them together.
const RECENT = 5;
const dash = <span className="text-ink-2">-</span>;

export default function Overview({ session }) {
  const { global, projects: grants } = session.me.effective;
  const reviews = [global, ...Object.values(grants)].some((g) => g['approvals.view']);
  const poll = usePoll(
    async () => {
      const lists = {};
      const runs = [];
      await Promise.all(
        session.projects.map(async (p) => {
          const e = encodeURIComponent(p);
          lists[p] = await allPages(api, `/api/projects/${e}/pipelines`).catch(() => null); // no access: a dash
          if (lists[p]) runs.push(...(await api(`/api/runs?project=${e}&limit=${RECENT}`).then((r) => r.items, () => [])));
        }),
      );
      const approvals = reviews ? await everyPage('/api/approvals?decidable=true').then((d) => d.items, () => []) : [];
      const names = new Map(Object.values(lists).flatMap((l) => l ?? []).map((x) => [x.id, x.name]));
      return {
        rows: overviewRows(session.projects, lists, approvals),
        runs: runs
          .sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt))
          .slice(0, RECENT * 3)
          .map((r) => ({ ...r, pipeline: names.get(r.pipelineId) ?? '' })),
      };
    },
    EVERY,
    [session.projects.join('\n'), reviews],
  );
  const num = (n, bad) => (n === 0 ? dash : <span className={bad ? 'font-semibold text-bad' : 'font-semibold'}>{n}</span>);
  return (
    <>
      <PageHeader title="Dashboard" description={`All projects, ${session.projects.length}. Projects that need a look come first.`} />
      <Panel title="Projects" poll={poll} empty={(d) => d.rows.length === 0} emptyText="You can see no project yet.">
        {(d) => (
          <Table
            label="Projects"
            head={['Project', { label: 'Pipelines', num: true }, { label: 'Last run failed', num: true }, { label: 'Running or queued', num: true }, { label: 'Waiting for review', num: true }, 'Latest run']}
          >
            {d.rows.map((r) => (
              <tr key={r.project}>
                <td>
                  <a className="font-semibold" href={projectPath(r.project)}>
                    {r.project}
                  </a>
                </td>
                <td className="num">{r.readable ? r.pipelines : dash}</td>
                <td className="num">{r.readable ? num(r.failed, true) : dash}</td>
                <td className="num">{r.readable ? num(r.active) : dash}</td>
                <td className="num">{reviews ? num(r.waiting) : dash}</td>
                <td>
                  {r.last ? (
                    <span className="flex items-center gap-2 whitespace-nowrap">
                      <Status status={r.last.status} result={r.last.result} reason={r.last.waitingReason} compact />
                      <a href={`/runs/${r.last.id}`}>{r.last.buildNumber ?? r.last.number}</a>
                      <Time iso={r.last.finishedAt ?? r.last.startedAt ?? r.last.createdAt} />
                    </span>
                  ) : (
                    dash
                  )}
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      <div className="mt-[34px] grid items-start gap-[34px] lg:grid-cols-[minmax(0,1.65fr)_minmax(0,1fr)] lg:gap-11">
        <Panel title="Recent runs" poll={poll} empty={(d) => d.runs.length === 0} emptyText="No run has started in any project yet.">
          {(d) => <RunList runs={d.runs} showProject />}
        </Panel>
        {reviews && <Reviews />}
      </div>
    </>
  );
}
