// SPDX-License-Identifier: GPL-3.0-or-later
// homenet-web apiClient unit test (node --test, no npm dependencies).
// Loads the shipped homenet-web/www/api.js in a vm context with a fake
// fetch that plays rpcd's /ubus JSON-RPC, and pins: memory-only session,
// login/destroy, -32002 -> re-login hook -> exactly one retry, ACL refusal
// without re-login, business error mapping, the view <-> wire adapter and
// the test-only mock transport staying out of the shipped file.
'use strict';

const test = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const P = require('./paths.js');
const API = path.join(P.WWW, 'api.js');
const SRC = fs.readFileSync(API, 'utf8');

function load(globals = {}) {
  const ctx = { console, setTimeout, clearTimeout, JSON, Promise, Date, Math, ...globals };
  ctx.globalThis = ctx;
  ctx.window = ctx;
  require('./lang-keys.js').installLabels(ctx);
  vm.createContext(ctx);
  vm.runInContext(SRC, ctx, { filename: 'api.js' });
  return ctx.HomeNetApi;
}

function fakeUbus(handler) {
  const calls = [];
  const fetch = async (url, init) => {
    const body = JSON.parse(init.body);
    calls.push({ url, init, body });
    const [sid, obj, method, params] = body.params;
    const out = handler(sid, obj, method, params, calls.length);
    return { json: async () => Object.assign({ jsonrpc: '2.0', id: body.id }, out) };
  };
  return { fetch, calls };
}

const OK = (data) => ({ result: [0, data] });
/* a homenet reply: contract 3 adds the envelope derived from the body */
const H = (data) => {
  const e = { v: 1, ok: data.ok !== false, code: data.ok === false ? data.code : 'ok' };
  if (data.ok === false && data.detail_code) e.detail_code = data.detail_code;
  return OK(Object.assign({ok:true}, data, { envelope: e }));
};
const DENIED = { error: { code: -32002, message: 'Access denied' } };

test('shipped api.js has no mock transport and no storage', () => {
  assert.ok(!/createMockTransport|mock=1|localStorage|sessionStorage|document\.cookie/.test(SRC));
  const Api = load();
  assert.strictEqual(typeof Api.createRpcTransport, 'function');
  assert.strictEqual(Api.createMockTransport, undefined);
});

test('login keeps the session in memory and logout destroys it', async () => {
  const Api = load();
  const u = fakeUbus((sid, obj, m, p) => {
    if (obj === 'session' && m === 'login') return p.password === 'pw' ? OK({ ubus_rpc_session: 'S1', expires: 300 }) : { result: [6] };
    if (obj === 'session' && m === 'destroy') return OK({});
    if (obj === 'homenet' && m === 'status') return sid === 'S1' ? H({ ok: true, contract: 3, contract_max: 3, capabilities: { acme: true } }) : DENIED;
    return { result: [3] };
  });
  const t = Api.createRpcTransport({ fetch: u.fetch });
  const api = Api.createApiClient(t, {});
  await assert.rejects(api.login('root', 'bad'), (e) => e.code === 'E_AUTH');
  assert.strictEqual(api.isAuthed(), false);
  await api.login('root', 'pw');
  assert.strictEqual(api.isAuthed(), true);
  const st = await api.getStatus();
  assert.strictEqual(st.contract_max, 3);
  assert.deepStrictEqual(Object.keys(t).sort(), ['embedded', 'invoke', 'isAuthed', 'kind', 'login', 'logout']);
  assert.strictEqual(t.embedded, false);
  const login = u.calls.find((c) => c.body.params[2] === 'login');
  assert.strictEqual(login.body.params[0], '00000000000000000000000000000000');
  assert.strictEqual(login.init.credentials, 'same-origin');
  assert.strictEqual(login.url, '/ubus');
  await api.logout();
  assert.strictEqual(api.isAuthed(), false);
  assert.ok(u.calls.some((c) => c.body.params[1] === 'session' && c.body.params[2] === 'destroy' && c.body.params[0] === 'S1'));
});

test('-32002 with a dead session asks for re-login and retries exactly once', async () => {
  const Api = load();
  let valid = 'S1';
  let statusCalls = 0;
  const u = fakeUbus((sid, obj, m) => {
    if (obj === 'session' && m === 'login') { valid = valid === 'S1' && statusCalls ? 'S2' : valid; return OK({ ubus_rpc_session: valid }); }
    if (obj === 'session' && m === 'access') return sid === valid ? OK({ access: false }) : DENIED;
    if (m === 'status') { statusCalls++; return sid === valid ? H({ ok: true, contract: 3 }) : DENIED; }
    return { result: [3] };
  });
  const t = Api.createRpcTransport({ fetch: u.fetch });
  let prompts = 0;
  const api = Api.createApiClient(t, { onAuthRequired: async () => { prompts++; await t.login('root', 'pw'); } });
  await t.login('root', 'pw');
  valid = 'EXPIRED';
  statusCalls = 1;
  const st = await api.getStatus();
  assert.strictEqual(st.contract, 3);
  assert.strictEqual(prompts, 1);
  assert.strictEqual(statusCalls, 3); // first (denied) + retry, counter started at 1
});

test('silent query on a dead session rejects with E_AUTH without prompting or clearing isAuthed', async () => {
  const Api = load();
  let valid = 'S1';
  const u = fakeUbus((sid, obj, m) => {
    if (obj === 'session' && m === 'login') return OK({ ubus_rpc_session: valid });
    if (obj === 'session' && m === 'access') return sid === valid ? OK({ access: true }) : DENIED;
    if (m === 'sub_status') return sid === valid ? H({ ok: true, available: true, subs: [] }) : DENIED;
    return { result: [3] };
  });
  const t = Api.createRpcTransport({ fetch: u.fetch });
  let prompts = 0;
  const api = Api.createApiClient(t, { onAuthRequired: async () => { prompts++; valid = 'S2'; await t.login('root', 'pw'); } });
  await api.login('root', 'pw');
  valid = 'EXPIRED';
  await assert.rejects(api.query('sub_status', null, { silent: true }), (e) => e.code === 'E_AUTH');
  assert.strictEqual(prompts, 0, 'silent background poll must never open the login dialog');
  assert.strictEqual(api.isAuthed(), true, 'keeps session state intact so draft rendering stays visible');
  const r = await api.query('sub_status');
  assert.strictEqual(r.available, true);
  assert.strictEqual(prompts, 1, 'an explicit call still prompts once and retries');
});

test('a stale in-flight call from an old session rejects with E_AUTH without wiping a newer session', async () => {
  const Api = load();
  let releaseOld;
  const oldGate = new Promise((r) => { releaseOld = r; });
  const live = new Set(['S1']);
  let nextLogin = 'S2';
  const calls = [];
  const fetch = async (_url, init) => {
    const body = JSON.parse(init.body);
    const [sid, obj, m] = body.params;
    calls.push([sid, obj, m]);
    if (obj === 'homenet' && m === 'sub_status' && sid === 'S1') await oldGate;
    let out = { result: [3] };
    if (obj === 'session' && m === 'login') { live.add(nextLogin); out = OK({ ubus_rpc_session: nextLogin }); }
    else if (obj === 'session' && m === 'destroy') { live.delete(sid); out = OK({}); }
    else if (obj === 'session' && m === 'access') out = live.has(sid) ? OK({ access: true }) : DENIED;
    else if (obj === 'homenet' && m === 'sub_status') out = live.has(sid) ? H({ ok: true, available: true, subs: [] }) : DENIED;
    return { json: async () => Object.assign({ jsonrpc: '2.0', id: body.id }, out) };
  };
  const t = Api.createRpcTransport({ fetch });
  nextLogin = 'S1';
  await t.login('root', 'pw');
  const stale = t.invoke('sub_status', {});
  await t.logout();
  nextLogin = 'S2';
  await t.login('root', 'pw');
  releaseOld();
  await assert.rejects(stale, (e) => e.code === 'E_AUTH');
  assert.strictEqual(t.isAuthed(), true, 'new session S2 must not be cleared by stale S1 failure');
  const fresh = await t.invoke('sub_status', {});
  assert.strictEqual(fresh.available, true);
});

test('-32002 with a live session is an ACL refusal: no re-login', async () => {
  const Api = load();
  const u = fakeUbus((sid, obj, m) => {
    if (obj === 'session' && m === 'login') return OK({ ubus_rpc_session: 'S1' });
    if (obj === 'session' && m === 'access') return OK({ access: false });
    return DENIED;
  });
  const t = Api.createRpcTransport({ fetch: u.fetch });
  let prompts = 0;
  const api = Api.createApiClient(t, { onAuthRequired: () => { prompts++; } });
  await api.login('root', 'pw');
  await assert.rejects(api.startTask('task_start_sync', {}), (e) => e.code === 'E_DENIED');
  assert.strictEqual(prompts, 0);
  assert.strictEqual(api.isAuthed(), true);
});

test('business errors map to ApiError codes', async () => {
  const Api = load();
  const u = fakeUbus((sid, obj, m) => {
    if (obj === 'session') return OK({ ubus_rpc_session: 'S1' });
    if (m === 'task_start_probe') return H({ ok: false, code: 'E_RATE_LIMIT', retry_after_s: 41.2 });
    if (m === 'intent_set') return H({ ok: false, code: 'E_VALIDATION', errors: [{ path: 'general.health_interval_s', code: 'range' }] });
    return { result: [3] };
  });
  const api = Api.createApiClient(Api.createRpcTransport({ fetch: u.fetch }), {});
  await api.login('root', 'pw');
  await assert.rejects(api.startTask('task_start_probe', { scope: 'all' }), (e) => e.code === 'E_RATE_LIMIT' && e.retry_after_s === 42);
  await assert.rejects(api.query('task_start_cleanup_missing'), (e) => e.code === 'E_NOT_FOUND');
  await assert.rejects(api.startTask('status'), (e) => e.code === 'E_INVALID_PARAM');
});

test('contract 3: a reply without a valid envelope is E_MALFORMED (no legacy fallback)', async () => {
  const Api = load();
  const u = fakeUbus((sid, obj, m) => {
    if (obj === 'session') return OK({ ubus_rpc_session: 'S1' });
    if (m === 'status') return OK({ ok: true, contract: 3 });                                  // no envelope
    if (m === 'intent_get') return OK({ ok: false, error: 'E_BUSY', detail: 'another task is active' }); // contract-2 shape
    return { result: [3] };
  });
  const api = Api.createApiClient(Api.createRpcTransport({ fetch: u.fetch }), {});
  await api.login('root', 'pw');
  await assert.rejects(api.getStatus(), (e) => e.code === 'E_MALFORMED');
  await assert.rejects(api.query('intent_get'), (e) => e.code === 'E_MALFORMED');
});

test('quick VPN IDs share the backend namespace and survive repeat saves', () => {
  const api = load(), a = api._adapter;
  const raw = {
    airports: [{id: 'vpn1'}], self_nodes: [{id: 'vpn2', mode: 'direct'}],
    self_pools: [{id: 'vpn3', members: ['vpn2']}],
    exit_groups: [{id: 'vpn4'}], front_groups: [{id: 'vpn5'}],
    tunnels: [{id: 'vpn6', cidrs: ['192.0.2.1/32']}],
    inbound: {enabled: true, lan_allow: [], listeners: []}
  };
  const view = a.viewIntent(raw, []);
  for (const cidr of ['100.100.100.5/32', 'fd00::1/128', '100.100.100.5/32']) {
    const id = api.freeID(api.intentIDs(view), 'vpn');
    const l = api.listenerView({id, mode: 'local', listen: cidr.split('/')[0]});
    l.quickCIDR = cidr;
    view.inbound.listeners.push(l);
  }
  const doc = a.wireIntent(view, raw, a.viewIntent(raw, []));
  assert.strictEqual(doc.inbound.listeners[0].id, 'vpn7');
  assert.strictEqual(doc.tunnels.length, 3);
  assert.strictEqual(doc.tunnels[1].id, 'vpn10');
  assert.strictEqual(doc.tunnels[2].id, 'vpn11');
  assert.strictEqual(doc.tunnels[2].cidrs[0], 'fd00::1/128');
  assert.strictEqual(api.intentIDs(a.viewIntent(doc, [])).size, 11);
  assert.strictEqual(JSON.stringify(a.wireIntent(view, doc, view).tunnels), JSON.stringify(doc.tunnels));
  const saved = a.viewIntent(doc, []);
  const id = api.freeID(api.intentIDs(view, saved.tunnelIDs), 'vpn');
  assert.strictEqual(id, 'vpn12');
  const extra = api.listenerView({id, mode: 'local', listen: 'fd00::2'});
  extra.quickCIDR = 'fd00::2/128';
  view.inbound.listeners.push(extra);
  assert.strictEqual(a.wireIntent(view, doc, saved).tunnels[3].id, 'vpn13');
});

test('adapter: capabilities and the intent round trip', () => {
  const Api = load();
  const A = Api._adapter;
  const caps = A.viewCaps({ acme: true, probe_scope: true, network_preset: true, vps_protocols: ['hysteria2', 'vless-reality', 'vless-ws-tls'] });
  assert.deepStrictEqual(Array.from(caps.vps_protocols), ['hysteria2', 'vless-reality', 'vless-ws-tls']); /* passed through */
  assert.deepStrictEqual(Array.from(caps.network_preset), ['standard', 'weak']);
  const raw = { schema_version: 5, airports: [{ id: 's2', role: 'fallback', priority: 2, subscription_ref: 'u2' }, { id: 's1', role: 'standard', priority: 1, subscription_ref: 'u1' }],
    self_nodes: [{ id: 'n1', region: 'HK', node_ref: 'r1', mode: 'relay', via: { airport: 's1' } }, { id: 'n2', region: 'JP', node_ref: 'r2', mode: 'direct', via: null }],
    self_pools: [{ id: 'p1', members: ['n1'] }, { id: 'p2', members: ['n2'] }], general: { health_interval_s: 300 }, inbound: { enabled: false, lan_allow: [], listeners: [] } };
  const v = A.viewIntent(raw, []);
  assert.strictEqual(v.sub_primary, 's1');
  assert.strictEqual(v.self_pools[0].mode, 'relay');
  assert.strictEqual(v.self_pools[0].via, 's1');
  const edited = JSON.parse(JSON.stringify(v));
  edited.self_pools[1].mode = 'relay'; edited.self_pools[1].via = 's2';
  edited.general.network_preset = 'weak';
  const w = A.wireIntent(edited, raw, v);
  assert.deepStrictEqual(JSON.parse(JSON.stringify(w.self_nodes[1].via)), { airport: 's2' });
  assert.strictEqual(w.self_nodes[1].mode, 'relay');
  assert.deepStrictEqual(JSON.parse(JSON.stringify(w.self_nodes[0])), raw.self_nodes[0]);
  assert.strictEqual(w.general.network_preset, 'weak');
  assert.deepStrictEqual(w.airports, raw.airports, 'sorting the displayed subscriptions must not reorder an untouched wire list');
  edited.sub_primary = 's2';
  const reordered = A.wireIntent(edited, raw, v);
  assert.deepStrictEqual(Array.from(reordered.airports, a => [a.id, a.priority]), [['s2', 1], ['s1', 2]]);
  assert.strictEqual(w.self_nodes[0].node_ref, 'r1');
});

test('adapter: an upstream change keeps via.region and reports the pins (A3)', () => {
  const A = load()._adapter;
  const raw = { schema_version: 5, airports: [{ id: 's1', role: 'standard', priority: 1, subscription_ref: 'u1' }, { id: 's2', role: 'fallback', priority: 2, subscription_ref: 'u2' }],
    self_nodes: [{ id: 'n1', region: 'HK', node_ref: 'r1', mode: 'relay', via: { airport: 's1', region: 'JP' } },
      { id: 'n2', region: 'US', node_ref: 'r2', mode: 'relay', via: { airport: 's1', region: 'SG' } },
      { id: 'n3', region: 'JP', node_ref: 'r3', mode: 'relay', via: { role: 'low_cost' } },
      { id: 'n4', region: 'KR', node_ref: 'r4', mode: 'direct', via: null }],
    self_pools: [{ id: 'p1', members: ['n1', 'n2'] }, { id: 'p2', members: ['n3'] }, { id: 'p3', members: ['n4'] }], general: {} };
  const v = A.viewIntent(raw, []);
  const e = JSON.parse(JSON.stringify(v));
  e.self_pools[0].via = 's2';
  e.self_pools[1].via = 's2';
  e.self_pools[2].mode = 'relay'; e.self_pools[2].via = 's1';
  const w = JSON.parse(JSON.stringify(A.wireIntent(e, raw, v)));
  assert.deepStrictEqual(w.self_nodes.map((n) => n.via), [{ airport: 's2', region: 'JP' }, { airport: 's2', region: 'SG' }, { airport: 's2' }, { airport: 's1' }]);
  assert.deepStrictEqual(raw.self_nodes[0].via, { airport: 's1', region: 'JP' }, 'raw doc untouched');
  const r = A.viaRisks(e, raw, v);
  assert.deepStrictEqual(JSON.parse(JSON.stringify(r.map((x) => [x.node, x.region, x.role]))), [['n1', 'JP', ''], ['n2', 'SG', ''], ['n3', '', 'low_cost']]);
  assert.strictEqual(A.viaRisks(v, raw, v).length, 0);
});

test('adapter: audit view fails closed and keeps drift fields (A1/A2)', () => {
  const A = load()._adapter;
  const a = A.viewAudit({ mode: 'v4', pass: false, intent_drift: true, generation_id: 'g4-x',
    findings: [{ code: 'x', severity: 'fail', path: 'a' }, { code: 'y', severity: 'warn' }, { code: 'z', severity: 'odd' }, { code: 'not_applied', severity: 'info' }] });
  assert.deepStrictEqual(JSON.parse(JSON.stringify(a.summary)), { fail: 2, warn: 1, pass: 1 });
  assert.strictEqual(a.intent_drift, true);
  assert.strictEqual(a.not_applied, true);
  assert.strictEqual(a.mode, 'v4');
  assert.strictEqual(A.viewAudit({ ok: true }).error, 'E_MALFORMED');
  assert.strictEqual(A.viewAudit({ mode: 'unmanaged', pass: false, findings: [{ code: 'unmanaged', severity: 'info', path: 'intent' }] }).mode, 'unmanaged');
});

test('adapter: task status, failure reason and restored apply', () => {
  const A = load()._adapter;
  const busy = A.viewTask({ task_id: 't', action: 'vps_renew', state: 'failed', result_code: 'VPS_RENEW_FAILED', reason: 'action_busy', log_tail: [] }, Date.now());
  assert.strictEqual(busy.state, 'failed');
  assert.strictEqual(busy.reason, 'action_busy');
  const run = A.viewTask({ task_id: 't', action: 'sync', state: 'running', deadline_seconds: 180, log_tail: ['[homenet] step 1'] }, Date.now());
  assert.strictEqual(run.state, 'running');
  assert.strictEqual(run.phase, 'step 1');
  const rec = A.viewTask({ task_id: 't', action: 'apply', state: 'recovered', result_code: 'APPLY_FAILED_RESTORED', generation_id: 'g4-x',
    result: { attribution: { egress_chain: ['A', 'B'], providers: [{ name: 's', status: 'empty' }], restored_snapshot: 'snap.tar.gz' } }, log_tail: [] }, Date.now());
  assert.strictEqual(rec.result.code, 'APPLY_FAILED_RESTORED');
  assert.strictEqual(rec.result.restored_generation, 'snap.tar.gz');
  assert.strictEqual(rec.result.network_state, 'unverified');
  const hot = A.viewTask({action:'apply', state:'recovered',reason:'hot_reload_reverted', result:{network_issue:'rule_provider',network_state:'restricted',source_issue:'订阅 2 更新失败（HTTP 404）'}},Date.now());
  assert.strictEqual(hot.result.network_state, 'restricted');
  assert.strictEqual(hot.result.attribution.check, '规则集加载不完整');
  assert.strictEqual(hot.result.attribution.detail, '订阅 2 更新失败（HTTP 404）');
});

test('adapter: viewStatus distinguishes loaded OOM count from unknown / unreadable', () => {
  const A = load()._adapter;
  const loaded0 = A.viewStatus({ contract: 3, oom: { state: 'loaded', count: '0' } });
  assert.strictEqual(loaded0.oom_known, true);
  assert.strictEqual(loaded0.oom_count, 0);
  const loaded2 = A.viewStatus({ contract: 3, oom: { state: 'loaded', count: '2' } });
  assert.strictEqual(loaded2.oom_known, true);
  assert.strictEqual(loaded2.oom_count, 2);
  const unk = A.viewStatus({ contract: 3, oom: { state: 'unknown', count: '' } });
  assert.strictEqual(unk.oom_known, false);
  assert.strictEqual(unk.oom_count, null);
  const emptyLoaded = A.viewStatus({ contract: 3, oom: { state: 'loaded', count: '' } });
  assert.strictEqual(emptyLoaded.oom_known, false);
  assert.strictEqual(emptyLoaded.oom_count, null);
});

test('the test-only mock transport stays loadable for UI tests', () => {
  const Api = load();
  const mk = require('./mock-transport.js')(Api.ApiError);
  const t = mk.createMockTransport();
  assert.strictEqual(t.kind, 'mock');
});

test('embedded transport: host session read per call, host ubus path, logout never destroys it', async () => {
  const Api = load();
  let host = 'H1';
  const u = fakeUbus((sid, obj, m) => {
    if (obj === 'homenet' && m === 'status') return sid === host && sid ? H({ ok: true, contract: 3, contract_max: 3 }) : DENIED;
    if (obj === 'session' && m === 'access') return DENIED;
    if (obj === 'session' && m === 'destroy') return OK({});
    return { result: [3] };
  });
  const t = Api.createRpcTransport({ fetch: u.fetch, endpoint: '/ubus/', session: () => host });
  assert.strictEqual(t.embedded, true);
  assert.strictEqual(t.isAuthed(), true);
  await t.invoke('status', {});
  host = 'H2';                             /* the host page renewed its session: the next call follows it */
  await t.invoke('status', {});
  assert.deepStrictEqual(u.calls.filter((c) => c.body.params[1] === 'homenet').map((c) => c.body.params[0]), ['H1', 'H2']);
  assert.ok(u.calls.every((c) => c.url === '/ubus/'));
  await t.logout();
  assert.ok(!u.calls.some((c) => c.body.params[2] === 'destroy'), 'the host page owns the session');
  host = '';
  await assert.rejects(t.invoke('status', {}), (e) => e.code === 'E_AUTH');
});
test('adapter: untouched pools / nodes round-trip; edits write only what changed', () => {
  const A = load()._adapter;
  const raw = { schema_version: 5, airports: [{ id: 's1', role: 'standard', priority: 1, subscription_ref: 'u1' }],
    self_nodes: [{ id: 'n1', region: 'HK', node_ref: 'r1', mode: 'direct', via: null, label: 'A' }, { id: 'n2', region: 'JP', node_ref: 'r2', mode: 'relay', via: { role: 'standard' } }],
    self_pools: [{ id: 'p1', members: ['n1'], strategy: 'fallback', label: 'P' }, { id: 'p2', members: ['n2'] }, { id: 'p4', label: 'p4', members: ['n1'] }], general: { default_landing_pool: 'p1' } };
  const v = A.viewIntent(raw, []);
  const same = JSON.parse(JSON.stringify(A.wireIntent(JSON.parse(JSON.stringify(v)), raw, v)));
  assert.deepStrictEqual(same.self_pools, raw.self_pools, 'pools byte-identical when untouched');
  assert.deepStrictEqual(same.self_nodes, raw.self_nodes, 'nodes untouched (role via kept)');
  const e = JSON.parse(JSON.stringify(v));
  e.self_pools.push({ id: 'p3', label: 'p3', mode: 'direct', nodes: ['n1', 'n2'], strategy: 'url-test' });
  e.self_pools[1].label = 'Two';
  e.self_nodes[0].region = 'SG';
  e.subs[0].role = 'low_cost';
  const w = JSON.parse(JSON.stringify(A.wireIntent(e, raw, v)));
  assert.deepStrictEqual(w.self_pools, [raw.self_pools[0], { id: 'p2', members: ['n2'], label: 'Two' }, raw.self_pools[2], { id: 'p3', members: ['n1', 'n2'], strategy: 'url-test' }]);
  assert.deepStrictEqual(w.self_nodes[0], { id: 'n1', region: 'SG', node_ref: 'r1', mode: 'direct', via: null, label: 'A' });
  assert.deepStrictEqual(w.self_nodes[1], raw.self_nodes[1], 'other node untouched');
  assert.strictEqual(w.airports[0].role, 'low_cost');
});
test('adapter: a relay pool reached by front role carries viaRole', () => {
  const A = load()._adapter;
  const raw = { schema_version: 5, airports: [{ id: 's1', role: 'standard', priority: 1, subscription_ref: 'u1' }],
    self_nodes: [{ id: 'a', region: 'HK', node_ref: 'r', mode: 'relay', via: { role: 'standard' } },
      { id: 'b', region: 'US', node_ref: 'r2', mode: 'relay', via: { role: 'standard' } },
      { id: 'c', region: 'HK', node_ref: 'r', mode: 'relay', via: { role: 'low_cost' } },
      { id: 'd', region: 'JP', node_ref: 'r3', mode: 'relay', via: { airport: 's1' } }],
    self_pools: [{ id: 'land', members: ['a', 'b'] }, { id: 'land_low', members: ['c'] }, { id: 'mix', members: ['a', 'c'] }, { id: 'up', members: ['d'] }], general: {} };
  const v = A.viewIntent(raw, []);
  assert.deepStrictEqual(v.self_pools.map((p) => [p.id, p.via, p.viaRole || '']), [['land', 'role:standard', 'standard'], ['land_low', 'role:low_cost', 'low_cost'], ['mix', '', ''], ['up', 's1', '']]);
});

test('fresh setup: createIntent atomically initializes with one standard subscription', async () => {
  const Api = load();
  let sent = null;
  const u = fakeUbus((sid, obj, m, params) => {
    if (obj === 'session') return OK({ ubus_rpc_session: 'S1' });
    if (m === 'intent_get') return H({ok:true,present:false,valid:true,revision:0,intent:null,secrets_meta:[]});
    if (m === 'secret_batch') { sent = params; return H({ ok: true, revision: 1 }); }
    return { result: [3] };
  });
  const api = Api.createApiClient(Api.createRpcTransport({ fetch: u.fetch }), {});
  await api.login('root', 'pw');
  await api.getIntent();
  const r = await api.createIntent({ id: 'sub_a', ref: 'sub_a_url', label: 'Home', url: 'https://test.example.invalid/sub' });
  assert.strictEqual(r.revision, 1);
  assert.deepStrictEqual(sent.items, [{ref:'sub_a_url',type:'url',value:'https://test.example.invalid/sub'}]);
  assert.strictEqual(sent.initial.schema_version, 5);
  const subs = Object.keys(sent.initial).filter(k => k !== 'schema_version');
  assert.strictEqual(subs.length, 1);
  const list = sent.initial[subs[0]];
  assert.strictEqual(list.length, 1);
  assert.deepStrictEqual(JSON.parse(JSON.stringify(list[0])), { id: 'sub_a', role: 'standard', priority: 1, subscription_ref: 'sub_a_url', label: 'Home' });
  assert.ok(!JSON.stringify(sent.initial).includes('https://'), 'the URL never enters the intent document');
});

test('adapter: rule sets round-trip (inline url or vault ref) and relay via auto / region', () => {
  const A = load()._adapter;
  const raw = { schema_version: 5, airports: [{ id: 's1', role: 'standard', priority: 1, subscription_ref: 'u1' }, { id: 's2', role: 'low_cost', priority: 2, subscription_ref: 'u2' }],
    self_nodes: [{ id: 'a', region: 'HK', node_ref: 'r', mode: 'relay', via: { airport: 's1' } }],
    self_pools: [{ id: 'land', members: ['a'] }], general: {},
    rule_sets: [{ id: 'ads', behavior: 'domain', format: 'text', url: 'https://rules.example.invalid/ads.txt' }, { id: 'priv', behavior: 'classical', format: 'yaml', url_ref: 'rs_priv' }],
    custom_rules: [{ type: 'RULE-SET', value: 'ads', target: 'REJECT', late: true }] };
  const v = A.viewIntent(raw, [{ ref: 'rs_priv', host_masked: 'p***.invalid' }]);
  assert.deepStrictEqual(JSON.parse(JSON.stringify(v.rule_sets.map((s) => [s.id, s.host, !!s.url, s.url_ref]))), [['ads', 'rules.example.invalid', true, ''], ['priv', 'p***.invalid', false, 'rs_priv']]);
  const orig = A.viewIntent(raw, []);
  const nv = JSON.parse(JSON.stringify(orig));
  nv.rule_sets.push({ id: 'dl', label: '', behavior: 'classical', format: 'text', url: 'https://rules.example.invalid/dl.list', url_ref: '', interval_s: 0, host: '' });
  nv.self_pools[0].via = 'role:standard';
  let w = A.wireIntent(nv, raw, orig);
  assert.deepStrictEqual(JSON.parse(JSON.stringify(w.rule_sets[2])), { id: 'dl', behavior: 'classical', format: 'text', url: 'https://rules.example.invalid/dl.list' });
  assert.deepStrictEqual(JSON.parse(JSON.stringify(w.rule_sets[1])), { id: 'priv', behavior: 'classical', format: 'yaml', url_ref: 'rs_priv' });
  assert.deepStrictEqual(JSON.parse(JSON.stringify(w.self_nodes[0].via)), { role: 'standard' });
  const nv2 = JSON.parse(JSON.stringify(orig));
  nv2.self_nodes[0].via = { region: 'HK' };
  w = A.wireIntent(nv2, raw, orig);
  assert.deepStrictEqual(JSON.parse(JSON.stringify(w.self_nodes[0].via)), { region: 'HK' });
  assert.strictEqual(JSON.stringify(w.rule_sets), JSON.stringify(raw.rule_sets), 'untouched rule sets keep the raw document');
});

test('adapter: AI / high-quality IP split view and write-back (fail_closed pairs with REJECT, relaxed with PROXY)', () => {
  const A = load()._adapter;
  const raw = { schema_version: 5, airports: [{ id: 's1', role: 'standard', priority: 1, subscription_ref: 'u1' }],
    self_nodes: [{ id: 'a', region: 'US', node_ref: 'r', mode: 'direct', via: null }], self_pools: [{ id: 'p1', members: ['a'] }, { id: 'p2', members: ['a'] }],
    general: {}, sensitive: { ai: { pools: ['p1'], fail_closed: false, fallback: 'PROXY' }, hq_ip: { pools: ['p1'], fail_closed: false, fallback: 'PROXY' } } };
  const v = A.viewIntent(raw, []);
  assert.strictEqual(JSON.stringify(v.sensitive), JSON.stringify({ ai: { pools: ['p1'], fail_closed: false }, hq_ip: { pools: ['p1'], fail_closed: false } }));
  assert.strictEqual(JSON.stringify(A.wireIntent(JSON.parse(JSON.stringify(v)), raw, v).sensitive), JSON.stringify(raw.sensitive), 'untouched: raw kept');
  const e = JSON.parse(JSON.stringify(v));
  e.sensitive.ai.fail_closed = true; e.sensitive.ai.pools = ['p1', 'p2'];
  const w = JSON.parse(JSON.stringify(A.wireIntent(e, raw, v)));
  assert.deepStrictEqual(w.sensitive.ai, { pools: ['p1', 'p2'], fail_closed: true, fallback: 'REJECT' });
  assert.deepStrictEqual(w.sensitive.hq_ip, { pools: ['p1'], fail_closed: false, fallback: 'PROXY' }, 'only the edited group changes');
  const none = A.viewIntent({ schema_version: 5, airports: [], self_nodes: [], self_pools: [], general: {} }, []);
  assert.strictEqual(JSON.stringify(none.sensitive), JSON.stringify({ ai: { pools: [], fail_closed: true }, hq_ip: { pools: [], fail_closed: true } }), 'absent = backend default (fail closed)');
});

test('task polling follows visibility, recovers after disconnect and releases listeners', async () => {
  const timers = new Map();
  const listeners = new Set();
  const document = {
    hidden: false,
    addEventListener: (_, fn) => listeners.add(fn),
    removeEventListener: (_, fn) => listeners.delete(fn)
  };
  let id = 0;
  const Api = load({
    document,
    setTimeout(fn, delay) { timers.set(++id, { fn, delay }); return id; },
    clearTimeout(key) { timers.delete(key); }
  });
  const pending = [];
  const updates = [];
  let streams = 0;
  const api = Api.createApiClient({
    invoke: () => new Promise((resolve, reject) => pending.push({ resolve, reject })),
    subscribe() { streams++; return () => { streams--; }; }
  });
  const closeStream = api.subscribeTask('ordinary', () => {});
  assert.equal(streams, 1);
  closeStream();
  const settle = () => new Promise(resolve => setImmediate(resolve));
  function visibility(hidden) { document.hidden = hidden; for (const fn of listeners) fn(); }
  function delay() {
    assert.equal(timers.size, 1);
    return [...timers.values()][0].delay;
  }
  function fire() {
    const [key, timer] = [...timers][0];
    timers.delete(key);
    timer.fn();
  }
  let stages;
  const stop = api.subscribeTask('fixture', (s, e) => {
    updates.push(e ? e.code : s.state);
    if (s) stages = Array.from(s.list_stage_ms);
  }, { poll: true });
  assert.equal(streams, 0);
  pending.shift().resolve({ task_id: 'fixture', state: 'running', list_stage_ms: [110, 20] });
  await settle();
  assert.equal(delay(), 1000);
  visibility(true);
  assert.equal(delay(), 2000);
  visibility(false);
  assert.equal(delay(), 12000); // only the in-flight request deadline
  visibility(true);
  visibility(false);
  assert.equal(pending.length, 1);
  pending.shift().reject(Object.assign(new Error('offline'), { code: 'E_TRANSPORT' }));
  await settle();
  assert.equal(delay(), 1000);
  assert.deepEqual(stages, [110, 20]);
  fire();
  pending.shift().resolve({ task_id: 'fixture', state: 'succeeded', list_stage_ms: [110, 75, 410, 255] });
  await settle();
  assert.deepEqual(stages, [110, 75, 410, 255]);
  assert.deepEqual(updates, ['running', 'E_TRANSPORT', 'ok']);
  assert.equal(updates[1], 'E_TRANSPORT');
  assert.equal(timers.size, 0);
  assert.equal(listeners.size, 0);
  stop();
  const cancel = api.subscribeTask('other', () => assert.fail('late response'), { poll: true });
  cancel();
  pending.shift().resolve({ state: 'running' });
  await settle();
  assert.equal(timers.size, 0);
  assert.equal(listeners.size, 0);
});

test('idle read budget, progress, visibility and terminal latency', async () => {
  const flush = () => new Promise(resolve => setImmediate(resolve));
  for (const hidden of [false,true]) {
    let now = 0, calls = 0, seq = 0, progress = [], done = false;
    const timers = new Map(), listeners = new Set();
    const document = {
      hidden, addEventListener: (_, fn) => listeners.add(fn),
      removeEventListener: (_, fn) => listeners.delete(fn)
    };
    const Api = load({ document,
      setTimeout(fn, delay) { timers.set(++seq, {fn,delay}); return seq; },
      clearTimeout(key) { timers.delete(key); }
    });
    const api = Api.createApiClient({
      async invoke(method, params) {
        assert.equal(method,'task_status');
        calls++;
        return {...params, state: done?'succeeded':'running', collected_at:now, list_stage_ms:progress};
      }
    });
    const delays = [];
    function next() {
      assert.equal(timers.size,1);
      const [id,timer] = [...timers][0];
      timers.delete(id);
      now += timer.delay;
      timer.fn();
      return timer.delay;
    }
    let status;
    api.subscribeTask('task',(s,e)=>{assert.ifError(e);status=s.state;});
    await flush();
    while(now+[...timers.values()][0].delay<60000) {
      delays.push(next());
      await flush();
    }
    console.log({hidden,calls,maxWait:Math.max(...delays)});
    assert.ok(calls<=(hidden?15:32));
    assert.ok(Math.max(...delays)<=(hidden?5000:2500));
    if(hidden) {
      document.hidden=false;
      for(const fn of listeners)fn();
      await flush();
    }
    progress=[30];
    next();
    await flush();
    done=true;
    assert.equal(next(),1000);
    await flush();
    assert.equal(status,'ok');
    assert.equal(timers.size+listeners.size,0);
  }
});

test('polling shares a read only within a task and session, aborts on last cancel and deadline', async () => {
  let session='a', timer, seq=0;
  const calls=[], updates=[];
  const Api=load({AbortController,setTimeout(fn){timer=fn;return ++seq;}});
  const rpc=Api.createRpcTransport({session:()=>session,fetch:(_,init)=>new Promise(resolve=>{
    assert.equal(init.cache,'no-store');
    calls.push({signal:init.signal,resolve:()=>resolve({json:async()=>({result:[0,
      {ok:true,task_id:'one',state:'succeeded',envelope:{v:1,ok:true,code:'ok'}}]})})});
  })});
  const api=Api.createApiClient(rpc);
  const watch=id=>api.subscribeTask(id,(s,e)=>updates.push(e?.code||s.state));
  const settle=()=>new Promise(resolve=>setImmediate(resolve));
  const first=watch('one');
  watch('one');
  const second=watch('two');
  assert.equal(calls.length,2);
  first();
  assert.equal(calls[0].signal.aborted,false);
  second();
  assert.equal(calls[1].signal.aborted,true);
  session='b';
  watch('one');
  assert.equal(calls.length,3);
  calls[0].resolve();
  await settle();
  assert.deepEqual(updates,['E_CONFLICT']);
  calls[2].resolve();
  await settle();
  assert.deepEqual(updates,['E_CONFLICT','ok']);
  watch('one');
  timer();
  await settle();
  assert.equal(calls[3].signal.aborted,true);
  calls[3].resolve();
  await settle();
  assert.deepEqual(updates,['E_CONFLICT','ok','E_TIMEOUT']);
});

test('hiding a stream releases it and visibility immediately refreshes the same task',async()=>{
  let active=0,calls=0,timer,listener;
  const document={hidden:false,
    addEventListener(_,fn){listener=fn;},
    removeEventListener(_,fn){if(listener===fn)listener=null;}
  };
  const Api=load({document,setTimeout(fn,delay){timer={fn,delay};return timer;},
    clearTimeout(t){if(t===timer)timer=null;}});
  const api=Api.createApiClient({
    subscribe(){active++;return ()=>active--;},
    async invoke(m,p){calls++;assert.equal(m,'task_status');return {...p,state:'succeeded'};}
  });
  let end;
  api.subscribeTask('stream',(s,e)=>{assert.ifError(e);end=s.state;});
  assert.equal(active,1);
  document.hidden=true;
  listener();
  assert.equal(active,0);
  assert.equal(timer.delay,2000);
  document.hidden=false;
  listener();
  await new Promise(resolve=>setImmediate(resolve));
  assert.equal(calls,1);
  assert.equal(end,'ok');
  assert.equal(timer,null);
  assert.equal(listener,null);
});

test('All client modes keep authorized LAN traffic on the home link across fallback choices', () => {
  const ctx = { window: {} };
  vm.runInNewContext(fs.readFileSync(path.join(P.WWW, 'qr.js'), 'utf8'), ctx);
  const profile = { name: 'HomeOnly', node: '', probe: 'https://example.org' };
  for (const mode of ['smart', 'all', 'pick']) {
    for (const fallback of [false, true]) {
      const yaml = ctx.window.portableProfile(profile, mode, fallback, new Set(['telegram']), ['192.168.50.10/32', 'fd00::1/128']);
      const rules = yaml.split('rules:\n')[1].trim().split('\n').map(s => JSON.parse(s.trim().slice(2)));
      const home = fallback ? 'HomeNet' : 'HomeOnly';
      assert.deepStrictEqual(rules.slice(0, 2), [
        'IP-CIDR,192.168.50.10/32,HomeOnly,no-resolve', 'IP-CIDR6,fd00::1/128,HomeOnly,no-resolve'
      ]);
      assert.strictEqual(yaml.includes('"proxies":["HomeOnly","DIRECT"]'), fallback);
      assert.strictEqual(rules.at(-1), 'MATCH,' + (mode === 'pick' ? 'DIRECT' : home));
      if (mode === 'pick') assert.ok(rules.includes('GEOSITE,telegram,' + home));
      if (mode === 'smart') assert.ok(rules.includes('GEOIP,CN,DIRECT'));
    }
  }
});

test('Concurrent status reads share a request without retaining a stale response', async () => {
  let count=0;
  const api=load().createApiClient({invoke:async m=>{assert.strictEqual(m,'status');count++;return {ok:true,capabilities:{}};}},{});
  await Promise.all([api.getStatus(),api.getStatus()]);
  assert.strictEqual(count,1);
  await api.getStatus();
  assert.strictEqual(count,2);
});

test('getIntent reuses metadata from the same snapshot; only absent metadata needs another read', async () => {
  const Api = load();
  let extra = 0;
  const items = [{ ref: 'sub_main', type: 'url', configured: true, fingerprint: '11112222' }];
  let meta = items;
  const u = fakeUbus((sid, obj, m) => {
    if (obj === 'session') return OK({ ubus_rpc_session: 'S1' });
    if (m === 'intent_get') return H({ ok: true, present:true, valid:true, revision: 3, intent: {schema_version:5}, secrets_meta: meta });
    if (m === 'secret_list') { extra++; return H({ ok: true, secrets: items }); }
    return { result: [3] };
  });
  const api = Api.createApiClient(Api.createRpcTransport({ fetch: u.fetch }), {});
  await api.login('root', 'pw');
  assert.strictEqual((await api.getIntent()).secrets.items[0].fp, '11112222');
  meta = [];
  assert.strictEqual((await api.getIntent()).secrets.items.length, 0);
  assert.strictEqual(extra, 0);
  meta = undefined;
  assert.strictEqual((await api.getIntent()).secrets.items[0].ref, 'sub_main');
  assert.strictEqual(extra, 1);
});

test('Single-hop paths: automatic members and mixed paths survive draft round trips', () => {
  const {viewIntent,wireIntent}=load()._adapter;
  const raw={airports:[],general:{default_landing_pool:'both'},self_nodes:[
    {id:'one',region:'HK',mode:'direct',via:null},
    {id:'two',region:'JP',mode:'relay',via:{front_group:'home'}}],
    front_groups:[{id:'home',members:['node:one'],fallback:'reject'}],
    self_pools:[{id:'both',members:['one','two']},{id:'jp',members:[],auto:{region:'JP'}}],
    exit_groups:[{id:'music',members:['pool:jp'],fail_closed:true}]};
  const v=viewIntent(raw,[]),d=JSON.parse(JSON.stringify(v));
  assert.equal(d.self_pools[0].mode,'mixed');
  assert.deepStrictEqual(d.self_pools[1].nodes,['two']);
  d.self_pools[0].label='New';
  d.exit_groups[0].fail_closed=false;
  const doc=JSON.parse(JSON.stringify(wireIntent(d,raw,v)));
  assert.deepStrictEqual(doc.self_nodes,raw.self_nodes);
  assert.deepStrictEqual(doc.self_pools[1],raw.self_pools[1]);
  assert.deepStrictEqual(doc.front_groups,raw.front_groups);
  assert.equal(doc.exit_groups[0].fail_closed,false);
});

test('rule inspection uses the current wire draft without sending credentials, files or provider sources', async () => {
  const doc = {schema_version:5, revision:4,
    airports:[{id:'s1',role:'standard',subscription_ref:'source_ref',priority:1}],
    self_nodes:[{id:'n1',node_ref:'node_private',mode:'direct',region:'HK',via:null}],
    rule_sets:[{id:'src',url:'https://list.example.invalid/rules',behavior:'domain',format:'text'}],
    business:{preset:'balanced',rules:[]}};
  const client = load().createApiClient({kind:'fixture', invoke:async m => {
    assert.equal(m,'intent_get');
    return {present:true,valid:true,revision:4,sha256_prefix:'aaaa00000000',intent:doc,secrets_meta:[]};
  }});
  const {intent:d} = await client.getIntent(), base = client.savedStamp();
  assert.deepEqual(Object.keys(client.ruleDraft(d,base)),['base']);
  d.self_nodes[0].region='JP';
  d.subs[0].label='backup';
  d.business.preset='blank';
  const delta=client.ruleDraft(d,base);
  assert.equal(delta.business.preset,'blank');
  assert.equal(delta.self_nodes[0].region,'JP');
  assert.equal(delta.airports[0].label,'backup');
  assert.doesNotMatch(JSON.stringify(delta), /_ref|node_private|rule_sets|https:/);
  assert.equal(doc.self_nodes[0].node_ref,'node_private');
  assert.equal(doc.airports[0].subscription_ref,'source_ref');
  assert.throws(()=>client.ruleDraft(d,'3-aaaa00000000'),{code:'E_CONFLICT'});
  client.forgetView();
  assert.throws(()=>client.ruleDraft(d,base),{code:'E_CONFLICT'});
});

test('only a present v5 intent can supply a save base, blank setup is separate', async () => {
  let reply, writes = 0;
  const client = load().createApiClient({kind:'fixture', invoke:async m=>{
    if (m==='intent_get') return reply;
    writes++;
    throw Error('unexpected request '+m);
  }});
  for(const v of [1,4,'5',6,null,undefined]){
    reply={present:true,valid:true,revision:4,intent:{schema_version:5},secrets_meta:[]};
    const saved=await client.getIntent();
    reply.intent={schema_version:v};
    await assert.rejects(client.getIntent(),{code:'E_SCHEMA_UNSUPPORTED'});
    await assert.rejects(client.setIntent(saved.intent),{code:'E_CONFLICT'});
  }
  reply={present:false,valid:true,revision:0,intent:null,secrets_meta:[]};
  await client.getIntent();
  await assert.rejects(client.setIntent({}),{code:'E_CONFLICT'});
  assert.equal(writes,0);
});

test('failed latest read and failed check-only invalidate the save base, including thrown RPC errors',async()=>{
  const Api=load();
  const good={present:true,valid:true,intent:{schema_version:5,revision:4},revision:4,secrets_meta:[],sha256_prefix:'123456789abc'};
  let reply=good, writes=0, reads=0;
  const client=Api.createApiClient({invoke:async method=>{
    if(method!=='intent_get'){writes++;throw Error('unexpected write')}
    reads++;
    if(reply instanceof Error)throw reply;
    return reply;
  }});
  for (const invalid of [new Error('E_SCHEMA_UNSUPPORTED'),new Api.ApiError('E_SCHEMA_UNSUPPORTED','version'),new Api.ApiError('E_TRANSPORT','offline'),
    {...good,present:false,valid:false,revision:0,intent:null,sha256_prefix:null},
    {...good,present:false,valid:true,revision:0,intent:null},
    {...good,valid:false},{...good,revision:5},{...good,sha256_prefix:'wrong'}]) {
    reply=good;
    const current=await client.getIntent();
    reply=invalid;
    await assert.rejects(client.getIntent());
    const n=reads;
    for(const check of [false,true])await assert.rejects(client.setIntent(current.intent,check),{code:'E_CONFLICT'});
    await assert.rejects(client.createIntent({}),{code:'E_CONFLICT'});
    assert.equal(reads,n);
  }
  for(const bad of [{...good,sha256_prefix:'aaaaaaaaaaaa'},new Api.ApiError('E_SCHEMA_UNSUPPORTED','bad')]){
    reply=good;const current=await client.getIntent();reply=bad;
    await assert.rejects(client.setIntent(current.intent,true));
    await assert.rejects(client.setIntent(current.intent),{code:'E_CONFLICT'});
  }
  assert.equal(writes,0);
});

test('older success and failure cannot invalidate a newer read or supply a missing base',async()=>{
  const Api=load();
  const snap=revision=>({present:true,valid:true,intent:{schema_version:5,revision},revision,secrets_meta:[],sha256_prefix:String(revision).padStart(12,'0')});
  let pending, sent;
  const client=Api.createApiClient({invoke:async(m,p)=>{
    if(m==='intent_set'){sent=p;return {revision:7}}
    return new Promise((resolve,reject)=>{pending={resolve,reject}});
  }});
  const old=client.getIntent(), first=pending, middle=client.getIntent(), second=pending;
  const current=client.getIntent();pending.resolve(snap(6));
  const saved=await current;
  first.reject(new Api.ApiError('E_SCHEMA_UNSUPPORTED','stale'));await assert.rejects(old);
  second.resolve(snap(5));await middle;
  await client.setIntent(saved.intent);
  assert.equal(sent.base_revision,6);assert.equal(sent.base_sha256_prefix,'000000000006');
  const late=client.getIntent(), earlier=pending;
  const denied=client.getIntent();pending.reject(new Error('newer failure'));await assert.rejects(denied);
  earlier.resolve(snap(7));await late;
  await assert.rejects(client.setIntent(saved.intent),{code:'E_CONFLICT'});
});

test('first setup only writes after confirmed absence, including after a failed batch',async()=>{
  const Api=load(),sub={id:'s1',ref:'test',url:'https://setup.example.invalid'};
  let n=0,blank={present:false,valid:true,revision:0,intent:null,secrets_meta:[]};
  const client=Api.createApiClient({invoke:async(m,p)=>{
    if(m==='intent_get')return blank;
    assert.equal(m,'secret_batch');
    assert.equal(p.initial.schema_version,5);
    if(++n===1)throw new Api.ApiError('E_INTERNAL','test');
    return {revision:1};
  }});
  await assert.rejects(client.createIntent(sub),{code:'E_CONFLICT'});
  await client.getIntent();
  await assert.rejects(client.createIntent(sub),{code:'E_INTERNAL'});
  await client.createIntent(sub);
  await assert.rejects(client.createIntent(sub),{code:'E_CONFLICT'});
  blank={...blank,valid:false};
  await assert.rejects(client.getIntent(),{code:'E_SCHEMA_UNSUPPORTED'});
  await assert.rejects(client.createIntent(sub),{code:'E_CONFLICT'});
  assert.equal(n,2);
});

function savedBusiness() {
  return {present:true, valid:true, revision:4, sha256_prefix:'123456789abc', secrets_meta:[],
    intent:{schema_version:5, revision:4,
      airports:[{id:'s1', role:'standard', subscription_ref:'url1', priority:7, filter:'HK'}],
      general:{business_rules:false}, service_routes:{github:'PROXY'},
      business:{preset:'balanced', rules:[
        {id:'home',owner:'chat',kind:'builtin',name:'主服务（A）',match:'suffix',domain:'chat.example',
          enabled:true,exit:'PROXY',dedicated_exit:'LOW_COST',dns:'follow',fallback:'REJECT',layer:11,priority:2},
        {id:'call',owner:'chat',kind:'personal',template:'call',domain:'',match:'exact',enabled:false,exit:'',dns:''},
        {id:'ad1',owner:'ads',kind:'ad',match:'exact',domain:'ad.chat.example',enabled:true,exit:'REJECT',dns:'follow'}],
        standalone:[{domain:'voice.chat.example',exit:'DIRECT'}],
        exceptions:[{domain:'ad.chat.example',owner:'home',source:'ad1',kind:'ads'}]}}};
}

function reviewPage({base=4, offset=0, changes=1, issues=0, blocked=false, permission=false, fp='a'}={}) {
  const slice = (n, fn) => Array.from({length:n},(_,i)=>fn(i)).slice(offset,offset+16);
  return {ok:true, saved_revision:base, defaults_before:base ? {github:'PROXY'} : {}, defaults_after:{github:'PROXY'},
    issue_count:issues, change_count:changes, offset, page_size:16, public_switch:false, provider_coverage:'unverified',
    business_review:{fingerprint:fp.repeat(64), checked:changes, blocked, requires_permission:permission,
      issues:slice(issues, i=>({code:blocked?'NEW_AD_BLOCK':permission?'PERMISSION_EXPANDED':'SUBGROUP_SHADOWED',
        severity:blocked?'block':'review', target:'home', probe:i+'.chat.example'})),
      changes:slice(changes,i=>{
        const before = {domain:i+'.chat.example',first:'',owner:'',kind:'',exit:'',action:'unmatched',path:null,
          dns:'',dns_source:'',dns_path:null,dns_allowed:false,reason:'unmatched'};
        const after = {...before,first:'home',owner:'chat',kind:'builtin',exit:'PROXY',action:'proxy',path_selection:'url-test',
          dns:'DIRECT',dns_source:'standalone',dns_allowed:true,reason:'configured'};
        return {before,after,changed:true};
      })}};
}
const approvePage = (page, permission=false) => ({mode:'confirm',fingerprint:page.business_review.fingerprint,changes:true,permission});

test('business-only edits preserve native declarations, unrelated fields and revision through preview, lookup and confirmation',async()=>{
  const Api=load(), saved=savedBusiness(), calls=[];
  const client=Api.createApiClient({invoke:async(m,p)=>{
    calls.push([m,JSON.parse(JSON.stringify(p))]);
    if (m==='intent_get') return saved;
    if (m==='network_review') return {preview:{business:{owner:'chat',first:'home',exit:'PROXY',dns:'DIRECT'}}};
    assert.equal(m,'intent_set');
    if (p.business_review.mode==='preview') return reviewPage({offset:p.business_review.offset,changes:18,issues:1,permission:true});
    return {revision:5,sha256_prefix:'aaaaaaaaaaaa'};
  }});
  const draft=(await client.getIntent()).intent;
  assert.deepStrictEqual(draft.business,saved.intent.business);
  draft.business.rules[0].name='新业务（A）';
  const snapshot=JSON.stringify(draft);
  const first=await client.previewBusiness(draft);
  const second=await client.previewBusiness(draft,16);
  assert.equal(first.business_review.changes.length,16);
  assert.equal(second.business_review.changes.length,2);
  assert.equal(second.business_review.issues.length,0);
  assert.equal((await client.review('voice.chat.example',draft)).preview.business.dns,'DIRECT');
  assert.equal(JSON.stringify(draft),snapshot);
  assert.equal(saved.intent.business.rules[0].name,'主服务（A）');
  for(const i of [1,2]){
    const p=calls[i][1];
    assert.deepStrictEqual(p.business_review,{mode:'preview',offset:(i-1)*16});
    assert.equal(p.base_revision,4);
    assert.equal(p.base_sha256_prefix,saved.sha256_prefix);
    assert.deepStrictEqual(p.intent,{...saved.intent,business:draft.business});
  }
  assert.deepStrictEqual(calls[3][1].draft,calls[1][1].intent);
  await assert.rejects(client.setIntent(draft,false,approvePage(first)),{code:'E_VALIDATION'});
  await assert.rejects(client.setIntent(draft,false,{...approvePage(first,true),changes:false}),{code:'E_INVALID_PARAM'});
  await assert.rejects(client.setIntent(draft,true,approvePage(first,true)),{code:'E_INVALID_PARAM'});
  await assert.rejects(client.setIntent({...draft,business:{preset:'blank',rules:[]}},false,approvePage(first,true)),{code:'E_CONFLICT'});
  assert.equal(calls.length,4);
  assert.equal((await client.setIntent(draft,false,approvePage(first,true))).revision,5);
  assert.deepStrictEqual(calls[4][1],{...calls[1][1],business_review:approvePage(first,true)});
  await assert.rejects(client.setIntent(draft,false,approvePage(first,true)),{code:'E_CONFLICT'});
  assert.equal(calls.length,5);
});

test('service binding, empty sensitive pool and mixed edits preserve every unedited field at preview and confirmation',async()=>{
  const Api=load();
  for (const which of ['telegram','empty-pool','mixed']) {
    const saved=savedBusiness(), requests=[];
    if (which==='mixed') {
      saved.intent.general.smart_core='off';
      saved.intent.general.disabled_rules={apple:true};
      saved.intent.sensitive={ai:{pools:[],fast_recovery:false,fail_closed:true,fallback:'REJECT'},
        hq_ip:{pools:[],fail_closed:true,fast_recovery:true}};
      saved.intent.inbound={listeners:[],lan_allow:[]};
    }
    const untouched=JSON.parse(JSON.stringify(saved.intent));
    const expected=JSON.parse(JSON.stringify(saved.intent));
    const api=Api.createApiClient({invoke:async(m,p)=>{
      if (m==='intent_get') return saved;
      assert.equal(m,'intent_set');
      requests.push(JSON.parse(JSON.stringify(p)));
      return p.business_review.mode==='preview' ? reviewPage({issues:1,permission:true}) : {revision:5,sha256_prefix:'bbbbbbbbbbbb'};
    }});
    const draft=(await api.getIntent()).intent;
    if (which!=='empty-pool') {
      draft.service_routes.telegram='PROXY';
      expected.service_routes.telegram='PROXY';
    }
    if (which!=='telegram') {
      draft.sensitive.ai.fail_closed=false;
      expected.sensitive ||= {};
      expected.sensitive.ai={...expected.sensitive.ai,fail_closed:false,fallback:'PROXY'};
    }
    if (which==='mixed') {
      draft.business.rules[0].name=expected.business.rules[0].name='Telegram（个人）';
      draft.general.network_preset=expected.general.network_preset='weak';
      delete draft.general.disabled_rules;
      delete expected.general.disabled_rules;
      draft.subs[0].label=expected.airports[0].label='Named subscription';
    }
    const before=JSON.stringify(draft);
    const page=await api.previewBusiness(draft);
    const approval=approvePage(page,true);
    await api.setIntent(draft,false,approval);
    const common={base_revision:4,base_sha256_prefix:saved.sha256_prefix,intent:expected};
    assert.deepStrictEqual(requests,[{...common,business_review:{mode:'preview',offset:0}},
      {...common,business_review:approval}],which);
    assert.deepStrictEqual(saved.intent,untouched,which+' mutated the original read');
    assert.equal(JSON.stringify(draft),before,which+' mutated the draft');
  }
});

function savedPaths() {
  const saved=savedBusiness(), doc=saved.intent;
  doc.self_nodes=[
    {id:'edge',region:'HK',mode:'direct',via:null,node_ref:'node1'},
    {id:'a',region:'JP',mode:'relay',via:{front_group:'home'},node_ref:'node2'},
    {id:'b',region:'US',mode:'direct',via:null,node_ref:'node3'},
    {id:'c',region:'HK',mode:'relay',via:{airport:'s1',region:'JP'},node_ref:'node4'}];
  doc.front_groups=[{id:'home',members:['node:edge'],fallback:'reject',fast_recovery:false}];
  doc.self_pools=[
    {id:'pay',members:['a'],strategy:'fallback',label:'pay'},
    {id:'bulk',members:['b'],label:'bulk'},
    {id:'auto',members:[],auto:{region:'HK',exclude:['edge']},front:'standard'}];
  doc.exit_groups=[{id:'fixed',members:['pool:pay'],fail_closed:true,fast_recovery:true}];
  doc.sensitive={ai:{pools:['pay'],fail_closed:true,fallback:'REJECT',fast_recovery:false}};
  doc.business.rules[0].dedicated_exit='exit:fixed';
  doc.business.rules.push({id:'payment',owner:'chat',kind:'personal',template:'payment',confirmed:true,
    domain:'pay.chat.example',match:'exact',enabled:true,exit:'exit:fixed',dns:'pool:pay',strict:true,fallback:'REJECT'});
  doc.business.standalone[0].exit='exit:fixed';
  return saved;
}

test('pool, front and node edits preserve native paths, references and untouched failure policy',()=>{
  const {viewIntent,wireIntent}=load()._adapter;
  const doc=savedPaths().intent, base=viewIntent(doc,[]);
  const check=(name,edit)=>{
    const draft=structuredClone(base), expected=structuredClone(doc);
    edit(draft,expected);
    const before=structuredClone(draft);
    const actual=structuredClone(wireIntent(draft,doc,base));
    assert.deepStrictEqual(actual,expected,name);
    assert.deepStrictEqual(draft,before,name);
    assert.deepStrictEqual(doc,savedPaths().intent,name);
  };
  check('pool front only, same explicit label and implicit strategy',(d,w)=>{
    d.self_pools[1].strategy='fallback';
    d.self_pools[1].front_group=w.self_pools[1].front_group='home';
  });
  check('change front priority without changing shared members',(d,w)=>{
    d.front_groups[0].members.unshift('sub:s1:JP');
    w.front_groups[0].members.unshift('sub:s1:JP');
  });
  check('one pool member, another pool untouched',(d,w)=>{
    d.self_pools[1].nodes=['c'];
    w.self_pools[1].members=['c'];
  });
  check('explicit node edit takes precedence over the pool summary',(d,w)=>{
    d.self_pools[1].nodes=['c'];
    w.self_pools[1].members=['c'];
    d.self_nodes[3].via={role:'standard',region:'JP'};
    w.self_nodes[3].via={role:'standard',region:'JP'};
  });
  check('automatic selection stays declarative',(d,w)=>{
    d.self_pools[1].nodes=['a'];
    d.self_pools[1].auto={mode:'relay',exclude:['c']};
    w.self_pools[1].members=[];
    w.self_pools[1].auto={mode:'relay',exclude:['c']};
  });
  check('remove prior overrides when switching to an explicit selection',(d,w)=>{
    delete d.self_pools[2].auto;
    delete d.self_pools[2].front;
    d.self_pools[2].nodes=['a','b'];
    w.self_pools[2]={id:'auto',members:['a','b']};
  });
  check('deleting an unused node preserves all remaining references',(d,w)=>{
    d.self_pools[2].auto.region=w.self_pools[2].auto.region='JP';
    d.self_nodes.pop();
    w.self_nodes.pop();
  });
  check('a partial path draft does not delete unedited groups',(d,w)=>{
    delete d.front_groups;
    delete d.exit_groups;
    delete d.self_pools;
    d.self_nodes[3].label=w.self_nodes[3].label='JP';
  });
  for (const id of ['a','unknown']) {
    const draft=structuredClone(base);
    draft.self_nodes[0].id=id;
    assert.throws(()=>wireIntent(draft,doc,base),{code:'E_INVALID_PARAM'});
  }
});

test('pool upstream by role keeps a pinned relay region and reports it before saving',()=>{
  const {viewIntent,wireIntent,viaRisks}=load()._adapter, doc=savedPaths().intent;
  doc.self_pools[1].members=['c'];
  const base=viewIntent(doc,[]), draft=structuredClone(base), expected=structuredClone(doc);
  draft.self_pools[1].via='role:standard';
  expected.self_nodes[3].via={role:'standard',region:'JP'};
  assert.deepStrictEqual(structuredClone(wireIntent(draft,doc,base)),expected);
  assert.deepStrictEqual(structuredClone(viaRisks(draft,doc,base)),[
    {node:'c',label:'c',region:'JP',role:'',to:'role:standard'}]);
});

test('rebind an exit across review, lookup and confirmed save, retaining strict DNS and hidden declarations',async()=>{
  const saved=savedPaths(), expected=structuredClone(saved.intent), calls=[];
  const api=load().createApiClient({invoke:async(m,p)=>{
    if(m==='intent_get')return saved;
    calls.push([m,structuredClone(p)]);
    if(m==='network_review')return {preview:{business:{first:'payment',exit:'exit:next'}}};
    assert.equal(m,'intent_set');
    return p.business_review.mode==='preview'?reviewPage({permission:true,issues:1}):{revision:5,sha256_prefix:'aaaaaaaaaaaa'};
  }});
  const draft=(await api.getIntent()).intent;
  assert.ok(!JSON.stringify(draft).includes('node_ref'));
  draft.front_groups.push({id:'spare',members:['node:b'],fallback:'reject'});
  draft.self_pools.push({id:'replacement',nodes:['a'],front_group:'spare',strategy:'fallback'});
  draft.exit_groups=[{id:'next',members:['pool:replacement'],fail_closed:true,fast_recovery:true}];
  expected.front_groups.push({id:'spare',members:['node:b'],fallback:'reject'});
  expected.self_pools.push({id:'replacement',members:['a'],front_group:'spare'});
  expected.exit_groups=[{id:'next',members:['pool:replacement'],fail_closed:true,fast_recovery:true}];
  for(const b of [draft.business,expected.business]){
    b.rules[0].dedicated_exit='exit:next';
    b.rules[3].exit='exit:next';
    b.rules[3].dns='pool:replacement';
    b.standalone[0].exit='exit:next';
  }
  const snap=structuredClone(draft);
  const page=await api.previewBusiness(draft);
  await api.review('pay.chat.example',draft);
  await assert.rejects(api.setIntent(draft,false,approvePage(page)),{code:'E_VALIDATION'});
  const altered=structuredClone(draft);
  altered.front_groups[1].fallback='direct';
  await assert.rejects(api.setIntent(altered,false,approvePage(page,true)),{code:'E_CONFLICT'});
  await api.setIntent(draft,false,approvePage(page,true));
  assert.deepStrictEqual(calls.map(c=>c[0]),['intent_set','network_review','intent_set']);
  for(const [,p] of calls)assert.deepStrictEqual(p.intent||p.draft,expected);
  assert.deepStrictEqual(calls[2][1],{...calls[0][1],business_review:approvePage(page,true)});
  assert.deepStrictEqual(saved,savedPaths());
  assert.deepStrictEqual(draft,snap);
});

test('outage previews are isolated, bounded and tied to the selected business',async()=>{
  const saved=savedPaths(), target='pool:bulk', sent=[];
  const domain='call.audit.example', failures=['node:edge>node:a'];
  Object.assign(saved.intent.business.rules.find(r=>r.id==='call'),{owner:'voice',exit:target,domain,
    enabled:true,dns:'DIRECT',match:'exact',fallback:'REJECT'});
  const projection={state:'paths',count:1,paths:[{front:'node:edge',landing:'node:a'}]};
  const simulation={domain,exit:target,action:'reject',dns:'DIRECT',first:'call',owner:'voice',kind:'personal',
    dns_source:'independent',dns_path:null,path:null,dns_allowed:false,reason:'paths_unavailable'};
  let reply={simulation,faults:failures,groups:9,limit:64};
  const page=reviewPage({permission:false,issues:0});
  const api=load().createApiClient({invoke:async(m,p)=>{
    if(m==='intent_get')return saved;
    assert.equal(m,'intent_set');
    sent.push(structuredClone(p.business_review));
    return {...page,path_review:{target,previous:target,expanded:false,saved:projection,draft:projection,...reply}};
  }});
  const d=(await api.getIntent()).intent, ask=()=>api.inspectPaths(d,target,undefined,{domain,failures});
  assert.deepStrictEqual((await ask()).paths.simulation,simulation);
  assert.deepStrictEqual(sent[0],{mode:'preview',path_target:target,path_domain:domain,path_failures:failures});
  await assert.rejects(api.setIntent(d,false,approvePage(page,true)),{code:'E_CONFLICT'});
  for(const x of [{domain:'another.example'},{first:''},{dns_allowed:true},{exit:'PROXY'},{kind:'builtin'},
    {path:projection.paths[0]}, {dns_path:projection.paths[0]}, {dns_source:'standalone'},
    {path_selection:'url-test'}, {dns_selection:'select'}]){
    reply.simulation={...simulation,...x};
    await assert.rejects(ask(),{code:'E_MALFORMED'},JSON.stringify(x));
  }
  reply.simulation=simulation;
  reply.faults=[];
  await assert.rejects(ask(),{code:'E_MALFORMED'});
  reply.simulation={...simulation,first:'',owner:'',domain:'',dns:'',kind:'',dns_source:''};
  assert.equal((await api.inspectPaths(d,target,undefined,{failures:[]})).paths.simulation.dns_allowed,false);
  reply.simulation.dns_selection='url-test';
  await assert.rejects(api.inspectPaths(d,target,undefined,{failures:[]}),{code:'E_MALFORMED'});
  const n=sent.length;
  for(const down of [['a','a'],Array.from({length:17},(_,i)=>String(i))])
    await assert.rejects(api.inspectPaths(d,target,undefined,{failures:down}),{code:'E_INVALID_PARAM'});
  assert.equal(sent.length,n);
});

test('path inspection uses the same wire draft without creating or consuming a confirmation',async()=>{
  const saved=savedPaths(), expected=structuredClone(saved.intent), requests=[];
  const previous='exit:fixed', target='pool:bulk';
  const paths={target,previous,expanded:true,
    saved:{state:'paths',count:1,paths:[{front:'node:edge',landing:'node:a'}]},
    draft:{state:'paths',count:1,paths:[{landing:'node:b'}]}};
  const page=reviewPage({permission:true,issues:1});
  let response=paths;
  const api=load().createApiClient({invoke:async(m,p)=>{
    if(m==='intent_get')return saved;
    assert.equal(m,'intent_set');
    requests.push(structuredClone(p));
    if(p.business_review.path_target)return {...page,path_review:response};
    return p.business_review.mode==='preview'?page:{revision:5,sha256_prefix:'aaaaaaaaaaaa'};
  }});
  const d=(await api.getIntent()).intent;
  d.business.rules[3].exit=expected.business.rules[3].exit=target;
  const inspection=await api.inspectPaths(d,target,previous);
  assert.deepStrictEqual(inspection.paths,paths);
  assert.equal(inspection.permission,true);
  assert.deepStrictEqual(requests[0].business_review,{mode:'preview',path_target:target,path_previous:previous});
  await assert.rejects(api.setIntent(d,false,approvePage(page,true)),{code:'E_CONFLICT'});
  const ticket=await api.previewBusiness(d);
  for(const bad of [{...paths,previous:target},{...paths,draft:{state:'paths',count:1,paths:[]}}]){
    response=bad;
    await assert.rejects(api.inspectPaths(d,target,previous),{code:'E_MALFORMED'});
  }
  response=paths;
  await api.inspectPaths(d,target,previous);
  await api.setIntent(d,false,approvePage(ticket,true));
  assert.equal(requests.length,6);
  for(const p of requests)assert.deepStrictEqual(p.intent,expected);
  assert.deepStrictEqual(requests.at(-1).business_review,approvePage(ticket,true));
});

async function retainedDraft(saved){
  const expected=structuredClone(saved.intent), sent=[];
  const api=load().createApiClient({invoke:async(m,p)=>{
    if(m==='intent_get')return saved;
    assert.equal(m,'intent_set');
    sent.push(structuredClone(p.intent));
    return p.business_review.mode==='preview'?reviewPage({base:p.base_revision}):{revision:p.base_revision+1,sha256_prefix:'aaaaaaaaaaaa'};
  }});
  const d=(await api.getIntent()).intent;
  async function save(){
    const snapshot=structuredClone(d);
    const page=await api.previewBusiness(d);
    await api.setIntent(d,false,approvePage(page));
    assert.deepStrictEqual(sent.splice(0),[expected,expected]);
    assert.deepStrictEqual(d,snapshot);
  }
  return {api,d,expected,save};
}

test('a retained membership draft must not rewrite its replacement node on the next business-only save',async()=>{
  const {d,expected,save}=await retainedDraft(savedPaths());
  d.self_pools[1].nodes=['a'];
  expected.self_pools[1].members=['a'];
  for(const name of ['', '新业务名称']){
    if(name)d.business.rules[0].name=expected.business.rules[0].name=name;
    await save();
  }
});

test('retained subscription priorities cannot override a normalized order after adding a peer',async()=>{
  for(const priority of [7,2]){
    const saved=savedBusiness();
    saved.intent.airports[0].priority=priority;
    const {d,expected,save}=await retainedDraft(saved);
    d.subs.push({id:'s2',label:'s2',role:'standard',priority:2,regions:[],subscription_ref:'url2'});
    expected.airports[0].priority=1;
    expected.airports.push({id:'s2',role:'standard',priority:2,subscription_ref:'url2'});
    await save();
    assert.equal(d.subs[0].priority,priority);
    d.business.preset=expected.business.preset='dedicated';
    await save();
    d.subs[0].label=expected.airports[0].label='Main';
    await save();
    d.sub_primary='s2';
    expected.airports.reverse().forEach((s,i)=>s.priority=i+1);
    await save();
    d.business.preset=expected.business.preset='balanced';
    await save();
  }
});

test('pending pool changes affect retained members only, never an added payment node',async()=>{
  const saved=savedPaths(), doc=saved.intent;
  doc.self_nodes=[
    {id:'n1',region:'HK',mode:'direct',via:null,node_ref:'r1'},
    {id:'n2',region:'JP',mode:'relay',via:{front_group:'home'},node_ref:'r2'},
    {id:'edge',region:'US',mode:'direct',via:null,node_ref:'r3'}];
  doc.self_pools=[{id:'bulk',members:['n1']},{id:'pay',members:['n2']}];
  doc.business.standalone[0].exit='pool:pay';
  const {api,d,expected,save}=await retainedDraft(saved);
  const base=structuredClone(d), pool=d.self_pools[0];
  pool.mode='relay';
  pool.via='role:standard';
  pool.nodes.push('n2');
  expected.self_pools[0].members.push('n2');
  Object.assign(expected.self_nodes[0],{mode:'relay',via:{role:'standard'}});
  const projected=structuredClone(api.routeView(d,base).self_nodes);
  assert.deepStrictEqual(projected[0].via,{role:'standard'});
  assert.deepStrictEqual(projected[1],base.self_nodes[1]);
  assert.equal(api.viaRisks(d).length,0);
  await save();
  const retained=structuredClone(d);
  d.self_nodes[1].label=expected.self_nodes[1].label='Payment';
  pool.label=expected.self_pools[0].label='Bulk';
  assert.deepStrictEqual(structuredClone(api.routeView(d,retained).self_nodes[0].via),{role:'standard'});
  await save();
  pool.via='s1';
  expected.self_nodes[0].via={airport:'s1'};
  await save();
  pool.nodes.shift();
  expected.self_pools[0].members.shift();
  pool.mode='direct';
  delete pool.via;
  await save();
});

test('pool relay edits and their warnings cover the same retained, unshared nodes',()=>{
  const {viewIntent,wireIntent,viaRisks}=load()._adapter, doc=savedPaths().intent;
  doc.self_nodes[1].via={airport:'s1',region:'SG'}; // also in the payment pool
  Object.assign(doc.self_nodes[2],{mode:'relay',via:{airport:'s1',region:'US'}});
  doc.self_pools[1].members=['a','c','edge']; // edge is a front group member
  const base=viewIntent(doc,[]), d=structuredClone(base), expected=structuredClone(doc);
  const pool=d.self_pools[1];
  pool.mode='relay';
  pool.via='role:standard';
  pool.nodes.push('b');
  expected.self_pools[1].members.push('b');
  expected.self_nodes[3].via={role:'standard',region:'JP'};
  assert.deepStrictEqual(structuredClone(viaRisks(d,doc,base)),[
    {node:'c',label:'c',region:'JP',role:'',to:'role:standard'}]);
  assert.deepStrictEqual(structuredClone(wireIntent(d,doc,base)),expected);
  pool.nodes.splice(1,1);
  expected.self_pools[1].members.splice(1,1);
  expected.self_nodes[3]=doc.self_nodes[3];
  assert.equal(viaRisks(d,doc,base).length,0);
  assert.deepStrictEqual(structuredClone(wireIntent(d,doc,base)),expected);
});

test('subscription removal requires an explicit rebind and leaves a shared payment front and DNS intact',async()=>{
  const saved=savedPaths(), doc=saved.intent, sent=[];
  doc.airports=['a','b'].map((id,i)=>({id,priority:i+1,role:'standard',subscription_ref:'url'+id}));
  doc.self_nodes=[
    {id:'n1',region:'HK',mode:'relay',via:{airport:'a',region:'JP'},node_ref:'r1'},
    {id:'n2',region:'JP',mode:'relay',via:{front_group:'home'},node_ref:'r2'},
    {id:'edge',region:'US',mode:'direct',via:null,node_ref:'r3'}];
  doc.self_pools=[{id:'mixed',members:['n1','n2']},{id:'pay',members:['n2']}];
  doc.business.standalone[0].exit='pool:pay';
  const api=load().createApiClient({invoke:async(m,p)=>{
    if(m==='intent_get')return saved;
    assert.equal(m,'intent_set');
    sent.push(structuredClone(p.intent));
    return p.business_review.mode==='preview'?reviewPage({issues:1,permission:true}):{revision:5,sha256_prefix:'aaaaaaaaaaaa'};
  }});
  const d=(await api.getIntent()).intent, before=structuredClone(d);
  assert.equal(d.self_pools[0].via,'a');
  // Exercise the actual button listener with the production save adapter.
  const page=fs.readFileSync(path.join(P.PKG,'assets','page-routes.js'),'utf8');
  const binding=page.match(/H\.all\('\.btn-del-ap'\)[\s\S]*?\n    \}\)\);/);
  assert.ok(binding);
  let click, message, english=false;
  const button={dataset:{idx:'0'},addEventListener:(_,fn)=>{click=fn;}};
  vm.runInNewContext(binding[0],{H:{api,all:()=>[button],biz05:{canEdit:()=>true}},S:{draft:d},d,
    usesSub:()=>false,memberUsed:()=>false,frontInUse:()=>false,render:()=>{},showError:e=>{throw e;},
    lt:(zh,en)=>english?en:zh,toast:m=>{message=m;}});
  click();
  assert.match(message,/中转上游.*n1/);
  english=true;
  click();
  assert.match(message,/relay upstream.*n1/);
  assert.deepStrictEqual(d,before);
  assert.equal(sent.length,0);
  d.self_nodes[0].via.upstream='b';
  click();
  assert.deepStrictEqual(d.subs.map(s=>s.id),['b']);
  assert.equal(d.sub_primary,'b');
  assert.deepStrictEqual(d.self_nodes[1],before.self_nodes[1]);
  const ticket=await api.previewBusiness(d);
  await api.setIntent(d,false,approvePage(ticket,true));
  const expected=structuredClone(doc);
  expected.airports.shift();
  expected.self_nodes[0].via.airport='b';
  assert.deepStrictEqual(sent,[expected,expected]);
});

test('subscription references follow pending pool edits, final role relays and isolated nodes',async()=>{
  const saved=savedPaths(), doc=saved.intent;
  doc.airports.push({id:'s2',role:'standard',priority:8,subscription_ref:'url2'});
  doc.self_pools[1].members=['c'];
  const api=load().createApiClient({invoke:async()=>saved});
  const d=(await api.getIntent()).intent;
  assert.equal(api.nodeUsingSubscription(d,'s2'),'');
  d.self_pools[1].via='s2';
  assert.equal(api.nodeUsingSubscription(d,'s2'),'c');
  assert.equal(api.nodeUsingSubscription(d,'s1'),'');
  d.self_pools.splice(1);
  assert.equal(api.nodeUsingSubscription(d,'s1'),'c');
  d.self_nodes[3].via={role:'standard'};
  assert.equal(api.nodeUsingSubscription(d,'s1'),'');
  d.subs.pop();
  assert.equal(api.nodeUsingSubscription(d,'s1'),'c');
  d.self_nodes[3].via={front_group:'home'};
  assert.equal(api.nodeUsingSubscription(d,'s1'),'');
});

test('editing a subscription or removing a peer preserves sparse priority, filter and native ordering',()=>{
  const {viewIntent,wireIntent}=load()._adapter;
  const doc=savedBusiness().intent;
  doc.airports.push({id:'s2',role:'standard',priority:3,subscription_ref:'url2',label:'Second'});
  const base=viewIntent(doc,[]), edit=JSON.parse(JSON.stringify(base));
  assert.equal(edit.subs[0].id,'s2');
  edit.subs[1].role='low_cost';
  assert.deepStrictEqual(JSON.parse(JSON.stringify(wireIntent(edit,doc,base).airports)),
    [{...doc.airports[0],role:'low_cost'},doc.airports[1]]);
  edit.subs.shift();
  edit.sub_primary='s1';
  edit.subs[0].role='standard';
  assert.deepStrictEqual(JSON.parse(JSON.stringify(wireIntent(edit,doc,base).airports)),[doc.airports[0]]);
});

test('first install preview uses one create-only batch and never replays it as an unreviewed save',async()=>{
  const Api=load(), input={id:'a',ref:'s_url',url:'https://first.example.invalid',label:'Home',business:{preset:'blank',rules:[]}};
  const blank={present:false,valid:true,revision:0,intent:null,secrets_meta:[]};
  const u=fakeUbus((sid,obj,m,p)=>{
    if(m==='intent_get')return H(blank);
    if(m==='secret_batch')return H(p.business_review?.mode==='preview'?reviewPage({base:0,changes:0}):{ok:true,revision:1});
    return {result:[3]};
  });
  const client=Api.createApiClient(Api.createRpcTransport({fetch:u.fetch,session:()=> 'host'}));
  await assert.rejects(client.previewInitial(input),{code:'E_CONFLICT'});
  assert.equal((await client.getIntent()).intent.business.preset,'balanced');
  const page=await client.previewInitial(input);
  assert.equal(u.calls.length,2);
  assert.ok(!JSON.stringify(page).includes(input.url));
  const sent=u.calls[1].body.params[3];
  assert.deepStrictEqual(sent,{items:[{ref:'s_url',type:'url',value:input.url}],
    initial:{schema_version:5,airports:[{id:'a',role:'standard',priority:1,subscription_ref:'s_url',label:'Home'}],
      business:input.business},business_review:{mode:'preview',offset:0}});
  await assert.rejects(client.createIntent({...input,label:'changed'},approvePage(page)),{code:'E_CONFLICT'});
  await client.createIntent(input,approvePage(page));
  assert.deepStrictEqual(u.calls[2].body.params[3],{...sent,business_review:approvePage(page)});
  await assert.rejects(client.previewInitial(input),{code:'E_CONFLICT'});
  assert.equal(u.calls.length,3);
});

test('self-hosted first setup uses one reviewed pair and preserves occupied references', async () => {
  const Api=load(), clientInput={type:'node',ref:'node_a_2',label:'Local (A)',region:'HK',
    fields:{protocol:'anytls',server:'192.0.2.4',port:'443',password:'TEST-ONLY'},
    business:{preset:'balanced',rules:[]}};
  const blank={present:false,valid:true,revision:0,intent:null,secrets_meta:[{type:'node',ref:'node_a'}]};
  const u=fakeUbus((sid,obj,m,p)=>{
    if(m==='intent_get')return H(blank);
    if(m==='secret_batch')return H(p.business_review?.mode==='preview'?reviewPage({base:0,changes:0}):{ok:true,revision:1});
    return {result:[3]};
  });
  const api=Api.createApiClient(Api.createRpcTransport({fetch:u.fetch,session:()=> 'host'}));
  await api.getIntent();
  await assert.rejects(api.previewInitial({...clientInput,ref:'node_a'}),{code:'E_CONFLICT'});
  await assert.rejects(api.createIntent(clientInput),{code:'E_CONFLICT'});
  const page=await api.previewInitial(clientInput), sent=u.calls[1].body.params[3];
  assert.deepStrictEqual(sent.items,[{type:'node',ref:'node_a_2',fields:clientInput.fields}]);
  assert.deepStrictEqual(sent.initial,{schema_version:5,airports:[],business:clientInput.business,
    self_nodes:[{id:'n1',label:'Local (A)',region:'HK',mode:'direct',via:null,node_ref:'node_a_2'}],
    self_pools:[{id:'fixed',members:['n1']}],general:{default_landing_pool:'fixed'}});
  const approval=approvePage(page);
  await assert.rejects(api.createIntent({...clientInput,region:'JP'},approval),{code:'E_CONFLICT'});
  await api.createIntent(clientInput,approval);
  await assert.rejects(api.createIntent(clientInput,approval),{code:'E_CONFLICT'});
  assert.equal(u.calls.length,3);
  assert.deepStrictEqual(u.calls[2].body.params[3],{...sent,business_review:approval});
});

test('malformed, old, stale and blocked business replies never grant confirmation',async()=>{
  const Api=load(),good=reviewPage(), b=good.business_review;
  let reply, writes=0;
  const client=Api.createApiClient({invoke:async(m,p)=>{
    if(m==='intent_get') return savedBusiness();
    if(p.business_review?.mode!=='preview') writes++;
    return reply;
  }});
  const draft=(await client.getIntent()).intent;
  for(const bad of [{revision:5},null,{...good,public_switch:true},{...good,page_size:0},{...good,offset:1},
    {...good,defaults_after:null},{...good,issue_count:2},{...good,change_count:0},
    {...good,business_review:{...b,checked:0}},{...good,business_review:{...b,changes:[{}]}},
    {...good,business_review:{...b,fingerprint:'bad'}},{...good,business_review:{...b,blocked:'false'}},
    {...good,issue_count:1,business_review:{...b,issues:[{severity:'block',code:'TEST',target:'x'}]}}]){
    reply=good;await client.previewBusiness(draft);
    reply=bad;await assert.rejects(client.previewBusiness(draft),{code:'E_MALFORMED'});
    await assert.rejects(client.setIntent(draft,false,approvePage(good)),{code:'E_CONFLICT'});
  }
  for(const offset of [-1,1,'16',Number.MAX_SAFE_INTEGER+1])
    await assert.rejects(client.previewBusiness(draft,offset),{code:'E_INVALID_PARAM'});
  reply=reviewPage({blocked:true,issues:1});await client.previewBusiness(draft);
  await assert.rejects(client.setIntent(draft,false,approvePage(reply,true)),{code:'E_VALIDATION'});
  reply=reviewPage({changes:0,issues:17});await client.previewBusiness(draft);
  reply=reviewPage({changes:0,issues:17,offset:16,fp:'b'});
  await assert.rejects(client.previewBusiness(draft,16),{code:'E_CONFLICT'});
  await assert.rejects(client.setIntent(draft,false,approvePage(good)),{code:'E_CONFLICT'});
  await client.getIntent();
  reply=reviewPage({base:3});
  await assert.rejects(client.previewBusiness(draft),{code:'E_CONFLICT'});
  await assert.rejects(client.setIntent(draft),{code:'E_CONFLICT'});
  assert.equal(writes,0);
});

test('session.access probes use exact ACL methods and a changed host cannot submit a prior review',async()=>{
  const Api=load();
  let host='host-a', access=OK({access:false});
  const u=fakeUbus((sid,obj,m,p)=>{
    if(obj==='session' && m==='access')return access;
    if(m==='intent_get')return H(savedBusiness());
    if(m==='intent_set' && p.business_review?.mode==='preview')return H(reviewPage());
    return {result:[6]};
  });
  const client=Api.createApiClient(Api.createRpcTransport({fetch:u.fetch,session:()=>host}));
  assert.equal(await client.canSaveBusiness(),false);
  access=OK({access:true});
  assert.equal(await client.canSaveBusiness(true),true);
  for(const [i,method] of ['intent_set','secret_batch'].entries())
    assert.deepStrictEqual(u.calls[i].body.params,['host-a','session','access',{scope:'ubus',object:'homenet',function:method}]);
  for(const result of [OK({access:'false'}),{result:[6]},DENIED]){
    access=result;assert.equal(await client.canSaveBusiness(),null);
  }
  const draft=(await client.getIntent()).intent;
  const page=await client.previewBusiness(draft);
  const n=u.calls.length;
  host='host-b';
  await assert.rejects(client.setIntent(draft,false,approvePage(page)),{code:'E_CONFLICT'});
  await assert.rejects(client.previewBusiness(draft),{code:'E_CONFLICT'});
  await assert.rejects(client.review('chat.example',draft),{code:'E_CONFLICT'});
  assert.equal(u.calls.length,n);
  assert.equal(await Api.createApiClient({kind:'rest',isAuthed:()=>true}).canSaveBusiness(),true);
  assert.equal(await Api.createApiClient({kind:'other'}).canSaveBusiness(),null);
});

test('late replies, modified inputs and new reads invalidate only the affected business review',async()=>{
  const Api=load(), queue=[];
  const client=Api.createApiClient({invoke:async(m,p)=>{
    if(m==='intent_get')return savedBusiness();
    if(p.business_review?.mode==='confirm')return {revision:5,sha256_prefix:'aaaaaaaaaaaa'};
    return new Promise(resolve=>queue.push(resolve));
  }});
  const a=(await client.getIntent()).intent, b=JSON.parse(JSON.stringify(a));
  b.business.preset='dedicated';
  const old=client.previewBusiness(a), fresh=client.previewBusiness(a), other=client.previewBusiness(b);
  queue[1](reviewPage());const page=await fresh;
  queue[0](reviewPage({fp:'b'}));await assert.rejects(old,{code:'E_CONFLICT'});
  queue[2](reviewPage({fp:'c'}));await other;
  const changed=client.previewBusiness(b);
  b.business.rules[0].name='Edited during preview';
  queue[3](reviewPage({fp:'d'}));await assert.rejects(changed,{code:'E_CONFLICT'});
  await client.setIntent(a,false,approvePage(page));
  const after=(await client.getIntent()).intent;
  const pending=client.previewBusiness(after);
  await client.getIntent();
  queue[4](reviewPage());await assert.rejects(pending,{code:'E_CONFLICT'});
  await assert.rejects(client.setIntent(after,false,approvePage(page)),{code:'E_CONFLICT'});
});

test('ACL rejection never falls back to a write and account changes discard an initial preview',async()=>{
  const Api=load();
  let host='one', prompts=0, deny=true;
  const input={id:'a',ref:'a_url',url:'https://initial.example.invalid'};
  const u=fakeUbus((sid,obj,m,p)=>{
    if(m==='intent_get')return H({present:false,valid:true,revision:0,intent:null,secrets_meta:[]});
    if(m==='secret_batch' && p.business_review?.mode==='preview')return deny?{result:[6]}:H(reviewPage({base:0,changes:0}));
    return {result:[3]};
  });
  const client=Api.createApiClient(Api.createRpcTransport({fetch:u.fetch,session:()=>host}),{onAuthRequired:()=>{prompts++;}});
  await client.getIntent();
  await assert.rejects(client.previewInitial(input),{code:'E_DENIED'});
  assert.equal(prompts,0);
  deny=false;
  const request=client.previewInitial(input);
  host='two';
  await assert.rejects(request,{code:'E_CONFLICT'});
  await assert.rejects(client.createIntent(input),{code:'E_CONFLICT'});
  assert.equal(u.calls.length,3);
  assert.equal(u.calls.filter(c=>c.body.params[3].business_review?.mode==='preview').length,2);
});

test('review confirmation is consumed on a failed save and never replayed after login',async()=>{
  const Api=load();
  for (const code of ['E_CONFLICT','E_AUTH','E_TRANSPORT','E_MALFORMED']) {
    let writes=0,prompts=0;
    const client=Api.createApiClient({invoke:async(m,p)=>{
      if(m==='intent_get')return savedBusiness();
      if(p.business_review?.mode==='preview')return reviewPage();
      writes++;
      if(code==='E_MALFORMED')return reviewPage();
      throw new Api.ApiError(code);
    }},{onAuthRequired:async()=>{prompts++;}});
    const draft=(await client.getIntent()).intent;
    const confirm=approvePage(await client.previewBusiness(draft));
    await assert.rejects(client.setIntent(draft,false,confirm),{code});
    await assert.rejects(client.setIntent(draft,false,confirm),{code:'E_CONFLICT'});
    assert.equal(writes,1);
    assert.equal(prompts,code==='E_AUTH'?1:0);
  }
});

test('private task RPC is session bound and never retries or forwards other actions', async()=>{
  const Api=load(), id='t-20260101T010101Z-1234abcd';
  let sid='one',deny=false;
  const u=fakeUbus((s,o,k,a)=>{
    if(o==='session')return OK({access:!deny||a.function!=='public_result'});
    if(k==='public_result')return H({ok:true,method:k,task_id:id+'0',outcome:{}});
    if(k==='task_start_public'&&a.request.action==='apply_saved')return {result:[6]};
    return H({ok:true,method:k,task_id:id,action:'public'});
  });
  const api=Api.createApiClient(Api.createRpcTransport({session:()=>sid,fetch:u.fetch}),{});
  const session=api.planSession(), call=(k,a)=>api.planCall(session,k,a);
  assert(await api.planAccess());deny=true;assert.equal(await api.planAccess(),false);
  const n=u.calls.length;
  for(const action of ['release','restore_history','rollback_predecessor','resume_http','apply','make_room','rotate_cut'])
    await assert.rejects(call('task_start_public',{action}),{code:'E_INVALID_PARAM'});
  await assert.rejects(call('task_status','bad'),{code:'E_INVALID_PARAM'});
  assert.equal(n,u.calls.length);
  for (const action of ['read','preview','save','review','approve','review_grant','activate','cancel','revoke','review_withdraw','withdraw','history','preview_history','preview_predecessor']) {
    await call('task_start_public',{action});
    assert.deepEqual(u.calls.at(-1).body.params[3],{request:{action}});
  }
  for(const action of ['restore_history','rollback_predecessor']){
    const request={action,generation_id:'historic',head:'0'.repeat(64),challenge:'1'.repeat(64),
      fingerprint:'2'.repeat(64),confirm:true,window_confirmed:true};
    const before=u.calls.length;
    for(const key of Object.keys(request))
      await assert.rejects(call('task_start_public',{...request,[key]:undefined}),{code:'E_INVALID_PARAM'});
    await call('task_start_public',request);
    assert.equal(u.calls.length,before+1);
    assert.deepEqual(u.calls.at(-1).body.params[3],{request});
  }
  await assert.rejects(call('public_result',id),{code:'E_MALFORMED'});
  sid='two';
  await assert.rejects(call('task_status',id),{code:'E_AUTH'});
  const len=u.calls.length;
  await assert.rejects(api.planCall(api.planSession(),'task_start_public',{action:'apply_saved'}),{code:'E_DENIED'});
  assert.equal(u.calls.length,len+1);
});

test('a confirmed subscription normalization is visible immediately and survives the next editor',async()=>{
  const saved=savedBusiness(), sent=[];
  const api=load().createApiClient({invoke:async(m,p)=>{
    if(m==='intent_get')return saved;
    sent.push(structuredClone(p));
    if(p.business_review.mode==='preview')return reviewPage({base:saved.revision});
    saved.intent={...structuredClone(p.intent),revision:5};
    saved.revision=5;
    saved.sha256_prefix='bbbbbbbbbbbb';
    return {revision:saved.revision,sha256_prefix:saved.sha256_prefix};
  }});
  const draft=(await api.getIntent()).intent;
  draft.subs.push({id:'s2',label:'s2',role:'standard',priority:2,regions:[],subscription_ref:'url2'});
  const approval=approvePage(await api.previewBusiness(draft));
  const accepted=(await api.setIntent(draft,false,approval,true)).intent;
  const priorities=view=>Array.from(view.subs,x=>x.priority);
  assert.deepEqual(priorities(draft),[7,2]);
  assert.deepEqual(priorities(accepted),[1,2]);
  assert.equal(api.savedStamp(),'5-bbbbbbbbbbbb');
  assert.deepEqual(structuredClone((await api.getIntent()).intent),structuredClone(accepted));
  accepted.business.rules[0].name='Edited';
  await api.previewBusiness(accepted);
  assert.deepEqual(sent.at(-1).intent.airports.map(x=>x.priority),[1,2]);
  assert.equal(sent.at(-1).base_revision,5);
});

test('editor inspection tolerates an identical read already in flight, never grants save permission',async()=>{
  for(const outcome of ['same','revision','digest','offline']){
    const saved=savedBusiness();
    let read,finish,inspections=0;
    const client=load().createApiClient({invoke:async(m,p)=>{
      if(m==='intent_get')return read || saved;
      assert.equal(m,'intent_set');
      assert.deepEqual(structuredClone(p.business_review),{mode:'preview'});
      inspections++;
      return new Promise(r=>{finish=r});
    }});
    const draft=(await client.getIntent()).intent;
    draft.business.rules[0].name='Edited';
    let deliver,fail;
    read=new Promise((resolve,reject)=>{deliver=resolve;fail=reject});
    const loading=client.getIntent();
    const inspecting=client.inspectPaths(draft);
    if(outcome==='offline'){
      fail(Error('offline'));
      await assert.rejects(loading);
    }else{
      const latest=structuredClone(saved);
      if(outcome==='revision')latest.revision=latest.intent.revision=5;
      if(outcome==='digest')latest.sha256_prefix='aaaaaaaaaaaa';
      deliver(latest);
      await loading;
    }
    finish(reviewPage());
    if(outcome==='same')assert.equal((await inspecting).blocked,false);
    else await assert.rejects(inspecting,{code:'E_CONFLICT'});
    await assert.rejects(client.setIntent(draft,false,approvePage(reviewPage())),{code:'E_CONFLICT'});
    assert.equal(inspections,1);
  }
});

test('probe retry needs an unambiguous dead RPC session and its own authorization',async()=>{
  for(const reason of ['expired','stopped','missing','unverified','transport','acl','business']){
    let attempts=0, prompts=0, checks=0, authorized=false;
    const Api=load(), u=fakeUbus((sid,obj,m)=>{
      if(m==='login')return OK({ubus_rpc_session:prompts?'S2':'S1'});
      if(m==='access'){
        if(reason==='unverified')throw Error('offline');
        return reason==='acl'?OK({access:false}):DENIED;
      }
      assert.equal(m,'task_start_probe');attempts++;
      if(reason==='transport')throw Error('no receipt');
      if(reason==='business')return H({ok:false,code:'E_AUTH'});
      return attempts===1?DENIED:H({ok:true,method:m,action:'probe',state:'queued',
        accepted_at:'2026-01-01T00:00:00Z',task_id:'t-20260101T000000Z-00000001'});
    });
    const transport=Api.createRpcTransport({fetch:u.fetch});
    const api=Api.createApiClient(transport,{onAuthRequired:async()=>{
      prompts++;await api.login('root','pw');return {next:api.planSession()};
    }});
    await api.login('root','pw');
    const first=api.planSession();
    const result=api.startTask('task_start_probe',{},reason==='missing'?undefined:(fresh,old)=>{
      checks++;
      authorized=reason==='expired'&&old===first&&fresh.next===api.planSession()&&fresh.next!==first;
      return authorized;
    });
    if(reason==='expired')assert.equal((await result).ok,true);
    else await assert.rejects(result);
    assert.equal(attempts,authorized?2:1,reason);
    assert.equal(checks,['expired','stopped'].includes(reason)?1:0,reason);
  }
});

test('expired writes are never replayed, even if the re-login hook returns a fresh identity',async()=>{
  for(const method of ['task_start_sync','task_start_apply','task_start_rollback','task_start_public',
    'intent_set','secret_set','secret_batch','secret_delete','inbound_rotate','web_config_set','nezha_import']){
    let seen=0, prompts=0;
    const Api=load(),u=fakeUbus((sid,obj,m)=>{
      if(m==='login')return OK({ubus_rpc_session:prompts?'S2':'S1'});
      if(m==='access')return DENIED;
      assert.equal(m,method);seen++;
      return DENIED;
    });
    const api=Api.createApiClient(Api.createRpcTransport({fetch:u.fetch}),{
      onAuthRequired:async()=>{prompts++;await api.login('root','pw');return true;}
    });
    await api.login('root','pw');
    // Both paths share the same method-level replay gate.
    const req=method.startsWith('task_') ? api.startTask(method,{},()=>true) : api.query(method,{});
    await assert.rejects(req,{code:'E_AUTH'});
    assert.equal(seen,1,method);
    assert.equal(prompts,1);
  }
});

test('saved review maps subscription section IDs only, including repeated private receipt reads', async () => {
  const Api=load(), task_id='t-20260101T010101Z-1234abcd';
  const personal={saved_revision:2, business_review:{issues:[{target:'airports'}]}};
  const outcome={personal, fingerprint:'abc', challenge:'def', saved_revision:3,
    comparison:{changes:[{domain:'airports.example',label:'airports'}]}};
  const u=fakeUbus((s,o,method)=>H({ok:true,method,task_id,outcome}));
  const api=Api.createApiClient(Api.createRpcTransport({session:()=>'one',fetch:u.fetch}),{});
  const read=()=>api.planCall(api.planSession(),'public_result',task_id);
  const sections=['credentials','general','business','airports','self_nodes','self_pools','front_groups',
    'exit_groups','service_routes','custom_rules','sensitive','inbound'];
  for(const keys of [['airports'],sections,['self_nodes'],null,[]]){
    personal.changed_sections=keys;
    const full=JSON.stringify(outcome);
    for(let i=0;i<2;i++){
      const view=(await read()).outcome;
      assert.equal(JSON.stringify(view),JSON.stringify({...outcome,personal:{...personal,
        changed_sections:keys&&keys.map(k=>k==='airports'?'subs':k)}}));
      assert.equal(JSON.stringify(outcome),full);
    }
  }
  for(const invalid of ['airports',[{}],[null]]){
    personal.changed_sections=invalid;
    await assert.rejects(read(),{code:'E_MALFORMED'});
  }
  assert(u.calls.every(c=>c.body.params[2]==='public_result'&&
    JSON.stringify(c.body.params[3])===JSON.stringify({task_id})));
});

test('Group references are validated before accepting a read or reusing its approval',async()=>{
  const Api=load(), original=savedBusiness();
  const cfg=original.intent.business;
  cfg.groups=[{id:'chat',name:'通话 (A)',icon:'voice',exit:'PROXY'}];
  Object.assign(cfg.rules[1],{inherit:true,exit:'PROXY'});
  let reply=original, writes=0;
  const client=Api.createApiClient({invoke:async(m,p)=>{
    if(m==='intent_get')return reply;
    assert.equal(m,'intent_set');
    if(p.business_review?.mode==='preview'){
      assert.deepStrictEqual(p.intent.business,cfg);
      return reviewPage();
    }
    writes++;
    throw Error('unexpected write');
  }});
  for(const corrupt of [
    b=>delete b.groups,b=>{b.groups=null;},b=>{b.groups=[null];},b=>{b.groups.push(b.groups[0]);},
    ...[null,1,'false'].map(value=>b=>{b.groups[0].disabled=value;}),
    b=>delete b.groups[0].icon,b=>{b.groups[0].exit='DIRECT';},b=>{b.rules[1].inherit='true';},
    b=>{b.rules[1].owner='missing';},b=>{b.rules[0].inherit=false;},b=>{b.rules.splice(1,1);}
  ]){
    reply=original;
    const draft=(await client.getIntent()).intent;
    const page=await client.previewBusiness(draft);
    reply=structuredClone(original);
    corrupt(reply.intent.business);
    await assert.rejects(client.getIntent(),{code:'E_SCHEMA_UNSUPPORTED'});
    await assert.rejects(client.setIntent(draft,false,approvePage(page)),{code:'E_CONFLICT'});
  }
  reply=structuredClone(original);
  reply.intent.business.groups[0].disabled=true;
  assert.deepStrictEqual((await client.getIntent()).intent.business,reply.intent.business);
  reply.intent.business.rules[1].inherit=false;
  reply.intent.business.groups[0].exit='DIRECT';
  assert.deepStrictEqual((await client.getIntent()).intent.business,reply.intent.business);
  assert.equal(writes,0);
});

test('a passive sealed audit cannot verify an endpoint or hide independent failures', async () => {
  const report={ok:true, mode:'v4', plan_mode:'controlled', pass:true, findings:[]};
  const api=load().createApiClient({invoke:async m=>{ assert.strictEqual(m,'audit_v4'); return report; }},{});
  const inspect=()=>api.query('audit_v4');
  assert.strictEqual((await inspect()).pass,true);
  report.findings.push({code:'projection_unverified',severity:'fail',path:'config'});
  assert.strictEqual((await inspect()).projectionPending,false);
  report.pass=false;
  assert.strictEqual((await inspect()).projectionPending,false);
  report.generation_id='gen-test';report.plan_mode='ordinary';
  assert.strictEqual((await inspect()).projectionPending,false);
  report.plan_mode='controlled';
  const pending=await inspect();
  assert.strictEqual(pending.projectionPending,true);
  assert.strictEqual(pending.pass,false);
  assert.strictEqual(pending.summary.fail,1);
  report.findings.push({code:'config_drift',severity:'fail',path:'config'});
  const drift=await inspect();
  assert.strictEqual(drift.summary.fail,2);
  assert.strictEqual(drift.pass,false);
  assert.strictEqual(drift.findings[1].id,'config_drift');
});

test('staging requires an explicit decision and structurally valid findings', async () => {
  const client = load();
  let report;
  const api = client.createApiClient({ invoke:async () => report }, {});
  const read = () => api.query('render_report', {task_id:'test'});
  const warn = {code:'future_warning', severity:'warn', path:'', more:true};
  const base = {mode:'v4', ok:true, generation_id:'g4-20260101T000000Z-0000000a', can_apply:true,
    findings:[warn, {...warn, severity:'info'}], diff:{}};
  report = base;
  assert.strictEqual((await read()).can_apply, true);
  assert.strictEqual((await read()).warnings[0], warn.code);
  report = {...base,can_apply:false,findings:[{...warn,severity:'fail'}]};
  assert.strictEqual((await read()).can_apply, false);
  for (const f of [null, false, [], {}, {code:'x',path:''}, {...warn,code:42},
      {...warn,path:0}, {...warn,severity:'fatal'}, {...warn,severity:'constructor'},
      {...warn,severity:['info']}, {...warn,severity:'fail'}]) {
    report = {...base, findings:[warn,f]};
    await assert.rejects(read(), e=>e.code==='E_MALFORMED',JSON.stringify(f));
  }
  for (const bad of [{generation_id:''},{can_apply:1},{findings:null}]) {
    report={...base,...bad};
    await assert.rejects(read(),e=>e.code==='E_MALFORMED');
  }
  for (const severity of ['constructor','fatal',['info']])
    assert.strictEqual(client._adapter.viewAudit({...base,pass:true, findings:[{...warn,severity}]}).pass,false);
});
