// SPDX-License-Identifier: Apache-2.0
//
// EditorFind: the code editor's find and replace panel, at the top right over the text. The search
// itself is CodeMirror's (@codemirror/search); this draws its panel with the app's icons and tokens.
// CodeEditor renders it into the panel element, which is inside the editor's shadow root, where the
// classes of app.css do not reach, so findTheme carries the look.
// Props: view (the EditorView), query (the SearchQuery), count ({text, none} of lib/editorfind.js),
// readOnly (no replace), replacing (whether the replace row is open), onReplacing(open).
import { useEffect, useRef } from 'react';
import { closeSearchPanel, findNext, findPrevious, replaceAll, replaceNext, SearchQuery, selectMatches, setSearchQuery } from '@codemirror/search';
import { EditorView, runScopeHandlers } from '@codemirror/view';
import { Glyph } from './Glyph.jsx';

const NARROW = '@container (max-width: 560px)';

export const findTheme = [
  // The panel lies over the text, so a match the editor scrolls to has to stop below it.
  EditorView.scrollMargins.of((view) => {
    const box = view.dom.querySelector('.cm-find-box');
    return box && { top: Math.max(0, box.getBoundingClientRect().bottom - view.scrollDOM.getBoundingClientRect().top) };
  }),
  EditorView.theme({
    '.cm-panels.cm-panels-top': { borderBottom: 'none', backgroundColor: 'transparent', containerType: 'inline-size' },
    '.cm-find': { position: 'relative', height: '0', font: '400 13px/1.4 var(--font-sans)' },
    '.cm-find *': { boxSizing: 'border-box' },
    '.cm-find-box': {
      position: 'absolute',
      top: '8px',
      right: '22px', // clear of the scrollbar
      display: 'flex',
      gap: '4px',
      padding: '5px',
      border: '1px solid var(--edge)',
      borderRadius: '6px',
      backgroundColor: 'var(--panel)',
      boxShadow: '0 6px 20px rgb(15 26 46 / 0.16)',
    },
    '.cm-find-rows': { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: '4px', minWidth: '0', flex: '1' },
    '.cm-find-row': { display: 'flex', alignItems: 'center', gap: '6px' },
    '.cm-find-field': { display: 'flex', alignItems: 'center', gap: '1px', width: '250px', paddingRight: '2px', border: '1px solid var(--edge)', borderRadius: '4px', backgroundColor: 'var(--panel)' },
    '.cm-find-field:focus-within': { borderColor: 'var(--live)', boxShadow: '0 0 0 1px var(--live)' },
    '.cm-find-field[data-none]': { borderColor: 'var(--bad)' },
    '.cm-find input': { flex: '1', minWidth: '0', height: '26px', padding: '0 8px', border: '0', outline: 'none', backgroundColor: 'transparent', color: 'var(--ink)', font: 'inherit' },
    '.cm-find input::placeholder': { color: 'var(--ink-2)', opacity: '1' },
    '.cm-find-side': { display: 'flex', alignItems: 'center', width: '196px' },
    '.cm-find-count': { flex: '1', color: 'var(--ink-2)', fontSize: '12px', fontVariantNumeric: 'tabular-nums', whiteSpace: 'nowrap' },
    '.cm-find-count[data-none]': { color: 'var(--bad)' },
    '.cm-find button': { display: 'inline-flex', flex: 'none', alignItems: 'center', justifyContent: 'center', width: '26px', height: '26px', padding: '0', border: '0', borderRadius: '4px', backgroundColor: 'transparent', color: 'var(--ink-2)', cursor: 'pointer' },
    '.cm-find-field button': { width: '24px', height: '22px' },
    '.cm-find button:hover': { backgroundColor: 'var(--tint)', color: 'var(--ink)' },
    '.cm-find button:focus-visible': { outline: '2px solid var(--live)', outlineOffset: '-1px' },
    '.cm-find button[aria-pressed=true]': { backgroundColor: 'var(--live-tint)', color: 'var(--live)' },
    '.cm-find button:disabled': { opacity: '0.45', backgroundColor: 'transparent', cursor: 'not-allowed' },
    // The switch is as tall as the rows it opens, as in VS Code.
    '.cm-find button.cm-find-switch': { width: '18px', height: 'auto' },
    '.cm-find-switch svg': { transform: 'rotate(-90deg)' },
    '.cm-find-switch[aria-expanded=true] svg': { transform: 'none' },
    // In a narrow editor the panel takes a strip of its own above the text instead of covering it.
    [NARROW]: {
      '.cm-find': { height: 'auto' },
      '.cm-find-box': { position: 'static', borderWidth: '0 0 1px', borderRadius: '5px 5px 0 0', boxShadow: 'none' },
      '.cm-find-row': { flexWrap: 'wrap' },
      '.cm-find-field, .cm-find-side': { width: '100%' },
    },
    '@media (max-width: 639.98px)': {
      '.cm-find input, .cm-find button, .cm-find-field button': { height: '44px' },
      '.cm-find button, .cm-find-field button': { width: '40px' },
      '.cm-find button.cm-find-switch': { width: '32px' },
    },
    '.cm-searchMatch': { backgroundColor: 'color-mix(in srgb, var(--pin) 22%, transparent)' },
    '.cm-searchMatch-selected': { backgroundColor: 'color-mix(in srgb, var(--pin) 26%, transparent)', outline: '2px solid var(--pin)' },
  }),
];

function Act({ label, hint, name, ...rest }) {
  return (
    <button type="button" aria-label={label} title={hint ? `${label} (${hint})` : label} {...rest}>
      <Glyph name={name} />
    </button>
  );
}

export function EditorFind({ view, query, count, readOnly, replacing, onReplacing }) {
  const find = useRef(null);
  useEffect(() => {
    find.current.focus();
    find.current.select();
  }, []);

  const set = (part) => {
    const { search, replace, caseSensitive, wholeWord, regexp } = query;
    view.dispatch({ effects: setSearchQuery.of(new SearchQuery({ search, replace, caseSensitive, wholeWord, regexp, ...part })) });
  };
  const onKeyDown = (e) => {
    if (runScopeHandlers(view, e.nativeEvent, 'search-panel')) e.preventDefault();
    else if (e.key === 'Enter' && e.target.tagName === 'INPUT') {
      e.preventDefault();
      if (e.target !== find.current) replaceNext(view);
      else if (e.shiftKey) findPrevious(view);
      else findNext(view);
    }
  };
  const none = query.search && count.none ? '' : undefined;
  const open = replacing && !readOnly;

  return (
    <div className="cm-find-box" role="search" aria-label="Find in the file" onKeyDown={onKeyDown}>
      {!readOnly && <Act label="Replace" name="chevron" className="cm-find-switch" aria-expanded={open} onClick={() => onReplacing(!open)} />}
      <div className="cm-find-rows">
        <div className="cm-find-row">
          <div className="cm-find-field" data-none={none}>
            {/* main-field is how CodeMirror finds the box to focus on Ctrl+F */}
            <input ref={find} main-field="true" aria-label="Find" placeholder="Find" autoComplete="off" spellCheck={false} value={query.search} onChange={(e) => set({ search: e.target.value })} />
            <Act label="Match case" name="match-case" aria-pressed={query.caseSensitive} onClick={() => set({ caseSensitive: !query.caseSensitive })} />
            <Act label="Whole word" name="whole-word" aria-pressed={query.wholeWord} onClick={() => set({ wholeWord: !query.wholeWord })} />
            <Act label="Regular expression" name="regex" aria-pressed={query.regexp} onClick={() => set({ regexp: !query.regexp })} />
          </div>
          <div className="cm-find-side">
            <span className="cm-find-count" role="status" data-none={none}>
              {count.text}
            </span>
            <Act label="Previous match" hint="Shift+Enter" name="up" disabled={count.none} onClick={() => findPrevious(view)} />
            <Act label="Next match" hint="Enter" name="down" disabled={count.none} onClick={() => findNext(view)} />
            <Act label="Select all matches" hint="Alt+Enter" name="select-all" disabled={count.none} onClick={() => selectMatches(view) && view.focus()} />
            <Act label="Close search" hint="Esc" name="close" onClick={() => closeSearchPanel(view)} />
          </div>
        </div>
        {open && (
          <div className="cm-find-row">
            <div className="cm-find-field">
              <input aria-label="Replace with" placeholder="Replace" autoComplete="off" spellCheck={false} value={query.replace} onChange={(e) => set({ replace: e.target.value })} />
            </div>
            <div className="cm-find-side">
              <Act label="Replace this match" hint="Enter" name="replace" disabled={count.none} onClick={() => replaceNext(view)} />
              <Act label="Replace all" name="replace-all" disabled={count.none} onClick={() => replaceAll(view)} />
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
