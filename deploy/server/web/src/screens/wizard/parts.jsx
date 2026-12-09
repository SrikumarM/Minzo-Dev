// SPDX-License-Identifier: Apache-2.0
//
// The wizard's shared parts (ADR 0026): the step bar, the page heading, the row classes, the
// glyphs of the starters and a branch picker that reads the repository's branches.
import { forwardRef, useEffect, useState } from 'react';
import { BookMarked, Braces, Code, Container, File, Folder, FolderOpen, GitBranch, Layers, Package, Terminal } from 'lucide-react';
import { api } from '../../lib/api.js';
import { STEPS, stepIndex } from '../../lib/wizard.js';
import { Glyph } from '../../ui/Glyph.jsx';
import { H1 } from '../../ui/PageHeader.jsx';
import { Select } from '../../ui/Select.jsx';
import { RULE } from '../../ui/Table.jsx';

// A list row that is one big button: 56px tall at least, 44px of touch on a phone, no button chrome.
export const ROW_BUTTON =
  'flex min-h-14 w-full items-center justify-start gap-4 rounded-none border-0 bg-transparent px-1.5 py-3 text-left font-normal whitespace-normal hover:bg-tint max-sm:gap-3';
export const LIST = RULE;
export const ROW_RULE = 'border-b border-rule';

// The fixed set of icon names a starter may name (GET /api/starters); an unknown one is a file.
const STARTER_GLYPHS = { code: Code, package: Package, braces: Braces, container: Container, layers: Layers, terminal: Terminal, file: File };

export function StarterGlyph({ name }) {
  const Lucide = STARTER_GLYPHS[name] ?? File;
  return <Lucide size={24} strokeWidth={1.5} aria-hidden="true" focusable="false" className="shrink-0 text-ink" />;
}

// IconTile frames a repository or folder glyph in a soft rounded square, so the picker reads as a
// modern grouped list rather than a column of flat line icons. tone carries the tile's background and
// the glyph's colour: the repository leaf (the thing a click picks) takes the live accent, the folder
// that only groups them stays a quiet neutral, so the eye lands on the repositories.
const IconTile = ({ tone, children }) => (
  <span aria-hidden="true" className={`grid size-9 shrink-0 place-items-center rounded-ctl ${tone}`}>
    {children}
  </span>
);
export const RepoGlyph = () => (
  <IconTile tone="bg-live-tint text-live">
    <BookMarked size={18} strokeWidth={1.75} focusable="false" />
  </IconTile>
);
export const FolderGlyph = ({ open }) => {
  const Lucide = open ? FolderOpen : Folder;
  return (
    <IconTile tone="bg-tint text-ink-2">
      <Lucide size={18} strokeWidth={1.75} focusable="false" />
    </IconTile>
  );
};
export const BranchGlyph = ({ size = 24 }) => <GitBranch size={size} strokeWidth={1.5} aria-hidden="true" focusable="false" className="shrink-0 text-ink-2" />;

// StepBar: four underline bars, a tick on a finished step, the active bar in ink. A finished step
// is a button that goes back to it; the others are text.
export function StepBar({ step, onGo }) {
  const at = stepIndex(step);
  return (
    <nav aria-label="New pipeline steps">
      <ol className="grid grid-cols-4 gap-1.5">
        {STEPS.map((s, i) => {
          const label = (
            <span className={`flex items-center gap-1.5 truncate pb-1.5 text-lg max-sm:gap-1 max-sm:text-[length:calc(13px*var(--ui-scale))] ${i === at ? 'font-bold text-ink' : i < at ? 'font-medium text-ink' : 'font-medium text-ink-2'}`}>
              {i < at && <Glyph name="check" size={14} />}
              {s.label}
            </span>
          );
          const bar = <span className={`block h-1 rounded-chip ${i === at ? 'bg-brand' : i < at ? 'bg-edge' : 'bg-rule'}`} />;
          return (
            <li key={s.id} aria-current={i === at ? 'step' : undefined} className="min-w-0">
              {i < at ? (
                <button
                  type="button"
                  aria-label={`Back to ${s.label}`}
                  className="flex min-h-0 w-full flex-col items-stretch justify-start gap-0 rounded-none border-0 bg-transparent p-0 text-left hover:bg-transparent max-sm:min-h-11"
                  onClick={() => onGo(s.id)}
                >
                  {label}
                  {bar}
                </button>
              ) : (
                <div className="max-sm:min-h-11">
                  {label}
                  {bar}
                </div>
              )}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}

// Heading: the small label and the step's title, the page's h1. It takes focus when the step changes.
export const Heading = forwardRef(function Heading({ title }, ref) {
  return (
    <header className="mt-8 mb-6 max-sm:mt-6">
      <p className="text-lg text-ink-2 max-sm:text-base">New pipeline</p>
      <h1 ref={ref} tabIndex={-1} className={`${H1} outline-none`}>
        {title}
      </h1>
    </header>
  );
});

// useBranches lists the branches of a repository through the checks route, with the current branch
// always among them; a failed call leaves just the current one.
function useBranches(project, connection, repo, branch) {
  const [list, setList] = useState([]);
  useEffect(() => {
    let live = true;
    api(`/api/projects/${encodeURIComponent(project)}/pipeline-checks`, { method: 'POST', body: { connection, repo } })
      .then((r) => live && setList(r.branches ?? []))
      .catch(() => live && setList([]));
    return () => {
      live = false;
    };
  }, [project, connection, repo]);
  const all = list.includes(branch) ? list : [branch, ...list];
  return all.map((b) => ({ value: b, label: b }));
}

// BranchPicker is the labelled branch select of the Configure and Review steps.
export function BranchPicker({ project, state, onPick }) {
  const options = useBranches(project, state.connection, state.repo, state.branch);
  return <Select label="Branch" value={state.branch} options={options} onChange={onPick} />;
}
