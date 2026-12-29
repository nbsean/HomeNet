// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const test=require('node:test'),assert=require('node:assert/strict'),vm=require('node:vm');
const read=require('../assets/read-source.cjs');
const base='pay.audit.example', exact='login.'+base;
const pair='node:f1>node:a', faults=['exit:pay','pool:fixed','node:f1','node:f2','node:a',pair,'>node:a','sub:s:HK','sub:s'];
const target='exit:pay',path={front:'node:f1',landing:'node:a'};
function answer(domain='',changes={},keys=faults){
  const data=domain?{domain,kind:'personal',owner:'G',first:'G.pay',dns:'DIRECT',dns_allowed:true,
    dns_source:domain===exact?'standalone':'independent'}:{domain:'',first:'',owner:'',dns:'',dns_source:'',dns_allowed:false};
  return {paths:{draft:{state:'paths'},faults:keys,simulation:{
    exit:target,action:'proxy',reason:'configured',path,dns_path:null,...data,...changes}}};
}

function screen(lang='en',write=true){
  const draft={
    business:{preset:'balanced',groups:[{id:'G',name:'Pay (A)',exit:target,icon:'wallet'}],
      rules:[{id:'G.pay',name:'<Calls>',owner:'G',kind:'personal',enabled:true,exit:target,dns:'DIRECT',
        domain:base,match:'suffix',exclude:['news.'+base]},
        {id:'off',owner:'G',kind:'personal',enabled:false,exit:target,domain:'off.example',match:'exact'}],
      standalone:[{domain:exact,exit:'DIRECT'},{domain:'news.'+base,exit:target}]},
    sensitive:{},subs:[{id:'s',label:'Source'}],general:{},
    self_nodes:[{id:'f1',label:'First'},{id:'f2',label:'First'},{id:'a',label:'Home'}],
    self_pools:[{id:'fixed',label:'Fixed',nodes:['a']}],
    exit_groups:[{id:'pay',label:'Payment',members:['pool:fixed']}]};
  const saved=structuredClone(draft);
  saved.self_nodes[0].label='Prior';
  const S={draft,saved,savedStamp:'base',businessWrite:write},document={body:{}};
  const calls=[],alerts=[],fields={};
  let respond,session=1;
  const el=k=>fields['out'+k];
  const esc=v=>String(v).replaceAll('<','&lt;').replaceAll('>','&gt;');
  const H={S,esc,taskRunning:()=>false,api:{isAuthed:()=>true,savedStamp:()=>S.savedStamp,planSession:()=>session,
    inspectPaths:async(view,key,previous,request)=>{
      assert.equal(previous,undefined);
      calls.push({source:view===saved?'saved':view===draft?'draft':'other',key,...structuredClone(request)});
      return respond?respond():answer(request.domain);
    }}};
  function openModal(title,body,foot,init){
    for(const [,id] of (body+foot).matchAll(/id="(out\w+)"/g)){
      fields[id]={value:'',isConnected:true,checked:[],content:'',
        closest:()=>({classList:{add(){}}}),focus(){document.activeElement=this},
        replaceChildren(){this.content='';this.checked=[];},
        set textContent(v){this.content=v;},get textContent(){return this.content;},
        set innerHTML(v){this.content=v;this.checked=[];},get innerHTML(){return this.content;},
        querySelectorAll:q=>{assert.equal(q,'input:checked');return el('Faults').checked.filter(x=>x.checked);}};
    }
    el('Source').value='draft';
    init();
  }
  const closeModal=()=>{el('Box').isConnected=false;};
  const ctx=vm.createContext({H,S,document,esc,openModal,closeModal,$:id=>fields[id],toast:v=>alerts.push(v),
    window:{HomeNetUI:H,HomeNetMessages:{},HomeNetI18n:{lang:()=>lang},HomeNetServiceData:{brands:{}}}});
  for(const file of ['business-review','business-icons','business-groups','business-dns','routes/paths','routes/policies','routes/outage'])
    vm.runInContext(read(file+'.js'),ctx);
  ctx.openOutage(draft,target);
  const run=()=>{el('Run').focus();return el('Run').onclick()};
  function change(key,value){
    const control=el(key);
    control.value=value;
    control.selectedOptions=[{dataset:{exit:target}}];
    control.focus(); control.onchange();
  }
  function down(...keys){
    el('Faults').checked=keys.map(value=>({checked:true,value}));
    el('Faults').onchange();
  }
  return {S,H,document,alerts,calls,el,closeModal,run,down,change,
    html:()=>el('Result').innerHTML,reply:f=>{respond=f},logout:()=>{session++;}};
}

test('bare exit starts locally, uses only explicit previews and makes no DNS claim',async()=>{
  const {S,el,run,calls,html,change,document}=screen();
  const original=structuredClone(S);
  assert.equal(calls.length,0);
  assert.ok(el('Domain').innerHTML.includes(exact));
  assert.doesNotMatch(el('Domain').innerHTML,/news\.|off\.example|<Calls>/);
  await run();
  assert.deepEqual(calls,[{source:'draft',key:target,failures:[]}]);
  assert.match(html(),/First \(node:f1\) → Home \(node:a\)/);
  assert.doesNotMatch(html(),/DNS|Blocked/);
  assert.equal(document.activeElement,el('Result'));
  assert.match(el('Faults').innerHTML,/value="node:f1&gt;node:a"/);
  assert.match(el('Faults').innerHTML,/No first hop → Home/);
  assert.match(el('Faults').innerHTML,/Source \(sub:s:HK\)/);
  change('Source','saved');
  assert.equal(el('Faults').innerHTML,'');
  assert.doesNotMatch(html(),/First/);
  assert.equal(calls.length,1);
  await run();
  assert.match(html(),/Prior \(node:f1\)/);
  assert.equal(calls[1].source,'saved');
  assert.deepEqual(S,original);
});

test('personal scope preserves independent DNS and separates whole hosts from failed pairs',async()=>{
  const {S,el,run,calls,html,down,change,reply}=screen();
  const original=structuredClone(S);
  change('Domain',exact);
  await run();
  assert.match(html(),/&lt;Calls&gt; \(G.pay\).*Pay \(A\) \(G\)/);
  assert.match(html(),/Exact override · Local direct/);
  down(pair);
  reply(()=>answer(exact,{path:{front:'node:f2',landing:'node:a'}}));
  await run();
  assert.deepEqual(calls[1],{source:'draft',key:target,domain:exact,failures:[pair]});
  assert.match(html(),/node:f1.*Simulated outages.*node:f2/);
  down('node:f1','node:f2');
  assert.doesNotMatch(html(),/node:f2/);
  reply(()=>answer(exact,{action:'reject',path:null,reason:'paths_unavailable',dns_allowed:false}));
  await run();
  assert.deepEqual(calls[2].failures,['node:f1','node:f2']);
  assert.match(html(),/No path available, rejected.*DNS · Exact override · .*DIRECT.*Independent DNS queries may still go out/);
  reply(()=>answer(exact));
  await el('Reset').onclick();
  assert.deepEqual(calls[3].failures,[]);
  assert.doesNotMatch(html(),/rejected|Simulated outages/);
  assert.equal(el('Reset').disabled,true);
  assert.deepEqual(S,original);
});

test('only a separate resolver carries an egress warning when traffic paths fail',async()=>{
  for(const lang of ['zh','en']){
    const {H,S}=screen(lang);
    const hint=H.biz05.dns.fields(H.biz05.exits(S.draft),'');
    assert.match(hint,lang==='zh'?/规则明确拒绝时 DNS 不外发.*线路故障时独立 DNS 仍可能外发/:
      /Explicit rejection blocks DNS.*Independent DNS queries may still go out during an outage/);
    const warning=lang==='zh'?/独立 DNS 仍可能外发。敏感业务建议跟随出口。/:
      /Independent DNS queries may still go out[.] For sensitive services, use Follow exit[.]/;
    for(const [domain,source,dns,reason,alert] of [
      [base,'independent','DIRECT','paths_unavailable',true],
      [exact,'standalone','DIRECT','paths_unavailable',true],
      [base,'follow',target,'paths_unavailable',false],
      [base,'independent',target,'paths_unavailable',false],
      [base,'independent','DIRECT','denied',false],
      [base,'independent','DIRECT','empty_sensitive',false]
    ]){
      const {change,down,html,reply,run}=screen(lang);
      change('Domain',domain);
      reply(()=>answer(domain,{dns_source:source,dns}));
      await run();
      assert.doesNotMatch(html(),warning);
      down('node:f1','node:f2');
      reply(()=>answer(domain,{dns_source:source,dns,action:'reject',path:null,reason,dns_allowed:false}));
      await run();
      assert.equal(warning.test(html()),alert);
      assert.equal(/不外发|Blocked/.test(html()),!alert);
    }
  }
});

test('dynamic pools never invent a landing and DNS failure is distinct from traffic rejection',async()=>{
  const {run,html,change,reply,down}=screen('zh');
  change('Domain',base);
  reply(()=>answer(base,{path:null,path_selection:'url-test',dns:target,dns_selection:'load-balance'}));
  await run();
  assert.match(html(),/动态选择 · url-test.*子组独立.*动态选择 · load-balance/);
  assert.doesNotMatch(html(),/node:a/);
  down('pool:fixed');
  reply(()=>answer(base,{reason:'dns_unavailable',dns_allowed:false}));
  await run();
  assert.match(html(),/模拟故障.*node:a.*DNS 路径不可用.*子组独立 · 不外发/);
  assert.doesNotMatch(html(),/拒绝连接/);
});

test('late results after scope, session, draft, revision, or modal changes do not replace evidence',async()=>{
  for(const invalidator of ['source','scope','session','draft','revision','close']){
    const b=screen();
    let done;
    b.reply(()=>new Promise(resolve=>{done=resolve}));
    const pending=b.run();
    await b.run();
    assert.equal(b.calls.length,1);
    if(invalidator==='source')b.change('Source','saved');
    if(invalidator==='scope')b.change('Domain',base);
    if(invalidator==='session')b.logout();
    if(invalidator==='draft')b.S.draft.business.rules[0].exit='DIRECT';
    if(invalidator==='revision')b.S.savedStamp='other';
    if(invalidator==='close')b.closeModal();
    done(answer());
    await pending;
    assert.doesNotMatch(b.html(),/First|node:f1/);
    assert.equal(b.el('Faults').innerHTML,'');
    if(['source','scope'].includes(invalidator)){
      assert.equal(b.el('Run').disabled,false);
      assert.notEqual(b.document.activeElement,b.el('Result'));
    }else assert.equal(b.el('Box').isConnected,false);
  }
});

test('no permission, malformed choices, changed menus and preview errors cannot imply a valid route',async()=>{
  assert.equal(screen('en',false).el('Box'),undefined);
  const {run,down,el,html,reply,calls}=screen();
  const many=Array.from({length:17},(_,i)=>'node:'+i);
  reply(()=>answer('',{},many));
  await run();
  for(const keys of [many,['node:unknown']]){
    down(...keys);
    await run();
    assert.match(html(),/up to 16/);
    assert.equal(calls.length,1);
  }
  down('node:2');
  reply(()=>answer('',{},['node:2']));
  await run();
  assert.equal(el('Faults').innerHTML,'');
  assert.match(html(),/options changed/);
  reply(()=>{throw {code:'E_INVALID_PARAM'};});
  await run();
  assert.match(html(),/Check the scope/);
  reply(()=>({...answer(),blocked:true}));
  await run();
  assert.match(html(),/Review the service/);
  assert.doesNotMatch(html(),/node:a/);
  reply(()=>answer());await run();
  assert.match(html(),/node:a/);
});

test('unlisted subdomains and receipts from other personal rules are not treated as the selected declaration',async()=>{
  const {run,change,reply,calls,html,el}=screen();
  change('Domain','new.'+base);
  await run();
  assert.equal(calls.length,0);
  assert.match(html(),/Check the scope/);
  change('Domain',exact);
  for(const mismatch of [{first:'alias'},{first:'off'},{owner:'other'},{exit:'exit:other'}]){
    reply(()=>answer(exact,mismatch));
    await run();
    assert.match(html(),/Incomplete review/);
    assert.equal(el('Faults').innerHTML,'');
  }
  change('Target','DIRECT');
  reply(()=>answer('',{exit:'DIRECT',path:null,action:'direct'},[]));
  await run();
  assert.deepEqual(calls.at(-1),{source:'draft',key:'DIRECT',failures:[]});
  assert.match(html(),/Local direct.*No outages available/);
  assert.doesNotMatch(html(),/DNS/);
});

test('a successful reply does not move focus away from another field',async()=>{
  const {document,run,reply,el,html}=screen();
  let done;
  reply(()=>new Promise(resolve=>{done=resolve}));
  const pending=run();
  el('Domain').focus();
  done(answer());
  await pending;
  assert.match(html(),/Baseline/);
  assert.equal(document.activeElement,el('Domain'));
});
