// SPDX-License-Identifier: GPL-3.0-or-later
// homenet-web against contracts/ (node --test, no npm dependencies).
//  1. The QA stub (ui/stub/server.js) is started and driven over /ubus, and
//     every reply that has a contract schema is validated against it. This
//     covers all audit scenarios, a backend with and without the Contract v3
//     keys, a full task life cycle and the error envelopes.
//  2. The test-only mock transport is a view-level prototype, so only its
//     wire-shaped parts are checked: the audit_v4 reply, its error codes and
//     its capability key names.
//  3. The api.js adapter expectations: every wire field the adapter reads
//     is declared in the matching schema, it covers the whole task-state
//     set, and schema-valid stub replies map to the expected view.
'use strict';

const test = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { spawn } = require('node:child_process');
const P = require('./paths.js');
const { contracts } = require('./schema-lite.js');

const C = contracts(P.CONTRACTS);
const METHODS = C.set['rpc-methods.json'].methods;
const CONTRACT = C.set['status.schema.json'].properties;
const SHIPPED = fs.readFileSync(path.join(P.WWW, 'api.js'), 'utf8');
// Static analysis depends on readable function names. Runtime tests use the built adapter.
const SRC = fs.readFileSync(path.join(P.PKG, 'assets', 'api.js'), 'utf8');
// transport-side codes api.js raises itself (never sent by the backend)
const CLIENT_CODES = ['E_AUTH', 'E_DENIED', 'E_TRANSPORT', 'E_MALFORMED', 'E_UNKNOWN'];

function loadApi() {
  const ctx = { console, setTimeout, clearTimeout, JSON, Promise, Date, Math };
  ctx.globalThis = ctx;
  ctx.window = ctx;
  require('./lang-keys.js').installLabels(ctx);
  vm.createContext(ctx);
  vm.runInContext(SHIPPED, ctx, { filename: 'api.js' });
  return ctx.HomeNetApi;
}

function schemaFor(method, body) {
  if (body && body.ok === false) return 'error.schema.json';
  return 'rpc-success.schema.json';
}

test('contracts: the Web ACL covers the closed RPC inputs exactly once', () => {
  const { object, groups, packages } = C.set['acl-groups.json'];
  const acl = JSON.parse(fs.readFileSync(path.join(P.ROOTFS, 'usr/share/rpcd/acl.d/homenet-web.json'), 'utf8'));
  const granted = [];
  for (const [group, rule] of Object.entries(groups)) {
    const name = packages['homenet-web'].group_names[group];
    const methods = acl[name][rule.acl_mode].ubus[object];
    assert.deepStrictEqual(methods, rule.methods, name);
    granted.push(...methods);
  }
  assert.deepStrictEqual(granted.sort(), Object.keys(METHODS).sort());
});

test('contracts: dialect, version and the validator rejects bad bodies', () => {
  for (const [f, doc] of Object.entries(C.set)) assert.strictEqual(doc['x-contract-version'], CONTRACT.contract_max.const, f);
  assert.match(C.check('audit_v4.schema.json', { ok: true, method: 'audit_v4', mode: 'v4', pass: true, intent_drift: false,
    generation_id: null, findings: [{ code: 'x', severity: 'odd', path: '' }], summary: { fail: 0, warn: 0, info: 0 } }), /not in enum/);
  assert.match(C.check('error.schema.json', { ok: false, code: 'E_NEW_UNLISTED', envelope: { v: 1, ok: false, code: 'E_BUSY' } }), /not in enum/);
  assert.match(C.check('error.schema.json', { ok: false, error: 'E_BUSY' }), /missing required/); // contract-2 shape
  assert.match(C.check('status.schema.json', { ok: true, method: 'status' }), /missing required/);
});

/* ---------------------------------------------------------------- 1. QA stub over HTTP */
const PORT = 18000 + (process.pid % 900);
let child;
let sid = null;
const BASE = 'http://127.0.0.1:' + PORT;

async function ubus(obj, method, params) {
  const r = await fetch(BASE + '/ubus', { method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'call', params: [sid || '00000000000000000000000000000000', obj, method, params || {}] }) });
  return r.json();
}
async function login() {
  sid = null;
  const j = await ubus('session', 'login', { username: 'root', password: 'qa-fixture-pw' });
  sid = j.result[1].ubus_rpc_session;
}
// a stub reset drops every session: log in again
async function reset(over) { await fetch(BASE + '/__ctl/reset', { method: 'POST', body: JSON.stringify(over || {}) }); await login(); }
async function call(method, params) {
  const j = await ubus('homenet', method, params);
  assert.ok(Array.isArray(j.result) && j.result[0] === 0, method + ': ubus status ' + JSON.stringify(j.result || j.error));
  return j.result[1];
}
const seen = new Set();
let envChecked = 0;
// strict envelope check, by method (contracts/envelope.schema.json $defs)
function checkEnvelope(method, body) {
  assert.ok('envelope' in body, method + ': contract 3 requires the envelope');
  for (const k of ['error', 'detail']) assert.ok(!(k in body), method + ': contract-2 key ' + k);
  const e = body.envelope;
  const msg = C.checkNode('envelope.schema.json', { $ref: '#/$defs/plain_envelope' }, e);
  assert.strictEqual(msg, '', method + ' envelope');
  assert.strictEqual(e.ok, body.ok !== false, method + ' envelope.ok');
  assert.strictEqual(e.code, body.ok === false ? body.code : 'ok', method + ' envelope.code');
  envChecked++;
}
async function checked(method, params = {}) {
  assert.ok(Object.hasOwn(METHODS, method), method);
  const fields = METHODS[method].params;
  for (const key of Object.keys(params)) assert.ok(Object.hasOwn(fields, key), method + '.' + key);
  const body = await call(method, params);
  if (body.ok) {
    for (const [key, field] of Object.entries(fields)) {
      if (field.required) assert.ok(Object.hasOwn(params, key), method + '.' + key);
    }
  }
  const sch = schemaFor(method, body);
  assert.strictEqual(checkBody(method, body), '', method + ' vs ' + sch);
  seen.add(C.set[sch].$defs[method]?.$ref || sch);
  checkEnvelope(method, body);
  return body;
}

test.before(async () => {
  child = spawn(process.execPath, [path.join(P.TESTS, 'ui', 'stub', 'server.js')], { env: Object.assign({}, process.env, { QA_PORT: String(PORT) }), stdio: 'ignore' });
  for (let i = 0; i < 100; i++) {
    try { if ((await fetch(BASE + '/__ctl/health')).ok) break; } catch (_) { /* not up yet */ }
    await new Promise((r) => setTimeout(r, 50));
  }
  await login();
});
test.after(() => { if (child) child.kill(); });

test('stub: serves the offline console data byte-for-byte', async () => {
  const expected = fs.readFileSync(path.join(P.WWW, 'static.bin'));
  assert.ok(expected.length);
  const r = await fetch(BASE + '/static.bin');
  assert.strictEqual(r.status, 200);
  assert.strictEqual(r.headers.get('content-type'), 'application/octet-stream');
  assert.deepStrictEqual(Buffer.from(await r.arrayBuffer()), expected);
  assert.strictEqual((await fetch(BASE + '/extra.bin')).status, 404);
});

test('stub: status / intent_get carry contract 4 and the capabilities', async () => {
  await reset();
  const st = await checked('status');
  assert.strictEqual(st.contract, CONTRACT.contract.const);
  assert.strictEqual(C.check('capabilities.schema.json', st.capabilities), '');
  const ig = await checked('intent_get');
  assert.strictEqual(C.check('capabilities.schema.json', ig.capabilities), '');
});

test('stub: every audit scenario; the malformed one is outside the contract', async () => {
  for (const audit of ['live', 'pass', 'fail', 'failwarn', 'compile', 'livefail', 'error']) {
    await reset({ audit: audit });
    await checked('audit_v4');
  }
  await reset({ audit: 'live', applied: false });
  await checked('audit_v4');
  await reset({ audit: 'malformed' });
  assert.match(C.check('audit_v4.schema.json', await call('audit_v4')), /missing required/);
});

test('stub: render_report, task life cycle and error envelopes', async () => {
  await reset({ taskPolls: 2 });
  const report = await checked('render_report', { task_id: 't-20260101T000000Z-00000001' });
  for (const m of ['task_start_sync', 'task_start_apply', 'task_start_probe', 'task_start_nezha_pull']) {
    const acc = await checked(m, m === 'task_start_apply' ? { generation_id: report.generation_id } : {});
    let s;
    do { s = await checked('task_status', { task_id: acc.task_id }); } while (s.state === 'running' || s.state === 'queued');
    assert.strictEqual(s.state, 'succeeded');
  }
  const renew = await checked('task_start_acme_renew', { vps_id: 7, host: 'edge.example.invalid', deploy_pat: 'nzp_' + 'QAFIXTURE000000000' });
  let s;
  do { s = await checked('task_status', { task_id: renew.task_id }); } while (s.state === 'running');
  assert.strictEqual(s.state, 'failed');
  await checked('task_status', { task_id: 't-20260101T000000Z-ffffffff' }); // E_NOT_FOUND
  await checked('intent_set', { base_revision: 999, intent: {} }); // E_CONFLICT
  await checked('task_start_acme_renew', { deploy_pat: 'short' }); // E_INVALID_PARAM
  for (const f of ['status.schema.json', 'intent_get.schema.json', 'audit_v4.schema.json', 'render_report.schema.json',
    'task_status.schema.json', 'task_accepted.schema.json', 'error.schema.json']) assert.ok(seen.has(f), 'not exercised: ' + f);
});

/* ---------------------------------------------------------------- 2. mock transport (view-level) */
test('mock transport: wire-shaped audit_v4, error codes and capability names', async () => {
  const Api = loadApi();
  const t = require('./mock-transport.js')(Api.ApiError).createMockTransport();
  t.setLatency(0);
  await t.login('root', 'pw');
  const a = await t.invoke('audit_v4');
  assert.strictEqual(C.check('audit_v4.schema.json', Object.assign({ ok: true, method: 'audit_v4' }, a)), '');
  const codes = C.set['error.schema.json'].$defs.code.enum;
  for (const f of ['E_BUSY', 'E_PENDING_TX', 'E_RATE_LIMIT', 'E_VALIDATION', 'E_INVALID_PARAM', 'E_NOT_FOUND', 'E_AUTH']) {
    t.setFault(f);
    if (f === 'E_AUTH') await t.login('root', 'pw');
    const e = await t.invoke('status').then(() => null, (x) => x);
    assert.ok(e && e.code === f, f);
    assert.ok(codes.includes(e.code) || CLIENT_CODES.includes(e.code), 'mock code outside the contract: ' + e.code);
    if (f === 'E_AUTH') await t.login('root', 'pw');
  }
  const st = await t.invoke('status');
  const capKeys = Object.keys(C.set['capabilities.schema.json'].properties);
  for (const k of Object.keys(st.capabilities)) assert.ok(capKeys.includes(k), 'mock capability not in the contract: ' + k);
  assert.ok(st.contract_max >= 3);
});

/* ---------------------------------------------------------------- 3. api.js adapter expectations */
// Wire fields the adapter reads (homenet-web/www/api.js viewStatus,
// getIntent, viewAudit, READ.render_report, viewTask, rpc error mapping).
const READS = {
  'status.schema.json': ['contract', 'contract_max', 'capabilities', 'runtime.state', 'runtime.uptime_seconds', 'memory.state', 'memory.total_kb',
    'memory.available_kb', 'oom.state', 'oom.count', 'tx.pending_present', 'tx.state_present', 'tx.retry', 'tx.generation_id', 'uci.core_type', 'data_refresh', 'homenet_version', 'env'],
  'intent_get.schema.json': ['present', 'valid', 'sha256_prefix', 'intent', 'revision', 'enums', 'contract_max', 'config_recovery', 'secrets_meta'],
  'audit_v4.schema.json': ['mode', 'plan_mode', 'generation_id', 'pass', 'intent_drift', 'summary', 'summary.fail', 'summary.warn', 'findings[].code',
    'findings[].severity', 'findings[].path'],
  'render_report.schema.json': ['generation_id', 'can_apply', 'diff', 'findings[].code', 'findings[].severity', 'findings[].path'],
  'task_accepted.schema.json': ['ok','method','action','state','accepted_at','task_id','envelope'],
  'task_status.schema.json': ['accepted_at', 'list_stage_ms', 'task_id', 'action', 'state', 'stale', 'log_tail', 'deadline_seconds', 'result_code', 'reason', 'generation_id', 'result',
    'result.network_state', 'result.network_issue', 'result.rollback_issue', 'result.source_issue', 'attribution.egress_chain', 'attribution.providers[].name', 'attribution.providers[].status', 'attribution.restored_snapshot'],
  'error.schema.json': ['ok', 'code', 'errors[].path', 'retry_after_s', 'in_use_by'],
  'capabilities.schema.json': ['probe_scope', 'network_preset', 'vps_protocols']
};

test('api.js: every wire field the adapter reads is declared in the contract', () => {
  for (const [file, fields] of Object.entries(READS)) {
    for (const f of fields) assert.ok(C.declared(file, f), file + ': ' + f + ' is read by api.js but not declared');
  }
  for (const f of ['runtime.uptime_seconds', 'memory.total_kb', 'oom.count']) assert.ok(SRC.includes(f.split('.')[1]), f);
});

/* READS is enforced, not curated: wireReads() derives the wire fields from the
   adapter source. Heuristic (documented): inside each adapter function, the
   reply parameter is VAR; a read is `VAR.key` (or `VAR && VAR.key`), and one
   level of nesting through a local alias `const a = VAR.key || {}` makes
   `a.sub` a read of `key.sub`. Arrays read with `VAR.key.map(x => x.sub)` or
   `(VAR.key || []).map/filter(x => ... x.sub ...)` give `key[].sub`.
   JS members (map, filter, length, some, slice, join ...) are ignored. */
const ADAPTERS = [
  // [schema, function header regex, reply variable]
  ['status.schema.json', /function viewStatus\(r\) \{/, 'r'],
  ['audit_v4.schema.json', /function viewAudit\(r\) \{/, 'r'],
  ['task_accepted.schema.json', /function probeReceipt\(r\) \{/, 'r'],
  ['task_status.schema.json', /function viewTask\(t, startedAt\) \{/, 't'],
  ['capabilities.schema.json', /function viewCaps\(c\) \{/, 'c'],
  ['intent_get.schema.json', /async function getIntent\(\) \{/, 'ig'],
  ['render_report.schema.json', /render_report: \(r\) => \{/, 'r'],
  ['error.schema.json', /function checkReply\(data\) \{/, 'data']
];
const JS_MEMBERS = new Set(['map', 'filter', 'some', 'length', 'slice', 'join', 'forEach', 'includes', 'replace', 'push', 'find', 'sort']);
// fields read only to choose between legacy and §20 paths or held opaquely (declared via $ref elsewhere)
const READ_ALLOW = { 'error.schema.json': ['envelope'] };

function block(src, header) {
  const m = header.exec(src);
  if (!m) return null;
  let i = m.index + m[0].length, depth = 1;
  for (; i < src.length && depth > 0; i++) { if (src[i] === '{') depth++; else if (src[i] === '}') depth--; }
  return src.slice(m.index, i);
}
function wireReads(src) {
  const out = {};
  for (const [file, header, v] of ADAPTERS) {
    const body = block(src, header);
    assert.ok(body, 'adapter not found: ' + header);
    const reads = new Set();
    const top = new RegExp('\\b' + v + '\\.([a-z_][a-z0-9_]*)', 'g');
    for (const m of body.matchAll(top)) if (!JS_MEMBERS.has(m[1])) reads.add(m[1]);
    // aliases: `const a = VAR.key || {}` (also `, a = ...` in one declaration).
    // The alias stands for the key of the LAST `VAR.key` on its right-hand side
    // (up to `,` `;` or end of line): `at = (t.result && t.result.attribution) || t.attribution` -> attribution.
    const alias = new RegExp('(?:const|let|,)\\s*([a-z][a-zA-Z0-9]*)\\s*=\\s*([^,;\\n]*\\b' + v + '\\.[a-z_][^,;\\n]*)', 'g');
    const aliases = {};
    for (const m of body.matchAll(alias)) {
      const keys = Array.from(m[2].matchAll(new RegExp('\\b' + v + '\\.([a-z_][a-z0-9_]*)', 'g')), (x) => x[1]);
      if (keys.length) aliases[m[1]] = keys[keys.length - 1];
    }
    for (const [a, key] of Object.entries(aliases)) {
      for (const s of body.matchAll(new RegExp('\\b' + a + '\\.([a-z_][a-z0-9_]*)', 'g'))) if (!JS_MEMBERS.has(s[1])) reads.add(key + '.' + s[1]);
    }
    // arrays: VAR.key.map(x => x.sub) / (VAR.key || []).map(x => ... x.sub), also through an alias
    const roots = [[v, '']].concat(Object.entries(aliases).map(([a, key]) => [a, key + '.']));
    for (const [name, prefix] of roots) {
      const arr = new RegExp('\\b' + name + '\\.([a-z_][a-z0-9_]*)(?:\\s*\\|\\|\\s*\\[\\]\\))?\\.(?:map|filter|some|forEach)\\((\\w+)\\s*=>([^;]*)', 'g');
      for (const m of body.matchAll(arr)) {
        for (const s of m[3].matchAll(new RegExp('\\b' + m[2] + '\\.([a-z_][a-z0-9_]*)', 'g'))) if (!JS_MEMBERS.has(s[1])) reads.add(prefix + m[1] + '[].' + s[1]);
      }
    }
    out[file] = reads;
  }
  return out;
}

// uncovered -> every derived read that READS / READ_ALLOW does not list or the
// contract does not declare. A read is listed when it is in READS exactly, or
// when it is only a path prefix (an alias root such as `runtime` from
// `rt = r.runtime`, or the array `attribution.providers`) of a listed
// sub-read; an object listed opaquely never covers new sub-reads.
function uncovered(derived) {
  const bad = [];
  for (const [file, reads] of Object.entries(derived)) {
    const listed = (READS[file] || []).concat(READ_ALLOW[file] || []);
    for (const r of reads) {
      const isRoot = listed.some((l) => l.startsWith(r + '.') || l.startsWith(r + '[]'));
      if (!listed.includes(r) && !isRoot) bad.push(file + ': api.js reads ' + r + ' but READS does not list it');
      else if (!C.declared(file, r) && !(READ_ALLOW[file] || []).includes(r)) bad.push(file + ': ' + r + ' is read by api.js but not declared');
    }
  }
  return bad;
}

test('api.js: READS covers every wire read derived from the adapter source (enforced)', () => {
  const derived = wireReads(SRC);
  assert.deepStrictEqual(uncovered(derived), []);
  assert.ok(derived['status.schema.json'].has('runtime.state') && derived['task_status.schema.json'].has('state'), 'derivation found nothing');
});

test('api.js: the READS derivation catches a planted new read', () => {
  const planted = SRC.replace('const rt = r.runtime || {},', 'const rt = r.runtime || {}, zz = rt.pid,');
  assert.notStrictEqual(planted, SRC, 'plant anchor moved');
  const bad = uncovered(wireReads(planted));
  assert.ok(bad.some((m) => m.includes('reads runtime.pid')), 'planted read not caught: ' + JSON.stringify(bad));
});

test('api.js: contract 3 envelope is mandatory; status states are ASCII codes', async () => {
  const A = loadApi()._adapter;
  await reset();
  const on = await checked('status');
  assert.strictEqual(on.runtime.state, 'running');
  assert.strictEqual(A.viewStatus(on).running, true);
  assert.ok(!('envelope_v3' in on.capabilities));
  await reset({ envelope: 'bad' }); // malformed envelope: the reply is refused
  const bad = await call('status');
  assert.strictEqual(A.envelopeOf(bad), null);
  assert.throws(() => A.checkReply(bad), (e) => e.code === 'E_MALFORMED');
  assert.ok(envChecked > 10, 'few envelopes validated: ' + envChecked);
});
test('api.js: the task-state view covers the contract state set', () => {
  const states = C.set['task_status.schema.json'].properties.state.enum;
  const m = SRC.match(/const STATE_ZH = \{([^}]*)\}/);
  assert.ok(m, 'STATE_ZH table not found');
  const known = Array.from(m[1].matchAll(/(\w+):/g), (x) => x[1]);
  assert.deepStrictEqual(known.slice().sort(), states.slice().sort());
});

test('api.js: schema-valid stub replies map to the expected view', async () => {
  const A = loadApi()._adapter;
  await reset({ audit: 'failwarn' });
  const st = A.viewStatus(await checked('status'));
  assert.strictEqual(st.contract_max, 4);
  assert.deepStrictEqual(Array.from(st.capabilities.vps_protocols), ['hysteria2', 'vless-reality', 'vless-ws-tls','naive']); /* backend names passed through */
  assert.strictEqual(st.capabilities.naive_outbound,true);
  assert.strictEqual(st.running, true);
  const au = A.viewAudit(await checked('audit_v4'));
  assert.deepStrictEqual(JSON.parse(JSON.stringify(au.summary)), { fail: 1, warn: 1, pass: 1 });
  const acc = await checked('task_start_sync', {});
  const t = A.viewTask(await checked('task_status', { task_id: acc.task_id }), Date.now());
  assert.strictEqual(t.state, 'running');
});

function checkBody(method, body) {
  const file = schemaFor(method, body);
  return body.ok === false ? C.check(file, body) : C.checkNode(file, { $ref: '#/$defs/' + method }, body);
}

test('all 40 replies, missing fields, failure and transport denial', async () => {
  const fixtures = C.set['rpc-samples.json'];
  const methods = Object.keys(METHODS).sort();
  assert.equal(methods.length, 40);
  assert.deepEqual(Object.keys(C.set['rpc-success.schema.json'].$defs).sort(), methods);
  assert.deepEqual(Object.keys(fixtures.success).sort(), methods);
  const api = loadApi(), A = api._adapter;
  for (const method of methods) {
    const body = fixtures.success[method];
    assert.equal(checkBody(method, body), '', method + ': ' + checkBody(method, body));
    assert.equal(A.checkReply(body), body);
    const bad = { ...body };
    delete bad[fixtures.missing[method]];
    assert.ok(checkBody(method, bad), method);
    const failure = { method, ...fixtures.failure };
    assert.equal(checkBody(method, failure), '');
    assert.throws(() => A.checkReply(failure), e => e.code === failure.code);
    assert.throws(() => A.checkReply({ ...failure, code:'E_TIMEOUT' }), e => e.code === 'E_MALFORMED');
    assert.throws(() => A.checkReply({ ...body, code:'E_BUSY' }), e => e.code === 'E_MALFORMED');
    const rpc = api.createRpcTransport({session:()=> 'fixture', fetch: async () => ({
      ok:true, status:200, json:async () => fixtures.denied, text:async () => JSON.stringify(fixtures.denied)
    })});
    await assert.rejects(rpc.invoke(method, {}), e => e.code === 'E_DENIED');
  }
  for (const result of fixtures.terminal) {
    const t = { ...fixtures.success.task_status, ...result };
    assert.equal(checkBody('task_status', t), '');
    assert.equal(A.viewTask(t, Date.now()).state, t.state === 'succeeded' ? 'ok' : 'failed');
    for (const change of [{state:'new'}, {result:{router_synced:'yes'}}, {result:{exported:-1}}, {list_stage_ms:[-1]}, {list_stage_ms:[1,2,3,4,5]}])
      assert.ok(checkBody('task_status', {...t, ...change}));
  }
  for (const state of ['future','constructor','__proto__']) assert.equal(A.viewTask({state},0).state,'failed');
  assert.equal(A.viewAudit({pass:true, findings:[{severity:'future'}]}).pass,false);
});

test('verified ranges use the active generation, never the advertised maximum as a floor', async () => {
  const api = loadApi(), policy = C.set['compatibility.json'];
  assert.deepEqual(policy.write,[4,4]);
  for (const contract_max of [undefined,3,'4',4.5]) {
    assert.equal(api.compatible({contract:4,contract_max}),false);
  }
  for (const contract of [undefined, 3, 4, 4.5, 5, '4']) {
    const reply = {contract,contract_max:9};
    const calls = [];
    const client = api.createApiClient({invoke: async m => { calls.push(m); return reply; }}, {verifyContract:true});
    const valid = Number.isInteger(contract) && policy.read[0] <= contract && contract <= policy.read[1];
    assert.equal(api.compatible(reply),valid);
    if (!valid) {
      await assert.rejects(client.getStatus(), e => e.code === 'E_CONTRACT');
      await assert.rejects(client.query('web_config'), e => e.code === 'E_CONTRACT');
      await assert.rejects(client.startTask('task_start_sync', {}), e => e.code === 'E_CONTRACT');
      assert.deepEqual(calls,['status']);
    }
  }
});

test('relogin rechecks a latched contract failure and only unblocks a compatible backend', async () => {
  const replies = C.set['rpc-samples.json'].success;
  const blocked = e => e.code === 'E_CONTRACT';
  for (const contract of [4, 5]) {
    const calls = [];
    let current = 5;
    const client = loadApi().createApiClient({
      logout() {},
      login() { current = contract; },
      async invoke(method) {
        calls.push(method);
        return method === 'status' ? { ...replies.status, contract:current, contract_max:5 } : replies[method];
      }
    }, {verifyContract:true});
    await client.getIntent();
    await assert.rejects(client.getStatus(), blocked);
    await assert.rejects(client.getIntent(), blocked);
    assert.deepEqual(calls, ['intent_get', 'status']);

    await client.logout();
    await client.login();
    if (contract === 4) {
      await client.getStatus();
      await assert.rejects(client.query('web_config'), blocked);
      await client.getIntent();
      await client.query('web_config');
      assert.deepEqual(calls.slice(2), ['status', 'intent_get', 'web_config']);
    } else {
      await assert.rejects(client.getStatus(), blocked);
      await assert.rejects(client.getIntent(), blocked);
      await assert.rejects(client.startTask('task_start_sync', {}), blocked);
      assert.deepEqual(calls.slice(2), ['status']);
    }
  }
});

test('writes stay blocked if intent_get disagrees with a verified status', async () => {
  const calls = [], api = loadApi();
  const client = api.createApiClient({invoke: async method => {
    calls.push(method);
    return { ...C.set['rpc-samples.json'].success[method], contract:method === 'status' ? 4 : 5, contract_max:6 };
  }}, {verifyContract:true});
  await client.getStatus();
  await assert.rejects(client.startTask('task_start_sync', {}), e => e.code === 'E_CONTRACT');
  await assert.rejects(client.getIntent(), e => e.code === 'E_CONTRACT');
  await assert.rejects(client.startTask('task_start_sync', {}), e => e.code === 'E_CONTRACT');
  assert.deepEqual(calls,['status','intent_get']);
});
