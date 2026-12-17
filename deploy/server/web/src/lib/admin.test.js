// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  auditRows, bytes, capabilitiesText, changes, connectionBody, filterKinds, groupBody, groupRows, kindGroups, kindOf, moveMapping, parseCapabilities, policyBody, policyForm, poolAgents, poolChoices, POLICY_GROUPS, PASSWORD_FIELDS, API_FIELDS, rolesBody, rolesFor, rolesForm, splitList, renewExpiry, tokenState,
} from './admin.js';

test('auditRows joins the loaded pages once each and keeps only the area', () => {
  const a = { id: 3, action: 'approval.approve' };
  const b = { id: 2, action: 'user.create' };
  const c = { id: 1, action: 'approval.reject' };
  assert.deepEqual(auditRows([[a, b], [b, c]], 'approval.'), [a, c]);
  assert.deepEqual(auditRows([[a, b], [c]], null), [a, b, c]);
});

test('splitList reads commas and lines, trimmed, without blanks', () => {
  assert.deepEqual(splitList(' iis, web\n\neu ,'), ['iis', 'web', 'eu']);
  assert.deepEqual(splitList(''), []);
});

test('capabilities round-trip as name=value lines, and a line without = is an error', () => {
  assert.deepEqual(parseCapabilities('iis=10\n\n psql = 16 \nurl=a=b'), { map: { iis: '10', psql: '16', url: 'a=b' }, error: null });
  assert.equal(parseCapabilities('iis').error, 'Write each capability as name=value on its own line: "iis" has no "=".');
  assert.equal(parseCapabilities('=10').error, 'Write each capability as name=value on its own line: "=10" has no name.');
  assert.equal(capabilitiesText({ iis: '10', psql: '16' }), 'iis=10\npsql=16');
  assert.equal(capabilitiesText(null), '');
});

test('a stored secret not replaced is sent without a value so the server keeps it', () => {
  const rows = groupRows({ TOKEN: { isSecret: true }, HOST: { value: 'registry.internal', isSecret: false } });
  assert.deepEqual(rows, [
    { name: 'TOKEN', value: '', isSecret: true, stored: true, replace: false },
    { name: 'HOST', value: 'registry.internal', isSecret: false, stored: false, replace: false },
  ]);
  const edited = [
    rows[0],
    { ...rows[1], isSecret: true },
    { name: ' NEW ', value: 'x', isSecret: false, stored: false, replace: false },
    { name: '  ', value: 'dropped', isSecret: false, stored: false, replace: false },
  ];
  assert.deepEqual(groupBody(edited), {
    TOKEN: { isSecret: true },
    HOST: { value: 'registry.internal', isSecret: true },
    NEW: { value: 'x', isSecret: false },
  });
  assert.deepEqual(groupBody([{ ...rows[0], replace: true, value: 'new' }]), { TOKEN: { value: 'new', isSecret: true } });
  assert.deepEqual(groupBody([{ ...rows[0], isSecret: false, value: 'plain' }]), { TOKEN: { value: 'plain', isSecret: false } });
});

test('roles map between the API list and the editor form', () => {
  const api = [{ role: 'admin', project: null }, { role: 'own', project: null }, { role: 'developer', project: 'platform' }, { role: 'viewer', project: 'platform' },
    { role: 'viewer', project: 'web' }];
  const form = rolesForm(api);
  assert.deepEqual(form, { global: ['admin', 'own'], projects: [{ project: 'platform', roles: ['developer', 'viewer'] }, { project: 'web', roles: ['viewer'] }] });
  // A project row still missing its project or its roles is not sent.
  const rows = [{ project: 'platform', roles: ['developer'] }, { project: 'web', roles: [] }, { project: '', roles: ['viewer'] }];
  assert.deepEqual(rolesBody({ global: [], projects: rows }), [{ role: 'developer', project: 'platform' }]);
  assert.deepEqual(rolesBody(form), api);
  // a save sends only what the person changed; the order of roles is no change
  const user = { displayName: 'D. Tan', email: 'd@example.internal', roles: api };
  assert.deepEqual(changes(user, { displayName: 'Dev Tan', email: user.email, roles: [...api].reverse() }), { displayName: 'Dev Tan' });
  assert.deepEqual(changes(user, { ...user, roles: api.slice(1) }), { roles: api.slice(1) });
});

test('a place offers the roles that can be given there, and the ones already held', () => {
  const roles = [{ id: 'ops', assignable: 'global' }, { id: 'dev', assignable: 'project' }, { id: 'viewer', assignable: 'both' }];
  const ids = (place, held) => rolesFor(roles, place, held).map((r) => r.id);
  assert.deepEqual(ids('global'), ['ops', 'viewer']);
  assert.deepEqual(ids('project'), ['dev', 'viewer']);
  assert.deepEqual(ids('global', ['dev']), ['ops', 'dev', 'viewer']);
  // A group mapping moved to a place keeps a role that fits there and loses one that does not.
  const map = { group: 'g', role: 'dev', project: 'web' };
  assert.deepEqual(moveMapping(map, 'shop', roles), { ...map, project: 'shop' });
  assert.deepEqual(moveMapping(map, '', roles), { group: 'g', role: '', project: '' });
  assert.deepEqual(moveMapping({ ...map, role: 'viewer' }, '', roles), { group: 'g', role: 'viewer', project: '' });
  assert.equal(moveMapping({ group: 'g', role: 'ops', project: '' }, 'web', roles).role, '');
});

test('bytes reads file sizes in the largest whole unit', () => {
  assert.equal(bytes(512), '512 bytes');
  assert.equal(bytes(1536), '1.5 KB');
  assert.equal(bytes(1048576), '1.0 MB');
});

const blank = { name: 'gh', url: 'https://github.com', method: 'token', token: 't', username: '', password: '', replaceAuth: false,
  webhookSecret: 's', replaceSecret: false, triggerMode: 'webhook', pollIntervalSeconds: '60', reportStatus: true };

test('a new git connection sends its auth, secret and git fields', () => {
  assert.deepEqual(connectionBody(null, { ...blank, kind: 'github' }, 'platform'), {
    project: 'platform', kind: 'github', name: 'gh', url: 'https://github.com', auth: { token: 't' },
    triggerMode: 'webhook', pollIntervalSeconds: 60, reportStatus: true, webhookSecret: 's',
  });
  // generic-git never reports status; poll mode sends no webhook secret
  assert.deepEqual(connectionBody(null, { ...blank, kind: 'generic-git', method: 'none', triggerMode: 'poll' }, 'platform'), {
    project: 'platform', kind: 'generic-git', name: 'gh', url: 'https://github.com', auth: {},
    triggerMode: 'poll', pollIntervalSeconds: 60, reportStatus: false,
  });
  assert.deepEqual(connectionBody(null, { ...blank, kind: 'registry', method: 'basic', username: 'u', password: 'p' }, 'platform'), {
    project: 'platform', kind: 'registry', name: 'gh', url: 'https://github.com', auth: { username: 'u', password: 'p' },
  });
});

test('an edit sends only what changed, and a secret only when replaced', () => {
  const conn = { kind: 'github', name: 'gh', url: 'https://github.com', triggerMode: 'webhook', pollIntervalSeconds: 60, reportStatus: true };
  assert.deepEqual(connectionBody(conn, { ...blank, kind: 'github' }), {});
  assert.deepEqual(connectionBody(conn, { ...blank, kind: 'github', name: 'gh2', triggerMode: 'both', replaceAuth: true, token: 'n', replaceSecret: true, webhookSecret: '' }), {
    name: 'gh2', auth: { token: 'n' }, triggerMode: 'both', webhookSecret: '',
  });
});

test('a token is Revoked, Expired, Used up or Active, and a revoked one cannot be renewed', () => {
  const now = Date.parse('2026-10-24T12:00:00Z');
  const t = { expiresAt: '2026-12-01T00:00:00Z', uses: 1, maxUses: null, revokedAt: null };
  assert.deepEqual(tokenState(t, now), { lamp: 'idle', label: 'Active', renewable: true, soon: false });
  assert.deepEqual(tokenState({ ...t, expiresAt: '2026-10-23T00:00:00Z' }, now), { lamp: 'disabled', label: 'Expired', renewable: true, soon: false });
  assert.deepEqual(tokenState({ ...t, uses: 3, maxUses: 3 }, now), { lamp: 'disabled', label: 'Used up', renewable: true, soon: false });
  assert.deepEqual(tokenState({ ...t, revokedAt: '2026-10-20T00:00:00Z', expiresAt: '2026-10-01T00:00:00Z' }, now), { lamp: 'canceled', label: 'Revoked', renewable: false, soon: false });
});

test('a token inside 14 days of its expiry is flagged as expiring soon, and that is not a label', () => {
  const now = Date.parse('2026-10-24T12:00:00Z');
  const t = { uses: 1, maxUses: null, revokedAt: null };
  // 13 days away is soon; 15 days away is not; the boundary at exactly 14 days is not.
  assert.deepEqual(tokenState({ ...t, expiresAt: '2026-11-06T12:00:00Z' }, now), { lamp: 'idle', label: 'Active', renewable: true, soon: true });
  assert.deepEqual(tokenState({ ...t, expiresAt: '2026-11-08T12:00:00Z' }, now), { lamp: 'idle', label: 'Active', renewable: true, soon: false });
  assert.deepEqual(tokenState({ ...t, expiresAt: '2026-11-07T12:00:00Z' }, now), { lamp: 'idle', label: 'Active', renewable: true, soon: false });
  // A used-up token keeps its own label and still carries the flag.
  assert.equal(tokenState({ ...t, uses: 3, maxUses: 3, expiresAt: '2026-11-06T12:00:00Z' }, now).soon, true);
});

test('a renewal sets the expiry to now plus the days', () => {
  assert.equal(renewExpiry(30, Date.parse('2026-10-24T12:00:00Z')), '2026-11-23T12:00:00.000Z');
});

test('each policy group form refuses a number outside its range before the server has to', () => {
  const settings = {
    passwordMinLength: 12, passwordMaxLength: 256, passwordMinUnique: 1, oneTimePasswordHours: 72,
    passwordRequireUpper: true, passwordRequireLower: false, passwordRequireDigit: true, passwordRequireSymbol: false,
    sessionIdleMinutes: 720, sessionAbsoluteHours: 168, lockoutThreshold: 0, lockoutMinutes: 15,
    loginLimitAddress: 5, loginLimitUserAddress: 5, loginLimitUser: 50,
    tokenDefaultDays: 90, tokenMaxDays: 365,
  };
  for (const g of POLICY_GROUPS) {
    const form = policyForm(settings, g.fields);
    assert.equal(Object.keys(form).length, g.fields.length, `${g.id}: one entry per field`);
    const { body, error } = policyBody(form, g.fields);
    assert.equal(error, undefined, `${g.id}: ${error}`);
    for (const f of g.fields) assert.equal(body[f.key], settings[f.key], `${g.id}.${f.key}`);
    for (const f of g.fields.filter((x) => !x.bool)) {
      for (const bad of [f.min - 1, f.max + 1, 'abc', '12.5']) {
        const got = policyBody({ ...form, [f.key]: String(bad) }, g.fields);
        assert.equal(got.body, undefined, `${f.key} = ${bad} was accepted`);
        assert.match(got.error, new RegExp(`${f.min} to ${f.max}`));
      }
      for (const ok of [f.min, f.max]) {
        const one = { ...form, [f.key]: String(ok) };
        if (f.key === 'tokenMaxDays') one.tokenDefaultDays = String(Math.min(ok, Number(form.tokenDefaultDays)));
        if (f.key === 'passwordMaxLength') one.passwordMinLength = String(Math.min(ok, Number(form.passwordMinLength)));
        assert.equal(policyBody(one, g.fields).error, undefined, `${f.key} = ${ok} was refused`);
      }
    }
  }
  // A bool field round-trips as a bool, not its text.
  assert.equal(policyForm(settings, PASSWORD_FIELDS).passwordRequireUpper, true);
  assert.equal(policyBody(policyForm(settings, PASSWORD_FIELDS), PASSWORD_FIELDS).body.passwordRequireLower, false);
  // Cross-field checks.
  assert.match(policyBody({ ...policyForm(settings, API_FIELDS), tokenDefaultDays: '90', tokenMaxDays: '30' }, API_FIELDS).error, /not be longer/);
  assert.match(policyBody({ ...policyForm(settings, PASSWORD_FIELDS), passwordMinLength: '128', passwordMaxLength: '100' }, PASSWORD_FIELDS).error, /not be longer/);
});

// The kinds come from GET /api/connection-kinds; this is what the pickers and the kinds page make
// of that list.
const KINDS = [
  { kind: 'github', label: 'GitHub', description: 'one line', details: 'the longer note', git: true },
  { kind: 'ms-git-repos', label: 'A host product', description: 'organization repositories', details: 'project/repo paths', git: true },
  { kind: 'registry', label: 'Container registry', description: 'images', details: 'log in before a push', git: false },
];

test('a kind the list has not reached yet stands in for its own label', () => {
  assert.equal(kindOf(KINDS, 'ms-git-repos').label, 'A host product');
  assert.equal(kindOf(KINDS, 'ms-git-repos').details, 'project/repo paths');
  assert.equal(kindOf([], 'ms-git-repos').label, 'ms-git-repos');
  assert.equal(kindOf([], 'ms-git-repos').details, '');
});

test('the picker groups split on the git flag, so a new kind needs no change here', () => {
  assert.deepEqual(kindGroups(KINDS).map(([name, ks]) => [name, ks.map((k) => k.kind)]), [
    ['Git repositories', ['github', 'ms-git-repos']],
    ['Other services', ['registry']],
  ]);
  // A kind nobody here has heard of is still offered, under Other services.
  const next = [...KINDS, { kind: 'queue', label: 'Message queue', git: false }];
  assert.deepEqual(kindGroups(next)[1][1].map((k) => k.kind), ['registry', 'queue']);
  assert.deepEqual(kindGroups([]), [['Git repositories', []], ['Other services', []]]);
});

test('the kinds search reads the label and both notes, and empty text keeps every kind', () => {
  assert.deepEqual(filterKinds(KINDS, 'host product').map((k) => k.kind), ['ms-git-repos']);
  assert.deepEqual(filterKinds(KINDS, 'LONGER NOTE').map((k) => k.kind), ['github']);
  assert.deepEqual(filterKinds(KINDS, 'images').map((k) => k.kind), ['registry']);
  assert.equal(filterKinds(KINDS, '   ').length, 3);
  assert.deepEqual(filterKinds(KINDS, 'nothing'), []);
});

test('poolChoices offers only the pools not yet a resource of the environment', () => {
  const pools = [{ id: 1, name: 'linux' }, { id: 2, name: 'windows' }, { id: 3, name: 'mac' }];
  const resources = [
    { id: 10, kind: 'agent', name: 'web-01' },
    { id: 11, kind: 'pool', poolId: 2, name: 'windows' },
    { id: 12, kind: 'pool', poolId: '3', name: 'mac' },
  ];
  assert.deepEqual(poolChoices(pools, resources), [{ value: 1, label: 'linux' }]);
  assert.deepEqual(poolChoices(pools, []).map((o) => o.label), ['linux', 'windows', 'mac']);
});

test('poolAgents counts a pool row\'s agents and the online ones', () => {
  assert.equal(poolAgents({ agents: 3, onlineAgents: 2 }), '3 agents, 2 online');
  assert.equal(poolAgents({ agents: 1, onlineAgents: 0 }), '1 agent, 0 online');
  assert.equal(poolAgents({ agents: 0, onlineAgents: 0 }), 'No agents');
  assert.equal(poolAgents({}), 'No agents');
});
