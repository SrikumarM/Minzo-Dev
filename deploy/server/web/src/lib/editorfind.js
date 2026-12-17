// SPDX-License-Identifier: Apache-2.0
//
// The match count of the code editor's find panel (ui/EditorFind.jsx). No DOM, so node --test loads it.

// shortcut: counting stops at LIMIT, since it runs on every change of the text, the selection and
// the query; raise it if files with more matches are edited here.
const LIMIT = 1000;

// findCount says how many matches query has in state and which one is selected: "2 of 5", "5 found"
// when none is, or '' while nothing is searched. none is whether there is nothing to go to.
export function findCount(state, query) {
  if (!query.search) return { text: '', none: true };
  if (!query.valid) return { text: 'Invalid pattern', none: true };
  const { from, to } = state.selection.main;
  const cursor = query.getCursor(state);
  let total = 0;
  let at = 0;
  for (let m = cursor.next(); !m.done && total < LIMIT; m = cursor.next()) {
    total++;
    if (m.value.from === from && m.value.to === to) at = total;
  }
  if (total === 0) return { text: 'No matches', none: true };
  const all = `${total}${total === LIMIT ? '+' : ''}`;
  return { text: at ? `${at} of ${all}` : `${all} found`, none: false };
}
