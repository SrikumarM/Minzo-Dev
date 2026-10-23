// SPDX-License-Identifier: Apache-2.0
//
// The Checks tab of an environment (docs/web-ui.md section 8). Without environments.manage it is a
// read-only ordered list; with it, an ordered editor with one form per kind that saves the whole
// list, and a 422 shows next to the check it names.
// Props: id (environment id), manage (holds environments.manage), roles (GET /api/roles items).
import { useRef, useState } from 'react';
import { api } from '../lib/api.js';
import { KINDS, checkErrors, move, newCheck, toBody } from '../lib/checks.js';
import { span } from '../lib/time.js';
import { usePoll } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Field } from '../ui/Field.jsx';
import { Panel } from '../ui/Panel.jsx';

const NONE = 'No checks. A deployment to this environment starts without a gate.';

export default function ChecksEditor({ id, manage, roles }) {
  // Loaded once, not polled, so a poll never overwrites an edit in progress.
  const stored = usePoll(() => api(`/api/environments/${id}/checks`), null, [id]);
  return (
    <Panel title="Checks" poll={stored} empty={(d) => !manage && d.length === 0} emptyText={NONE}>
      {(d) => (manage ? <Editor key={id} id={id} initial={d} roles={roles} /> : <ReadOnly list={d} roles={roles} />)}
    </Panel>
  );
}

function ReadOnly({ list, roles }) {
  return (
    <ol className="checks">
      {list.map((c) => (
        <li key={c.id} className="check-item">
          <h3>{KINDS[c.kind] ?? c.kind}</h3>
          <Summary check={c} roles={roles} />
        </li>
      ))}
    </ol>
  );
}

const joined = (list) => (list?.length ? list.join(', ') : '-');

function Summary({ check: { kind, config: c }, roles }) {
  const roleName = (r) => roles.find((x) => x.id === r)?.name ?? r;
  const rows = {
    branch_control: [['Allowed branches', joined(c.allowedBranches)]],
    required_template: [
      ['Repository', c.repository],
      ['Paths', joined(c.paths)],
      ['Refs', joined(c.refs)],
    ],
    approval: [
      ['Approver roles', joined(c.approverRoles?.map(roleName))],
      ['Approver users', joined(c.approverUsers)],
      ['Minimum approvals', c.minApprovals],
      ['Requester may approve', c.allowRequester ? 'Yes' : 'No'],
      ['Timeout', span((c.timeoutMinutes ?? 0) * 60)],
      ['Instructions', c.instructions || '-'],
    ],
    exclusive_lock: [['Runs', 'One deployment at a time']],
  }[kind];
  if (!rows) return null;
  return (
    <dl className="check-config">
      {rows.map(([k, v]) => (
        <div key={k}>
          <dt>{k}</dt>
          <dd>{v}</dd>
        </div>
      ))}
    </dl>
  );
}

function Editor({ id, initial, roles }) {
  const keys = useRef(0);
  const keyed = (list) => list.map((c) => ({ kind: c.kind, config: c.config, key: ++keys.current }));
  const [list, setList] = useState(() => keyed(initial));
  const free = Object.keys(KINDS).filter((k) => !list.some((c) => c.kind === k));
  const [adding, setAdding] = useState(free[0] ?? '');
  const [failed, setFailed] = useState({ byKey: {}, rest: null });
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);
  const kind = free.includes(adding) ? adding : free[0];

  const edit = (key, config) => {
    setSaved(false);
    setList(list.map((c) => (c.key === key ? { ...c, config } : c)));
  };
  const change = (next) => {
    setSaved(false);
    setList(next);
  };
  const save = async (e) => {
    e.preventDefault();
    const posted = list;
    setBusy(true);
    setFailed({ byKey: {}, rest: null });
    try {
      setList(keyed(await api(`/api/environments/${id}/checks`, { method: 'POST', body: toBody(posted) })));
      setSaved(true);
    } catch (err) {
      if (err.status !== 422) setFailed({ byKey: {}, rest: err });
      else {
        // A 422 names checks by position in the list as posted; the text stays on that check if it moves.
        const { byIndex, rest } = checkErrors(err.message);
        setFailed({ byKey: Object.fromEntries(Object.entries(byIndex).map(([i, text]) => [posted[i]?.key, text])), rest: rest || null });
      }
    }
    setBusy(false);
  };

  return (
    <form onSubmit={save} noValidate>
      {list.length === 0 && <p className="muted">{NONE}</p>}
      <ol className="checks">
        {list.map((c, i) => {
          const label = KINDS[c.kind] ?? c.kind;
          return (
            <li key={c.key} className="check-item">
              <div className="check-head">
                <h3>{label}</h3>
                <span className="row-actions">
                  <button type="button" aria-label={`Move ${label} up`} disabled={i === 0} onClick={() => change(move(list, i, -1))}>
                    Move up
                  </button>
                  <button type="button" aria-label={`Move ${label} down`} disabled={i === list.length - 1} onClick={() => change(move(list, i, 1))}>
                    Move down
                  </button>
                  <button type="button" className="danger" aria-label={`Remove ${label}`} onClick={() => change(list.filter((x) => x.key !== c.key))}>
                    Remove
                  </button>
                </span>
              </div>
              <CheckForm check={c} roles={roles} onChange={(config) => edit(c.key, config)} />
              {failed.byKey[c.key] && (
                <p className="error-text" role="alert">
                  {failed.byKey[c.key]}
                </p>
              )}
            </li>
          );
        })}
      </ol>
      {kind && (
        <div className="actions">
          <select aria-label="Kind of check to add" value={kind} onChange={(e) => setAdding(e.target.value)}>
            {free.map((k) => (
              <option key={k} value={k}>
                {KINDS[k]}
              </option>
            ))}
          </select>
          <button type="button" onClick={() => change([...list, { ...newCheck(kind), key: ++keys.current }])}>
            Add check
          </button>
        </div>
      )}
      <Diagnostics error={failed.rest} />
      <div className="actions">
        <button type="submit" className="primary" disabled={busy}>
          Save checks
        </button>
        <span role="status">{saved ? 'Checks saved.' : ''}</span>
      </div>
    </form>
  );
}

// Lines edits a list field as one entry per line; blank lines stay until the list is saved.
function Lines({ label, hint, value, onChange }) {
  return (
    <Field label={label} hint={hint}>
      <textarea rows={3} value={(value ?? []).join('\n')} onChange={(e) => onChange(e.target.value.split('\n'))} />
    </Field>
  );
}

function CheckForm({ check: { kind, config: c }, roles, onChange }) {
  const set = (k) => (v) => onChange({ ...c, [k]: v });
  if (kind === 'branch_control') {
    return <Lines label="Allowed branches" hint="One per line, for example main or refs/heads/release/*." value={c.allowedBranches} onChange={set('allowedBranches')} />;
  }
  if (kind === 'required_template') {
    return (
      <>
        <Field label="Repository" hint="The template repository, for example platform/pipeline-templates.">
          <input value={c.repository ?? ''} onChange={(e) => set('repository')(e.target.value)} />
        </Field>
        <Lines label="Paths" hint="Template files the pipeline may extend, one per line." value={c.paths} onChange={set('paths')} />
        <Lines label="Refs" hint="Allowed refs of the template repository, one per line, for example refs/tags/v*." value={c.refs} onChange={set('refs')} />
      </>
    );
  }
  if (kind === 'approval') {
    const chosen = c.approverRoles ?? [];
    return (
      <>
        <fieldset className="fieldset">
          <legend>Approver roles</legend>
          {roles.map((r) => (
            <label key={r.id} className="check">
              <input
                type="checkbox"
                checked={chosen.includes(r.id)}
                onChange={(e) => set('approverRoles')(e.target.checked ? [...chosen, r.id] : chosen.filter((x) => x !== r.id))}
              />
              {r.name}
            </label>
          ))}
        </fieldset>
        <Lines label="Approver users" hint="Usernames, one per line. Name at least one approver role or user." value={c.approverUsers} onChange={set('approverUsers')} />
        <Field label="Minimum approvals">
          <input type="number" min={1} value={c.minApprovals ?? ''} onChange={(e) => set('minApprovals')(e.target.value)} />
        </Field>
        <label className="check">
          <input type="checkbox" checked={Boolean(c.allowRequester)} onChange={(e) => set('allowRequester')(e.target.checked)} />
          The person who requested the run may approve it
        </label>
        <Field label="Timeout in minutes" hint="1 to 43200. The approval expires after this, and the stage is skipped.">
          <input type="number" min={1} max={43200} value={c.timeoutMinutes ?? ''} onChange={(e) => set('timeoutMinutes')(e.target.value)} />
        </Field>
        <Field label="Instructions" hint="Shown to the approvers.">
          <textarea rows={2} value={c.instructions ?? ''} onChange={(e) => set('instructions')(e.target.value)} />
        </Field>
      </>
    );
  }
  return <p className="muted">Deployments to this environment run one at a time. This check has no settings.</p>;
}
