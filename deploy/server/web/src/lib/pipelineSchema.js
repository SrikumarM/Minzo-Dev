// SPDX-License-Identifier: Apache-2.0
//
// pipelineSchema derives, from the YAML text and the cursor, what the editor's completion should
// offer (plan A1): the keys valid at this point, the step kinds after "- ", a task name after
// "task:", or a task's input names inside its "inputs:" map. It is a plain indentation walk over
// block YAML (the pipeline files are block YAML, two-space indent), with no CodeMirror or Lezer
// dependency, so node --test can cover the risky path-to-context logic.
//
// It is deliberately conservative: when the enclosing context is not one it recognises, contextAt
// returns kind 'none' and completion offers nothing, rather than risk offering a key the validator
// would reject at that level.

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

// contextAt returns what completion should offer at pos in text:
//   { kind: 'keys', context }        offer the keys valid in context (minus rejected)
//   { kind: 'stepKind' }             offer the step kinds (a fresh "- " in a steps list)
//   { kind: 'taskName' }             offer task names (the value of task:)
//   { kind: 'inputName', task }      offer the task's input names (inside its inputs:)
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

  const stack = stackAt(lines);
  // Pop to the cursor's indent so the key being typed is judged against its parent frame. A dash
  // item at indent N is a child of the collection at indent < N, so the same pop finds it.
  while (stack.length && stack[stack.length - 1].indent >= rawIndent) stack.pop();
  const top = stack[stack.length - 1];

  // A fresh item in a steps list, before its kind is chosen: offer the step kinds.
  if (isDash && top && top.key === 'steps') return { kind: 'stepKind', word };

  const context = contextFor(stack);
  if (context === 'inputs') return { kind: 'inputName', task: taskOf(lines), word };
  if (!context) return { kind: 'none', word };
  return { kind: 'keys', context, word };
}

// completionsAt turns contextAt into the list of labels to offer, from the served schema (keys,
// stepKinds, rejected) and the served tasks (name + inputs). It drops any key the validator would
// reject at that context, so completion never suggests one. Returns { from, options } where from is
// the offset the typed word began at, or null for nothing.
export function completionsAt(text, pos, schema, tasks) {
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
  // keys
  const keys = schema?.keys?.[ctx.context] ?? [];
  const rejected = schema?.rejected ?? {};
  const ok = keys.filter((k) => !(`${ctx.context}.${k}` in rejected));
  return { from, options: labels(ok, 'property') };
}

function labels(list, type) {
  return (list ?? []).map((label) => ({ label, type }));
}
