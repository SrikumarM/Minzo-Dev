// SPDX-License-Identifier: Apache-2.0
//
// BranchSelect: a labelled, select-only branch picker (R7). Given a repository's branches it shows
// the house combobox, always including the current value, so a stored or default branch missing from
// the list - or a host that cannot list branches at all - still leaves one real option and never a
// free-text field. A truncated list adds a note that not every branch is shown.
// Props: label (default 'Branch'), value, branches (string[]), truncated, hint, onChange.
import { Select } from './Select.jsx';

export function BranchSelect({ label = 'Branch', value, branches = [], truncated = false, hint, onChange }) {
  const all = value && !branches.includes(value) ? [value, ...branches] : branches;
  return (
    <>
      <Select label={label} value={value} options={all.map((b) => ({ value: b, label: b }))} onChange={onChange} />
      {hint && <p className="-mt-2.5 mb-2 text-sm text-ink-2">{hint}</p>}
      {truncated && (
        <p className="-mt-2.5 mb-3.5 text-sm text-ink-2" role="status">
          Only the first {branches.length} branches are listed.
        </p>
      )}
    </>
  );
}
