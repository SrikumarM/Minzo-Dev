// SPDX-License-Identifier: Apache-2.0
//
// Tabs: a row of pill buttons that switch a view in place; the pressed one is filled in ink.
// Props: label (accessible name of the group), tabs ([{id, label}]), value (the current id), onChange(id).

export function Tabs({ label, tabs, value, onChange }) {
  return (
    <div className="mb-3.5 flex flex-wrap gap-1" role="group" aria-label={label}>
      {tabs.map((t) => (
        <button
          key={t.id}
          type="button"
          aria-pressed={t.id === value}
          onClick={() => onChange(t.id)}
          className="min-h-8 border-transparent px-3 text-ink-2 hover:border-transparent aria-pressed:bg-ink aria-pressed:text-on-ink"
        >
          {t.label}
        </button>
      ))}
    </div>
  );
}
