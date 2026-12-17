// SPDX-License-Identifier: Apache-2.0
//
// FileTree: the explorer column of a template library's Files tab (docs/web-ui.md section 12a).
// Design plan (web-ui.md section 19, no new visual language): a 264px column on the panel, under
// the same 2px ink top rule the old file list had. A toolbar row holds the word Files and four
// 34px icon buttons (New file, New folder, Rename, Delete) in the .icon style, ink-2 until hover.
// Rows are 28px (44px on phones) in the mono face at 12.5px: 12px of indent per level drawn as
// hairline guides in rule, a chevron that turns a quarter, a folder or file glyph in ink-2, then
// the name. Hover is the tint row; the selected row is tint with a 2px inset ink bar and semibold
// text; focus is the app's 2px live ring. Pending changes keep their words in warn ("new",
// "edited"), a folder holding any shows a warn dot, and deleted files stay listed under the tree,
// struck through in ink-2, as before.
// Props: label, files ({path: text} of the working copy), head ({path: text} of the version read),
// folders (paths of folders that hold no file yet), open (the file in the editor), onOpen(path),
// onChange({files, folders}), mayEdit, storageKey (where the closed folders are remembered; every
// other folder, a new one included, is open).
import { useEffect, useMemo, useRef, useState } from 'react';
import { ancestors, buildTree, emptyFolders, folderProblem, moveFolder, parentOf, removeFolder, rows as flatten } from '../lib/filetree.js';
import { read, write } from '../lib/storage.js';
import { changes, pathProblem } from '../lib/templates.js';
import { Dialog } from './Dialog.jsx';
import { Field } from './Field.jsx';
import { Glyph } from './Glyph.jsx';

// NEW_FILE is the text of a new file.
const NEW_FILE = 'steps:\n  - script: echo hello\n';
const ROW =
  'flex min-h-7 cursor-pointer items-stretch gap-1 pr-2 font-mono text-[12.5px] text-ink outline-offset-[-2px] select-none hover:bg-tint aria-selected:bg-tint aria-selected:font-semibold aria-selected:shadow-[inset_2px_0_0_var(--ink)] max-sm:min-h-11';

export function FileTree({ label, files, head, folders, open, onOpen, onChange, mayEdit, storageKey }) {
  const pending = useMemo(() => changes(head, files), [head, files]);
  const tree = useMemo(() => buildTree(Object.keys(files), folders), [files, folders]);
  const [closed, setClosed] = useState(() => {
    const stored = read(storageKey);
    return new Set(Array.isArray(stored) ? stored : []);
  });
  const expanded = { has: (path) => !closed.has(path) };
  const [sel, setSel] = useState(open ?? '');
  const [dialog, setDialog] = useState(null); // {kind: 'file' | 'folder' | 'delete', from?}
  const list = useRef(null);
  const focusNext = useRef(false);

  const shown = flatten(tree, expanded);
  const at = shown.findIndex((r) => r.node.path === sel);
  const current = at >= 0 ? shown[at] : null;
  const dirty = ancestors(Object.keys(pending));

  useEffect(() => {
    if (open && open !== sel && shown.some((r) => r.node.path === open)) setSel(open);
  }, [open]);
  useEffect(() => {
    if (!focusNext.current) return;
    focusNext.current = false;
    list.current?.querySelector('[aria-selected="true"]')?.focus();
  });

  const expand = (paths, on) => {
    const next = new Set(closed);
    for (const p of paths) (on ? next.delete(p) : next.add(p));
    setClosed(next);
    write(storageKey, [...next]);
  };
  // reveal opens every folder above path, so a new or moved item shows.
  const reveal = (path) => {
    const up = [];
    for (let f = parentOf(path); f !== ''; f = parentOf(f)) up.push(f);
    if (up.some((f) => !expanded.has(f))) expand(up, true);
  };
  const choose = (path, focus = true) => {
    setSel(path);
    focusNext.current = focus;
  };
  const activate = (r) => {
    if (r.node.kind === 'folder') expand([r.node.path], !expanded.has(r.node.path));
    else onOpen(r.node.path);
  };
  // base is the folder new items go into: the selected folder, else the selected file's folder.
  const base = current ? (current.node.kind === 'folder' ? current.node.path : parentOf(current.node.path)) : '';
  const editable = mayEdit && Boolean(current);

  const onKey = (e) => {
    if (!current) {
      if (shown.length && (e.key === 'ArrowDown' || e.key === 'Home')) choose(shown[0].node.path);
      return;
    }
    const n = current.node;
    const isOpen = n.kind === 'folder' && expanded.has(n.path);
    const go = (i) => shown[i] && choose(shown[i].node.path);
    const keys = {
      ArrowDown: () => go(at + 1),
      ArrowUp: () => go(at - 1),
      Home: () => go(0),
      End: () => go(shown.length - 1),
      ArrowRight: () => (n.kind !== 'folder' ? null : isOpen ? go(at + 1) : expand([n.path], true)),
      ArrowLeft: () => (isOpen ? expand([n.path], false) : current.parent && choose(current.parent)),
      Enter: () => activate(current),
      F2: () => editable && setDialog({ kind: n.kind, from: n.path }),
      Delete: () => editable && setDialog({ kind: 'delete', from: n.path }),
    };
    if (!keys[e.key]) return;
    e.preventDefault();
    keys[e.key]();
  };

  const done = (next, path) => {
    onChange({ files: next.files, folders: emptyFolders(next.files, next.folders) });
    setDialog(null);
    if (path === undefined) return;
    reveal(path);
    choose(path);
  };
  const action = (glyph, name, onClick, enabled = true) => (
    <button type="button" className="icon" aria-label={name} title={name} disabled={!enabled} onClick={onClick}>
      <Glyph name={glyph} />
    </button>
  );

  return (
    <div className="min-w-0 border-t border-rule">
      <div className="sticky top-0 z-10 flex min-h-9 items-center justify-between gap-1 border-b border-rule bg-panel pl-2">
        <h2 className="text-xs font-semibold tracking-[0.06em] text-ink-2 uppercase">Files</h2>
        {mayEdit && (
          <span className="flex">
            {action('file-plus', 'New file', () => setDialog({ kind: 'file' }))}
            {action('folder-plus', 'New folder', () => setDialog({ kind: 'folder' }))}
            {action('rename', 'Rename', () => setDialog({ kind: current.node.kind, from: current.node.path }), editable)}
            {action('trash', 'Delete', () => setDialog({ kind: 'delete', from: current.node.path }), editable)}
          </span>
        )}
      </div>
      {shown.length === 0 ? (
        <p className="px-2 py-2.5 text-sm text-ink-2">No files yet.</p>
      ) : (
        <div ref={list} role="tree" aria-label={label} className="py-1" onKeyDown={onKey}>
          {shown.map((r) => {
            const n = r.node;
            const folder = n.kind === 'folder';
            const isOpen = folder && expanded.has(n.path);
            const state = n.path in pending ? (head[n.path] === undefined ? 'new' : 'edited') : '';
            return (
              <div
                key={n.kind + n.path}
                role="treeitem"
                aria-level={r.level}
                aria-setsize={r.size}
                aria-posinset={r.pos}
                aria-expanded={folder ? isOpen : undefined}
                aria-selected={n.path === sel}
                aria-current={n.path === open ? 'true' : undefined}
                tabIndex={n.path === sel || (at < 0 && r === shown[0]) ? 0 : -1}
                className={ROW}
                onFocus={() => setSel(n.path)}
                onClick={() => {
                  choose(n.path, false);
                  activate(r);
                }}
              >
                {Array.from({ length: r.level }, (_, i) => (
                  <span key={i} aria-hidden="true" className={`w-3 shrink-0 ${i > 0 ? 'ml-px border-l border-rule' : ''}`} />
                ))}
                <span aria-hidden="true" className={`grid w-4 shrink-0 place-items-center text-ink-2 transition-transform duration-150 ${isOpen ? 'rotate-90' : ''}`}>
                  {folder && <Glyph name="next" size={14} />}
                </span>
                <span aria-hidden="true" className="grid shrink-0 place-items-center text-ink-2">
                  <Glyph name={folder ? (isOpen ? 'folder-open' : 'folder') : 'file'} size={15} />
                </span>
                <span className="min-w-0 flex-1 self-center truncate">{n.name}</span>
                {state && <span className="shrink-0 self-center font-sans text-xs font-normal text-warn">{state}</span>}
                {folder && dirty.has(n.path) && (
                  <span className="grid shrink-0 place-items-center">
                    <span className="size-1.5 rounded-full bg-warn" />
                    <span className="sr-only">has changes</span>
                  </span>
                )}
              </div>
            );
          })}
        </div>
      )}
      {Object.entries(pending)
        .filter(([, v]) => v === null)
        .map(([p]) => (
          <p key={p} className="border-b border-rule px-2 py-1.5 font-mono text-[12.5px] break-all text-ink-2 line-through">
            {p} <span className="font-sans text-xs no-underline">deleted</span>
          </p>
        ))}
      {emptyFolders(files, folders).length > 0 && <p className="mt-1.5 px-2 text-xs text-ink-2">A folder without files is not saved: add a file to it first.</p>}

      {dialog?.kind === 'file' && (
        <FileDialog
          files={files}
          from={dialog.from}
          base={base}
          onClose={() => setDialog(null)}
          onDone={(p) => {
            const next = { ...files };
            if (dialog.from) {
              next[p] = next[dialog.from];
              delete next[dialog.from];
            } else {
              next[p] = NEW_FILE;
            }
            done({ files: next, folders }, p);
            onOpen(p);
          }}
        />
      )}
      {dialog?.kind === 'folder' && (
        <FolderDialog
          files={files}
          folders={folders}
          from={dialog.from}
          base={base}
          onClose={() => setDialog(null)}
          onDone={(p) => {
            if (!dialog.from) {
              done({ files, folders: [...folders, p] }, p);
              return 'ok';
            }
            const moved = moveFolder(files, folders, dialog.from, p);
            if (moved.error) return moved.error;
            done(moved, p);
            if (open && open.startsWith(dialog.from + '/')) onOpen(p + open.slice(dialog.from.length));
            expand([p], expanded.has(dialog.from));
            return 'ok';
          }}
        />
      )}
      {dialog?.kind === 'delete' && (
        <Dialog
          size="sm"
          danger
          title={`Delete ${dialog.from}?`}
          submitLabel="Delete"
          onClose={() => setDialog(null)}
          onSubmit={() => {
            const isFolder = !(dialog.from in files);
            const next = isFolder ? removeFolder(files, folders, dialog.from) : { files: { ...files }, folders };
            if (!isFolder) delete next.files[dialog.from];
            done(next);
            choose(parentOf(dialog.from));
          }}
        >
          <p>
            {dialog.from in files
              ? `${dialog.from} leaves the working copy. Save deletes it from the library.`
              : `Every file under ${dialog.from} leaves the working copy. Save deletes them from the library.`}
          </p>
        </Dialog>
      )}
    </div>
  );
}

// FileDialog names a new file in folder base, or a new path for file from.
function FileDialog({ files, from, base, onClose, onDone }) {
  const [path, setPath] = useState(from ?? (base ? `${base}/` : ''));
  const [error, setError] = useState('');
  const submit = () => {
    const p = path.trim();
    if (p === from) return onClose();
    // A renamed file leaves its old path, which then cannot clash with the new one.
    const others = Object.fromEntries(Object.entries(files).filter(([f]) => f !== from));
    const problem = pathProblem(p, others);
    if (problem) setError(problem);
    else onDone(p);
  };
  return (
    <Dialog title={from ? `Rename ${from}` : 'New file'} onClose={onClose} onSubmit={submit} submitLabel={from ? 'Rename' : 'Add file'} error={error}>
      <Field label="Path" hint="Folders and a name ending in .yml or .yaml, such as steps/build.yml.">
        <input required maxLength={256} className="font-mono" value={path} onChange={(e) => setPath(e.target.value)} />
      </Field>
    </Dialog>
  );
}

// FolderDialog names a new folder in folder base, or a new path for folder from, which moves every
// file under it. onDone returns 'ok' or why the move is refused.
function FolderDialog({ files, folders, from, base, onClose, onDone }) {
  const [path, setPath] = useState(from ?? (base ? `${base}/` : ''));
  const [error, setError] = useState('');
  const submit = () => {
    const p = path.trim().replace(/\/+$/, '');
    if (p === from) return onClose();
    const problem = p in files ? `${p} is a file.` : folderProblem(p, files, folders);
    // A rename may move into an existing folder: moveFolder refuses only a file path that is taken.
    if (problem && !(from && problem.endsWith(' exists.'))) return setError(problem);
    const result = onDone(p);
    if (result !== 'ok') setError(result);
  };
  return (
    <Dialog title={from ? `Rename ${from}` : 'New folder'} onClose={onClose} onSubmit={submit} submitLabel={from ? 'Rename' : 'Add folder'} error={error}>
      <Field
        label="Path"
        hint={from ? 'Every file under the folder moves with it.' : 'Such as steps/deploy. A folder without files is not saved: add a file to it before you save.'}
      >
        <input required maxLength={200} className="font-mono" value={path} onChange={(e) => setPath(e.target.value)} />
      </Field>
    </Dialog>
  );
}
