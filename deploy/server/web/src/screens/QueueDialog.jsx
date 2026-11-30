// SPDX-License-Identifier: Apache-2.0
//
// QueueDialog: queue a manual run in a dialog (docs/web-ui.md section 5). The branch is chosen from
// the repository's live branches (GET .../ref-branches); if that host list cannot be read the field
// falls back to free text. The branch's parameters load when the dialog opens and when the branch
// changes, never per keystroke, because each load fetches from the git host (KTD12). A 422 keeps
// every input.
// Props: project, pipeline (an item of GET /api/projects/{p}/pipelines), from ({branch, parameters}
// of a run, for Run new), onClose.
import { useEffect, useRef, useState } from 'react';
import { api } from '../lib/api.js';
import { fieldFor, initialValues, queueBody } from '../lib/queue.js';
import { navigate, useAction } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Field, LABEL } from '../ui/Field.jsx';

export function QueueDialog({ project, pipeline, from, onClose }) {
  const base = `/api/projects/${encodeURIComponent(project)}/pipelines/${pipeline.id}`;
  const [branch, setBranch] = useState(from?.branch ?? pipeline.defaultBranch);
  const [branches, setBranches] = useState(null); // string[] once loaded, [] when the host list is unavailable
  const [params, setParams] = useState(null); // {branch, list} once loaded
  const [values, setValues] = useState({});
  const [rows, setRows] = useState([]);
  const load = useAction();
  const loadBranches = useAction();
  const act = useAction();
  const wanted = useRef(null);

  const loadParams = async (b) => {
    if (wanted.current === b) return;
    wanted.current = b;
    setParams(null);
    const res = await load.run(() => api(`${base}/parameters?branch=${encodeURIComponent(b)}`));
    if (wanted.current !== b) return;
    if (!res) return void (wanted.current = null); // leaving the field again retries
    setParams({ branch: b, list: res.value.parameters });
    setValues(initialValues(res.value.parameters, from?.parameters ?? {}));
  };
  useEffect(() => {
    loadParams(branch);
    (async () => {
      const res = await loadBranches.run(() => api(`${base}/ref-branches`));
      setBranches(res ? res.value.branches : []); // [] falls back to the free-text field
    })();
  }, []);

  const pickBranch = (b) => {
    setBranch(b);
    loadParams(b);
  };

  const submit = async () => {
    const body = queueBody(branch, params?.list ?? [], values, rows);
    const res = await act.run(() => api(`${base}/runs`, { method: 'POST', body }));
    if (res) {
      navigate(`/runs/${res.value.id}`);
      onClose();
    }
  };

  const set = (name, v) => setValues({ ...values, [name]: v });
  const editRow = (i, patch) => setRows(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));

  return (
    <Dialog title={`Run ${pipeline.name}`} onClose={onClose} onSubmit={submit} submitLabel="Queue run" busy={act.busy || load.busy} error={act.error}>
      <Field
        label="Branch"
        hint={branches && branches.length ? 'Pick the branch to run.' : "Leave the field or press Enter to load the branch's parameters."}
      >
        {branches === null ? (
          <select disabled aria-label="Branch">
            <option>Loading branches…</option>
          </select>
        ) : branches.length ? (
          <select value={branch} onChange={(e) => pickBranch(e.target.value)}>
            {!branches.includes(branch) && <option value={branch}>{branch}</option>}
            {branches.map((b) => (
              <option key={b} value={b}>
                {b}
              </option>
            ))}
          </select>
        ) : (
          <input
            required
            value={branch}
            onChange={(e) => setBranch(e.target.value)}
            onBlur={() => loadParams(branch.trim())}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                loadParams(branch.trim());
              }
            }}
          />
        )}
      </Field>

      <h3 className="mt-1 mb-2 text-[14.5px] font-bold">Parameters</h3>
      <Diagnostics error={load.error} />
      {load.busy && <p className="text-ink-2">Loading parameters</p>}
      {params?.list.length === 0 && <p className="text-ink-2">This branch declares no parameters.</p>}
      {params?.list.map((p) => (
        <Param key={`${params.branch}/${p.name}`} p={p} value={values[p.name]} onChange={(v) => set(p.name, v)} />
      ))}

      <fieldset className="mb-3.5 min-w-0">
        <legend className={`${LABEL} mb-2`}>Variables</legend>
        <p className="mb-3 text-sm text-ink-2">A variable with the same name in the YAML wins over this value.</p>
        {rows.map((r, i) => {
          const label = r.name || `variable ${i + 1}`;
          return (
            <div key={i} className="mb-2 grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] items-center gap-2">
              <input aria-label="Variable name" value={r.name} onChange={(e) => editRow(i, { name: e.target.value })} />
              <input aria-label={`Value of ${label}`} value={r.value} onChange={(e) => editRow(i, { value: e.target.value })} />
              <button type="button" className="text" aria-label={`Remove ${label}`} onClick={() => setRows(rows.filter((_, j) => j !== i))}>
                Remove
              </button>
            </div>
          );
        })}
        <button type="button" onClick={() => setRows([...rows, { name: '', value: '' }])}>
          Add variable
        </button>
      </fieldset>
    </Dialog>
  );
}

// Param is one runtime parameter's field, labelled with its displayName; a required one says so
// but is left to the server, so a missing value comes back as its 422 diagnostic.
function Param({ p, value, onChange }) {
  const field = fieldFor(p);
  const label = p.displayName || p.name;
  const hint = [p.required && 'Required.', field === 'yaml' && 'YAML or JSON. The server checks it.'].filter(Boolean).join(' ') || undefined;
  if (field === 'checkbox') {
    return (
      <label className="mb-3.5 flex items-center gap-2">
        <input className="size-4" type="checkbox" checked={value} onChange={(e) => onChange(e.target.checked)} />
        {label}
      </label>
    );
  }
  if (field === 'list') {
    return (
      <fieldset className="mb-3.5 min-w-0">
        <legend className={`${LABEL} mb-2`}>{label}</legend>
        {hint && <p className="mb-3 text-sm text-ink-2">{hint}</p>}
        {value.map((v, i) => (
          <div key={i} className="mb-2 grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2">
            <input aria-label={`${label} value ${i + 1}`} value={v} onChange={(e) => onChange(value.map((x, j) => (j === i ? e.target.value : x)))} />
            <button type="button" className="text" aria-label={`Remove ${label} value ${i + 1}`} onClick={() => onChange(value.filter((_, j) => j !== i))}>
              Remove
            </button>
          </div>
        ))}
        <button type="button" onClick={() => onChange([...value, ''])}>
          Add value
        </button>
      </fieldset>
    );
  }
  const common = { value, 'aria-required': p.required || undefined, onChange: (e) => onChange(e.target.value) };
  return (
    <Field label={label} hint={hint}>
      {field === 'select' ? (
        <select {...common}>
          {value === '' && <option value="">Choose a value</option>}
          {p.values.map((v) => (
            <option key={String(v)}>{String(v)}</option>
          ))}
        </select>
      ) : field === 'yaml' ? (
        <textarea rows={4} spellCheck={false} {...common} />
      ) : (
        <input type={field === 'number' ? 'number' : 'text'} {...common} />
      )}
    </Field>
  );
}
