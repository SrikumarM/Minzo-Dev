// SPDX-License-Identifier: Apache-2.0
//
// Tabs: underline tabs on a rule that switch a view in place.
// Props: label (accessible name of the group), tabs ([{id, label}]), value (the current id), onChange(id).

export function Tabs({ label, tabs, value, onChange }) {
  return (
    <div className="tabs" role="group" aria-label={label}>
      {tabs.map((t) => (
        <button key={t.id} type="button" aria-pressed={t.id === value} onClick={() => onChange(t.id)}>
          {t.label}
        </button>
      ))}
    </div>
  );
}
