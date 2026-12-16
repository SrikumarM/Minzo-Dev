// SPDX-License-Identifier: Apache-2.0
//
// Where a run's time went (docs/web-ui.md section 2, Durations): the time its jobs really ran, which
// the stage cards and the Jobs list show, and the Summary card's split of the whole run. Worked out
// from the timeline and the approvals. A span is [from, to] in ms; every list of spans is merged.
// shortcut: step times are the agent's clock and the rest the server's, so an agent whose clock is off moves time between Running and Waiting for an agent; send the dispatch's own server times on the timeline if that shows
import { attemptSpan } from './run.js';

const ms = (iso) => Date.parse(iso);

// merge sorts spans and joins the ones that touch, so parallel jobs are not counted twice.
function merge(spans) {
  const out = [];
  for (const [from, to] of spans.filter(([a, b]) => b > a).sort((a, b) => a[0] - b[0])) {
    const last = out.at(-1);
    if (last && from <= last[1]) last[1] = Math.max(last[1], to);
    else out.push([from, to]);
  }
  return out;
}

// minus is what is left of spans outside cut; both are merged.
const minus = (spans, cut) =>
  cut.reduce((rest, [a, b]) => rest.flatMap(([from, to]) => [[from, Math.min(to, a)], [Math.max(from, b), to]].filter(([x, y]) => y > x)), spans);

const total = (spans) => spans.reduce((n, [from, to]) => n + to - from, 0);

// held is when the approvals waited for a person: until the last decision, or now while pending. One
// that closed with no decision counts to its expiry, which the end of the run cuts short.
const held = (approvals, now) =>
  merge(approvals.map((a) => [ms(a.requestedAt), a.status === 'pending' ? now : a.decisions?.length ? Math.max(...a.decisions.map((d) => ms(d.at))) : ms(a.expiresAt)]));

// worked is when the job ran: from the first step to the last of each of its dispatches. A server
// job has no agent; it runs from its start, except while its own manual approval waits.
function worked(job, approvals, now) {
  if (job.kind === 'server') {
    if (!job.startedAt) return [];
    const asked = approvals.filter((a) => a.kind === 'manual' && a.job?.toLowerCase() === job.name.toLowerCase());
    return minus(merge([[ms(job.startedAt), job.finishedAt ? ms(job.finishedAt) : now]]), held(asked, now));
  }
  return merge(
    job.dispatches.flatMap((d) => {
      const steps = d.steps.filter((s) => s.startedAt);
      if (!steps.length) return [];
      const start = Math.min(...steps.map((s) => ms(s.startedAt)));
      if (d.status !== 'completed') return [[start, now]];
      // a step with no end is one whose agent was lost: the job's end closes it
      return [[start, Math.max(...steps.map((s) => ms(s.finishedAt ?? job.finishedAt ?? s.startedAt)))]];
    }),
  );
}

// ranSeconds is how long jobs really ran, parallel ones counted once. A carried job ran in an earlier
// attempt, so a stage leaves it out; asked for alone, it shows the time it took there.
export function ranSeconds(jobs, approvals, now) {
  const own = jobs.length === 1 ? jobs : jobs.filter((j) => !j.carried);
  return total(merge(own.flatMap((j) => worked(j, approvals, now)))) / 1000;
}

// runParts splits the shown attempt's time, from its start to its end or now, into [label, seconds]
// rows that add up to the total: Running when any job ran, else Waiting for an agent when a started
// job had none, else Waiting for approval, else Other. stages are those of every attempt.
export function runParts(run, stages, approvals, now) {
  const { start, end } = attemptSpan(run);
  if (!start) return [];
  const span = merge([[ms(start), end ? ms(end) : now]]);
  const jobs = stages.flatMap((s) => {
    const own = approvals.filter((a) => a.stage?.toLowerCase() === s.name.toLowerCase() && (a.stageAttempt ?? 1) === (s.attempt ?? 1));
    return s.jobs.filter((j) => !j.carried).map((j) => ({ job: j, ran: worked(j, own, now) }));
  });
  const running = merge(jobs.flatMap((j) => j.ran));
  const queued = merge(
    jobs
      .filter(({ job }) => job.kind !== 'server' && job.startedAt)
      .map(({ job, ran }) => [ms(job.startedAt), !job.finishedAt ? now : (ran.at(-1)?.[1] ?? ms(job.finishedAt))]),
  );
  let rest = span;
  const parts = [['Running', running], ['Waiting for an agent', queued], ['Waiting for approval', held(approvals, now)]].map(([label, spans]) => {
    const left = minus(rest, spans);
    const took = total(rest) - total(left);
    rest = left;
    return { label, took };
  });
  parts.push({ label: 'Other', took: total(rest) });
  // Whole seconds that still add up: the seconds lost to rounding down go to the largest fractions.
  for (const p of parts) p.seconds = Math.floor(p.took / 1000);
  let lost = Math.floor(total(span) / 1000) - parts.reduce((n, p) => n + p.seconds, 0);
  for (const p of [...parts].sort((a, b) => (b.took % 1000) - (a.took % 1000))) if (lost-- > 0) p.seconds++;
  // Running under a second still shows, as "<1 s": the run did run
  return parts.filter((p) => p.seconds > 0 || (p.label === 'Running' && p.took > 0)).map((p) => [p.label, p.seconds || p.took / 1000]);
}
