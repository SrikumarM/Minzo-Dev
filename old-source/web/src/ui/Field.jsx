// SPDX-License-Identifier: Apache-2.0
//
// Field: a labelled form control with an optional hint under it.
// Props: label, hint, children (one <input>, <select> or <textarea>). LABEL is the label's class
// string, for a control that is not a single native field (Select.jsx, a fieldset legend).

export const LABEL = 'text-sm font-semibold';
// A checkbox with its label on one line, 44px tall on phones.
export const CHECK = 'mb-3.5 flex items-center gap-2 max-sm:min-h-11 [&>input]:size-4 [&>input]:flex-none';

export function Field({ label, hint, children }) {
  return (
    <label className="mb-3.5 flex flex-col gap-[5px]">
      <span className={LABEL}>{label}</span>
      {children}
      {hint && <span className="text-sm text-ink-2">{hint}</span>}
    </label>
  );
}
