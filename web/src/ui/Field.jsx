// SPDX-License-Identifier: Apache-2.0
//
// Field: a labelled form control with an optional hint under it.
// Props: label, hint, children (one <input>, <select> or <textarea>).

export function Field({ label, hint, children }) {
  return (
    <label className="field">
      <span className="field-label">{label}</span>
      {children}
      {hint && <span className="hint">{hint}</span>}
    </label>
  );
}
