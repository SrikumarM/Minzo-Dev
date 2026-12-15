// SPDX-License-Identifier: Apache-2.0
//
// FolderPicker picks a folder the project's folder records or pipelines already use, or takes a new
// path, which wins (R63). It calls onChange with the folder path, "" for the root. Props: project,
// value (the starting folder), onChange, pipelines (the project's pipelines, for their folders).
import { useState } from 'react';
import { api } from '../lib/api.js';
import { allPages } from '../lib/dashboard.js';
import { folderPaths } from '../lib/pipelines.js';
import { usePoll } from '../hooks.js';
import { Field } from './Field.jsx';
import { Select } from './Select.jsx';

const ROOT = '/';

export function FolderPicker({ project, value, onChange, pipelines }) {
  const records = usePoll(() => allPages(api, `/api/projects/${encodeURIComponent(project)}/folders`), null, [project]);
  const known = folderPaths(pipelines, records.data ?? []);
  // null until the user picks: the starting folder shows once the folder list has loaded.
  const [picked, setPicked] = useState(null);
  const [typed, setTyped] = useState('');
  const shown = picked ?? (known.includes(value) ? value : ROOT);
  const set = (p, t) => {
    setPicked(p);
    setTyped(t);
    onChange(t.trim() || (p === ROOT ? '' : p));
  };
  return (
    <>
      <Select label="Folder" value={shown} onChange={(v) => set(v, typed)} options={[{ value: ROOT, label: 'No folder' }, ...known.map((f) => ({ value: f, label: f }))]} />
      <Field label="New folder" hint="Optional. Names separated by /, such as web/frontend. It wins over the folder above.">
        <input value={typed} onChange={(e) => set(shown, e.target.value)} />
      </Field>
    </>
  );
}
