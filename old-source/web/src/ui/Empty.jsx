// SPDX-License-Identifier: Apache-2.0
//
// Empty: an empty list's state, saying what belongs there and offering the action that adds it
// when the user may take it. Props: children (the sentence), action (node, or nothing).

export function Empty({ children, action }) {
  return (
    <div className="flex flex-col items-start gap-3 border-b border-rule px-1.5 py-[26px] text-ink-2">
      <p className="max-w-[64ch]">{children}</p>
      {action}
    </div>
  );
}
