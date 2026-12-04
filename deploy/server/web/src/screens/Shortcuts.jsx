// SPDX-License-Identifier: Apache-2.0
//
// Keyboard shortcuts: the reference the YAML editor links to in a new tab (rebrand). Every binding
// comes from lib/editorkeys.js (KEY_GROUPS), so a binding added there appears here on its own. Mod
// is Ctrl, or Cmd on macOS; Alt is Option there — formatKeys writes the right one for the platform.
import { KEY_GROUPS, formatKeys, isMac } from '../lib/editorkeys.js';
import { PageHeader } from '../ui/PageHeader.jsx';
import { RULE } from '../ui/Table.jsx';

export default function Shortcuts() {
  const mac = isMac();
  return (
    <>
      <PageHeader title="Keyboard shortcuts" description="Every key the pipeline YAML editor binds. Keep this tab open while you edit." />
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
        {KEY_GROUPS.map((g) => (
          <section key={g.name} className={RULE}>
            <h2 className="mb-2 text-xs font-semibold tracking-wide text-ink-2 uppercase">{g.name}</h2>
            <dl>
              {g.rows.map((r) => (
                <div key={r.keys.join()} className="flex items-baseline justify-between gap-3 py-0.5 text-sm">
                  <dt className="min-w-0">{r.what}</dt>
                  <dd className="flex shrink-0 flex-wrap justify-end gap-x-1 text-right">
                    {(mac && r.mac ? r.mac : r.keys).map((k, i) => (
                      <span key={k}>
                        {i > 0 && <span className="text-ink-2"> / </span>}
                        <kbd className="rounded-sm border border-rule bg-paper px-1 font-mono text-xs whitespace-nowrap">{formatKeys(k, mac)}</kbd>
                      </span>
                    ))}
                  </dd>
                </div>
              ))}
            </dl>
          </section>
        ))}
      </div>
    </>
  );
}
