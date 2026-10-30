// SPDX-License-Identifier: Apache-2.0
//
// The Files tab's explorer tree (docs/web-ui.md section 12a): folders come from the '/' segments
// of a library's file paths, plus folders made in the browser that hold no file yet. Pure: node
// --test loads it.
import { clash } from './templates.js';

const byName = (a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()) || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);

// buildTree returns the root folder {kind, name, path, children} of files (paths) and folders
// (paths of folders that hold no file). Each folder lists its folders first, then its files, each
// by name without regard to case.
export function buildTree(files, folders = []) {
  const root = { kind: 'folder', name: '', path: '', children: [] };
  const index = new Map([['', root]]);
  const folder = (path) => {
    if (index.has(path)) return index.get(path);
    const cut = path.lastIndexOf('/');
    const node = { kind: 'folder', name: path.slice(cut + 1), path, children: [] };
    folder(cut < 0 ? '' : path.slice(0, cut)).children.push(node);
    index.set(path, node);
    return node;
  };
  for (const f of folders) folder(f);
  for (const path of files) {
    const cut = path.lastIndexOf('/');
    folder(cut < 0 ? '' : path.slice(0, cut)).children.push({ kind: 'file', name: path.slice(cut + 1), path });
  }
  const sort = (node) => {
    node.children.sort((a, b) => (a.kind === b.kind ? byName(a, b) : a.kind === 'folder' ? -1 : 1));
    node.children.forEach((c) => c.kind === 'folder' && sort(c));
  };
  sort(root);
  return root;
}

// rows flattens the folders of root that expanded (a Set of paths) opens into the rows a tree
// shows, in order: {node, level (1 at the top), parent (its folder's path), size, pos}.
export function rows(root, expanded) {
  const out = [];
  const walk = (node, level) =>
    node.children.forEach((c, i) => {
      out.push({ node: c, level, parent: node.path, size: node.children.length, pos: i + 1 });
      if (c.kind === 'folder' && expanded.has(c.path)) walk(c, level + 1);
    });
  walk(root, 1);
  return out;
}

// parentOf is the folder path of path, '' at the top.
export const parentOf = (path) => path.slice(0, Math.max(path.lastIndexOf('/'), 0));

// ancestors returns every folder path above each of paths, for the dot on a folder with changes.
export function ancestors(paths) {
  const out = new Set();
  for (const p of paths) for (let f = parentOf(p); f !== ''; f = parentOf(f)) out.add(f);
  return out;
}

const under = (path, folder) => path.startsWith(folder + '/');

// SEGMENT is one folder name of the server's path rule (internal/server/api/templates.go).
const SEGMENT = /^[A-Za-z0-9._-]+$/;

// folderProblem says why path cannot name a new folder among files and folders, or returns ''.
export function folderProblem(path, files, folders = []) {
  if (!path || path.length > 200 || path.split('/').some((s) => !SEGMENT.test(s) || s === '.' || s === '..')) {
    return 'Use folder names of letters, digits, ".", "_" and "-", separated by "/", such as steps/build.';
  }
  if (path in files || folders.includes(path) || Object.keys(files).some((p) => under(p, path))) return `${path} exists.`;
  return clash(path, files);
}

// moveFolder returns files and folders with folder from renamed to to: every path under from
// moves under to. A path it would move onto that exists already refuses the move with a reason.
export function moveFolder(files, folders, from, to) {
  if (to === from || under(to, from)) return { error: `${to} is inside ${from}.` };
  const next = {};
  for (const [p, text] of Object.entries(files)) {
    if (!under(p, from)) next[p] = text;
  }
  for (const [p, text] of Object.entries(files)) {
    if (!under(p, from)) continue;
    const target = to + p.slice(from.length);
    if (target in next) return { error: `${target} exists.` };
    const problem = clash(target, next);
    if (problem) return { error: problem };
    next[target] = text;
  }
  const moved = (f) => (f === from || under(f, from) ? to + f.slice(from.length) : f);
  return { files: next, folders: [...new Set(folders.map(moved))] };
}

// removeFolder returns files and folders without folder and everything under it.
export function removeFolder(files, folders, folder) {
  return {
    files: Object.fromEntries(Object.entries(files).filter(([p]) => !under(p, folder))),
    folders: folders.filter((f) => f !== folder && !under(f, folder)),
  };
}

// emptyFolders keeps the folders no file lies under: only the browser knows them, and a save
// drops them.
export const emptyFolders = (files, folders) => folders.filter((f) => !Object.keys(files).some((p) => under(p, f)));
