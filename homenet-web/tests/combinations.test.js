// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const test=require('node:test'),assert=require('node:assert/strict');
const {readFileSync}=require('node:fs'),{join}=require('node:path'),vm=require('node:vm');
const {PKG}=require('./paths.js');
const path=(front='',landing='node:a')=>({front,landing});
const f1=path('node:f1'),f2=path('node:f2'),b=path('node:f2','node:b');
const spec=(...paths)=>({label:'Game (US)',paths,fail_closed:true});
const original=()=>({
  general:{},airports:[{id:'s',priority:1,label:'S',role:'standard',subscription_ref:'sub_ref'}],
  self_nodes:['f1','f2','a','b','alias'].map(id=>({id,mode:'direct',region:'HK',via:null,label:id==='alias'?'Alias':'Station',
    node_ref:'ref_'+(id==='alias'?'f1':id)})),
  front_groups:[],self_pools:[],exit_groups:[],
  sensitive:{ai:{pools:[],fail_closed:true},hq_ip:{pools:[],fail_closed:true}},
});
function env(doc=original()){
  const H={biz05:{t:(zh,en)=>en}},window={};
  const ctx=vm.createContext({H,window,TextEncoder});
  for(const file of ['api.js','routes/policies.js','routes/combinations.js'])
    vm.runInContext(readFileSync(join(PKG,'assets',file),'utf8'),ctx,{filename:file});
  const {viewIntent,wireIntent}=window.HomeNetApi._adapter;
  const saved=structuredClone(viewIntent(doc,[])),draft=structuredClone(saved);
  const wire=d=>structuredClone(wireIntent(d,doc,saved));
  const ref=id=>doc.self_nodes.find(n=>n.id===id)?.node_ref;
  H.api={sameNode:(a,b)=>a===b||!!ref(a)&&ref(a)===ref(b),routeView:d=>viewIntent(wire(d),[])};
  return {draft,wire,confirms:H.combinations.confirms,view:d=>viewIntent(d,[]),plan:(...args)=>structuredClone(H.combinations.plan(...args)),
    read:(...args)=>structuredClone(H.combinations.read(...args))};
}
function counts(items){
  return [items.front_groups.length,items.self_pools.length,items.exit_groups.length];
}

test('Pair-specific pools retain exact S06 order, omit unselected pairs and preserve S12',()=>{
  const {draft,wire,view,read,plan}=env(),before=structuredClone(draft);
  const hard=plan(draft,spec(f1));
  assert.deepEqual(counts(hard.created),[1,1,1]);
  const game=plan(hard.draft,spec(f1,f2,b,path()));
  assert.deepEqual(counts(game.created),[1,3,1]);
  assert.deepEqual(counts(game.reused),[1,1,0]);
  assert.deepEqual(draft,before);
  const doc=wire(game.draft);
  assert.deepEqual(doc.sensitive,original().sensitive);
  assert.deepEqual(doc.self_nodes,original().self_nodes);
  assert.deepEqual(doc.front_groups.map(g=>[g.members,g.fallback]),[[['node:f1'],'reject'],[['node:f2'],'reject']]);
  assert.deepEqual(doc.self_pools.map(g=>[g.members,g.front_group||g.front]),
    [[['a'],'front_1'],[['a'],'front_2'],[['b'],'front_2'],[['a'],'direct']]);
  assert.deepEqual(doc.exit_groups.map(g=>[g.members,g.fail_closed]),
    [[['pool:pool_1'],true],[['pool:pool_1','pool:pool_2','pool:pool_3','pool:pool_4'],true]]);
  assert.deepEqual(read(view(doc),hard.target).paths,[f1]);
  assert.deepEqual(read(view(doc),game.target).paths,[f1,f2,b,path()]);
  const pay=plan(game.draft,spec(f1,f2));
  assert.deepEqual(counts(pay.created),[0,0,1]);
  assert.deepEqual(read(pay.draft,pay.target).paths,[f1,f2]);
});

test('Local direct, a bare subscription, a subscription first hop and no hop are disjoint',()=>{
  const doc=original();
  Object.assign(doc.self_nodes[2],{mode:'relay',via:{role:'standard'}});
  const {draft,wire,read,plan}=env(doc);
  const local=path('','DIRECT'),subscriber=path('','sub:s');
  const plain=plan(draft,spec(local));
  assert.equal(plain.target,'DIRECT');
  assert.deepEqual(plain.draft,draft);
  assert.deepEqual(counts(plain.created),[0,0,0]);
  assert.throws(()=>plan(draft,spec(local,path())),/own/);
  assert.throws(()=>plan(draft,spec(path('node:f2','sub:s'))),/cannot/);
  const result=plan(draft,spec(path(),path('sub:s'),subscriber));
  const raw=wire(result.draft);
  assert.deepEqual(raw.self_nodes,doc.self_nodes);
  assert.equal(raw.self_pools[0].front,'direct');
  assert.equal(raw.self_pools[1].front_group,raw.front_groups[0].id);
  assert.deepEqual(raw.front_groups[0].members,['sub:s']);
  assert.equal(raw.exit_groups[0].members.at(-1),'sub:s');
  assert.deepEqual(read(result.draft,result.target).paths,[path(),path('sub:s'),subscriber]);
});

test('Ordering is stable within each preference and the tail must match exactly for reuse',()=>{
  const {draft,read,plan}=env();
  const input=spec(f1,b,f2,path());
  const first=plan(draft,input);
  const ordered=plan(first.draft,{...input,order:'landing'});
  assert.deepEqual(ordered.paths,[f1,f2,path(),b]);
  assert.deepEqual(counts(ordered.created),[0,0,1]);
  const front=plan(draft,{...spec(f2,f1,b),order:'front'});
  assert.deepEqual(front.paths,[f2,b,f1]);
  assert.deepEqual(input.paths,[f1,b,f2,path()]);
  const same=plan(ordered.draft,{...input,label:'Other name'});
  assert.equal(same.target,first.target);
  assert.deepEqual(same.draft,ordered.draft);
  assert.deepEqual(counts(same.created),[0,0,0]);
  assert.deepEqual(counts(same.reused),[2,4,1]);
  const fallback=plan(ordered.draft,{...input,fail_closed:false});
  assert.notEqual(fallback.target,first.target);
  assert.deepEqual(counts(fallback.created),[0,0,1]);
  assert.equal(read(fallback.draft,fallback.target).fail_closed,false);
  assert.throws(()=>plan({...draft,subs:[]},{...input,fail_closed:false}),/daily proxy/);
  assert.throws(()=>plan(draft,{...input,fail_closed:null}),/failure policy/);
});

test('Edit retains exact IDs even when an equivalent pool is earlier in the list',()=>{
  const {draft,read,plan}=env();
  const old=plan(draft,spec(f1,b));
  const d=old.draft;
  d.self_pools.unshift({...d.self_pools[0],id:'also'});
  const before=structuredClone(d);
  const data=read(d,old.target);
  assert.deepEqual(plan(d,data).draft,d);
  const changed=plan(d,{...data,label:'Edited',paths:[f2,...data.paths]});
  assert.equal(changed.target,old.target);
  assert.equal(changed.draft.exit_groups[0].id,d.exit_groups[0].id);
  assert.equal(changed.draft.exit_groups[0].label,'Edited');
  assert.deepEqual(changed.draft.exit_groups[0].members.slice(1),d.exit_groups[0].members);
  assert.deepEqual(d,before);
  assert.throws(()=>plan(d,{...data,edit:'exit:missing'}),/advanced/);
  assert.throws(()=>plan(d,{...data,paths:[path('','DIRECT')]}),/exit group/);
});

test('Dynamic or implicit routes stay out of the simple editor and are not misidentified as static',()=>{
  const {draft,read,plan}=env();
  const seed=plan(draft,spec(f1));
  for(const change of [
    d=>d.front_groups[0].members.push('node:f2'),
    d=>d.front_groups[0].fallback='direct',
    d=>d.front_groups[0].fast_recovery=true,
    d=>d.front_groups[0].members[0]='sub:s:HK',
    d=>d.self_pools[0].nodes.push('b'),
    d=>d.self_pools[0].auto={mode:'direct'},
    d=>d.self_pools[0].strategy='url-test',
    d=>delete d.self_pools[0].front_group,
    d=>d.exit_groups[0].fast_recovery=true,
    d=>d.exit_groups[0].members[0]='sub:s:HK',
  ]){
    const d=structuredClone(seed.draft);change(d);
    assert.equal(read(d,seed.target),null);
    assert.throws(()=>plan(d,{...spec(f1),edit:seed.target}),/advanced/);
    const next=plan(d,spec(f1));
    assert.notEqual(next.target,seed.target);
    assert.deepEqual(read(next.draft,next.target).paths,[f1]);
  }
});

test('Invalid paths, credential aliases and relay loops fail without touching input',()=>{
  const doc=original();
  Object.assign(doc.self_nodes[1],{mode:'relay',via:{role:'standard'}});
  const {draft,plan}=env(doc),before=structuredClone(draft);
  for(const bad of [[f1,f1],[f1,path('node:alias')],[path('node:alias','node:f1')],
    [path('node:f1','node:f1')],[f2],[path('front:also')],[path('sub:s','sub:s')],
    [path('','node:missing')],[path('sub:s:HK')],[{...f1,enabled:false}],[]]){
    assert.throws(()=>plan(draft,spec(...bad)));
  }
  assert.throws(()=>plan(draft,{...spec(f1),label:'游'.repeat(11)}),/32 bytes/);
  assert.deepEqual(draft,before);
});

test('A new front cannot hide a pending pool-wide relay edit on its chosen first hop',()=>{
  const doc=original();
  doc.self_pools=[{id:'prev',members:['f1']}];
  const {draft,plan}=env(doc);
  Object.assign(draft.self_pools[0],{mode:'relay',via:'s'});
  assert.throws(()=>plan(draft,spec(f1)),/pending pool/);
  assert.equal(draft.self_pools[0].via,'s');
});

test('Capacity is charged only for new objects, including at each exact limit',()=>{
  const doc=original();
  for(let i=3;i<=9;i++)doc.self_nodes.push({id:'f'+i,mode:'direct',region:'JP',via:null,node_ref:'ref_f'+i});
  const {draft,plan}=env(doc);
  const front=Array.from({length:8},(_,i)=>'node:f'+(i+1));
  const picks=front.flatMap(f=>[path(f),path(f,'node:b')]);
  const full=plan(draft,spec(...picks));
  assert.deepEqual(counts(full.created),[8,16,1]);
  assert.throws(()=>plan(draft,spec(...picks,path())),/16 paths/);
  assert.throws(()=>plan(full.draft,spec(path())),/16 landing/);
  assert.throws(()=>plan(full.draft,spec(path('node:f9'))),/8 first-hop/);
  let d=full.draft;
  for(let i=0;i<7;i++)d=plan(d,spec(picks[i])).draft;
  assert.equal(d.exit_groups.length,8);
  assert.deepEqual(plan(d,spec(...picks)).draft,d);
  assert.throws(()=>plan(d,spec(picks[7])),/8 exits/);
  assert.deepEqual(counts(plan(d,{...spec(picks[7]),edit:full.target}).created),[0,0,0]);
});

test('Allocated IDs respect listeners, tunnels and other resource namespaces',()=>{
  const {draft,plan}=env();
  draft.tunnelIDs=['front_1','pool_1'];
  draft.inbound.listeners=[{id:'exit_1'}];
  const out=plan(draft,spec(f1));
  assert.equal(out.target,'exit:exit_2');
  assert.equal(out.created.front_groups[0].id,'front_2');
  assert.equal(out.created.self_pools[0].id,'pool_2');
});

test('only a verified ordered prefix with the requested fallback policy is accepted',()=>{
  const {confirms}=env(),chosen=[f1,f2],extra=path();
  const summary=paths=>({state:'paths',paths,count:paths.length});
  for(const paths of [[f2,f1],[f1],[f1,f2,extra],[f1,path('node:alias')]])
    assert.equal(confirms(chosen,true,summary(paths)),false);
  assert.equal(confirms(chosen,true,{state:'unknown',paths:null,count:0}),false);
  assert.equal(confirms(chosen,true,summary(chosen)),true);
  assert.equal(confirms(chosen,false,summary([...chosen,extra])),true);
  assert.equal(confirms(chosen,false,summary([extra,...chosen])),false);
  assert.equal(confirms([path('', 'sub:s')],true,summary([{landing:'sub:s'}])),true);
  assert.equal(confirms([extra],true,summary([{landing:'node:a'}])),true);
  assert.equal(confirms(chosen,true,{...summary(chosen),count:1}),false);
});

test('composer requires each preview consent and rechecks it at the draft boundary',async()=>{
  const {draft,plan,confirms}=env(), next=plan(draft,spec(f1,path()));
  const fields={}, $=key=>fields[key]??={focus(){},isConnected:true,closest:()=>({classList:{add(){}}})};
  const root=$('lnComposer'), preview=$('lnPreview'), take=$('bzTake');
  preview.contains=el=>el===$('bzWider');
  preview.replaceChildren=()=>{delete fields.bzWider};
  $('bzFallback').value='reject';
  let reveals=0;
  $('lnConsent').scrollIntoView=()=>reveals++;
  const field=()=>'';
  const choices={};
  const form={input:field,select:(id,_,options)=>{choices[id]=options;return '';},check:field,button:field,pair:field};
  const H={biz05:{canEdit:()=>true,form},combinations:{plan:()=>next,confirms},
    api:{inspectPaths:async()=>({permission:true,paths:{target:next.target,groups:4,limit:64,
      draft:{state:'paths',count:2,paths:[f1,path()]}}})}};
  let writes=0;
  const ctx={H,S:{draft},$,esc:String,lt:(zh,en)=>en,pathsEnabled:()=>true,viaText:(_,ref)=>ref?"Station":"None",
    lineGuard:()=>()=>true,lineCancel:field,skipConsent:field,lineLabel:field,pathDescription:field,
    openModal:(title,body,foot,mount)=>mount(),savedLineKey:field,
    setSkip:needed=>{$('lnConsent').hidden=!needed;$('lnSkip').checked=false},
    consentOK:()=>!$('lnConsent').hidden&&$('lnSkip').checked,saveLine:()=>writes++};
  vm.runInNewContext(readFileSync(join(PKG,'assets/routes/composer.js'),'utf8')+'\ncomposeLine(S.draft)',ctx);
  assert.equal(choices.Land0.find(([ref])=>ref==='node:a')[1],'Station');
  assert.equal(choices.Hop0.find(([ref])=>ref==='node:f1')[1],'Station');
  await $('bzTrial').onclick();
  assert.match(preview.innerHTML,/<details><summary>Technical details<\/summary>exit:exit_1.*node:f1 → node:a.*Compiled groups 4 \/ 64<\/details>/);
  assert.doesNotMatch(preview.innerHTML.replace(/<details>.*<\/details>/,''),/node:|exit:|Compiled groups/);
  const toggle=(id,checked)=>root.onchange({target:Object.assign($(id),{id,checked})});
  assert.equal(reveals,1);
  assert.equal($('lnConsent').hidden,false);
  assert.equal($('lnSkip').checked,false);
  assert.equal(take.disabled,true);
  toggle('lnSkip',true);assert.equal(take.disabled,true);
  toggle('bzWider',true);assert.equal(take.disabled,false);
  toggle('lnSkip',false);assert.equal(take.disabled,true);
  toggle('lnSkip',true);assert.equal(take.disabled,false);
  $('bzWider').checked=false;take.onclick();assert.equal(writes,0);
  toggle('bzWider',true);take.onclick();assert.equal(writes,1);
});
