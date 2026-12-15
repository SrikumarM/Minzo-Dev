// SPDX-License-Identifier: Apache-2.0
//
// The code editor's Notepad++ text commands that CodeMirror has no equal for. Each takes an editor
// view, or any {state, dispatch}, and returns whether it handled the key, as CodeMirror commands do.
// No DOM, so node --test loads it.
import { EditorSelection } from '@codemirror/state';
import { indentMore } from '@codemirror/commands';

// change applies f to every cursor and selection as one undo step.
export const change = (view, f) => {
  if (view.state.readOnly) return false;
  view.dispatch(view.state.update(view.state.changeByRange(f), { scrollIntoView: true, userEvent: 'input' }));
  return true;
};

const indentOf = (line) => /^[ \t]*/.exec(line.text)[0];

// newline starts the next line under the first character of the current one, whatever the YAML
// nesting. Inside the indentation the rest of the line keeps its column.
export const newline = (view) =>
  change(view, (r) => {
    const line = view.state.doc.lineAt(r.from);
    const insert = '\n' + indentOf(line).slice(0, r.from - line.from);
    return { changes: { from: r.from, to: r.to, insert }, range: EditorSelection.cursor(r.from + insert.length) };
  });

// insertLine adds an empty line below or above the cursor's, with its indentation.
export const insertLine = (below) => (view) =>
  change(view, (r) => {
    const line = view.state.doc.lineAt(r.head);
    const indent = indentOf(line);
    return below
      ? { changes: { from: line.to, insert: `\n${indent}` }, range: EditorSelection.cursor(line.to + 1 + indent.length) }
      : { changes: { from: line.from, insert: `${indent}\n` }, range: EditorSelection.cursor(line.from + indent.length) };
  });

// tab puts spaces at the cursor up to the next tab stop; with a selection it indents the lines.
export function tab(view) {
  if (view.state.selection.ranges.some((r) => !r.empty)) return indentMore(view);
  const size = view.state.tabSize;
  return change(view, (r) => {
    const n = size - ((r.from - view.state.doc.lineAt(r.from).from) % size);
    return { changes: { from: r.from, insert: ' '.repeat(n) }, range: EditorSelection.cursor(r.from + n) };
  });
}

// duplicate repeats the selection after itself, or the cursor's line below it; the cursor stays.
export const duplicate = (view) =>
  change(view, (r) => {
    const line = view.state.doc.lineAt(r.head);
    const changes = r.empty ? { from: line.to, insert: `\n${line.text}` } : { from: r.to, insert: view.state.sliceDoc(r.from, r.to) };
    return { changes, range: r };
  });
