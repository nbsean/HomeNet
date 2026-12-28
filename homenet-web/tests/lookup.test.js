// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const source = require('../assets/read-source.cjs');

function screen() {
  const box = {isConnected:true,replaceChildren(){this.textContent=this.innerHTML='';}};
  const els = {homeBasis:{value:'active'},homeQuery:{value:'test.example'},homeItems:{dataset:{}},
    homeType:{},homeResult:box,homeGo:{},routeLookup:{}};
  const S = {planAdmin:true,audit:{plan_mode:'controlled'},saved:{name:'new'},draft:{},route:'overview'};
  const calls = [];
  const ui = {S,$:k=>els[k],biz05:{t:(_,en)=>en},esc:String,quickItems(){},validHost:()=>true,
    api:{savedStamp:()=>12,planSession:()=>42},routePath:()=>['','','default fallback'],
    savedPlan:{path:p=>p?.name,source:(id,d)=>d?.name||id,target:id=>id,problem:code=>code}};
  new vm.Script(source('lookup.js')).runInNewContext({window:{HomeNetUI:ui}});
  ui.bindHome();
  const hit = {source:'rule:voice',target:'PROXY'};
  const side = {traffic:hit,dns:{...hit,target:'LOW_COST'}};
  const comparison = {configured_paths:{PROXY:{name:'common'},LOW_COST:{name:'new hop'}},
    prior_configured_paths:{LOW_COST:{name:'old hop'}},query:{before:side,after:side}};
  ui.savedPlan.point = async q=>{
    calls.push(q);
    return {reg:{saved_differs:true,active_generation:'a'},r:{current_index:'index',comparison}};
  };
  return {S,calls,ui,els,box,go:els.homeGo.onclick};
}

test('index predictions qualify live cache changes separately from verified downloads',async()=>{
  for(const sealed of [true,false]){
    const {ui,go,box}=screen(),point=ui.savedPlan.point;
    ui.savedPlan.point=async q=>{const x=await point(q);x.reg.sealed=sealed;return x;};
    await go();
    assert.match(box.innerHTML,/Index predictions only, not live tests/);
    assert.match(box.innerHTML,sealed?/Other dynamic sources/:/Even without a switch/);
    assert.equal(box.innerHTML.includes('Sealed download files verified'),sealed);
    assert.ok(box.innerHTML.indexOf('Index predictions')<box.innerHTML.indexOf('Registered index'));
  }
});

test('a point uses the path of each target, with changes on the old side only', async()=>{
  const {calls,go,box}=screen();
  assert.equal(calls.length,0);
  await go();
  const [old,current]=box.innerHTML.split('Saved ·');
  assert.match(old,/common.*old hop/);
  assert.doesNotMatch(old,/new hop|new \(rule/);
  assert.match(current,/common.*new hop/);
  assert.deepEqual(calls,['test.example']);
});

test('a stale receipt cannot overwrite a changed input, basis, session or draft', async()=>{
  for(const change of [
    ({els})=>els.homeQuery.oninput(), ({els})=>els.homeBasis.onchange(),
    ({ui})=>ui.api.planSession=()=>43, ({S})=>S.saved.name='replacement',
    ({S})=>S.route='biz', ({box})=>box.isConnected=false
  ]){
    const x=screen();
    const done=x.go();
    change(x);
    await done;
    assert(!x.box.innerHTML?.includes('old hop'));
  }
  const x=screen();
  x.els.homeBasis.value='draft';
  x.ui.api.review=async()=>({preview:{kind:'DOMAIN',target:'PROXY'}});
  const pending=x.go();
  x.S.draft.changed=true;
  await pending;
  assert.match(x.box.textContent,/Version changed/);
});

test('pending recovery, denied access and a candidate IP never start a task', async()=>{
  const a=screen();
  a.S.status={pending_tx:true};
  await a.go();
  assert.equal(a.box.textContent,'E_RECOVERY_REQUIRED');
  a.S.status.pending_tx=false;
  a.S.planAdmin=false;
  await a.go();
  assert.equal(a.box.textContent,'E_DENIED');
  a.S.planAdmin=true;
  a.els.homeBasis.value='candidate';
  a.els.homeQuery.value='2001:db8::1';
  a.els.homeQuery.oninput();
  await a.go();
  assert.match(a.box.textContent,/domains only/);
  assert.deepEqual(a.calls,[]);
});
