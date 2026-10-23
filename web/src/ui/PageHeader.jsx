// SPDX-License-Identifier: Apache-2.0
//
// PageHeader: the screen's one h1 (the KTD9 title), an optional line about its data, and its
// actions at the right; the primary one is a button with className="primary" (R6).
// Props: title, description (node), actions (node).

export function PageHeader({ title, description, actions }) {
  return (
    <header className="page-header">
      <div>
        <h1>{title}</h1>
        {description && <p className="muted">{description}</p>}
      </div>
      {actions && <div className="page-actions">{actions}</div>}
    </header>
  );
}
