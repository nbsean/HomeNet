// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const assert=require('node:assert/strict'),test=require('node:test');
const fs=require('node:fs'),vm=require('node:vm'),path=require('node:path');
const read=file=>fs.readFileSync(path.join(__dirname,'..','assets',file),'utf8');
const controls={}, H={S:{},$:id=>controls[id],esc:String,clone:structuredClone};
const ctx=vm.createContext({window:{HomeNetUI:H,HomeNetI18n:{lang:()=>'zh'}},JSON});
const app=read('app.js');
vm.runInContext('window.HomeNetUI.diffCount='+app.slice(app.indexOf('function diffCount'),app.indexOf('function dirtyCount')),ctx);
for(const file of ['api.js','business-review.js','business-groups.js','business-dns.js','draft-merge.js'])
  vm.runInContext(read(file),ctx,{filename:file});
const {wireIntent}=ctx.window.HomeNetApi._adapter;
const group=(id='G',exit='PROXY')=>({id,name:'游戏 (A)',icon:'game',exit});
const rule=(id,owner='G',exit='PROXY',inherit=true)=>({id,owner,exit,kind:'personal',match:'suffix',enabled:true,
  domain:id+'.game.example',dns:'DIRECT',...(inherit?{inherit:true}:{})});
const view=(groups,...rules)=>({business:{preset:'balanced',rules,...(groups?{groups}:{})}});
const merge=(base,mine,live,answers={})=>{
  const held=new Set(), choices=new Map();
  const run=()=>structuredClone(H.merge.merge(base,mine,live,null,held,choices));
  for(const [label,choice] of Object.entries(answers)){
    const row=run().changes.find(x=>x.path.at(-1)===label);
    assert.ok(row,label);
    choices.set(row.id,choice);
  }
  return run();
};

test('Parent edits cannot move a concurrent choice fixed at the old exit, in either direction',()=>{
  const base=view([group()],rule('voice'));
  const changed=view([group('G','DIRECT')],rule('voice','G','DIRECT'));
  const fixed=view([group()],rule('voice','G','PROXY',false));
  for(const [mine,live] of [[changed,fixed],[fixed,changed]]){
    const {changes}=merge(base,mine,live);
    assert.deepEqual(changes.map(x=>x.path.at(-1)),['#exit']);
    for(const pick of ['live','mine']){
      const {draft}=merge(base,mine,live,{'#exit':pick});
      const wire=wireIntent(draft,live,live);
      const expected=(pick==='live'?live:mine).business.rules[0];
      assert.deepEqual(structuredClone(wire.business.rules[0]),expected);
      assert.equal(wire.business.groups[0].exit,'DIRECT');
    }
  }
});

test('Stable IDs keep independent name, icon, DNS and owner edits apart',()=>{
  const actors=[rule('voice'),rule('patch','G','PROXY',false),rule('other','H')];
  const base=view([group(),group('H')],...actors);
  const mine=structuredClone(base),live=structuredClone(base);
  mine.business.groups[0].exit=mine.business.rules[0].exit='DIRECT';
  mine.business.rules[2].name='My group';
  live.business.groups[0].icon='shield';
  live.business.groups[1].name='Other (own)';
  live.business.rules[0].dns='pool:fixed';
  live.business.rules[1].exit='LOW_COST';
  live.business.groups.reverse();
  const {draft,changes}=merge(base,mine,live);
  assert.equal(changes.length,0);
  const [v,p,o]=draft.business.rules;
  assert.deepEqual([v.exit,v.dns,v.inherit,p.exit,p.inherit,o.name],['DIRECT','pool:fixed',true,'LOW_COST',undefined,'My group']);
  assert.deepEqual(draft.business.groups,[live.business.groups[0],{...group('G','DIRECT'),icon:'shield'}]);
  live.business.rules[0].owner='H';
  const switched=merge(base,mine,live,{'#exit':'live'});
  assert.equal(switched.changes.length,1);
  assert.deepEqual(switched.draft.business.rules[0],live.business.rules[0]);
});

test('Optional group records merge by ID when absent at either end',()=>{
  const a=rule('a','G','PROXY',false),b=rule('b','H','PROXY',false);
  const doc=groups=>view(groups,a,b);
  const g=group(),h=group('H');
  const independent=merge(doc(),doc([g]),doc([h]));
  assert.deepEqual(independent.changes,[]);
  assert.deepEqual(independent.draft.business.groups,[h,g]);
  assert.deepEqual(merge(doc([g]),doc(),doc([g,h])).draft,doc([h]));
  assert.deepEqual(merge(doc([g]),doc([g]),doc()).draft,doc());
});

test('A new follower of a changed default requires an explicit choice without touching the original',()=>{
  const base=view([group()],rule('main'));
  const changed=view([group('G','DIRECT')],rule('main','G','DIRECT'));
  const extra=view([group()],rule('main'),rule('voice'));
  for(const [mine,live] of [[changed,extra],[extra,changed]]){
    const pending=merge(base,mine,live);
    assert.equal(pending.changes.length,1);
    const [row]=pending.changes;
    assert.deepEqual([row.repair,row.owner,row.exit,row.parent],[true,'G','PROXY','DIRECT']);
    for(const pick of ['follow','fixed']){
      const {draft}=merge(base,mine,live,{'#parent':pick});
      const child=draft.business.rules[1];
      assert.deepEqual(child,rule('voice','G',pick==='fixed'?'PROXY':'DIRECT',pick==='follow'));
    }
    assert.deepEqual(extra.business.rules[1],rule('voice'));
  }
  const gone=view(undefined);
  const out=merge(base,gone,extra,{'#parent':'fixed'});
  assert.deepEqual(out.draft,view(undefined,rule('voice','G','PROXY',false)));
  const name=view([{...group(),name:'New'}],rule('main'));
  const conflict=merge(base,name,gone);
  assert.equal(conflict.changes.length,1);
  assert.deepEqual(merge(base,name,gone,{G:'mine','#parent':'drop'}).draft,gone);
});

test('Dependent questions use the same dialog and the last read still gates the draft',async()=>{
  const base=view([group()],rule('main'));
  const mine=view([group('G','DIRECT')],rule('main','G','DIRECT'));
  const live=view([group()],rule('main'),rule('voice'));
  mine.business.groups[0].name='Mine';
  live.business.groups[0].name='Live';
  Object.assign(H,{render(){},closeModal(){},toast(){}});
  Object.assign(H.S,{saved:live,draft:mine});
  let html='',last,reads=0;
  H.merge.track(base,'controlled','B',true);
  H.merge.dialog({saved_revision:3,active_generation:'C'},{
    draw:body=>{html=body;for(const id of ['mgPrev','mgNext','mgChoice'])controls[id]={};},
    note:String,item:(a,b)=>a+':'+b,pos:String,btn:String,act:fn=>{last=fn();},
    commit:async accept=>{reads++;accept();}
  });
  const pick=v=>{controls.mgChoice.value=v;controls.mgChoice.onchange();controls.mgNext.onclick();};
  assert.match(html,/我的修改/);
  pick('mine');
  assert.match(html,/子组与业务默认出口不一致/);
  assert.match(html,/固定 · PROXY/);
  assert.match(html,/继承 · DIRECT/);
  assert.equal(controls.mgNext.disabled,true);
  controls.mgPrev.onclick();
  assert.match(html,/我的修改/);
  pick('live');
  assert.equal(reads,0);
  assert.equal(H.S.draft,mine);
  pick('fixed');
  await last;
  assert.equal(reads,1);
  assert.equal(H.S.draft.business.groups[0].name,'Live');
  assert.deepEqual(H.S.draft.business.rules[1],rule('voice','G','PROXY',false));
  assert.equal(H.merge.pending(),false);
});

test('A projected binding choice still needs a consistent owner, leaving exact DNS and position intact',()=>{
  const base=view([group()],rule('voice'));
  const mine=view([group('G','DIRECT')],rule('voice','G','DIRECT'));
  const live=structuredClone(base);
  live.business.standalone=[{domain:'call.voice.game.example',exit:'pool:fixed'}];
  const held=new Set(),choices=new Map(),projection={id:'voice',effective:{layer:6,priority:10}};
  const run=()=>structuredClone(H.merge.merge(base,mine,live,projection,held,choices));
  const [binding]=run().changes;
  assert.equal(binding.path.at(-1),'#binding');
  choices.set(binding.id,'live');
  const pending=run();
  assert.equal(pending.changes.length,2);
  const repair=pending.changes[1];
  assert.equal(repair.parent,'DIRECT');
  choices.set(repair.id,'fixed');
  const out=run().draft;
  assert.deepEqual(out.business.standalone,live.business.standalone);
  assert.deepEqual(out.business.rules,[rule('voice','G','PROXY',false)]);
  assert.equal(out.business.groups[0].exit,'DIRECT');
});

const host='login.voice.game.example', exact={domain:host,exit:'LOW_COST'};
const allow={kind:'ads',domain:host,owner:'voice',source:'ads'};
const adSource={kind:'ad',id:'ads',owner:'public',enabled:true,domain:host,match:'exact',exit:'REJECT',dns:'follow'};

test('pausing one service preserves its switches and DNS but conflicts with newly granted exact exceptions',()=>{
  const base=view([group(),group('H')],rule('voice'),rule('backup','H'),adSource);
  base.business.standalone=[exact];
  const off=structuredClone(base), grant=structuredClone(base);
  off.business.groups[0].disabled=true;
  grant.business.exceptions=[allow];
  for(const [mine,live] of [[off,grant],[grant,off]]){
    const {changes}=merge(base,mine,live);
    assert.deepEqual(changes.map(x=>x.path.at(-1)),['#scope']);
    const fixed=merge(base,mine,live,{'#scope':'drop'}).draft;
    assert.deepEqual(fixed,off);
    assert.equal(H.biz05.active(fixed.business,fixed.business.rules[0]),false);
    assert.equal(H.biz05.active(fixed.business,fixed.business.rules[1]),true);
    assert.deepEqual(structuredClone(wireIntent(fixed,live,live).business),off.business);
  }
});
test('Exact DNS requires a covering rule after both branches merge, regardless of editor order',()=>{
  const base=view([group()],rule('voice'),rule('other'));
  const dns=structuredClone(base);
  dns.business.standalone=[exact];
  const edits=[r=>r.match='exact',r=>r.domain='else.example',r=>r.enabled=false,
    r=>r.exclude=['login.voice.game.example'],(_,rows)=>rows.shift()];
  for(const edit of edits){
    const scope=structuredClone(base),rules=scope.business.rules;
    edit(rules[0],rules);
    for(const [mine,live] of [[scope,dns],[dns,scope]]){
      const {changes,draft}=merge(base,mine,live);
      assert.deepEqual(changes.map(x=>x.entry),[exact]);
      assert.deepEqual(draft.business.standalone,[exact]);
      const fixed=merge(base,mine,live,{'#scope':'drop'});
      assert.equal(wireIntent(fixed.draft,live,live).business.standalone,undefined);
    }
    rules.push({...rule('rescue'),domain:host,match:'exact'});
    const ok=merge(base,dns,scope);
    assert.deepEqual(ok.changes,[]);
    assert.deepEqual(ok.draft.business.standalone,[exact]);
    const other=ok.draft.business.rules.at(-1);
    assert.equal(H.biz05.dns.records(ok.draft.business,other).entries(other)[0].orphan,false);
  }
  assert.deepEqual(dns.business.standalone,[exact]);
});

test('Blank preset coverage depends on the actual fixed service, even for exact DNS',()=>{
  const base=view(null,{...rule('voice','V','PROXY',false),kind:'builtin'});
  const dns=structuredClone(base),live=structuredClone(base);
  dns.business.standalone=[exact];
  live.business.preset='blank';
  assert.deepEqual(merge(base,dns,live).changes.map(x=>x.entry),[exact]);
  live.business.rules[0].fixed=true;
  assert.deepEqual(merge(base,dns,live).changes,[]);
});

test('Precise grants keep their own source and the highest ranked non-public owner',()=>{
  const download={...adSource,id:'dl',kind:'download',exit:'LOW_COST'};
  const keep={...allow,kind:'keep',source:download.id};
  const base=view([group()],{...rule('voice'),priority:10},{...rule('another'),domain:host,priority:30},adSource,download);
  const permits=structuredClone(base);
  permits.business.exceptions=[allow,keep];
  const cases=[
    [rows=>rows.splice(2,1),[allow]],
    [rows=>rows[2].domain='else.example',[allow]],
    [rows=>rows[2].enabled=false,[allow]],
    [rows=>rows[2].kind='accelerator',[allow]],
    [rows=>rows[0].layer=6,[keep]],
    [rows=>rows[0].exclude=[host],[allow,keep]],
  ];
  for(const [edit,bad] of cases){
    const changed=structuredClone(base);
    edit(changed.business.rules);
    for(const [mine,live] of [[changed,permits],[permits,changed]]){
      const {changes}=merge(base,mine,live);
      assert.deepEqual(changes.map(row=>row.entry),bad);
      assert.equal(new Set(changes.map(row=>row.id)).size,bad.length);
      const picks=new Map(changes.map(row=>[row.id,'drop']));
      const {draft}=H.merge.merge(base,mine,live,null,new Set(),picks);
      assert.deepEqual(structuredClone(draft.business.exceptions||[]),[allow,keep].filter(x=>!bad.includes(x)));
    }
  }
  const a=structuredClone(permits),b=structuredClone(permits);
  a.business.rules[0].priority=25;
  b.business.rules[1].priority=20;
  assert.deepEqual(merge(permits,a,b).changes.map(row=>row.entry),[allow,keep]);
});

test('Resolving one orphan neither drops another nor mutates the draft when cancelled',async()=>{
  const base=view([group()],rule('voice'),rule('patch'),adSource);
  const mine=structuredClone(base),saved=structuredClone(base);
  const orphan={...exact,domain:'cdn.patch.game.example'};
  mine.business.standalone=[exact,orphan];
  mine.business.exceptions=[allow];
  saved.business.rules[1].enabled=false;
  saved.business.rules[2].enabled=false;
  const original=structuredClone(mine);
  Object.assign(H,{render(){},closeModal(){},toast(){}});
  Object.assign(H.S,{saved,draft:mine});
  H.merge.track(base,'controlled','B',true);
  let body,last,reads=0;
  const open=()=>H.merge.dialog({saved_revision:3,active_generation:'C'},{
    draw:html=>{body=html;for(const id of ['mgPrev','mgNext','mgChoice'])controls[id]={};},
    note:String,item:(a,b)=>a+':'+b,pos:String,btn:String,act:fn=>{last=fn();},
    commit:async accept=>{reads++;accept();}
  });
  const choose=()=>{controls.mgChoice.value='drop';controls.mgChoice.onchange();controls.mgNext.onclick();};
  open();
  assert.ok(body.includes(orphan.domain));
  assert.equal(controls.mgNext.disabled,true);
  choose();
  assert.ok(body.includes(host)&&body.includes('ads → voice'));
  assert.equal(controls.mgNext.disabled,true);
  assert.equal(reads,0);
  assert.deepEqual(H.S.draft,original);
  open();
  assert.equal(controls.mgChoice.value,'');
  choose();
  choose();
  await last;
  assert.equal(reads,1);
  assert.deepEqual(structuredClone(H.S.draft.business.standalone),[exact]);
  assert.equal(H.S.draft.business.exceptions,undefined);
  assert.deepEqual(mine,original);
});

test('Two new parents with the very same ID never acquire each other’s children',()=>{
  const base=view(undefined);
  const a=view([{...group(),name:'Gaming'}],rule('G'),rule('patch','G','PROXY',false));
  const b=view([{...group(),name:'Phone'}],rule('G'),rule('voice'));
  for(const [mine,live] of [[a,b],[b,a]]){
    const pending=merge(base,mine,live);
    assert.deepEqual(pending.changes.map(row=>row.path.at(-1)),['#members']);
    for(const pick of ['mine','live']){
      const {draft}=merge(base,mine,live,{'#members':pick});
      const result=wireIntent(draft,live,live).business;
      assert.deepEqual(structuredClone(result),(pick==='mine'?mine:live).business);
    }
  }
});
