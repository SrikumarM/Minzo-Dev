// SPDX-License-Identifier: Apache-2.0
//
// Tabs: a row of pill buttons that switch a view in place; the pressed one takes the live tint and
// the branding's accent as a 2px underline.
// Props: label (accessible name of the group), tabs ([{id, label}]), value (the current id), onChange(id).
// LinkTabs is the same pills as links to routes, for pages that are separate addresses (R6): tabs
// are [{id, label, href}] and the current one has aria-current="page".

export function Tabs({ label, tabs, value, onChange }) {
  return (
    <div className="mb-3.5 flex flex-wrap gap-1" role="group" aria-label={label}>
      {tabs.map((t) => (
        <button
          key={t.id}
          type="button"
          aria-pressed={t.id === value}
          onClick={() => onChange(t.id)}
          className="min-h-8 border-transparent px-3 text-ink-2 hover:border-transparent aria-pressed:bg-live-tint aria-pressed:text-live aria-pressed:shadow-[inset_0_-2px_0_var(--accent)]"
        >
          {t.label}
        </button>
      ))}
    </div>
  );
}

export function LinkTabs({ label, tabs, value }) {
  return (
    <nav className="mb-3.5 flex flex-wrap gap-1" aria-label={label}>
      {tabs.map((t) => (
        <a
          key={t.id}
          href={t.href}
          aria-current={t.id === value ? 'page' : undefined}
          className="inline-flex min-h-8 items-center rounded-ctl px-3 font-semibold text-ink-2 no-underline hover:bg-tint hover:text-ink aria-[current=page]:bg-live-tint aria-[current=page]:text-live aria-[current=page]:shadow-[inset_0_-2px_0_var(--accent)] max-sm:min-h-11"
        >
          {t.label}
        </a>
      ))}
    </nav>
  );
}
