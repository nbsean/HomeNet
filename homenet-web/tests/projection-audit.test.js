// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const source = require('../assets/read-source.cjs');

const scripts = ['api.js', 'public-apply.js'].map(file => new vm.Script(source(file), {filename:file}));
const generation = 'g4-20261226T043444Z-aaaaaaaa', other = generation.replace(/a+$/, 'bbbbbbbb');
const digest = 'a'.repeat(64), prefix = digest.slice(0, 12);
const task_id = 't-20261226T043500Z-1234abcd';
const read = ['task_start_public', 'task_status', 'public_result'];
const settle = () => new Promise(resolve => setImmediate(resolve));

async function screen(patch = {}) {
  const calls = [], timers = new Set();
  let session = 'first', cleanup;
  const outcome = {ok:true, sealed:true, activation:'registered', baseline:'registered',
    active_generation:generation, active_index:'b'.repeat(64), head:'c'.repeat(64),
    active_intent_digest:digest, saved_revision:17, saved_prefix:prefix, saved_differs:false, ...patch};
  const report = {mode:'v4', plan_mode:'controlled', generation_id:generation, pass:false,
    intent_drift:outcome.saved_differs, findings:[{code:'projection_unverified',severity:'fail',path:'config'}]};
  const replies = {
    intent_get:{valid:true,present:true,revision:17,sha256_prefix:prefix,secrets_meta:[],intent:{schema_version:5,revision:17}},
    audit_v4:report, task_start_public:{task_id,action:'public'},
    task_status:{task_id,action:'public',state:'succeeded'}, public_result:{task_id,outcome}
  };
  const fetch = async (_, req) => {
    const [,,method,params] = JSON.parse(req.body).params;
    if (method !== 'intent_get' && method !== 'audit_v4') calls.push({method,params});
    const reply = {method,ok:true,envelope:{v:1,ok:true,code:'ok'},...replies[method]};
    return {json:async()=>({result:[0,reply]})};
  };
  const body = {innerHTML:'',setAttribute(){},removeAttribute(){},closest:()=>({focus(){}})};
  const elements = {modalBody:body,modalFoot:{}};
  const S = {generation,status:{},planAdmin:true};
  const H = {S,$:id=>elements[id],esc:String,biz05:{t:s=>s,title:String},hasCap:()=>true,
    dirtyCount:()=>0,taskRunning:()=>false,render(){},toast(){},openLogin:async()=>{},refreshAfterTask(){},
    openModal(title,b,f,mount,close){cleanup=close;elements.planClose={};},
    closeModal(){cleanup?.();delete elements.planClose;body.innerHTML='';},onClick(){}};
  const env = vm.createContext({window:{HomeNetUI:H},setTimeout,clearTimeout,
    setInterval(fn){timers.add(fn);return fn;},clearInterval:fn=>timers.delete(fn)});
  for (const script of scripts) script.runInContext(env);
  const api = env.window.HomeNetApi;
  H.api = api.createApiClient(api.createRpcTransport({session:()=>session,fetch}));
  S.saved = (await H.api.getIntent()).intent;
  S.audit = await H.api.query('audit_v4');
  return {S,calls,shown:()=>body.innerHTML.includes('data-projection-verified'),
    switchAccount(){session='second';},
    async failAudit(){
      report.findings.push({code:'config_drift',severity:'fail',path:'config'});
      S.audit = await H.api.query('audit_v4');
    },
    async tick(){for(const fn of timers) fn();await settle();},
    async verify(){H.savedPlan.verify();await settle();}
  };
}

const mismatch = {active_intent_digest:'d'.repeat(64)};
for (const [reason,patch,shown] of [
  ['matching saved intent',{},true],
  ['contradictory active digest',mismatch,false],
  ['actual predecessor with a different saved intent',{...mismatch,activation:'previous',generation_id:other,saved_differs:true},true],
  ['stale saved stamp despite intent drift',{...mismatch,saved_differs:true,saved_prefix:'e'.repeat(12)},false]
]) test('sealed read checks '+reason, async () => {
  const x = await screen(patch);
  await x.verify();
  assert.deepEqual(x.calls.map(c=>c.method),read);
  assert.deepEqual(x.calls[0].params,{request:{action:'read'}});
  assert.equal(x.shown(),shown);
  assert.equal(x.S.audit.pass,false);
});

for (const [reason,change] of [
  ['generation', x=>{x.S.generation=other;}],
  ['same-generation audit failure', x=>x.failAudit()],
  ['account', x=>x.switchAccount()],
  ['administrator access', x=>{x.S.planAdmin=false;}]
]) test('a displayed sealed verification expires on changed '+reason, async () => {
  const x = await screen();
  await x.verify();
  await x.tick();
  assert(x.shown());
  await change(x);
  await x.tick();
  assert(!x.shown());
  assert.deepEqual(x.calls.map(c=>c.method),read);
});

test('an ordinary installation or a non-admin cannot start the audit task', async () => {
  for (const change of [s=>{s.planAdmin=false;},s=>{s.audit.plan_mode='ordinary';}]) {
    const x = await screen();
    change(x.S);
    await x.verify();
    assert(!x.shown());
    assert.deepEqual(x.calls,[]);
  }
});
