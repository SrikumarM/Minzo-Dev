// SPDX-License-Identifier: Apache-2.0
//
// CodeEditor: a YAML code editor on CodeMirror 6 (ADR 0027). Highlighting, line numbers, folding,
// bracket matching, search and replace (Ctrl+F), multiple cursors, undo, comment toggling (Ctrl+/)
// and Tab indentation come from its basic setup. Lint marks are the YAML parser's errors as the
// text changes, plus the server's diagnostics for this file after Validate. Shift+Alt+F formats the
// document (one undo reverts it); Ctrl+S calls onSave. The editor lives in an open shadow root.
// Props: value, onChange(text), label (the text box's accessible name), readOnly, diagnostics
// ([{line, col, message, severity}] of this file, or null), onSave, onFormatError(message),
// ref (receives {format()}), minHeight (CSS length, default 60vh).
import { useEffect, useImperativeHandle, useRef } from 'react';
import { basicSetup, EditorView } from 'codemirror';
import { Annotation, Compartment, EditorState, Transaction } from '@codemirror/state';
import { keymap } from '@codemirror/view';
import { indentWithTab } from '@codemirror/commands';
import { HighlightStyle, indentUnit, syntaxHighlighting } from '@codemirror/language';
import { forceLinting, linter, lintGutter } from '@codemirror/lint';
import { yaml } from '@codemirror/lang-yaml';
import { tags } from '@lezer/highlight';
import { format, problems } from '../lib/yamlformat.js';

// The look follows the app's tokens (app.css), so it is right in both themes.
const theme = EditorView.theme({
  '&': { backgroundColor: 'var(--panel)', color: 'var(--ink)', fontSize: '12.5px', border: '1px solid var(--edge)', borderRadius: '6px', maxHeight: '75vh' },
  '.cm-scroller': { overflow: 'auto' },
  '&.cm-focused': { outline: '2px solid var(--live)', outlineOffset: '1px' },
  '.cm-scroller': { fontFamily: "'JetBrains Mono Variable', ui-monospace, monospace", lineHeight: '20px' },
  '.cm-content': { caretColor: 'var(--ink)' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--ink)' },
  '.cm-gutters': { backgroundColor: 'var(--paper)', color: 'var(--ink-2)', borderRight: '1px solid var(--rule)' },
  '.cm-activeLine': { backgroundColor: 'color-mix(in srgb, var(--tint) 70%, transparent)' },
  '.cm-activeLineGutter': { backgroundColor: 'var(--tint)', color: 'var(--ink)' },
  '&.cm-focused .cm-selectionBackground, .cm-selectionBackground, ::selection': { backgroundColor: 'var(--live-tint)' },
  '.cm-selectionMatch': { backgroundColor: 'var(--warn-tint)' },
  '.cm-matchingBracket': { outline: '1px solid var(--edge)' },
  '.cm-panels': { backgroundColor: 'var(--paper)', color: 'var(--ink)' },
  '.cm-tooltip': { backgroundColor: 'var(--panel)', border: '1px solid var(--rule)', color: 'var(--ink)' },
  '.cm-diagnostic-error': { borderLeftColor: 'var(--bad)' },
  '.cm-diagnostic-warning': { borderLeftColor: 'var(--warn)' },
});

const highlight = HighlightStyle.define([
  { tag: [tags.propertyName, tags.definition(tags.propertyName)], color: 'var(--code-key)' },
  { tag: [tags.string, tags.special(tags.string), tags.content], color: 'var(--code-string)' },
  { tag: tags.number, color: 'var(--code-number)' },
  { tag: [tags.bool, tags.null, tags.atom, tags.keyword], color: 'var(--code-literal)' },
  { tag: tags.comment, color: 'var(--code-comment)', fontStyle: 'italic' },
  { tag: [tags.meta, tags.typeName, tags.labelName, tags.annotation], color: 'var(--code-meta)' },
  { tag: tags.invalid, color: 'var(--bad)' },
]);

// outside marks a change that came in through the value prop, which onChange does not echo back.
const outside = Annotation.define();

// toPos turns a 1-based line and column into an offset of doc, clamped to the document.
function toPos(doc, line, col) {
  const l = doc.line(Math.min(Math.max(1, line || 1), doc.lines));
  return Math.min(l.from + Math.max(0, (col || 1) - 1), l.to);
}

export function CodeEditor({ value, onChange, label, readOnly = false, diagnostics = null, onSave, onFormatError, ref, minHeight = '60vh' }) {
  const host = useRef(null);
  const view = useRef(null);
  // The latest props, read by the editor's callbacks, which are made once.
  const props = useRef({});
  props.current = { onChange, onSave, onFormatError, diagnostics };
  const editable = useRef(new Compartment());

  const runFormat = (v) => {
    const text = v.state.doc.toString();
    let out;
    try {
      out = format(text);
    } catch (e) {
      props.current.onFormatError?.(`Cannot format: ${e.message}`);
      return true;
    }
    if (out !== text) v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: out } });
    return true;
  };

  useEffect(() => {
    const lint = linter((v) => {
      const doc = v.state.doc;
      const out = problems(doc.toString()).map((p) => ({ ...p, to: Math.min(p.to, doc.length), from: Math.min(p.from, doc.length) }));
      for (const d of props.current.diagnostics ?? []) {
        const from = toPos(doc, d.line, d.col);
        out.push({ from, to: Math.max(from, doc.lineAt(from).to), severity: d.severity === 'warning' ? 'warning' : 'error', message: d.message });
      }
      return out;
    }, { delay: 300 });
    // In a shadow root CodeMirror styles itself with constructed style sheets instead of a <style>
    // element, which the server's Content-Security-Policy (style-src 'self') refuses.
    const root = host.current.shadowRoot ?? host.current.attachShadow({ mode: 'open' });
    const v = new EditorView({
      root,
      parent: root,
      state: EditorState.create({
        doc: value,
        extensions: [
          basicSetup,
          keymap.of([
            indentWithTab,
            { key: 'Mod-s', preventDefault: true, run: () => (props.current.onSave?.(), true) },
            { key: 'Shift-Alt-f', preventDefault: true, run: (ev) => !ev.state.readOnly && runFormat(ev) },
          ]),
          yaml(),
          indentUnit.of('  '),
          EditorState.tabSize.of(2),
          syntaxHighlighting(highlight),
          lint,
          lintGutter(),
          theme,
          EditorView.theme({ '.cm-content, .cm-gutter': { minHeight } }),
          EditorView.contentAttributes.of({ 'aria-label': label, spellcheck: 'false' }),
          editable.current.of([EditorState.readOnly.of(readOnly), EditorView.editable.of(!readOnly)]),
          EditorView.updateListener.of((u) => {
            if (u.docChanged && !u.transactions.some((t) => t.annotation(outside))) props.current.onChange?.(u.state.doc.toString());
          }),
        ],
      }),
    });
    view.current = v;
    return () => {
      v.destroy();
      view.current = null;
    };
    // The editor is made once; value, readOnly and diagnostics reach it below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // A value from outside (a reload, a discard, another file) replaces the text.
  useEffect(() => {
    const v = view.current;
    if (v && v.state.doc.toString() !== value) v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: value }, annotations: [outside.of(true), Transaction.addToHistory.of(false)] });
  }, [value]);
  useEffect(() => {
    view.current?.dispatch({ effects: editable.current.reconfigure([EditorState.readOnly.of(readOnly), EditorView.editable.of(!readOnly)]) });
  }, [readOnly]);
  useEffect(() => {
    if (view.current) forceLinting(view.current);
  }, [diagnostics]);

  useImperativeHandle(ref, () => ({ format: () => view.current && !readOnly && runFormat(view.current) }), [readOnly]);

  return <div ref={host} data-editor="yaml" />;
}
