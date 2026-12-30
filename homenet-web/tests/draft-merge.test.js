// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const assert=require('node:assert/strict'),test=require('node:test');
const fs=require('node:fs'),vm=require('node:vm'),path=require('node:path');
const read=f=>fs.readFileSync(path.join(__dirname,'..',f),'utf8');
const H={S:{},biz05:{t:zh=>zh},esc:String},window={HomeNetUI:H};
const ctx=vm.createContext({window,JSON,structuredClone});
const app=read('assets/app.js');
vm.runInContext('window.HomeNetUI.diffCount='+app.slice(app.indexOf('function diffCount'),app.indexOf('function dirtyCount')),ctx);
vm.runInContext(read('assets/draft-merge.js'),ctx);
require('./lang-keys.js').installLabels(window);
vm.runInContext(fs.readFileSync(path.join(require('./paths').WWW,'api.js'),'utf8'),ctx);
H.Api=window.HomeNetApi;
const {viewIntent,wireIntent}=window.HomeNetApi._adapter;
const run=(a,b,c,x=null,choose='live',held=new Set())=>{
  const first=H.merge.merge(a,b,c,x,held,new Map());
  const choices=new Map(first.changes.map(row=>[row.id,choose]));
  return structuredClone(H.merge.merge(a,b,c,x,held,choices));
};
const user={id:'part',kind:'personal',owner:'owner',domain:'part.example',layer:9,priority:20,exit:'PROXY',dns:'follow'};
const view=(...rules)=>({business:{rules},service_routes:{}});
const project={id:user.id,effective:{layer:6,priority:10}};
const a=view(user),mine={...view({...user,priority:25}),service_routes:{telegram:'pool:fixed'}};
test('F05 public position is not a declaration, explicit positions are',()=>{
  for(const [choice,layer,priority] of [['live',9,20],['mine',9,25],[project.effective,6,10],[{layer:6,priority:11},6,11]]){
    const {changes,draft}=run(a,mine,a,project,choice);
    assert.equal(changes.length,1);
    assert.deepEqual(draft.business.rules,[{...user,layer,priority}]);
    assert.equal(draft.service_routes.telegram,'pool:fixed');
  }
  assert.equal(a.business.rules[0].priority,20);
  assert.equal(mine.business.rules[0].priority,25);
});
test('Unresolved position stays grouped across later versions',()=>{
  const held=new Set();
  assert.equal(run(a,mine,a,project,'live',held).changes.length,1);
  assert.equal(run(a,mine,a,null,'live',held).changes.length,1);
  assert.equal(run(a,mine,view({...user,layer:6,priority:20})).changes.length,1);
  assert.equal(run(a,mine,view({...user,layer:6,priority:20})).draft.business.rules[0].priority,20);
});
test('Projected binding changes are visible. No layer editor on removal.',()=>{
  for(const patch of [{domain:'new.example'},{owner:'z'},{exclude:['x.part.example']},{exit:'DIRECT'},{dns:'LOW_COST'}]){
    const edited=view({...user,...patch,name:'Mine'});
    const {changes,draft}=run(a,edited,a,project);
    assert.equal(changes.length,1);assert.equal(changes[0].path.at(-1),'#binding');
    assert.deepEqual(draft.business.rules,[{...user,name:'Mine'}]);
    assert.deepEqual(run(a,edited,a,project,'mine').draft,edited);
  }
  assert.equal(run(a,view({...user,name:'New'}),a,project).changes.length,0);
  for(const [b,c] of [[view(),a],[mine,view()]]){
    const {changes}=run(a,b,c,project);assert.equal(changes.length,1);assert(!changes[0].position);
  }
});
test('Optional maps and exclusions handle removal of last key and missing sections',()=>{
  const map=v=>({general:v?{disabled_rules:v}:{}});
  assert.deepEqual(run(map(),map({x:true}),map({y:true})).draft,map({y:true,x:true}));
  assert.deepEqual(run(map({x:true}),map(),map({x:true,y:true})).draft,map({y:true}));
  const exc=(...exclude)=>view({...user,exclude});
  assert.deepEqual(run(exc('a'),a,exc('a','b')).draft,exc('b'));
  assert.deepEqual(run(a,exc('a'),exc('b')).draft,exc('b','a'));
});
test('Independent DNS and source-scoped exceptions do not resurrect removed entries',()=>{
  const ex=source=>({domain:'api.example',source,kind:'ad',owner:'mine'});
  const cfg=(domain,exceptions)=>({business:{standalone:domain?[{domain,exit:'DIRECT'}]:[],exceptions}});
  const r=run(cfg(null,[ex('old')]),cfg('a.example',[ex('old'),ex('mine')]),cfg('b.example',[ex('other')]));
  assert.equal(r.changes.length,0);
  assert.deepEqual(r.draft.business.exceptions,[ex('other'),ex('mine')]);
  assert.deepEqual(r.draft.business.standalone.map(x=>x.domain),['b.example','a.example']);
  const changed=cfg(null,[{...ex('old'),owner:'different'}]);
  const gone=run(cfg(null,[ex('old')]),changed,cfg(null,[]));
  assert.equal(gone.changes.length,1);assert.equal(gone.draft.business.exceptions,undefined);
});
test('Mutually exclusive node and landing selectors survive actual wire conversion',()=>{
  const source=id=>({self_nodes:[{id:'n',mode:'relay',via:{airport:id}}],self_pools:[{id:'p',members:['n'],front:id}]});
  const raw=source('b'),next=viewIntent(raw,[]),before=viewIntent(source('a'),[]);
  const draft=structuredClone(before);
  draft.self_nodes[0].via={front_group:'F'};
  delete draft.self_pools[0].front;draft.self_pools[0].front_group='F';
  for(const pick of ['live','mine']){
    const out=run(before,draft,next,null,pick);assert.equal(out.changes.length,2);
    const doc=wireIntent(out.draft,raw,next),p=doc.self_pools[0];
    assert.deepEqual(structuredClone(doc.self_nodes[0].via),pick==='mine'?{front_group:'F'}:{airport:'b'});
    assert.equal(p.front_group,pick==='mine'?'F':undefined);
    assert.equal(p.front,pick==='mine'?undefined:'b');
  }
});
test('Moves conflict, ordered members do not become sets, stable IDs keep independent edits',()=>{
  const list=(...ids)=>({front_groups:ids.map(id=>({id,members:['a','b']}))});
  const x=list('x','y','z'),b=list('y','x','z'),c=list('z','x','y');
  b.front_groups[1].members.reverse();c.front_groups[1].members.push('c');
  const result=run(x,b,c);
  assert.equal(result.changes.length,2);assert.deepEqual(result.draft,c);
  assert.deepEqual(run(x,b,c,null,'mine').draft,b);
  const d=list('x','y','z');d.front_groups[2].name='ZZ';
  const combined=run(x,b,d);assert.equal(combined.changes.length,0);
  assert.equal(combined.draft.front_groups[2].name,'ZZ');
});

test('Restored rule or subscription stays at its anchor with no second hidden question',()=>{
  for(const key of ['subs','rules'])for(const extra of [[],[{id:'C'}]]){
    const base={[key]:[{id:'A'},{id:'B'}]};
    const mine={[key]:[{id:'A',name:'changed'},{id:'B'},...extra]};
    const live={[key]:[{id:'B'},...extra]};
    const held=new Set();
    const first=H.merge.merge(base,mine,live,null,held,new Map());
    assert.equal(first.changes.length,1);
    const kept=run(base,mine,live,null,'mine',held);
    assert.equal(kept.changes.length,1);assert.deepEqual(kept.draft,mine);
    assert.deepEqual(run(base,mine,live).draft,live);
  }
});

test('A pool toggle never expands onto a newly added path, direct and relay',()=>{
  for(const relay of [true,false]){
    const raw={self_nodes:['n1','n2'].map(id=>({id,mode:relay?'relay':'direct',via:relay?{airport:'a'}:null})),self_pools:[{id:'p',members:['n1','n2']}]};
    const fresh=viewIntent(raw,[]),base=structuredClone(fresh);
    base.self_pools[0].nodes.pop();
    const edit=structuredClone(base);
    Object.assign(edit.self_pools[0],{mode:relay?'direct':'relay',via:relay?'':'b'});
    const draft=run(base,edit,fresh).draft;
    const out=wireIntent(draft,raw,fresh);
    assert.equal(out.self_nodes[0].mode,relay?'direct':'relay');
    assert.deepEqual(structuredClone(out.self_nodes[1]),raw.self_nodes[1]);
    assert.equal(out.self_pools[0].bulkScope,undefined);
    const back=run(fresh,draft,fresh).draft;
    assert.deepEqual(structuredClone(wireIntent(back,raw,fresh).self_nodes[1]),raw.self_nodes[1]);
  }
});
test('Concurrent node path change cannot be swallowed by a pool toggle',()=>{
  const raw={self_nodes:[{id:'n',mode:'relay',via:{airport:'b'}}],self_pools:[{id:'p',members:['n']}]};
  const fresh=viewIntent(raw,[]),base=structuredClone(fresh);
  base.self_nodes[0].via.upstream=base.self_pools[0].via='a';
  const mine=structuredClone(base);
  mine.self_pools[0].mode='direct';delete mine.self_pools[0].via;
  const keep=run(base,mine,fresh);
  assert.equal(keep.changes.length,1);
  assert.equal(wireIntent(keep.draft,raw,fresh).self_nodes[0].via.airport,'b');
  assert.equal(wireIntent(run(base,mine,fresh,null,'mine').draft,raw,fresh).self_nodes[0].mode,'direct');
});
test('A→B→A before opening the merge still remembers an observed position conflict',()=>{
  Object.assign(H.S,{saved:a,draft:mine,audit:{plan_mode:'controlled'}});
  H.merge.track(a,'controlled','A',true);
  H.merge.observe({active_generation:'B',runtime:'verified_at_apply',active_recipe:{subgroup:{id:user.id}}});
  let body='';
  H.biz05.t=zh=>zh;
  assert.throws(()=>H.merge.dialog({active_generation:'A',saved_revision:1},{
    draw:html=>{body=html;throw Error('drawn');},note:String,item:String,pos:String,btn:String
  }),/drawn/);
  assert.match(body,/mgChoice/);
  H.merge.reset();
});

test('F06 identical effective and saved position still conflicts with an older registered declaration',()=>{
  const latest=view({...user,...project.effective}),x={...project,declared:{layer:9,priority:20}};
  const keep=run(latest,mine,latest,x,'mine');
  assert.equal(keep.changes.length,1);
  assert.equal(keep.changes[0].path.at(-1),'#position');
  assert.equal(keep.draft.business.rules[0].priority,25);
  const live=run(latest,mine,latest,x,'live');
  assert.deepEqual(live.draft.business.rules,latest.business.rules);
  assert.equal(live.draft.service_routes.telegram,'pool:fixed');
  assert.equal(run(latest,mine,latest,{...project,declared:project.effective}).changes.length,0);
});

test('F06 only a redacted view survives in one tab and retrieval never overwrites a draft',()=>{
  let key=1,dirty=1,opened=0;
  const state=H.S;
  Object.assign(H,{api:{planSession:()=>key},clone:structuredClone,render(){},dirtyCount:()=>dirty,taskRunning:()=>false,
    savedPlan:{ready:()=>true,pending:()=>false,switchPending:()=>false,open(a,b){assert(!a&&b);opened++}}});
  const saved=viewIntent({business:mine.business,self_nodes:[{id:'n',password:'test-private'}]},[]);
  state.draft=structuredClone(saved);state.draft.service_routes.telegram='DIRECT';
  state.planAdmin=false;
  H.merge.track(saved,'controlled','P',true);
  H.merge.stash(true);H.merge.reset();state.draft.service_routes.telegram='PROXY';
  assert(!H.merge.available());
  state.planAdmin=true;
  H.merge.retrieve();assert.equal(opened,0);
  assert.equal(state.draft.service_routes.telegram,'PROXY');
  dirty=0;H.merge.retrieve();assert.equal(opened,1);
  assert(state.staleDraft);
  assert.equal(state.draft.service_routes.telegram,'DIRECT');
  assert(!JSON.stringify(state.draft).includes('test-private'));
  key=2;assert(!H.merge.available());
  key=1;assert(!H.merge.available());
  H.merge.forget();
});

function reviewFixture(){
  const w={HomeNetUI:{esc:String,S:{saved:{business:{rules:[{id:'n',name:'new-rule'}]},self_pools:[{id:'fixed',label:'new-label',nodes:[]}]}}},
    HomeNetI18n:{lang:()=>'zh'}};
  const env=vm.createContext({window:w});
  vm.runInContext(read('assets/business-review.js'),env);
  vm.runInContext(read('assets/public-apply.js').replace('  H.savedPlan={','  H.routesProbe=routes;H.savedPlan={'),env);
  return w;
}

test('F06 predecessor labels never borrow reused pool and rule names from the saved editor',()=>{
  const w=reviewFixture();
  const change=(source,target)=>({traffic:{source,target},dns:{source,target}});
  const rows={changes:[{domain:'one.example',before:change('ads_domain','REJECT'),after:change('MATCH','NO_MATCH')},
    {domain:'two.example',before:change('rule:n','pool:fixed'),after:change('rule:n','pool:fixed')}],
    prior_configured_paths:{'pool:fixed':{path:{landing:'A'}}},configured_paths:{'pool:fixed':{path:{landing:'B'}}}};
  for(const lang of ['zh','en']){
    w.HomeNetI18n.lang=()=>lang;
    const html=w.HomeNetUI.routesProbe(rows,null,null);
    assert.match(html,lang==='en'?/No specific match · Fallback/:/未命中专用规则 · 兜底/);
    assert.doesNotMatch(html,/MATCH|new-rule|new-label/);
    assert.match(html,/rule:n.*→ A.*pool:fixed.*→ B/);
  }
});

test('public review explains destination and DNS blocks without hiding new reason codes',()=>{
  const w=reviewFixture();
  const q={traffic:{source:'ads_domain',target:'REJECT'},dns:{source:'ads_domain',target:'BLOCK'}};
  for(const [code,zh,en] of [
    ['EXCEPTION_DESTINATION',/未回到原业务.*下一条命中/,/original service.*next matching rule/],
    ['UNSAFE_DNS',/拒绝.*DNS 仍可能外发/,/rejected.*DNS queries may still be sent/],
    ['DNS_BLOCKS_TRAFFIC',/DNS 已拦截.*流量规则/,/DNS is blocked.*traffic rule/]
  ]){
    for(const lang of ['zh','en']){
      w.HomeNetI18n.lang=()=>lang;
      const html=w.HomeNetUI.routesProbe({changes:[{domain:'pay.example',before:q,after:q,risks:[code,'DNS_FUTURE_REASON']}]},null,null);
      assert.match(html,lang==='en'?en:zh);
      assert.ok(!html.includes(code));
      assert.match(html,/DNS_FUTURE_REASON/);
    }
  }
});
