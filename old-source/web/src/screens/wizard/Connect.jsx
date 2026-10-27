// SPDX-License-Identifier: Apache-2.0
//
// Step 1, Connect: the project's git connections. A row picks one; "More options" lists the kinds
// that can be added and opens the Connections screen with ?new=<kind>&next=<this page>.
import { describe } from '../../lib/wizard.js';
import { projectPath } from '../../lib/router.js';
import { Empty } from '../../ui/Empty.jsx';
import { Glyph } from '../../ui/Glyph.jsx';
import { OverflowMenu } from '../../ui/OverflowMenu.jsx';
import { BranchGlyph, LIST, ROW_BUTTON, ROW_RULE } from './parts.jsx';

export default function Connect({ project, conns, kinds, here, mayAdd, onPick }) {
  const gitKinds = kinds.filter((k) => k.git);
  const items = gitKinds.map((k) => ({
    label: k.label,
    href: `${projectPath(project, '/connections')}?new=${encodeURIComponent(k.kind)}&next=${encodeURIComponent(here)}`,
  }));
  const more = (label, className) => mayAdd && <OverflowMenu label={label} items={items} className={className} trigger={<>{label}<Glyph name="chevron" /></>} />;

  if (conns.length === 0) {
    return (
      <div className={LIST}>
        <Empty action={more('Add a connection', 'primary')}>
          No git connection in {project} yet. {mayAdd ? 'Add one so the pipeline can read your repository.' : 'Ask an admin to add one.'}
        </Empty>
      </div>
    );
  }
  return (
    <ul className={`${LIST} max-w-[960px]`} aria-label="Git connections">
      {conns.map((c, i) => (
        <li key={c.id} className={`${ROW_RULE} flex flex-wrap items-center gap-x-4`}>
          <button type="button" className={`${ROW_BUTTON} min-w-0 flex-1 basis-60`} onClick={() => onPick(c)}>
            <BranchGlyph />
            <span className="min-w-0 flex-1">
              <span className="flex items-center gap-2">
                <span className="truncate text-lg">{c.name}</span>
                <span className="rounded-chip bg-tint px-2 py-px text-xs font-semibold text-ink-2">YAML</span>
              </span>
              <span className="block truncate text-ink-2">{describe(c, kinds)}</span>
            </span>
          </button>
          {i === conns.length - 1 && mayAdd && <span className="max-sm:basis-full max-sm:pb-3">{more('More options', 'max-sm:w-full')}</span>}
        </li>
      ))}
    </ul>
  );
}
