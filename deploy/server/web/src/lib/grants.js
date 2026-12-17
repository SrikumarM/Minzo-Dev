// SPDX-License-Identifier: Apache-2.0
//
// The role editor's rules over a grant set ({perm: "all" | "own"}, as GET /api/roles sends it)
// and the permission catalogue (GET /api/permissions), plan R14, R15, R23. Pure: node --test loads it.
import { roleSlug } from './names.js';
import { sidebar } from './nav.js';

// viewOf is the view permission of perm's area, as the server judges it (rbac.View): runs.view for
// runs.cancel, securefiles.view for securefiles.upload.
const viewOf = (perm) => perm.slice(0, perm.indexOf('.')) + '.view';

// every holds each catalogue permission at All, so sidebar() lists every screen.
const every = (catalogue) => ({ global: Object.fromEntries(catalogue.map((e) => [e.id, 'all'])), projects: {} });

// groups is the sidebar of a caller holding grants globally, with a stand-in project so the
// project screens show; the bottom items form a last group without a label.
function groups(catalogue, grants) {
  const nav = sidebar(catalogue, { global: grants, projects: {} }, '-');
  return [...nav.groups, { label: null, items: nav.bottom }];
}

// menus is the catalogue as the editor shows it: [{label, screens: [{screen, icon, areas: [{area,
// entries}]}]}], menus and screens in sidebar order (label null: no menu), entries in catalogue order.
export function menus(catalogue) {
  return groups(catalogue, every(catalogue).global)
    .map((g) => ({
      label: g.label,
      screens: g.items
        .map((i) => {
          const scr = [i.screen, ...(i.also ?? [])];
          const areas = [];
          for (const entry of catalogue.filter((x) => scr.includes(x.screen))) {
            const at = areas.find((a) => a.area === entry.area);
            if (at) at.entries.push(entry);
            else areas.push({ area: entry.area, entries: [entry] });
          }
          return { screen: i.label, icon: i.icon, areas };
        })
        .filter((s) => s.areas.length),
    }))
    .filter((m) => m.screens.length);
}

// grant returns grants with perm set to scope ("all", "own", or null to clear it). A view must be
// at least as wide as its area's actions, because the server hides every item of an area outside
// its view (plan R20): ticking an action widens the view to it, narrowing a view to Own narrows
// the area's ownable actions, and clearing a view clears the area. A permission that is not
// ownable is always granted at All.
export function grant(catalogue, grants, perm, scope) {
  const ownable = (id) => catalogue.find((e) => e.id === id)?.ownable;
  const view = viewOf(perm);
  const out = { ...grants };
  if (scope == null) {
    for (const id of Object.keys(out)) if (id === perm || (perm === view && viewOf(id) === view)) delete out[id];
    return out;
  }
  out[perm] = ownable(perm) ? scope : 'all';
  if (perm !== view && out[view] !== 'all') out[view] = ownable(view) ? out[perm] : 'all';
  if (perm === view && out[view] === 'own') {
    for (const id of Object.keys(out)) if (viewOf(id) === view && ownable(id)) out[id] = 'own';
  }
  return out;
}

// setPerms grants (on true) or clears (on false) every id in ids, each through grant() so views,
// scopes and the area cascade stay consistent. It backs the editor's "grant whole menu/screen" toggles.
export function setPerms(catalogue, grants, ids, on) {
  return ids.reduce((g, id) => grant(catalogue, g, id, on ? 'all' : null), grants);
}

// heldCount is how many of ids the grant set holds, at any scope: 0 none, ids.length all.
export const heldCount = (grants, ids) => ids.filter((id) => grants[id]).length;

// reach is what a role with grants opens, as the sidebar it would see: [{label, items: [{label,
// icon, own}]}], where own marks a screen whose granted views are all at Own scope.
export function reach(catalogue, grants) {
  const own = (screens) => {
    const views = catalogue.filter((e) => screens.includes(e.screen) && e.id.endsWith('.view') && grants[e.id]);
    return views.length > 0 && views.every((e) => grants[e.id] === 'own');
  };
  return groups(catalogue, grants)
    .map((g) => ({ label: g.label, items: g.items.map((i) => ({ label: i.label, icon: i.icon, own: own([i.screen, ...(i.also ?? [])]) })) }))
    .filter((g) => g.items.length);
}

// offered is the part of the catalogue a role can use where it is given (assignable: "global",
// "project" or "both"): a permission judged globally does nothing for a role given in projects only.
export const offered = (catalogue, assignable) => (assignable === 'project' ? catalogue.filter((e) => e.judged !== 'global') : catalogue);

// fitting is the part of grants to send for a role with assignable. The editor keeps the whole set, so
// choosing another place before saving brings the others back.
export function fitting(catalogue, grants, assignable) {
  const usable = offered(catalogue, assignable).map((e) => e.id);
  return Object.fromEntries(Object.entries(grants).filter(([id]) => usable.includes(id)));
}

export const roleId = roleSlug;
