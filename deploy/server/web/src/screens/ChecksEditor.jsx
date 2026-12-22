// SPDX-License-Identifier: Apache-2.0
//
// The Approvals and checks tab of an environment (docs/web-ui.md section 8, plan R91, R92): the
// "Check execution order" table, and with environments.checks.edit, Add new for a kind the
// environment lacks, Edit in a dialog, Move up and down, and Delete. Every save posts the whole
// ordered list; a 422 shows in the dialog of the check it names, and any other refusal (such as the
// server's own-scope 403) beside the action. Without the permission the table is read-only.
// Props: id (environment id), env (its name), project (the environment's project, for the Branch
// control picker), edit (holds environments.checks.edit), roles (GET /api/roles items). A secure
// file's tab (ADR 0076) passes path (its checks route), kinds (FILE_KINDS), gate (the empty text) and
// users (who waits), and gets no Branch control picker, which browses an environment's repositories.
import { useRef, useState } from 'react';
import { api } from '../lib/api.js';
import BranchPicker from './BranchPicker.jsx';
import { KINDS, checkErrors, checkRow, freeKinds, move, newCheck, toBody } from '../lib/checks.js';
import { useAction, usePoll } from '../hooks.js';
import { Dialog } from '../ui/Dialog.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { CHECK, Field } from '../ui/Field.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { Panel } from '../ui/Panel.jsx';
import { MultiSelect } from '../ui/Select.jsx';
import { Table } from '../ui/Table.jsx';
import { useToast } from '../ui/Toast.jsx';

export default function ChecksEditor({ id, env, project, edit, roles, path, kinds, gate, users }) {
  const route = path ?? `/api/environments/${id}/checks`;
  // Loaded once and after each save, not polled, so the table never changes under an open menu.
  const stored = usePoll(() => api(route), null, [route]);
  const [editing, setEditing] = useState(null); // {index, kind, config}
  const [deleting, setDeleting] = useState(null); // index
  const act = useAction();
  const toast = useToast();
  const roleName = (r) => roles.find((x) => x.id === r)?.name;
  const list = stored.data ?? [];
  const label = (c) => `${KINDS[c.kind] ?? c.kind} check`;

  // save posts next as the whole ordered list and reloads the table.
  const save = (next) => api(route, { method: 'POST', body: toBody(next) });
  const saved = (text) => {
    toast(text);
    stored.reload();
  };
  const reorder = async (i, delta) => {
    if (await act.run(() => save(move(list, i, delta)))) saved('Check order saved');
  };
  const free = freeKinds(list, kinds);
  const add = edit && free.length > 0 && (
    <OverflowMenu
      label="Add new check"
      trigger="Add new"
      className=""
      items={free.map((k) => ({ label: KINDS[k], onSelect: () => setEditing({ index: list.length, ...newCheck(k) }) }))}
    />
  );

  return (
    <>
      <Panel
        title="Check execution order"
        actions={add}
        poll={stored}
        empty={(d) => d.length === 0}
        emptyText={gate ?? `No checks. A deployment to ${env} starts without a gate.`}
      >
        {(d) => (
          <>
            <Table label={`Checks of ${env}`} head={[{ label: 'Order', num: true }, 'Display name', 'Type', 'Timeout', 'Details', ...(edit ? [''] : [])]}>
              {d.map((c, i) => {
                const row = checkRow(c, roleName);
                return (
                  <tr key={c.id ?? c.kind}>
                    <td className="num">{i + 1}</td>
                    <td className="font-semibold">{row.name}</td>
                    <td>{row.type}</td>
                    <td>{row.timeout === '-' ? <span className="text-ink-2">-</span> : row.timeout}</td>
                    <td className="break-words">
                      <Details row={row} />
                    </td>
                    {edit && (
                      <td className="text-right">
                        <span className="inline-flex items-center gap-2">
                          <button type="button" className="text" aria-label={`Edit ${label(c)}`} onClick={() => setEditing({ index: i, kind: c.kind, config: c.config })}>
                            Edit
                          </button>
                          <OverflowMenu
                            label={`More actions for ${label(c)}`}
                            items={[
                              ...(i > 0 ? [{ label: 'Move up', onSelect: () => reorder(i, -1) }] : []),
                              ...(i < d.length - 1 ? [{ label: 'Move down', onSelect: () => reorder(i, 1) }] : []),
                              { label: 'Delete', danger: true, onSelect: () => setDeleting(i) },
                            ]}
                          />
                        </span>
                      </td>
                    )}
                  </tr>
                );
              })}
            </Table>
            <Diagnostics error={act.error} />
          </>
        )}
      </Panel>
      {editing && (
        <CheckDialog
          id={path ? null : id}
          env={env}
          project={project}
          check={editing}
          roles={roles}
          save={(c) => save(list.map((x, i) => (i === editing.index ? c : x)).concat(editing.index === list.length ? [c] : []))}
          onClose={(done) => {
            setEditing(null);
            if (done) saved(`${label(editing)} saved`);
          }}
        />
      )}
      {deleting !== null && (
        <DeleteCheck
          env={env}
          users={users ?? `Deployments to ${env}`}
          label={label(list[deleting])}
          save={() => save(list.filter((_, i) => i !== deleting))}
          onClose={(done) => {
            if (done) saved(`${label(list[deleting])} deleted`);
            setDeleting(null);
          }}
        />
      )}
    </>
  );
}

// Details is the R91 details cell: approver initials (four, then +N), or the check's own facts.
function Details({ row }) {
  if (row.type !== 'Approval') return row.details || null;
  return (
    <span className="inline-flex items-center gap-1 whitespace-nowrap">
      <span className="sr-only">Approvers: {row.approvers.join(', ')}</span>
      {row.initials.map((s, i) => (
        <span key={i} className="inline-grid h-6 min-w-6 flex-none place-items-center rounded-full bg-tint px-1 text-xs font-semibold" title={row.approvers[i]} aria-hidden="true">
          {s}
        </span>
      ))}
      {row.more > 0 && (
        <span className="ml-0.5 text-sm text-ink-2 tabular-nums" aria-hidden="true">
          +{row.more}
        </span>
      )}
    </span>
  );
}

function CheckDialog({ id, env, project, check, roles, save, onClose }) {
  const [config, setConfig] = useState(check.config);
  const act = useAction();
  const name = KINDS[check.kind] ?? check.kind;
  const submit = async () => {
    if (await act.run(() => save({ kind: check.kind, config }))) onClose(true);
  };
  // A 422 names checks by position; this dialog changes one, so its text is shown without the prefix.
  let error = act.error;
  if (error?.status === 422) {
    const { byIndex, rest } = checkErrors(error.message);
    const text = [...Object.values(byIndex), rest].filter(Boolean).join(' ');
    error = text.charAt(0).toUpperCase() + text.slice(1);
  }
  return (
    <Dialog title={`${name} check of ${env}`} onClose={() => onClose(false)} onSubmit={submit} submitLabel="Save check" busy={act.busy} error={error}>
      <CheckForm id={id} project={project} kind={check.kind} config={config} roles={roles} onChange={setConfig} />
    </Dialog>
  );
}

function DeleteCheck({ env, users, label, save, onClose }) {
  const act = useAction();
  const submit = async () => {
    if (await act.run(save)) onClose(true);
  };
  return (
    <Dialog size="sm" title={`Delete the ${label} of ${env}?`} onClose={() => onClose(false)} onSubmit={submit} submitLabel="Delete check" busy={act.busy} error={act.error} danger>
      <p>{users} no longer wait for it. The other checks keep their order.</p>
    </Dialog>
  );
}

// Lines edits a list field as one entry per line; blank lines stay until the list is saved.
// inputRef, when given, reaches the textarea, so what writes into it can hand the focus back.
function Lines({ label, hint, value, onChange, inputRef }) {
  return (
    <Field label={label} hint={hint}>
      <textarea ref={inputRef} rows={3} value={(value ?? []).join('\n')} onChange={(e) => onChange(e.target.value.split('\n'))} />
    </Field>
  );
}

function CheckForm({ id, project, kind, config: c, roles, onChange }) {
  const set = (k) => (v) => onChange({ ...c, [k]: v });
  const allowed = useRef(null);
  if (kind === 'branch_control') {
    // The textarea is first, so the dialog opens with the focus on it, and the picker only adds to
    // what it holds: a glob is typed there, since no picker can express one.
    return (
      <>
        <Lines
          label="Allowed branches"
          hint="One per line, for example main or refs/heads/release/*."
          value={c.allowedBranches}
          onChange={set('allowedBranches')}
          inputRef={allowed}
        />
        {id && <BranchPicker id={id} project={project} lines={c.allowedBranches} onAdd={set('allowedBranches')} onFocusLines={() => allowed.current?.focus()} />}
      </>
    );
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
    return (
      <>
        <MultiSelect label="Approver roles" value={c.approverRoles ?? []} onChange={set('approverRoles')} options={roles.map((r) => ({ value: r.id, label: r.name }))} />
        <div className="mb-3.5 flex flex-col gap-[5px] [&>div]:mb-0">
          <MultiSelect
            label="Approver users"
            value={c.approverUsers ?? []}
            onChange={set('approverUsers')}
            source="/api/users"
            toOption={(u) => ({ value: u.username, label: u.username })}
          />
          <span className="text-sm text-ink-2">Name at least one approver role or user.</span>
        </div>
        <Field label="Minimum approvals">
          <input type="number" min={1} value={c.minApprovals ?? ''} onChange={(e) => set('minApprovals')(e.target.value)} />
        </Field>
        <label className={CHECK}>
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
  return <p className="text-ink-2">Deployments to this environment run one at a time. This check has no settings.</p>;
}
