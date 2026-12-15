// SPDX-License-Identifier: Apache-2.0
//
// pipelineSchema derives, from the YAML text and the cursor, what the editor's completion should
// offer (plan A1): the keys valid at this point, the step kinds after "- ", a task name after
// "task:", a task's input names inside its "inputs:" map, or a template's parameters inside the
// "parameters:" map of its call, one by one or all at once. It is a plain indentation walk over
// block YAML (the pipeline files are block YAML, two-space indent), with no CodeMirror or Lezer
// dependency, so node --test can cover the risky path-to-context logic.
//
// It is deliberately conservative: when the enclosing context is not one it recognises, contextAt
// returns kind 'none' and completion offers nothing, rather than risk offering a key the validator
// would reject at that level.
import { stringify } from 'yaml';

// parseLine returns a content line's raw indent (leading spaces), whether it is a sequence item
// ("- "), and the text after the marker. A blank or comment line returns null.
function parseLine(line) {
  const m = /^(\s*)(-\s+)?(\S.*)?$/.exec(line);
  if (!m || m[3] === undefined || m[3].startsWith('#')) return null;
  return { raw: m[1].length, dash: !!m[2], text: m[3] };
}

// keyOf returns the mapping key a line's text declares and whether it opened a block (an empty
// value), or null when the text is not "key:" or "key: value".
function keyOf(text) {
  const m = /^([\w.$-]+):(.*)$/.exec(text);
  if (!m) return null;
  return { key: m[1], opensBlock: m[2].trim() === '' };
}

// stackAt walks the completed lines (every line before the cursor's) and returns the stack of
// enclosing frames, innermost last. A sequence item ("- job: build") pushes an item frame at the
// dash's indent, carrying its lead key, so a sibling key at the same column as the lead does not
// pop away the knowledge that the cursor is inside that item.
export function stackAt(lines) {
  const stack = [];
  const pop = (indent) => {
    while (stack.length && stack[stack.length - 1].indent >= indent) stack.pop();
  };
  for (const raw of lines) {
    const p = parseLine(raw);
    if (!p) continue;
    pop(p.raw);
    const k = keyOf(p.text);
    if (p.dash) {
      stack.push({ indent: p.raw, key: '-', item: true, lead: k ? k.key : '' });
      if (k) stack.push({ indent: p.raw + 2, key: k.key, leaf: !k.opensBlock });
    } else if (k) {
      stack.push({ indent: p.raw, key: k.key, leaf: !k.opensBlock });
    }
  }
  return stack;
}

// A mapping key whose block's direct children are mappings of this context.
const CHILD_CONTEXT = {
  pool: 'pool',
  workspace: 'workspace',
  container: 'container',
  trigger: 'trigger',
  pr: 'pr',
  resources: 'resources',
  on: 'on',
  runOnce: 'runOnce',
  rolling: 'rolling',
};

// A mapping key whose block is a sequence; each item is a mapping of this context (a step item is
// refined by its kind).
const ITEM_CONTEXT = {
  stages: 'stage',
  jobs: 'job',
  steps: 'step',
  variables: 'variable',
  repositories: 'repository',
  pipelines: 'pipeline',
  containers: 'container',
  schedules: 'schedule',
};

// contextFor maps the enclosing stack to a schema context name, or null when it is not one the
// resolver recognises (then completion offers nothing, rather than a key wrong for the level).
function contextFor(stack) {
  if (stack.length === 0) return 'root';
  const top = stack[stack.length - 1];
  if (top.item) {
    // Inside a sequence item's mapping: its lead key names the kind.
    const lead = top.lead;
    if (lead === 'template') return 'template';
    if (lead === 'stage') return 'stage';
    if (lead === 'job') return 'job';
    if (lead === 'deployment') return 'deployment';
    if (lead === 'repository') return 'repository';
    if (lead === 'pipeline') return 'pipeline';
    if (lead === 'container') return 'container';
    if (STEP_KINDS.includes(lead)) return lead;
    const coll = stack[stack.length - 2]; // e.g. a variables item
    return coll && ITEM_CONTEXT[coll.key] ? ITEM_CONTEXT[coll.key] : null;
  }
  if (top.key === 'inputs') return 'inputs';
  if (top.key === 'extends') return 'extends';
  // The first key of a sequence item being typed, under a collection whose items are mappings.
  if (ITEM_CONTEXT[top.key]) return ITEM_CONTEXT[top.key];
  if (CHILD_CONTEXT[top.key]) return CHILD_CONTEXT[top.key];
  return null;
}

// STEP_KINDS are the step kinds, for spotting a task step's lead key. The server's stepKinds drive
// the actual completion, so this list only needs the kinds that open their own key context.
const STEP_KINDS = ['script', 'bash', 'pwsh', 'powershell', 'publish', 'download', 'checkout', 'task'];

// taskOf finds the task name of the step the cursor is in, by scanning the completed lines back for
// the nearest "task: Name@ver" (parseLine strips the "- " marker), so input completion can look up
// that task's inputs. The inputs: block sits under the task line, so the nearest one is the step's.
function taskOf(lines) {
  for (let i = lines.length - 1; i >= 0; i--) {
    const p = parseLine(lines[i]);
    if (!p) continue;
    const m = /^task:\s*(\S+)/.exec(p.text);
    if (m) return m[1].split('@')[0];
  }
  return '';
}

// A template call is a "- template:" item or the extends block; these are the keys it may hold.
const CALL_KEYS = { template: ['parameters'], extends: ['template', 'parameters'] };

// inCall reports whether the innermost frame of stack is the parameters block of a template call.
function inCall(stack) {
  const top = stack[stack.length - 1];
  const up = stack[stack.length - 2];
  return top?.key === 'parameters' && !top.leaf && !!up && (up.item ? up.lead === 'template' : up.key === 'extends');
}

// callAt reads the template call whose keys stand at column col, for the cursor's line cur: ref is the
// template it names, has the keys of the call and passed the parameters it gives, the cursor's line
// left out of both.
function callAt(lines, cur, col) {
  const out = { ref: '', has: [], passed: [] };
  // The lines of the call: up and down from the cursor, until one starts left of its keys. The item's
  // own "- template:" line is left of them and belongs to the call.
  const lead = (p) => p.dash && p.raw + 2 === col;
  let from = cur;
  while (from > 0) {
    const p = parseLine(lines[from - 1]);
    if (p && p.raw < col && !lead(p)) break;
    from--;
    if (p && lead(p)) break;
  }
  let inner = -1; // the column of the parameters' names, once inside that block
  let params = false;
  for (let i = from; i < lines.length; i++) {
    const p = parseLine(lines[i]);
    if (!p || i === cur) continue;
    if (p.raw < col && !(i === from && lead(p))) break;
    const at = p.dash ? p.raw + 2 : p.raw;
    if (at === col) {
      const k = keyOf(p.text);
      if (k) out.has.push(k.key);
      params = k?.key === 'parameters';
      const ref = /^template:\s*(['"]?)(.*?)\1(?:\s+#.*)?$/.exec(p.text);
      if (ref) out.ref = ref[2];
    } else if (params) {
      if (inner < 0) inner = p.raw;
      const k = p.raw === inner && !p.dash && keyOf(p.text);
      if (k) out.passed.push(k.key);
    }
  }
  return out;
}

// contextAt returns what completion should offer at pos in text:
//   { kind: 'keys', context }        offer the keys valid in context (minus rejected)
//   { kind: 'stepKind' }             offer the step kinds (a fresh "- " in a steps list)
//   { kind: 'taskName' }             offer task names (the value of task:)
//   { kind: 'inputName', task }      offer the task's input names (inside its inputs:)
//   { kind: 'templateParam', ref, passed, nest }
//                                    offer the parameters of template ref that are not passed yet; nest
//                                    when the line must first go one level in, since Enter after
//                                    "parameters:" keeps that line's indent
//   { kind: 'call', context, ref, has }
//                                    offer the keys of a template call it does not have yet
//   { kind: 'none' }                 offer nothing
// word is the identifier already typed before the cursor, for filtering.
export function contextAt(text, pos) {
  const before = text.slice(0, pos);
  const nl = before.lastIndexOf('\n');
  const curLine = before.slice(nl + 1);
  const lines = nl < 0 ? [] : before.slice(0, nl).split('\n');

  // The value of a "task:" line: offer task names.
  const taskVal = /^\s*(?:-\s+)?task:\s*(\S*)$/.exec(curLine);
  if (taskVal) return { kind: 'taskName', word: taskVal[1] };

  // A key being typed (no colon yet), or a bare "- " item: offer keys or step kinds. Anything else
  // (a value, a comment) offers nothing.
  const keyTyping = /^(\s*)(-\s+)?([\w.$-]*)$/.exec(curLine);
  if (!keyTyping) return { kind: 'none', word: '' };
  const rawIndent = keyTyping[1].length;
  const isDash = !!keyTyping[2];
  const word = keyTyping[3];

  const all = text.split('\n');
  const stack = stackAt(lines);
  if (!isDash && inCall(stack) && stack[stack.length - 1].indent === rawIndent) {
    const { ref, passed } = callAt(all, lines.length, rawIndent);
    if (passed.length === 0) return { kind: 'templateParam', ref, passed, nest: true, word };
  }
  // Pop to the cursor's indent so the key being typed is judged against its parent frame. A dash
  // item at indent N is a child of the collection at indent < N, so the same pop finds it.
  while (stack.length && stack[stack.length - 1].indent >= rawIndent) stack.pop();
  const top = stack[stack.length - 1];

  // A fresh item in a steps list, before its kind is chosen: offer the step kinds.
  if (isDash && top && top.key === 'steps') return { kind: 'stepKind', word };

  if (!isDash && inCall(stack)) {
    const { ref, passed } = callAt(all, lines.length, top.indent);
    return { kind: 'templateParam', ref, passed, nest: false, word };
  }

  const context = contextFor(stack);
  if (CALL_KEYS[context]) {
    const { ref, has } = callAt(all, lines.length, rawIndent);
    return isDash ? { kind: 'none', word } : { kind: 'call', context, ref, has, word };
  }
  if (context === 'inputs') return { kind: 'inputName', task: taskOf(lines), word };
  if (!context) return { kind: 'none', word };
  return { kind: 'keys', context, word };
}

// completionsAt turns contextAt into the list of labels to offer, from the served schema (keys,
// stepKinds, rejected), the served tasks (name + inputs) and templates, the parameters of each template
// the text calls as the last check returned them ({ref: [{name, type, required, default, options}]}).
// An option with a snippet inserts that instead of its label. It drops any key the validator would
// reject at that context, so completion never suggests one. Returns { from, options } where from is
// the offset the typed word began at, or null for nothing.
export function completionsAt(text, pos, schema, tasks, templates) {
  const ctx = contextAt(text, pos);
  const from = pos - (ctx.word ? ctx.word.length : 0);
  if (ctx.kind === 'none') return null;
  if (ctx.kind === 'stepKind') return { from, options: labels(schema?.stepKinds, 'keyword') };
  // A task is called as Name@version in YAML, so the completion inserts the version too (the newest
  // the server lists), or the user is left with a task line the compiler rejects for its missing @ver.
  // A task reference pins the major version only (ADO convention), so a "1.0.0" task offers @1.
  if (ctx.kind === 'taskName')
    return { from, options: (tasks ?? []).map((t) => ({ label: `${t.name}@${String(t.versions?.[0] ?? t.version ?? '1').split('.')[0]}`, type: 'class' })) };
  if (ctx.kind === 'inputName') {
    const task = (tasks ?? []).find((t) => t.name === ctx.task);
    return { from, options: labels((task?.inputs ?? []).map((i) => i.name), 'property') };
  }
  if (ctx.kind === 'templateParam') {
    const missing = notPassed(templates?.[ctx.ref], ctx.passed);
    const pad = ctx.nest ? '  ' : '';
    // boost keeps the template's order; the list sorts by name otherwise.
    const names = missing.map((p, i) => ({ label: p.name, type: 'property', detail: p.required ? `${p.type}, required` : p.type, boost: -Math.min(i, 99), snippet: indent(entry(p), pad) }));
    return { from, options: [...fills(missing, (body) => indent(body, pad)), ...names] };
  }
  if (ctx.kind === 'call') {
    const keys = labels(CALL_KEYS[ctx.context].filter((k) => !ctx.has.includes(k)), 'property');
    if (ctx.has.includes('parameters')) return { from, options: keys };
    return { from, options: [...keys, ...fills(templates?.[ctx.ref] ?? [], (body) => `parameters:\n${indent(body, '  ')}`)] };
  }
  // keys
  const keys = schema?.keys?.[ctx.context] ?? [];
  const rejected = schema?.rejected ?? {};
  const ok = keys.filter((k) => !(`${ctx.context}.${k}` in rejected));
  return { from, options: labels(ok, 'property') };
}

const notPassed = (params, passed) => (params ?? []).filter((p) => !passed.some((n) => n.toLowerCase() === p.name.toLowerCase()));

const indent = (body, pad) => body.replace(/^(?=.)/gm, pad);

// entry is a parameter as a line of the call, in CodeMirror's snippet syntax: its default, or a blank
// to fill in, which Tab reaches.
function entry(p) {
  if (p.required) return `${p.name}: \${}`;
  return stringify({ [p.name]: p.default ?? null }, { lineWidth: 0 }).trimEnd().replace(/[{}]/g, '\\$&');
}

// fills offers every parameter of params in one go, and only the required ones when both kinds are
// there. wrap places the lines. A default with ${{ }} is left to the template, since the caller's file
// would evaluate it with its own values.
function fills(params, wrap) {
  const all = params.filter((p) => !JSON.stringify(p.default ?? null).includes('${{'));
  const required = all.filter((p) => p.required);
  const fill = (label, list, boost) => ({ label, type: 'text', boost, snippet: wrap(list.map(entry).join('\n')) });
  const out = [];
  if (all.length > 0) out.push(fill('Fill in all parameters', all, 99));
  if (required.length > 0 && required.length < all.length) out.push(fill('Fill in required parameters', required, 98));
  return out;
}

function labels(list, type) {
  return (list ?? []).map((label) => ({ label, type }));
}
