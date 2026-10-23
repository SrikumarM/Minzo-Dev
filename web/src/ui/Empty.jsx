// SPDX-License-Identifier: Apache-2.0
//
// Empty: an empty list's state, saying what belongs there and offering the action that adds it
// when the user may take it (R6). Props: children (the sentence), action (node, or nothing).

export function Empty({ children, action }) {
  return (
    <div className="empty">
      <p>{children}</p>
      {action}
    </div>
  );
}
