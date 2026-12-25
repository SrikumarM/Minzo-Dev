// SPDX-License-Identifier: Apache-2.0
//
// Pure helpers of the admin screens (docs/web-ui.md sections 9 to 15): the audit action area and
// row cursor, list and capability fields, variable group rows, role assignments, file sizes and
// connection bodies.

// auditRows joins loaded pages (a later poll can repeat a row) and keeps the rows in area; the CSV
// export uses it to flatten and de-duplicate its cursor pages (area null).
export function auditRows(pages, area) {
  const seen = new Set();
  return pages.flat().filter((e) => !seen.has(e.id) && seen.add(e.id) && (area == null || e.action.startsWith(area)));
}

// splitList reads "a, b" or one entry per line.
export const splitList = (text) =>
  text
    .split(/[,\n]/)
    .map((s) => s.trim())
    .filter(Boolean);

// parseCapabilities reads name=value lines into {map, error}.
export function parseCapabilities(text) {
  const map = {};
  for (const line of text.split('\n').map((l) => l.trim())) {
    if (!line) continue;
    const at = line.indexOf('=');
    if (at < 0) return { map, error: `Write each capability as name=value on its own line: "${line}" has no "=".` };
    const name = line.slice(0, at).trim();
    if (!name) return { map, error: `Write each capability as name=value on its own line: "${line}" has no name.` };
    map[name] = line.slice(at + 1).trim();
  }
  return { map, error: null };
}

export const capabilitiesText = (map) =>
  Object.entries(map ?? {})
    .map(([k, v]) => `${k}=${v}`)
    .join('\n');

// groupRows turns a group's variables into editor rows; a stored secret comes without a value.
export const groupRows = (variables) =>
  Object.entries(variables ?? {}).map(([name, v]) => ({ name, value: v.value ?? '', isSecret: v.isSecret, stored: v.isSecret, replace: false }));

// groupBody is the variables map to send. A stored secret that stays secret and was not replaced
// goes as {isSecret: true}, so the server keeps its value and the page never holds it.
export function groupBody(rows) {
  const out = {};
  for (const r of rows) {
    const name = r.name.trim();
    if (!name) continue;
    out[name] = r.stored && r.isSecret && !r.replace ? { isSecret: true } : { value: r.value, isSecret: r.isSecret };
  }
  return out;
}

// rolesForm and rolesBody map the API's role list to the user form ({global: [role], projects:
// [{project, roles: [role]}]}, one row per project) and back; a row without a project or a role is not
// sent.
export function rolesForm(roles) {
  const form = { global: [], projects: [] };
  for (const { role, project } of roles) {
    const row = form.projects.find((p) => p.project === project);
    if (project == null) form.global.push(role);
    else if (row) row.roles.push(role);
    else form.projects.push({ project, roles: [role] });
  }
  return form;
}

export function rolesBody(form) {
  const rows = form.projects.filter((p) => p.project).flatMap(({ project, roles }) => roles.map((role) => ({ role, project })));
  return [...form.global.map((role) => ({ role, project: null })), ...rows];
}

// rolesFor is the roles that can be given in place ("global" or "project"), and those in held whatever
// their place, so a field never hides a role it already holds.
export const rolesFor = (roles, place, held = []) => roles.filter((r) => ['both', place].includes(r.assignable) || held.includes(r.id));

// moveMapping is a group mapping moved to project ('' is global). A role that cannot be given there is
// cleared, so the form asks for another one.
export function moveMapping(mapping, project, roles) {
  const fits = rolesFor(roles, project ? 'project' : 'global').some((r) => r.id === mapping.role);
  return { ...mapping, project, role: fits ? mapping.role : '' };
}

// changes is the part of after that differs from before, so a save does not write back what someone
// else changed since the form opened. Role lists compare without their order.
export function changes(before, after) {
  const text = (v) => JSON.stringify(Array.isArray(v) ? v.map((r) => `${r.project ?? ''} ${r.role}`).sort() : v);
  return Object.fromEntries(Object.entries(after).filter(([k, v]) => text(v) !== text(before[k])));
}

// A token under this far from its expiry is flagged as expiring soon.
const SOON = 14 * 86400000;

// tokenState is a registration token's state as the browser labels it: the lamp, the word, whether
// it can be renewed, and whether its expiry is near. A revoked token stays revoked whatever else
// holds; the server stays the judge of what it accepts. A used-up token renews in date only
// (TD-116). soon is a flag beside the label, not a label of its own, because the state filter
// compares labels and a near-expiry token is still Active.
export function tokenState(t, now) {
  if (t.revokedAt) return { lamp: 'canceled', label: 'Revoked', renewable: false, soon: false };
  const expires = Date.parse(t.expiresAt);
  if (expires <= now) return { lamp: 'disabled', label: 'Expired', renewable: true, soon: false };
  const soon = expires - now < SOON;
  if (t.maxUses != null && t.uses >= t.maxUses) return { lamp: 'disabled', label: 'Used up', renewable: true, soon };
  return { lamp: 'idle', label: 'Active', renewable: true, soon };
}

// renewExpiry is the expiry a renewal for days sets: now plus days, as an ISO time (never the old
// expiry plus days, which is the server's rule too).
export const renewExpiry = (days, now) => new Date(now + days * 86400000).toISOString();

// poolChoices is the Add pool picker's options: the organization's pools that are not yet a resource
// of the environment (ADR 0067), since the server refuses a pool twice. Ids are compared as strings
// so a number and its text still match.
export function poolChoices(pools, resources) {
  const taken = new Set(resources.filter((r) => r.kind === 'pool').map((r) => String(r.poolId)));
  return pools.filter((p) => !taken.has(String(p.id))).map((p) => ({ value: p.id, label: p.name }));
}

// poolAgents is a pool resource's row status: "3 agents, 2 online", or "No agents".
export function poolAgents({ agents, onlineAgents }) {
  if (!agents) return 'No agents';
  return `${agents} ${agents === 1 ? 'agent' : 'agents'}, ${onlineAgents ?? 0} online`;
}

// The sign-in policy's settings (Organization preferences > Security, ADR 0057), split into three
// groups each saved on its own: passwords, sessions and sign-ins, and API tokens. A field is a number
// (min/max from store.AuthRanges, which the route and the table's CHECK constraints refuse outside) or
// a bool (a toggle). min/max repeat the server's floors so the form only saves a round trip.
export const PASSWORD_FIELDS = [
  { key: 'passwordMinLength', label: 'Shortest password allowed', unit: 'characters', min: 12, max: 128 },
  { key: 'passwordMaxLength', label: 'Longest password allowed', unit: 'characters', min: 16, max: 256 },
  { key: 'passwordMinUnique', label: 'Fewest distinct characters', unit: 'characters, 1 turns the check off', min: 1, max: 64 },
  { key: 'oneTimePasswordHours', label: 'A one-time password works for', unit: 'hours, then an administrator resets it again', min: 1, max: 720 },
  { key: 'passwordRequireUpper', label: 'Require an uppercase letter', bool: true },
  { key: 'passwordRequireLower', label: 'Require a lowercase letter', bool: true },
  { key: 'passwordRequireDigit', label: 'Require a digit', bool: true },
  { key: 'passwordRequireSymbol', label: 'Require a symbol', bool: true },
];
const SESSION_FIELDS = [
  { key: 'sessionIdleMinutes', label: 'Sign out after no use for', unit: 'minutes', min: 5, max: 10080 },
  { key: 'sessionAbsoluteHours', label: 'Sign out after sign-in, however active', unit: 'hours', min: 1, max: 720 },
  { key: 'lockoutThreshold', label: 'Lock an account after failed sign-ins', unit: 'attempts, 0 turns lockout off', min: 0, max: 100 },
  { key: 'lockoutMinutes', label: 'Keep a locked account locked for', unit: 'minutes', min: 1, max: 10080 },
  { key: 'loginLimitAddress', label: 'Sign-in attempts a minute from one address', unit: 'attempts', min: 1, max: 100 },
  { key: 'loginLimitUserAddress', label: 'Sign-in attempts a minute for one user from one address', unit: 'attempts', min: 1, max: 100 },
  { key: 'loginLimitUser', label: 'Sign-in attempts a minute for one user from anywhere', unit: 'attempts', min: 1, max: 1000 },
];
export const API_FIELDS = [
  { key: 'tokenDefaultDays', label: 'A new token expires after', unit: 'days, unless another lifetime is asked for', min: 1, max: 365 },
  { key: 'tokenMaxDays', label: 'Longest token lifetime', unit: 'days', min: 1, max: 365 },
];

export const POLICY_GROUPS = [
  { id: 'password', title: 'Password policy', intro: 'Rules every password must meet, checked when a password is chosen or changed.', fields: PASSWORD_FIELDS },
  { id: 'session', title: 'Session policy', intro: 'How sign-ins, lockout and sessions behave. These apply to every account from the next request.', fields: SESSION_FIELDS },
  { id: 'api', title: 'API policy', intro: 'The lifetime of API tokens.', fields: API_FIELDS },
];

// POLICY_FIELDS is the flat list of every field, kept for callers that read all of them.
const POLICY_FIELDS = [...PASSWORD_FIELDS, ...SESSION_FIELDS, ...API_FIELDS];

// policyForm is the form state for a group's fields (a bool stays a bool, a number becomes its text).
export const policyForm = (settings, fields = POLICY_FIELDS) =>
  Object.fromEntries(fields.map((f) => [f.key, f.bool ? Boolean(settings?.[f.key]) : String(settings?.[f.key] ?? '')]));

// policyBody reads a group's form: {body} of its values, or {error} naming the first number outside its
// range. A cross-field check runs only when both of its fields are in this group.
export function policyBody(form, fields = POLICY_FIELDS) {
  const body = {};
  for (const f of fields) {
    if (f.bool) {
      body[f.key] = Boolean(form[f.key]);
      continue;
    }
    const n = Number(String(form[f.key] ?? '').trim());
    if (!Number.isInteger(n) || n < f.min || n > f.max) return { error: `${f.label} must be a whole number from ${f.min} to ${f.max}.` };
    body[f.key] = n;
  }
  if (body.tokenDefaultDays != null && body.tokenMaxDays != null && body.tokenDefaultDays > body.tokenMaxDays)
    return { error: 'A new token’s lifetime must not be longer than the longest token lifetime.' };
  if (body.passwordMinLength != null && body.passwordMaxLength != null && body.passwordMinLength > body.passwordMaxLength)
    return { error: 'The shortest password allowed must not be longer than the longest.' };
  return { body };
}

export const GIT_KINDS = ['github', 'gitlab', 'ms-git-repos', 'generic-git'];

// AUTH lists the auth shapes each kind takes (docs/api/rest.md /api/connections), the first the default.
export const AUTH = {
  github: ['token'],
  gitlab: ['token'],
  'ms-git-repos': ['token'],
  'generic-git': ['token', 'basic', 'none'],
  registry: ['basic'],
  'package-feed': ['token', 'basic'],
  kubernetes: ['kubeconfig', 'token'],
  ssh: ['sshkey', 'basic'],
  winrm: ['basic'],
  cloud: ['cloud'],
  generic: ['token', 'basic', 'headers'],
};

// The kind pickers print what GET /api/connection-kinds serves, so no kind label and no host name
// is written here (ADR 0026). kindOf finds one kind's entry; while the list is still loading, and
// for a kind the server no longer lists, the stored kind stands in for its label.
export const kindOf = (kinds, kind) => kinds.find((k) => k.kind === kind) ?? { kind, label: kind, description: '', details: '' };

// kindGroups is the two groups a picker shows, so the git hosts read as one choice and not as four
// products. It splits on the git flag the API returns, so a kind added to the server appears
// without a change here, and an unknown kind lands in Other services rather than vanishing.
export const kindGroups = (kinds) => [
  ['Git repositories', kinds.filter((k) => k.git)],
  ['Other services', kinds.filter((k) => !k.git)],
];

// filterKinds keeps the kinds the search text appears in: the stored kind, its label or its notes.
export function filterKinds(kinds, text) {
  const q = text.trim().toLowerCase();
  return q ? kinds.filter((k) => `${k.kind} ${k.label} ${k.description} ${k.details}`.toLowerCase().includes(q)) : kinds;
}

// The cloud providers. Plain-text labels, no logos (design D9). Each lists the credential fields
// its form shows; ambient (the agent's instance identity) replaces all of them.
export const CLOUD_PROVIDERS = ['aws', 'azure', 'oci'];
export const PROVIDER_LABELS = { aws: 'AWS', azure: 'Azure', oci: 'OCI' };
export const PROVIDER_FIELDS = {
  aws: ['accessKeyId', 'secretAccessKey', 'sessionToken', 'roleArn', 'externalId'],
  azure: ['tenantId', 'clientId', 'clientSecret', 'subscriptionId'],
  oci: ['userOcid', 'tenancyOcid', 'fingerprint', 'privateKey'],
};

const trimmed = (o) => Object.fromEntries(Object.entries(o).filter(([, v]) => v !== '' && v != null));

// cloudCreds builds a cloud connection's auth from the form: ambient, or the chosen provider's
// fields with the empty ones dropped.
const cloudCreds = (f) => {
  if (f.ambient) return { ambient: true };
  return trimmed(Object.fromEntries((PROVIDER_FIELDS[f.provider] ?? []).map((k) => [k, f[k]])));
};

// A kubernetes token may carry the API server's CA certificate, or insecure instead.
const clusterToken = (f) => ({ token: f.token.trim(), ...(f.caCert ? { caCert: f.caCert } : f.insecure ? { insecure: true } : {}) });

// An ssh connection takes a private key, with its optional passphrase, or a password, and either
// may pin the host key with known_hosts lines.
const sshAuth = (f, a) => ({ username: f.username, ...a, ...(f.knownHosts ? { knownHosts: f.knownHosts } : {}) });

// A winrm connection sends its Windows authentication and transport, and a thumbprint, which pins
// an HTTPS certificate, only over HTTPS.
const winrmAuth = (f) => {
  const https = f.useHttps !== false;
  const thumbprint = https ? (f.thumbprint ?? '').trim() : '';
  return { username: f.username, password: f.password, authentication: f.winrmAuth || 'Negotiate', useHttps: https, ...(thumbprint ? { thumbprint } : {}) };
};

// A generic connection adds its request headers to any of its auth shapes, or sends them alone.
const auth = (f) => (f.kind === 'generic' && f.headers?.trim() ? { ...creds(f), headers: f.headers } : creds(f));

const creds = (f) => {
  if (f.kind === 'cloud') return { cloud: cloudCreds(f) };
  if (f.method === 'kubeconfig') return { kubeconfig: f.kubeconfig };
  if (f.method === 'token') return f.kind === 'kubernetes' ? clusterToken(f) : { token: f.token.trim() };
  if (f.method === 'sshkey') return sshAuth(f, { privateKey: f.privateKey, ...(f.passphrase ? { passphrase: f.passphrase } : {}) });
  if (f.method === 'basic' && f.kind === 'ssh') return sshAuth(f, { password: f.password });
  if (f.kind === 'winrm') return winrmAuth(f);
  return f.method === 'basic' ? { username: f.username, password: f.password } : {};
};

// connectionBody is the POST body for a new connection (conn null) or the PATCH body of what the
// form changed. Secrets go only on create or when the person chose Replace.
export function connectionBody(conn, f, project) {
  const git = GIT_KINDS.includes(f.kind);
  const cloud = f.kind === 'cloud';
  const report = f.kind !== 'generic-git' && f.reportStatus;
  const secretUsed = f.triggerMode !== 'poll';
  if (!conn) {
    const body = { project, kind: f.kind, name: f.name, auth: auth(f) };
    if (cloud) {
      body.provider = f.provider;
      const region = (f.defaultRegion ?? '').trim();
      if (region) body.defaultRegion = region;
      return body;
    }
    body.url = f.url;
    if (!git) return body;
    Object.assign(body, { triggerMode: f.triggerMode, pollIntervalSeconds: Number(f.pollIntervalSeconds), reportStatus: report });
    if (secretUsed && f.webhookSecret) body.webhookSecret = f.webhookSecret;
    return body;
  }
  const body = {};
  if (f.name !== conn.name) body.name = f.name;
  if (!cloud && f.url !== conn.url) body.url = f.url;
  if (f.replaceAuth) body.auth = auth(f);
  if (cloud) {
    const region = (f.defaultRegion ?? '').trim();
    if (region !== (conn.defaultRegion ?? '')) body.defaultRegion = region; // provider is immutable; never sent
    return body;
  }
  if (!git) return body;
  if (f.triggerMode !== conn.triggerMode) body.triggerMode = f.triggerMode;
  if (Number(f.pollIntervalSeconds) !== conn.pollIntervalSeconds) body.pollIntervalSeconds = Number(f.pollIntervalSeconds);
  if (report !== Boolean(conn.reportStatus)) body.reportStatus = report;
  if (f.replaceSecret) body.webhookSecret = f.webhookSecret;
  return body;
}
