// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const {isDeepStrictEqual} = require('node:util');
const vm = require('node:vm');
const source = require('../assets/read-source.cjs');

function screen(lang='en') {
  const cfg = {preset:'balanced',groups:[{id:'g',icon:'game',name:'Play (主机)',exit:'PROXY'}],
    rules:[{id:'pay',kind:'personal',owner:'g',enabled:true,domain:'pay.example',match:'exact',exit:'PROXY',dns:'follow'}],
    standalone:[{domain:'pay.example',exit:'DIRECT'}]};
  const saved = {business:cfg,subs:[{id:'s1',subscription_ref:'private-pointer'}],general:{},sensitive:{},
    self_pools:[{id:'a',label:'Same',nodes:['a']},{id:'b',label:'Same',nodes:['b']}]};
  const S={saved,draft:structuredClone(saved)};
  const els={modalBody:{isConnected:true},modalFoot:{},brBack:{},brChecking:{isConnected:true},brConfirm:{}};
  const esc=x=>String(x).replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;');
  const calls=[];
  const api={previewBusiness:async(_,offset)=>{
    calls.push(offset);
    return {offset,page_size:16,issue_count:0,change_count:0,defaults_before:{},defaults_after:{},
      business_review:{fingerprint:'p',issues:[],changes:[],requires_permission:false,blocked:false}};
  }};
  const ui={api,S,$:id=>els[id],symbol:String,esc,diffCount:(a,b)=>!isDeepStrictEqual(a,b)};
  const ctx=vm.createContext({window:{HomeNetUI:ui,HomeNetMessages:{},HomeNetServiceData:{brands:{}},HomeNetI18n:{lang:()=>lang}}});
  for(const name of ['business-review','business-icons']) new vm.Script(source(name+'.js')).runInContext(ctx);
  return {S,els,ui,calls,cfg,draft:S.draft.business,delta:()=>structuredClone(ui.biz05.delta(saved,S.draft))};
}

test('metadata-only review shows saved and draft values without implying a routing change',async()=>{
  for(const lang of ['zh','en']){
    const {ui,S,els,calls,draft}=screen(lang);
    Object.assign(draft.groups[0],{name:'<Play> (海外)',icon:'wallet',exit:'LOW_COST'});
    let back=0,write=0;
    await ui.biz05.check({input:S.draft,current:()=>true,back:()=>back++,proceed:()=>write++});
    const html=els.modalBody.innerHTML;
    assert.match(html,/data-biz-delta open/);
    assert.match(html,/Play \(主机\).*→.*&lt;Play&gt; \(海外\)/);
    assert.match(html,lang==='en'?/Icon Game.*Default exit Daily proxy.*Icon Payment.*Default exit Low cost/:
      /图标 游戏.*默认出口 日常代理.*图标 支付.*默认出口 成本优先/);
    assert.doesNotMatch(html,/class="brChange"|private-pointer|<Play>|id="brAllow"/);
    assert.match(html,lang==='en'?/No changes to service matches/:/未发现业务匹配变化/);
    els.brBack.onclick();
    assert.equal(back,1);
    assert.equal(write,0);
    assert.deepEqual(calls,[0]);
    assert.equal(S.saved.business.groups[0].icon,'game');
  }
});

test('stable IDs align personal groups and rules across reorder, including pin and inherit with identical destinations',()=>{
  const {ui,S,cfg,draft,delta}=screen();
  cfg.groups.push({...cfg.groups[0],id:'second'});
  draft.groups.unshift({...cfg.groups[1]});
  assert.deepEqual(delta(),[]);
  draft.rules[0].inherit=true;
  assert.equal(delta().length,1);
  assert.match(delta()[0][0],/pay/);
  assert.match(delta()[0][1],/Pinned · Daily proxy.*→.*Inherited · Daily proxy/);
  assert.match(ui.biz05.delta(S.draft,S.saved)[0][1],/Inherited.*→.*Pinned/);
  draft.groups[0].icon='voice';
  assert.match(delta()[0][0],/second/);
  assert.doesNotMatch(delta()[0][0],/ · g$/);
});

test('service previews separate automatic, manual and inactive exits without translating user labels',()=>{
  for (const lang of ['zh','en']){
    const {S,delta,ui}=screen(lang), en=lang==='en';
    S.saved.self_pools[0].label=S.draft.self_pools[0].label='自建 (QA)';
    S.draft.service_routes={example:'pool:a'};
    assert.match(delta()[0][1],en?/Use preset → Manual exit · Pool · 自建 \(QA\)/:/跟随预设 → 手动指定出口 · 落地池 · 自建 \(QA\)/);
    S.draft.general.disabled_rules={example:true,'@downloads':true};
    assert.equal(delta().length,1);
    assert.match(delta()[0][1],en?/No separate route · Choice retained.*自建 \(QA\)/:/不单独分流 · 保留指定出口.*自建 \(QA\)/);
    assert.match(ui.biz05.error({code:'E_NOT_FOUND',ref:'intent_set'}),en?/Object or method not found.*intent_set.*E_NOT_FOUND/:/对象或方法不存在.*intent_set.*E_NOT_FOUND/);
  }
});

test('exact DNS additions, target edits and removals use endpoint labels and distinct IDs',()=>{
  const {cfg,draft,delta}=screen();
  cfg.standalone[0].exit='pool:a';
  cfg.standalone.push({domain:'removed.example',exit:'PROXY'});
  draft.standalone[0].exit='pool:b';
  draft.standalone.unshift({domain:'added.example',exit:'DIRECT'});
  const rows=delta();
  assert.equal(rows.length,3);
  assert.match(rows[0][0],/Exact domain DNS · pay.example/);
  assert.match(rows[0][1],/\(pool:a\).*→.*\(pool:b\)/);
  assert.match(rows[1][1],/Removed · Daily proxy/);
  assert.match(rows[2][1],/Added · Local direct/);
});

test('local display bounds are per section and cannot hide an independent DNS change behind many route edits',()=>{
  const {draft,delta}=screen();
  draft.rules.push(...Array.from({length:35},(_,i)=>({...draft.rules[0],id:'entry.'+i})));
  draft.standalone[0].exit='PROXY';
  const rows=delta();
  assert.equal(rows.length,14);
  assert.match(rows[12][1],/^\+23/);
  assert.match(rows[13][0],/Exact domain DNS/);
});

test('initial conflicts at preview or confirmation explain safe checks and never resubmit', async()=>{
  for(const lang of ['zh','en']) for(const step of ['preview','confirm','ordinary']){
    const {ui,els,S}=screen(lang);
    let reload=0,writes=0;
    const conflict={code:'E_CONFLICT'};
    ui.closeModal=()=>{};
    ui.refreshAfterTask=()=>reload++;
    ui.api.query=async()=>({items:[]});
    ui.api.previewInitial=step==='confirm'?ui.api.previewBusiness:async()=>{throw conflict;};
    if(step==='ordinary')ui.api.previewBusiness=async()=>{throw conflict;};
    els.brRetry={};
    await ui.biz05.check({input:S.draft,initial:step!=='ordinary',back(){},current:()=>true,
      proceed(_,failed){writes++;failed(conflict);}});
    if(step==='confirm')els.brConfirm.onclick();
    const html=els.modalBody.innerHTML;
    assert.match(html,/id="brError"/);
    if(step==='ordinary')assert.doesNotMatch(html,/备份|back up/i);
    else assert.match(html,lang==='zh'?/凭据.*未登记.*备份/:/credentials.*unregistered.*back up/i);
    assert.doesNotMatch(html,/删除|未写入|delete|nothing was written|private-pointer/i);
    els.brRetry.onclick();
    assert.equal(reload,1);
    assert.equal(writes,step==='confirm'?1:0);
  }
});
