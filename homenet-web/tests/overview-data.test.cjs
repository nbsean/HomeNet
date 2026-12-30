// SPDX-License-Identifier: GPL-3.0-or-later
// Run node tests/overview-data.test.cjs from this package (or append --built
// to verify the generated www/api.js after rebuilding in a separate step).
'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const {join} = require('node:path');
const vm = require('node:vm');
const packageVersion = require('./paths.js').packageVersion();
const source = process.argv.includes('--built') ? join(require('./paths').WWW, 'api.js') : join(__dirname,'..','assets','api.js');
const context = {window:{fetch(){assert.fail('projection must not fetch')}}};
if(process.argv.includes('--built')) require('./lang-keys.js').installLabels(context.window);
vm.runInNewContext(readFileSync(source,'utf8'),context,{filename:'api.js'});
const api = context.window.HomeNetApi;
const view = api._adapter.viewStatus;
const data = (st,a) => JSON.parse(JSON.stringify(api.overviewData(st,a)));
const fixture = () => ({
  runtime:{state:'running',uptime_seconds:'3600'},
  memory:{state:'loaded',available_kb:'65536',total_kb:'262144'},
  env:{core:{version:'v1.2.3',flavor:'alpha_smart'}},
  homenet_version:packageVersion,tx:{generation_id:'gen-example',pending_present:false}
});

test('uses status view values, independent from HomeNet version or access checks',()=>{
  const st = Object.freeze(view(fixture()));
  assert.equal(st.version,packageVersion);
  assert.equal(st.running,true);
  assert.deepEqual(data(st),{
    runtime:{state:'running',uptime:3600,version:'v1.2.3'},
    memory:{free:64,total:256,freePct:25,level:'normal'},
    generation:{id:'gen-example',pending:false},
    access:{state:'unchecked',advertised:null,approved:null,attention:false}
  });
});

test('missing uptime and transaction state do not become measured zero or false',()=>{
  const st=view({runtime:{state:'running'},homenet_version:'v1.0.0'});
  assert.equal(st.uptime_s,0);assert.equal(st.pending_tx,false); // prior API contract
  const {runtime,generation,memory}=data(st,null);
  assert.deepEqual(runtime,{state:'running',uptime:null,version:''});
  assert.deepEqual(generation,{id:'',pending:null});
  assert.deepEqual(memory,{free:null,total:null,freePct:null,level:'unknown'});
  assert.equal(data().runtime.state,'unknown');
  assert.equal(data(view({runtime:{state:'running',uptime_seconds:'0'}})).runtime.uptime,0);
  assert.equal(data(view({runtime:{state:'running',uptime_seconds:'123ms'}})).runtime.uptime,null);
});

test('explicit core states are authoritative, malformed fields are not shown',()=>{
  for(const state of ['failed','stopped','unknown','inconsistent']){
    const st=view({runtime:{state,uptime_seconds:84},env:{core:{version:'untrusted text'}},tx:{generation_id:'[redacted]'}});
    const card=data(st);
    assert.equal(card.runtime.state,state==='inconsistent'?'unknown':state);
    assert.equal(card.runtime.uptime,null);
    assert.equal(card.runtime.version,'');
    assert.equal(card.generation.id,'');
  }
  const g=view({tx:{generation_id:'g4-20260101T000000Z-01234567',pending_present:true}});
  assert.deepEqual(data(g).generation,{id:'g4-20260101T000000Z-01234567',pending:true});
  assert.equal(data({running:false}).runtime.state,'unknown');
  assert.equal(data({running:true}).runtime.state,'running');
});

test('free memory thresholds preserve real zero and avoid fictitious bar values',()=>{
  for(const [n,level] of [[0,'critical'],[23,'critical'],[24,'low'],[47,'low'],[48,'normal'],[128,'normal']]){
    const m=data({mem_total_mib:128,mem_free_mib:n}).memory;
    assert.equal(m.level,level);assert.equal(m.free,n);assert.equal(m.freePct,Math.round(100*n/128));
  }
  for(const n of [null,undefined,NaN,Infinity,-2,300,'12 MiB',true]){
    const m=data({mem_total_mib:256,mem_free_mib:n}).memory;
    assert.equal(m.free,null);assert.equal(m.freePct,null);assert.equal(m.level,'unknown');
  }
  assert.equal(data({mem_total_mib:0,mem_free_mib:32}).memory.freePct,null);
  for(const memory of [{state:'unknown',total_kb:10240,available_kb:0},{state:'loaded',total_kb:10240,available_kb:'2xx'}])
    assert.equal(data(view({memory})).memory.free,null);
});

test('bar reflects available KB once, including zero and threshold neighbors',()=>{
  const measure=(available_kb,total_kb=256*1024)=>data(view({memory:{state:'loaded',total_kb,available_kb}})).memory;
  assert.equal(measure(64*1024).freePct,25);
  assert.equal(measure(192*1024).freePct,75);
  assert.equal(measure(0).freePct,0);
  assert.equal(measure(256*1024).freePct,100);
  assert.equal(measure(48*1024-1).level,'low');
  assert.equal(measure(48*1024).level,'normal');
  assert.equal(measure(24*1024-1).level,'critical');
  assert.equal(measure('49050').free,47);
  assert.equal(measure('49050').level,'low');
  assert.equal(data({mem_free_mib:47.9,mem_total_mib:256}).memory.level,'low');
  // 47.625 / 64 MiB gives 74%. Prematurely rounding to 47 or 48
  // would instead give 73% or 75%.
  assert.equal(measure(48768,65536).freePct,74);
  for(const [free,total] of [[null,1024],[1024,null],[0,0],[10,-1],[1025,1024],[20,'NaN']]){
    assert.equal(measure(free,total).freePct,null);
  }
});

test('unchecked, ACL denial, expired session, busy and API failure remain distinguishable from offline',()=>{
  for(const [code,state] of [['E_AUTH','denied'],['E_DENIED','denied'],['E_BUSY','busy'],['E_TRANSPORT','unavailable'],['E_NOT_FOUND','unavailable'],['E_VALIDATION','unavailable']]){
    const v=data(null,new api.ApiError(code,'synthetic error')).access;
    assert.equal(v.state,state);assert.equal(v.approved,null);assert.equal(v.advertised,null);
  }
  assert.equal(data(null,{busy:true}).access.state,'busy');
  assert.equal(data(null,{ok:false,state:'running',advertised:true,approved:true}).access.state,'unavailable');
  assert.equal(data(null,null).access.state,'unchecked');
  for(const state of ['offline','stopped','waiting','login','installing','missing','unknown','unexpected']){
    const v=data(null,{state,advertised:true,approved:true}).access;
    assert.equal(v.state,state==='unexpected'?'unknown':state);
    assert.equal(v.approved,null);assert.equal(v.advertised,null);
  }
});

test('only confirmed published exits expose approval, alerts stay visible',()=>{
  const use = fields => data(null,{state:'running',...fields}).access;
  for(const fields of [{},{advertised:false,approved:true},{advertised:'true',approved:'true'},{advertised:true}]){
    assert.equal(use(fields).approved,null);
  }
  assert.equal(use({advertised:false}).advertised,false);
  assert.equal(use({advertised:true,approved:false}).approved,false);
  const ok={advertised:true,approved:true};
  assert.deepEqual(use(ok),{state:'running',advertised:true,approved:true,attention:false});
  for(const warning of [{pending:'withdraw'},{reason:'partial'},{external:true},{protection:'dns'},{checks:{exit_path:'check'}},{result:'check'}]){
    assert(use({...ok,...warning}).attention);
  }
  assert.equal(use({...ok,checks:{approved:'ok',dns_local:'later'}}).attention,false);
});

test('already available replies are sufficient, no transport calls, mutations or client details from projection',async()=>{
  const calls=[];
  const result=Object.freeze({state:'running',advertised:true,approved:true,
    revision:'excluded',clients:[{token:'excluded'}],quality:{extra:'excluded'}});
  const client=api.createApiClient({kind:'synthetic',invoke:async (method,p,opts)=>{
    calls.push(method);
    if(method==='status')return fixture();
    assert.equal(method,'access_status');assert.deepEqual(Object.keys(p),[]);assert(opts.silent);
    return result;
  }});
  const st=await client.getStatus();
  assert.equal(data(st).access.state,'unchecked');
  assert.deepEqual(calls,['status']);
  const a=await client.query('access_status',{},{silent:true});
  for(let i=0;i<3;i++){
    const overview=data(Object.freeze(st),a);
    assert(!JSON.stringify(overview).includes('excluded'));
    assert.equal(overview.access.approved,true);
  }
  assert.deepEqual(calls,['status','access_status']);
});

test('only a coherent local success can publish an approval',()=>{
  const current={method:'access_status',ok:true,envelope:{v:1,ok:true,code:'ok'},
    state:'running',advertised:true,approved:true,source:'tailscale_local',observed_at:'2024-02-29T23:59:59Z'};
  const use=raw=>data(null,api.accessSnapshot(raw)).access;
  assert.equal(api.accessSnapshot(current).observedAt,current.observed_at);
  assert.equal(use(current).approved,true);
  for (const observed_at of ['2026-02-31T10:11:12Z','2026-02-29T00:00:00Z','2026-12-20T24:00:00Z',
     '2026-12-20T10:00:60Z','2026-12-20T10:00:00+00:00','bad',null])
    assert.equal(use({...current,observed_at}).approved,null);
  for (const key of Object.keys(current)) {
    const r={...current};delete r[key];assert.equal(use(r).approved,null,key);
  }
  for(const changed of [{source:'other'},{method:'access_manage'},{ok:1},{ok:false},{state:'offline'},
    {advertised:false},{approved:'yes'},{envelope:{v:1,ok:true,code:'E_DENIED'}},
    {envelope:{v:1,ok:false,code:'ok'}},{error:'E_BUSY'},{reason:'pending'},{code:'E_DENIED'}])
    assert.equal(use({...current,...changed}).approved,null);
  const unpublished={...current,advertised:false};delete unpublished.approved;
  assert.equal(use(unpublished).advertised,false);
  assert.equal(use({...unpublished,approved:false}).state,'unknown');
  assert.equal(use({...current,approved:false}).approved,false);
});
