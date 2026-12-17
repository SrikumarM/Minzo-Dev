// SPDX-License-Identifier: Apache-2.0
//
// CodeEditor: a YAML code editor on CodeMirror 6 (ADR 0027). Highlighting, line numbers, folding,
// bracket matching, search and replace (drawn by EditorFind.jsx), multiple cursors, undo, comment toggling and Tab indentation
// come from the setup below (the codemirror package's basicSetup, copied and adjusted: no
// rectangularSelection and no crosshairCursor, so box selection has one trigger, Alt+Shift, not also
// plain Alt-drag, and plain Alt no longer turns the pointer into a "+"). This file adds column (box)
// selection on the keyboard and the mouse (Alt+Shift drag or click), Tab to accept a completion, the
// Notepad++ keys (its key wins where VS Code's differs; lib/editorcommands.js), indent
// guides, a visible-whitespace toggle, an editor-local text-size zoom (the toolbar buttons, Ctrl +/-/0
// or Ctrl+wheel; saved per browser so it zooms the code, not the page), a status bar and a link to the keyboard-shortcuts page
// (/shortcuts, lib/editorkeys.js lists every binding). Lint marks are the YAML parser's errors as the
// text changes, plus the server's diagnostics for this file after Validate. Ctrl+S calls onSave;
// Shift+Alt+F formats the document (one undo reverts it). Esc then Tab leaves the editor, since Tab
// indents. The editor lives in an open shadow root.
// Props: value, onChange(text), label (the text box's accessible name), readOnly, diagnostics
// ([{line, col, message, severity}] of this file, or null), onSave, onFormatError(message),
// ref (receives {format()}), minHeight (CSS length, default 60vh), schema (the pipeline schema from
// GET /api/pipeline-schema; when passed, keys/step-kinds/task-name/input autocomplete and key hover
// docs turn on — the TemplateLibrary editor passes none, so it is unchanged), tasks (the GET
// /api/tasks list, for task-name and input completion), templates (the parameters of the templates the
// text calls, from the last check; they complete and fill in a call's parameters).
import { useEffect, useImperativeHandle, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { EditorView } from 'codemirror';
import { Annotation, Compartment, EditorSelection, EditorState, Prec, RangeSetBuilder, StateEffect, StateField, Transaction } from '@codemirror/state';
import { Decoration, drawSelection, dropCursor, highlightActiveLine, highlightActiveLineGutter, highlightSpecialChars, highlightWhitespace, hoverTooltip, keymap, lineNumbers, ViewPlugin } from '@codemirror/view';
import { acceptCompletion, autocompletion, closeBrackets, closeBracketsKeymap, completionKeymap, snippet, startCompletion } from '@codemirror/autocomplete';
import { cursorMatchingBracket, defaultKeymap, deleteLine, deleteToLineEnd, deleteToLineStart, history, historyKeymap, indentLess, indentSelection, lineComment, lineUncomment, moveLineDown, moveLineUp, redoSelection, toggleComment, undoSelection } from '@codemirror/commands';
import { bracketMatching, defaultHighlightStyle, foldAll, foldGutter, foldKeymap, getIndentUnit, HighlightStyle, indentOnInput, indentUnit, syntaxHighlighting, unfoldAll } from '@codemirror/language';
import { forceLinting, linter, lintGutter, lintKeymap } from '@codemirror/lint';
import { getSearchQuery, gotoLine, highlightSelectionMatches, openSearchPanel, search, searchKeymap, searchPanelOpen, selectMatches, selectNextOccurrence, selectSelectionMatches, setSearchQuery, SearchQuery } from '@codemirror/search';
import { yaml } from '@codemirror/lang-yaml';
import { tags } from '@lezer/highlight';
import { boxMove, boxRanges } from '../lib/editorbox.js';
import { change, duplicate, insertLine, newline, tab } from '../lib/editorcommands.js';
import { activeGuide, guideLevels } from '../lib/indentguides.js';
import { format, problems } from '../lib/yamlformat.js';
import { completionsAt, contextAt } from '../lib/pipelineSchema.js';
import { findCount } from '../lib/editorfind.js';
import { loadZoom, saveZoom, stepZoom, ZOOM_DEFAULT } from '../lib/editorzoom.js';
import { EditorFind, findTheme } from './EditorFind.jsx';
import { Glyph } from './Glyph.jsx';
import { Tip } from './Tip.jsx';

// Indent guides are drawn as a background on each .cm-line (a class per level count and per active
// guide, since the CSP refuses style attributes); levels past MAX_GUIDES share the last class.
const MAX_GUIDES = 24;
const guideRules = {};
for (let i = 1; i <= MAX_GUIDES; i++) {
  guideRules[`.cm-ig-${i}`] = { '--ig-w': `calc(${i} * var(--ig-unit, 2) * 1ch)` };
  guideRules[`.cm-ig-a${i - 1}`] = { '--ig-x': `calc(${i - 1} * var(--ig-unit, 2) * 1ch)` };
}

// The look follows the app's tokens (app.css), so it is right in both themes.
const theme = EditorView.theme({
  // No maxHeight here: the height compartment (heightExt) sets it in both modes and is added after
  // this theme, where an equal-specificity rule here would otherwise win and cap full screen at 75vh.
  // fontSize follows --cm-font-size (set on the host element from the zoom state below), so the editor
  // zooms on its own; the line height is relative, so it tracks the font. 12.5px is the fallback.
  '&': { backgroundColor: 'var(--panel)', color: 'var(--ink)', fontSize: 'var(--cm-font-size, 12.5px)', border: '1px solid var(--edge)', borderRadius: '6px' },
  '&.cm-focused': { outline: '2px solid var(--live)', outlineOffset: '1px' },
  '.cm-scroller': { overflow: 'auto', fontFamily: "'JetBrains Mono Variable', ui-monospace, monospace", lineHeight: '1.6em' },
  '.cm-content': { caretColor: 'var(--ink)' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--ink)' },
  '.cm-gutters': { backgroundColor: 'var(--paper)', color: 'var(--ink-2)', borderRight: '1px solid var(--rule)' },
  // No active-line background: it paints on the .cm-line, above the selection layer, so on the caret
  // line it would cover the selection and that line would look unselected. The gutter still marks the
  // caret's line.
  '.cm-activeLineGutter': { backgroundColor: 'var(--tint)', color: 'var(--ink)' },
  // A clearly visible selection: a 32% wash of the accent, not the faint --live-tint, so it reads as
  // selected in both themes while the text underneath stays legible. Still the accent, so branding keeps it.
  '&.cm-focused .cm-selectionBackground, .cm-selectionBackground, ::selection': { backgroundColor: 'color-mix(in srgb, var(--live) 32%, transparent)' },
  '.cm-selectionMatch': { backgroundColor: 'var(--warn-tint)' },
  '.cm-matchingBracket': { outline: '1px solid var(--edge)' },
  '.cm-foldPlaceholder': { backgroundColor: 'var(--tint)', color: 'var(--ink-2)', border: '1px solid var(--rule)' },
  '.cm-panels': { backgroundColor: 'var(--paper)', color: 'var(--ink)' },
  '.cm-tooltip': { backgroundColor: 'var(--panel)', border: '1px solid var(--rule)', color: 'var(--ink)' },
  '.cm-diagnostic-error': { borderLeftColor: 'var(--bad)' },
  '.cm-diagnostic-warning': { borderLeftColor: 'var(--warn)' },
  // CodeMirror draws these marks as data: SVGs, which the CSP (img-src 'self') blocks; plain CSS instead
  '.cm-lintRange': { backgroundImage: 'none', textDecoration: 'underline wavy', textUnderlineOffset: '3px' },
  '.cm-lintRange-error': { textDecorationColor: 'var(--bad)' },
  '.cm-lintRange-warning': { textDecorationColor: 'var(--warn)' },
  '.cm-lint-marker': { content: 'none', width: '0.6em', height: '0.6em', margin: '0.35em 0.2em', borderRadius: '50%' },
  '.cm-lint-marker-error': { backgroundColor: 'var(--bad)' },
  '.cm-lint-marker-warning': { backgroundColor: 'var(--warn)' },
  // a faint rule at every indent level, the active block's guide stronger
  '.cm-ig': {
    backgroundImage: 'linear-gradient(var(--edge), var(--edge)), repeating-linear-gradient(to right, var(--rule) 0 1px, transparent 1px calc(var(--ig-unit, 2) * 1ch))',
    backgroundRepeat: 'no-repeat',
    backgroundOrigin: 'content-box',
    backgroundSize: '1px 100%, var(--ig-w) 100%',
    backgroundPosition: 'var(--ig-x, -99px) 0, 0 0',
  },
  ...guideRules,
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

// hoverText is the hover doc for the key the pointer is on: the reason the schema rejects it, its
// one-line doc, or — for an input under a task's inputs: or a parameter of a template call — its type,
// whether it is required, its default and its allowed values. Null when there is nothing useful to say.
function hoverText(ctx, key, schema, tasks, templates) {
  if (ctx.kind === 'inputName' || ctx.kind === 'templateParam') {
    const inputs = ctx.kind === 'inputName' ? (tasks ?? []).find((t) => t.name === ctx.task)?.inputs : templates?.[ctx.ref];
    const input = inputs?.find((i) => (ctx.kind === 'inputName' ? i.name === key : i.name.toLowerCase() === key.toLowerCase()));
    if (!input) return null;
    const parts = [input.type || 'string'];
    if (input.required) parts.push('required');
    if (input.default != null && input.default !== '') parts.push(`default ${typeof input.default === 'object' ? JSON.stringify(input.default) : input.default}`);
    if (input.options?.length) parts.push(`one of: ${input.options.join(', ')}`);
    return `${key} — ${parts.join(', ')}`;
  }
  if (ctx.kind !== 'keys' && ctx.kind !== 'call') return null;
  const reason = schema.rejected?.[`${ctx.context}.${key}`];
  if (reason) return `${key}: not allowed here — ${reason}`;
  const doc = schema.docs?.[`${ctx.context}.${key}`] ?? schema.docs?.[key];
  if (doc) return doc;
  const known = (schema.keys?.[ctx.context] ?? []).includes(key);
  return known ? `${key} — valid in a ${ctx.context}` : null;
}

// offerParams opens the completion list when the cursor is on an empty line of a template call's
// parameters with none passed yet and the template has some, so they can be filled in at once.
function offerParams(view, templates) {
  const pos = view.state.selection.main.head;
  if (view.state.readOnly || view.state.doc.lineAt(pos).text.trim() !== '') return;
  const ctx = contextAt(view.state.doc.toString(), pos);
  if (ctx.kind === 'templateParam' && ctx.passed.length === 0 && templates?.[ctx.ref]?.length) startCompletion(view);
}

// --- indent guides ---

const lineDecos = new Map();
const lineDeco = (cls) => lineDecos.get(cls) ?? lineDecos.set(cls, Decoration.line({ class: cls })).get(cls);

// shortcut: the levels and the decorations are rebuilt for the whole document on each edit, which
// a pipeline file (tens to a few thousand lines) takes in well under a frame; limit them to
// view.visibleRanges when files of tens of thousands of lines are edited here.
const indentGuides = ViewPlugin.fromClass(
  class {
    constructor(view) {
      this.unit = 0;
      this.lines = [];
      this.levels = [];
      this.build(view, true);
    }
    update(u) {
      if (u.docChanged || u.selectionSet || getIndentUnit(u.state) !== this.unit) this.build(u.view, u.docChanged || getIndentUnit(u.state) !== this.unit);
    }
    build(view, relevel) {
      const { state } = view;
      if (relevel) {
        this.unit = getIndentUnit(state);
        this.lines = state.doc.toString().split('\n');
        this.levels = guideLevels(this.lines, this.unit);
        view.contentDOM.style.setProperty('--ig-unit', String(this.unit)); // CSSOM, which the CSP allows
      }
      const act = activeGuide(this.levels, state.doc.lineAt(state.selection.main.head).number - 1, this.lines);
      const b = new RangeSetBuilder();
      this.levels.forEach((n, i) => {
        if (n === 0) return;
        const hot = act && i >= act.from && i <= act.to && n > act.guide;
        const from = state.doc.line(i + 1).from;
        b.add(from, from, lineDeco(`cm-ig cm-ig-${Math.min(n, MAX_GUIDES)}${hot ? ` cm-ig-a${Math.min(act.guide, MAX_GUIDES - 1)}` : ''}`));
      });
      this.decorations = b.finish();
    }
  },
  { decorations: (p) => p.decorations },
);

// --- column (box) selection with the keyboard ---

// boxField holds the box the last column-select key made, so Up and Down keep their column on short
// lines; any other change of the selection or the text forgets it.
const setBox = StateEffect.define();
const boxField = StateField.define({
  create: () => null,
  update(box, tr) {
    for (const e of tr.effects) if (e.is(setBox)) return e.value;
    return tr.selection || tr.docChanged ? null : box;
  },
});

// columnSelect grows the box one step in dir ('Left', 'Right', 'Up' or 'Down') from the current
// selection (a box made with the mouse counts) and selects its span on every line.
function columnSelect(view, dir) {
  const { state } = view;
  const doc = state.doc;
  const lens = [];
  for (let i = 1; i <= doc.lines; i++) lens.push(doc.line(i).length);
  const at = (pos) => ({ line: doc.lineAt(pos).number - 1, col: pos - doc.lineAt(pos).from });
  let box = state.field(boxField);
  if (!box) {
    const { ranges, main } = state.selection;
    const a = at(ranges.length === 1 ? main.anchor : main === ranges[0] ? ranges.at(-1).anchor : ranges[0].anchor);
    const h = at(main.head);
    box = { aLine: a.line, aCol: a.col, hLine: h.line, hCol: h.col };
  }
  box = boxMove(box, dir, lens);
  selectBox(view, box);
  return true;
}

// selectBox selects the span of box on every line it covers and remembers it (setBox), so the
// keyboard column keys can grow it further. Shared by the keyboard (columnSelect) and the mouse.
function selectBox(view, box) {
  const doc = view.state.doc;
  const lens = [];
  for (let i = 1; i <= doc.lines; i++) lens.push(doc.line(i).length);
  const spans = boxRanges(box, lens);
  const sel = EditorSelection.create(
    spans.map((s) => EditorSelection.range(doc.line(s.line + 1).from + s.anchor, doc.line(s.line + 1).from + s.head)),
    box.hLine - Math.min(box.aLine, box.hLine),
  );
  view.dispatch({ selection: sel, effects: setBox.of(box), scrollIntoView: true, userEvent: 'select' });
}

// boxBetween builds the box {aLine,aCol,hLine,hCol} from two document positions, for the mouse.
function boxBetween(doc, aPos, hPos) {
  const a = doc.lineAt(aPos);
  const h = doc.lineAt(hPos);
  return { aLine: a.number - 1, aCol: aPos - a.from, hLine: h.number - 1, hCol: hPos - h.from };
}

// mouseBox handles Alt+Shift with the mouse: a drag boxes from where the drag started to the pointer;
// a click with no drag boxes from the previous cursor to the clicked point, so you click a start,
// then Alt+Shift+click an end, and every line between is selected without dragging. Alt+Shift is used
// (not Ctrl+Alt) because Ctrl+Alt is AltGr on many keyboard layouts and never reached this handler.
// Returning true takes the event over so nothing else handles the same press.
function mouseBox(view, event) {
  if (event.button !== 0 || !(event.altKey && event.shiftKey)) return false;
  const start = view.posAtCoords({ x: event.clientX, y: event.clientY });
  if (start == null) return false;
  const prior = view.state.selection.main.anchor;
  let moved = false;
  view.focus();
  const move = (me) => {
    const p = view.posAtCoords({ x: me.clientX, y: me.clientY });
    if (p == null) return;
    moved = true;
    selectBox(view, boxBetween(view.state.doc, start, p));
  };
  const up = () => {
    window.removeEventListener('mousemove', move);
    window.removeEventListener('mouseup', up);
    if (moved) return;
    // A click with no drag extends the box. While a box is live (boxField), keep its original anchor
    // and move only the head to the click, so clicking 6, then line 15, then line 16 keeps the start
    // at 6 (6-16), as VS Code and Notepad++ do. With no live box, box from the previous cursor.
    const doc = view.state.doc;
    const box = view.state.field(boxField);
    if (box) {
      const h = doc.lineAt(start);
      selectBox(view, { aLine: box.aLine, aCol: box.aCol, hLine: h.number - 1, hCol: start - h.from });
    } else {
      selectBox(view, boxBetween(doc, prior, start));
    }
  };
  window.addEventListener('mousemove', move);
  window.addEventListener('mouseup', up);
  return true;
}

// --- line and case commands CodeMirror has no command for ---

const recase = (fn) => (view) =>
  change(view, (r) => {
    const text = fn(view.state.sliceDoc(r.from, r.to));
    return r.empty ? { range: r } : { changes: { from: r.from, to: r.to, insert: text }, range: EditorSelection.range(r.from, r.from + text.length) };
  });
// Join each selected line with the next (a one-line cursor joins that line and the one after), with
// one space between the texts; a blank line is just removed.
function joinLines(view) {
  if (view.state.readOnly) return false;
  const doc = view.state.doc;
  const done = new Set();
  const changes = [];
  for (const r of view.state.selection.ranges) {
    const first = doc.lineAt(r.from).number;
    const last = Math.min(Math.max(doc.lineAt(r.to).number, first + 1), doc.lines);
    for (let n = first; n < last; n++) {
      if (done.has(n)) continue;
      done.add(n);
      const cur = doc.line(n);
      const next = doc.line(n + 1);
      const curBlank = cur.text.trim() === '';
      const nextBlank = next.text.trim() === '';
      const trail = cur.text.length - cur.text.trimEnd().length;
      const lead = next.text.length - next.text.trimStart().length;
      changes.push(nextBlank ? { from: cur.to, to: next.to } : { from: cur.to - (curBlank ? 0 : trail), to: next.from + lead, insert: curBlank ? '' : ' ' });
    }
  }
  if (changes.length) view.dispatch({ changes, scrollIntoView: true, userEvent: 'input' });
  return true;
}

// The cursor stops blinking when the person asks for less motion (Preferences or the system).
const stillCursor = () => {
  const m = document.documentElement.dataset.motion;
  return m === 'reduce' || (m !== 'full' && matchMedia('(prefers-reduced-motion: reduce)').matches);
};

// openFind opens the find panel on the selected text, as CodeMirror's command does, but keeps the
// replacement, which that command empties. Pressed inside the panel it only goes to the find field:
// the selection is then the last match, which must not become the search.
function openFind(view) {
  const field = view.dom.querySelector('.cm-find [main-field]');
  if (field?.closest('.cm-find').contains(view.root.activeElement)) {
    field.focus();
    field.select();
    return true;
  }
  const { replace } = getSearchQuery(view.state);
  openSearchPanel(view);
  const { search, caseSensitive, wholeWord, regexp } = getSearchQuery(view.state);
  if (replace) view.dispatch({ effects: setSearchQuery.of(new SearchQuery({ search, caseSensitive, wholeWord, regexp, replace })) });
  return true;
}

// stats is what the status bar shows of a state.
function stats(state) {
  const { ranges, main } = state.selection;
  const line = state.doc.lineAt(main.head);
  return { ln: line.number, col: main.head - line.from + 1, sel: ranges.reduce((n, r) => n + r.to - r.from, 0), cursors: ranges.length };
}

// setup is the codemirror package's basicSetup array, copied per its docs and adjusted: no
// rectangularSelection and no crosshairCursor. Box selection then has a single trigger (Alt+Shift,
// wired below), not also plain Alt-drag, and plain Alt no longer shows a "+" pointer.
const setup = [
  lineNumbers(),
  highlightActiveLineGutter(),
  highlightSpecialChars(),
  history(),
  foldGutter(),
  drawSelection(),
  dropCursor(),
  EditorState.allowMultipleSelections.of(true),
  indentOnInput(),
  syntaxHighlighting(defaultHighlightStyle, { fallback: true }),
  bracketMatching(),
  closeBrackets(),
  autocompletion(),
  highlightActiveLine(),
  highlightSelectionMatches(),
  keymap.of([...closeBracketsKeymap, ...defaultKeymap, ...searchKeymap, ...historyKeymap, ...foldKeymap, ...completionKeymap, ...lintKeymap]),
];

export function CodeEditor({ value, onChange, label, readOnly = false, diagnostics = null, onSave, onFormatError, ref, minHeight = 'calc(60vh/var(--zoom))', schema, tasks, templates }) {
  const host = useRef(null);
  const view = useRef(null);
  // Editor text size in px (zoom), a per-browser preference. bumpZoom(+1/-1) steps, bumpZoom(0) resets.
  const [zoom, setZoom] = useState(loadZoom);
  const bumpZoom = (dir) =>
    setZoom((z) => {
      const n = dir === 0 ? ZOOM_DEFAULT : stepZoom(z, dir);
      saveZoom(n);
      return n;
    });
  // The latest props, read by the editor's callbacks, which are made once.
  const props = useRef({});
  props.current = { onChange, onSave, onFormatError, diagnostics, schema, tasks, templates, bumpZoom };
  // Whether this editor opted into schema completion and hover, fixed at mount: the pipeline editor
  // passes a schema prop (null until it loads), the template editor passes none.
  const schemaOn = useRef(schema !== undefined);
  const editable = useRef(new Compartment());
  const spaces = useRef(new Compartment());
  const height = useRef(new Compartment());
  const [stat, setStat] = useState({ ln: 1, col: 1, sel: 0, cursors: 1 });
  const [showSpaces, setShowSpaces] = useState(false);
  // The open find panel ({dom, query, count}), or null. CodeMirror opens and closes it; its content is
  // a portal into dom, below.
  const [find, setFind] = useState(null);
  const [replacing, setReplacing] = useState(false);
  const [full, setFull] = useState(false);

  // heightExt sets the editor's size: normally capped at 75vh with the caller's minHeight; full
  // screen (the overlay below) lets it fill its container (height 100%, no cap) like the AWS Lambda
  // editor. Held in a compartment so toggling full screen does not rebuild the editor.
  const heightExt = (on) =>
    EditorView.theme({
      '&': { maxHeight: on ? 'none' : 'calc(75vh/var(--zoom))', height: on ? '100%' : 'auto' },
      '.cm-content, .cm-gutter': { minHeight: on ? '0' : minHeight },
    });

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
    // Above the defaults, so Alt+Shift+Arrow is a column selection and not "select syntax node" or
    // "copy line"; duplicate line is Ctrl+D instead. Mod is Ctrl, or Cmd on macOS. Enter accepts an
    // open suggestion first: autocompletion() binds it above these.
    const keys = Prec.high(
      keymap.of([
        // Tab accepts the open autocomplete suggestion (the world-standard key); acceptCompletion
        // returns false when no suggestion is open, so the next Tab binding runs.
        { key: 'Tab', run: acceptCompletion },
        { key: 'Tab', run: tab, shift: indentLess },
        { key: 'Enter', run: (v) => newline(v) && (offerParams(v, props.current.templates), true) },
        // One box-selection trigger, Alt+Shift+Arrow, matching the Alt+Shift mouse box (no second combo).
        ...['Left', 'Right', 'Up', 'Down'].map((d) => ({ key: `Shift-Alt-Arrow${d}`, run: (v) => columnSelect(v, d), preventDefault: true })),
        // Editor-local zoom. These take over the browser's own Ctrl +/-/0 while the editor has focus,
        // so you zoom the code, not the whole page; Ctrl+wheel is handled on the host element below.
        { key: 'Mod-=', preventDefault: true, run: () => (props.current.bumpZoom(1), true) },
        { key: 'Mod-+', preventDefault: true, run: () => (props.current.bumpZoom(1), true) },
        { key: 'Mod--', preventDefault: true, run: () => (props.current.bumpZoom(-1), true) },
        { key: 'Mod-0', preventDefault: true, run: () => (props.current.bumpZoom(0), true) },
        { key: 'Mod-s', preventDefault: true, run: () => (props.current.onSave?.(), true) },
        { key: 'Shift-Alt-f', preventDefault: true, run: (ev) => !ev.state.readOnly && runFormat(ev) },
        { key: 'Mod-Shift-f', preventDefault: true, run: indentSelection },
        { key: 'Mod-d', preventDefault: true, run: duplicate },
        { key: 'Mod-Shift-d', preventDefault: true, run: duplicate },
        { key: 'Mod-l', preventDefault: true, run: deleteLine },
        { key: 'Mod-Shift-l', preventDefault: true, run: deleteLine },
        { key: 'Ctrl-Shift-ArrowUp', preventDefault: true, run: moveLineUp },
        { key: 'Ctrl-Shift-ArrowDown', preventDefault: true, run: moveLineDown },
        { key: 'Ctrl-q', preventDefault: true, run: toggleComment },
        { key: 'Mod-k', preventDefault: true, run: lineComment },
        { key: 'Mod-Shift-k', preventDefault: true, run: lineUncomment },
        { key: 'Mod-b', preventDefault: true, run: cursorMatchingBracket },
        { key: 'Mod-F3', preventDefault: true, run: selectNextOccurrence },
        // selectMatches opens the search panel when nothing was searched, so the editor tries the selection first.
        { key: 'Alt-Enter', scope: 'search-panel', preventDefault: true, run: selectMatches },
        { key: 'Alt-Enter', preventDefault: true, run: (v) => selectSelectionMatches(v) || (searchPanelOpen(v.state) && selectMatches(v)) },
        { key: 'Mod-Enter', preventDefault: true, run: insertLine(true) },
        { key: 'Ctrl-Alt-Shift-Enter', preventDefault: true, run: insertLine(true) },
        { key: 'Mod-Shift-Enter', preventDefault: true, run: insertLine(false) },
        { key: 'Ctrl-Alt-Enter', preventDefault: true, run: insertLine(false) },
        { key: 'Mod-j', preventDefault: true, run: joinLines },
        { key: 'Mod-Shift-u', preventDefault: true, run: recase((t) => t.toUpperCase()) },
        { key: 'Mod-u', preventDefault: true, run: recase((t) => t.toLowerCase()) },
        { key: 'Alt-u', preventDefault: true, run: undoSelection },
        { key: 'Shift-Alt-u', preventDefault: true, run: redoSelection },
        { key: 'Mod-Shift-Backspace', preventDefault: true, run: deleteToLineStart },
        { key: 'Mod-Shift-Delete', preventDefault: true, run: deleteToLineEnd },
        { key: 'Mod-g', preventDefault: true, run: gotoLine },
        { key: 'Mod-f', scope: 'editor search-panel', preventDefault: true, run: openFind },
        { key: 'Mod-h', mac: 'Mod-Alt-f', scope: 'editor search-panel', preventDefault: true, run: (v) => (setReplacing(true), openFind(v)) },
        { key: 'Alt-0', preventDefault: true, run: foldAll },
        { key: 'Shift-Alt-0', preventDefault: true, run: unfoldAll },
      ]),
    );
    // The YAML language instance, reused so schema completion can hang off its language data (the
    // CSP-safe way the plan requires: one autocomplete source on the language, not a second
    // autocompletion() extension).
    const yamlLang = yaml();
    // Schema completion and hover, only when the caller opted in. The source reads the live schema
    // and task list from props.current, since both load after the editor is built.
    const schemaExtensions = schemaOn.current
      ? [
          yamlLang.language.data.of({
            autocomplete: (cx) => {
              const s = props.current.schema;
              if (!s) return null;
              const word = cx.matchBefore(/[\w.$-]*/);
              if (!cx.explicit && word && word.from === word.to) return null; // don't pop up on empty
              const res = completionsAt(cx.state.doc.toString(), cx.pos, s, props.current.tasks, props.current.templates);
              if (!res || res.options.length === 0) return null;
              return { from: res.from, options: res.options.map((o) => (o.snippet ? { ...o, apply: snippet(o.snippet) } : o)), validFor: /^[\w.$-]*$/ };
            },
          }),
          hoverTooltip((v, pos) => {
            const s = props.current.schema;
            if (!s) return null;
            const line = v.state.doc.lineAt(pos);
            const m = /^(\s*)(?:-\s+)?([\w.$-]+):/.exec(line.text);
            if (!m) return null;
            const from = line.from + line.text.indexOf(m[2], m[1].length);
            const to = from + m[2].length;
            if (pos < from || pos > to) return null;
            const key = m[2];
            const ctx = contextAt(v.state.doc.toString(), from + key.length);
            const text = hoverText(ctx, key, s, props.current.tasks, props.current.templates);
            if (!text) return null;
            return {
              pos: from,
              end: to,
              create: () => {
                const dom = document.createElement('div');
                dom.style.padding = '4px 8px'; // element.style is CSSOM, which the CSP allows
                dom.style.maxWidth = '340px';
                dom.textContent = text;
                return { dom };
              },
            };
          }),
        ]
      : [];
    const findPanel = (v) => {
      const dom = document.createElement('div');
      dom.className = 'cm-find';
      const show = (state) => setFind({ dom, query: getSearchQuery(state), count: findCount(state, getSearchQuery(state)) });
      return {
        dom,
        top: true,
        mount: () => show(v.state),
        update: (u) => {
          if (u.docChanged || u.selectionSet || getSearchQuery(u.state) !== getSearchQuery(u.startState)) show(u.state);
        },
        destroy: () => setFind(null),
      };
    };
    // In a shadow root CodeMirror styles itself with constructed style sheets instead of a <style>
    // element, which the server's Content-Security-Policy (style-src 'self') refuses.
    const root = host.current.shadowRoot ?? host.current.attachShadow({ mode: 'open' });
    const v = new EditorView({
      root,
      parent: root,
      state: EditorState.create({
        doc: value,
        extensions: [
          keys,
          setup,
          yamlLang,
          schemaExtensions,
          indentUnit.of('  '),
          EditorState.tabSize.of(2),
          boxField,
          EditorView.domEventHandlers({ mousedown: (e, view) => mouseBox(view, e) }),
          indentGuides,
          stillCursor() ? drawSelection({ cursorBlinkRate: 0 }) : [],
          spaces.current.of([]),
          syntaxHighlighting(highlight),
          lint,
          lintGutter(),
          theme,
          search({ createPanel: findPanel }),
          findTheme,
          height.current.of(heightExt(false)),
          EditorView.contentAttributes.of({ 'aria-label': label, spellcheck: 'false' }),
          editable.current.of([EditorState.readOnly.of(readOnly), EditorView.editable.of(!readOnly)]),
          EditorView.updateListener.of((u) => {
            if (u.docChanged && !u.transactions.some((t) => t.annotation(outside))) props.current.onChange?.(u.state.doc.toString());
            if (u.docChanged || u.selectionSet) {
              const s = stats(u.state);
              setStat((p) => (p.ln === s.ln && p.col === s.col && p.sel === s.sel && p.cursors === s.cursors ? p : s));
            }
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
    view.current?.dispatch({ effects: spaces.current.reconfigure(showSpaces ? highlightWhitespace() : []) });
  }, [showSpaces]);
  useEffect(() => {
    view.current?.dispatch({ effects: height.current.reconfigure(heightExt(full)) });
    // heightExt closes over minHeight, which never changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [full]);
  // Escape leaves full screen, but only if nothing in the editor took the key first (closing an open
  // completion or the search panel), which it marks by preventing the default.
  useEffect(() => {
    if (!full) return undefined;
    const onKey = (e) => {
      // Let an open dialog (Save, Discard) or anything in the editor (a completion, the search panel)
      // take Escape first; only a bare Escape leaves full screen.
      if (e.key === 'Escape' && !e.defaultPrevented && !document.querySelector('dialog[open]')) setFull(false);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [full]);
  useEffect(() => {
    if (view.current) forceLinting(view.current);
  }, [diagnostics]);
  // The check that reads a template's parameters often answers after the person has pressed Enter.
  useEffect(() => {
    if (view.current?.hasFocus) offerParams(view.current, templates);
  }, [templates]);
  // The zoom drives --cm-font-size on the host, which the editor (in its shadow root) inherits.
  useEffect(() => {
    host.current?.style.setProperty('--cm-font-size', `${zoom}px`); // CSSOM, which the CSP allows
  }, [zoom]);
  // Ctrl+wheel zooms the editor instead of the page. A non-passive listener so preventDefault works.
  useEffect(() => {
    const el = host.current;
    if (!el) return undefined;
    const onWheel = (e) => {
      if (!e.ctrlKey) return;
      e.preventDefault();
      props.current.bumpZoom(e.deltaY < 0 ? 1 : -1);
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    return () => el.removeEventListener('wheel', onWheel);
  }, []);

  useImperativeHandle(
    ref,
    () => ({
      format: () => view.current && !readOnly && runFormat(view.current),
      // insert drops snippet at the cursor (the task assistant uses it), then focuses the editor.
      insert: (snippet) => {
        const v = view.current;
        if (!v || readOnly) return;
        const pos = v.state.selection.main.head;
        v.dispatch({ changes: { from: pos, insert: snippet }, selection: { anchor: pos + snippet.length }, userEvent: 'input' });
        v.focus();
      },
      // goto puts the cursor at the start of a 1-based line and scrolls it into view (the outline
      // panel uses it); the line is clamped to the document.
      goto: (line) => {
        const v = view.current;
        if (!v) return;
        const pos = v.state.doc.line(Math.min(Math.max(1, line), v.state.doc.lines)).from;
        v.dispatch({ selection: { anchor: pos }, effects: EditorView.scrollIntoView(pos, { y: 'start' }) });
        v.focus();
      },
    }),
    [readOnly],
  );

  return (
    <div className={full ? 'fixed inset-0 z-[55] flex flex-col bg-paper p-4' : undefined}>
      <div className="mb-1.5 flex items-center justify-end gap-1 text-sm">
        <div role="group" aria-label="Editor text size" className="mr-auto flex items-center gap-1 tabular-nums">
          <button type="button" className="text no-underline" onClick={() => bumpZoom(-1)} aria-label="Zoom out" title="Zoom out (Ctrl+-)">
            &#8722;
          </button>
          <button type="button" className="text no-underline" onClick={() => bumpZoom(0)} aria-label="Reset text size" title="Reset text size (Ctrl+0)">
            {Math.round(zoom)}px
          </button>
          <button type="button" className="text no-underline" onClick={() => bumpZoom(1)} aria-label="Zoom in" title="Zoom in (Ctrl+=)">
            +
          </button>
        </div>
        <Tip label="Show whitespace">
          <button type="button" className="icon aria-pressed:bg-live-tint aria-pressed:text-live" aria-label="Show whitespace" aria-pressed={showSpaces} onClick={() => setShowSpaces((s) => !s)}>
            <Glyph name="whitespace" />
          </button>
        </Tip>
        <Tip label="Keyboard shortcuts">
          <a className="button w-[30px] border-transparent p-0 text-ink-2 hover:text-ink max-sm:w-11" aria-label="Keyboard shortcuts" href="/shortcuts" target="_blank" rel="noopener noreferrer">
            <Glyph name="keyboard" />
          </a>
        </Tip>
        <Tip label={full ? 'Exit full screen (Esc)' : 'Full screen'}>
          <button type="button" className="icon" aria-label={full ? 'Exit full screen' : 'Full screen'} onClick={() => setFull((v) => !v)}>
            <Glyph name={full ? 'minimize' : 'maximize'} />
          </button>
        </Tip>
      </div>
      <div ref={host} data-editor="yaml" className={full ? 'min-h-0 flex-1' : undefined} />
      {find && createPortal(<EditorFind view={view.current} query={find.query} count={find.count} readOnly={readOnly} replacing={replacing} onReplacing={setReplacing} />, find.dom)}
      <div role="group" aria-label="Editor status" className="mt-1 flex flex-wrap items-center gap-x-4 text-xs text-ink-2 tabular-nums">
        <span>
          Ln {stat.ln}, Col {stat.col}
        </span>
        {stat.cursors > 1 && <span>{stat.cursors} cursors</span>}
        {stat.sel > 0 && <span>{stat.sel} selected</span>}
        <span className="ml-auto">Spaces: 2</span>
        <span>YAML</span>
        {readOnly && <span>Read only</span>}
      </div>
    </div>
  );
}
