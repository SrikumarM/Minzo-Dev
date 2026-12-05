// SPDX-License-Identifier: Apache-2.0
//
// outline turns a pipeline YAML text into the stage/job/step tree the editor's Outline panel shows,
// each node carrying the 1-based line it starts on so a click can jump there. It is a plain
// indentation walk over block YAML (two-space indent), with no CodeMirror or Lezer dependency, so
// node --test can cover it. It is deliberately shallow: it tracks only stages, jobs/deployments and
// steps, and ignores the intermediate keys (jobs:, steps:, strategy:, runOnce:, deploy:) between
// them, which the absolute indent of each item still parents correctly.

// Lead keys that name a node, by the kind of node they open.
const STAGE = 'stage';
const JOBS = new Set(['job', 'deployment']);
const STEPS = new Set(['script', 'bash', 'pwsh', 'powershell', 'publish', 'download', 'checkout', 'task', 'template']);

// parse returns a content line's indent, whether it is a sequence item, its key, and the text after
// the key, or null for a blank or comment line.
function parse(line) {
  const m = /^(\s*)(-\s+)?(\S.*)?$/.exec(line);
  if (!m || m[3] === undefined || m[3].startsWith('#')) return null;
  const km = /^([\w.$-]+):(.*)$/.exec(m[3]);
  return { indent: m[1].length, dash: !!m[2], key: km ? km[1] : null, value: km ? km[2].trim() : '' };
}

export function outline(text) {
  const roots = [];
  const stack = []; // { indent, node } of open stage/job/step nodes, by increasing dash indent
  const lines = text.split('\n');

  lines.forEach((raw, i) => {
    const p = parse(raw);
    if (!p) return;

    if (!p.dash && p.key === 'displayName' && p.value) {
      // A displayName belongs to the nearest open node shallower than this line; set it once.
      let owner = null;
      for (const e of stack) if (e.indent < p.indent) owner = e.node;
      if (owner && !owner.named) {
        owner.label = p.value;
        owner.named = true;
      }
      return;
    }
    if (!p.dash || !p.key) return;

    let kind = null;
    if (p.key === STAGE) kind = 'stage';
    else if (JOBS.has(p.key)) kind = 'job';
    else if (STEPS.has(p.key)) kind = 'step';
    if (!kind) return;

    const node = { kind, label: p.value || p.key, line: i + 1, named: false, children: [] };
    while (stack.length && stack[stack.length - 1].indent >= p.indent) stack.pop();
    const parent = stack.length ? stack[stack.length - 1].node : null;
    // A step parents to the nearest job; a job to the nearest stage; anything without a fitting
    // parent on the stack is a root (a pipeline of bare steps or jobs).
    (parent ? parent.children : roots).push(node);
    stack.push({ indent: p.indent, node });
  });

  return roots;
}
