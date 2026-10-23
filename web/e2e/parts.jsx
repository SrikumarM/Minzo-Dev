// SPDX-License-Identifier: Apache-2.0
//
// A page that holds the shared parts no M14 screen uses yet, so the smoke flow can check their
// keyboard behaviour: the side sheet, the overflow menu and the multi-select. The flow bundles it
// with esbuild and serves it on a path the server does not have; it is never in the SPA bundle.
import { useState } from 'react';
import { createRoot } from 'react-dom/client';
import { SideSheet } from '../src/ui/Dialog.jsx';
import { Field } from '../src/ui/Field.jsx';
import { OverflowMenu } from '../src/ui/OverflowMenu.jsx';
import { MultiSelect } from '../src/ui/Select.jsx';
import '../src/style.css';

const POOLS = ['linux', 'windows', 'windows-iis-prod'].map((p) => ({ value: p, label: p }));

function Parts() {
  const [open, setOpen] = useState(false);
  const [pools, setPools] = useState([]);
  const [chosen, setChosen] = useState('');
  const pick = (label) => ({ label, onSelect: () => setChosen(label) });
  return (
    <main>
      <h1>Parts</h1>
      <button type="button" onClick={() => setOpen(true)}>
        New token
      </button>
      <OverflowMenu label="More actions for build-farm" items={[pick('Rotate'), pick('Copy id'), { ...pick('Revoke'), danger: true }]} />
      <p>Chosen: {chosen}</p>
      {open && (
        <SideSheet title="New token" onClose={() => setOpen(false)} onSubmit={() => setOpen(false)} submitLabel="Create token">
          <Field label="Name">
            <input />
          </Field>
          <MultiSelect label="Pools" value={pools} onChange={setPools} options={POOLS} />
        </SideSheet>
      )}
    </main>
  );
}

createRoot(document.getElementById('root')).render(<Parts />);
