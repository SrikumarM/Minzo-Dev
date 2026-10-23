// SPDX-License-Identifier: Apache-2.0
//
// The queue dialog's parameter fields and request body (docs/web-ui.md section 5, KTD12).

const SCALAR = { string: 'text', number: 'number', boolean: 'checkbox', stringList: 'list' };

// fieldFor is the field a parameter gets: select when it has values, else by type; the object,
// step, job, deployment and stage types get a YAML text area that only the server validates.
export const fieldFor = (p) => (p.values.length ? 'select' : (SCALAR[p.type] ?? 'yaml'));

const text = (v) => (v == null ? '' : typeof v === 'string' ? v : JSON.stringify(v, null, 2));

// initialValues are the fields' first values: the source run's value (Run new) when the branch
// still declares the parameter, else its default. A required parameter has no default.
export function initialValues(params, given) {
  const out = {};
  for (const p of params) {
    const v = Object.hasOwn(given, p.name) ? given[p.name] : p.default;
    const field = fieldFor(p);
    out[p.name] = field === 'checkbox' ? String(v).toLowerCase() === 'true' : field === 'list' ? (Array.isArray(v) ? v.map(String) : []) : text(v);
  }
  return out;
}

// queueBody is POST .../runs: only declared parameters, an empty one left out so the server applies
// its default or names it as missing, and the variable rows that have a name.
export function queueBody(branch, params, values, rows) {
  const parameters = {};
  for (const p of params) {
    const v = values[p.name];
    if (fieldFor(p) === 'checkbox') parameters[p.name] = v ? 'true' : 'false';
    else if (Array.isArray(v)) {
      if (v.some((s) => s !== '')) parameters[p.name] = v.filter((s) => s !== '');
    } else if (v !== '') parameters[p.name] = v;
  }
  const variables = Object.fromEntries(rows.filter((r) => r.name.trim() !== '').map((r) => [r.name.trim(), r.value]));
  return { branch, parameters, variables };
}
