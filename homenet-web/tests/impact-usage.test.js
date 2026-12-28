// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const test=require('node:test'), assert=require('node:assert/strict');
const {readFileSync}=require('node:fs'), {join}=require('node:path'), vm=require('node:vm');
const {PKG}=require('./paths.js');
const read=name=>readFileSync(join(PKG,'assets',name),'utf8');
const serviceCatalog=JSON.parse(read('services.json')).map(([group,ids])=>[group,ids.split(' ')]);
const routes=['services','sources','groups','paths','pools','rule-sets','policies','impact']
  .map(name=>read('routes/'+name+'.js')).join('\n');

function fixture(){
  const exit='exit:Game';
  const rule=(id,owner,opts)=>({id,owner,kind:'personal',name:'Voice (EU)',enabled:true,match:'suffix',
    domain:id+'.example',exit,dns:'follow',...opts});
  const d={
    business:{preset:'balanced',
      groups:['g','other'].map(id=>({id,name:'Team (East)',exit})),
      rules:[rule('voice','g',{inherit:true,dns:exit}),rule('fixed','other'),
        rule('off','g',{inherit:true,enabled:false}),rule('pay','other',{exit:'DIRECT',fallback:exit})],
      standalone:[{domain:'login.voice.example',exit}]},
    general:{business_parts:{downloads:exit}},sensitive:{ai:{pools:[],fail_closed:true},hq_ip:{pools:[],fail_closed:true}},
    subs:[{id:'s1',label:'Main',role:'standard'},{id:'s2',label:'Secondary',role:'low_cost'}],
    self_nodes:['F1','F2','A'].map(id=>({id,label:id,mode:'direct'})),
    front_groups:[{id:'F',members:['node:F1','node:F2'],fallback:'reject'}],
    self_pools:[{id:'P',label:'Landing',nodes:['A'],front_group:'F'}],
    exit_groups:[{id:'Game',label:'Play',members:['pool:P','sub:s1:HK'],fail_closed:true}],
    service_routes:{telegram:exit},custom_rules:[{target:'DIRECT',dns_target:exit}]
  };
  const S={draft:d,saved:structuredClone(d),session:'first'}, els={},log=[];
  const H={S,taskRunning:()=>false,diffCount:(a,b)=>Number(JSON.stringify(a)!==JSON.stringify(b)),
    api:{isAuthed:()=>true,routeView:d=>d,sameNode:(a,b)=>a===b,
    planSession:()=>S.session,async inspectPaths(input,key){
      log.push(['paths',key]);
      const path={state:key==='AI'?'reject':'paths',paths:[{front:'node:F1',landing:'node:A'}]};
      return {paths:{draft:path,saved:path,target:key,previous:key}};
    }},
    focusBusiness:(...args)=>log.push(['focus',...args])};
  const dictionary=JSON.parse(read('en.json'));
  const window={HomeNetUI:H,HomeNetI18n:{lang:()=>'en',tr:s=>dictionary[s]||s},HomeNetServiceData:{serviceCatalog},
    HomeNetMessages:{STRAT_ZH:JSON.parse(read('messages.json')).STRAT_ZH,serviceTitles:{telegram:'Telegram'},TARGET_ZH:{}}};
  const ctx=vm.createContext({window,H,S,esc:v=>String(v).replaceAll('<','&lt;'),$:id=>els[id],hasCap:()=>true,
    toast:msg=>log.push(['toast',msg]),closeModal(){els.lnWhere.isConnected=false;},render(){log.push(['render']);},
    document:{querySelector:sel=>({click(){log.push(['go',sel]);}})},
    openModal(title,body,foot,mount){
      els.lnWhere={isConnected:true};els.lnUsers={};
      els.mount=mount();
    }});
  for(const file of ['api','business-review','business-groups','business-dns','review'])vm.runInContext(read(file+'.js'),ctx);
  vm.runInContext(routes+'\nObject.assign(H,{usageIndex,dependents,lineInfo,lineGuard,replaceLine,pendingLines});',ctx);
  return {d,H,S,els,log,window,open(key){H.lineInfo(d,key);return els.mount;}};
}

test('draft first hops invalidate the dependent live path only, and discard restores it',()=>{
  const {d,H,S}=fixture();
  d.front_groups.push({id:'Other',members:['node:F2'],fallback:'reject'});
  d.self_pools.push({id:'Q',label:'Landing',nodes:['A'],front_group:'Other'});
  d.exit_groups.push({id:'Other',members:['pool:Q'],fail_closed:true});
  S.saved=structuredClone(d);
  const state=change=>{
    const draft=structuredClone(d);change(draft);
    return H.pendingLines(S.saved,draft);
  };
  for(const edit of [x=>x.self_pools[0].front_group='Other', x=>x.front_groups[0].members.reverse(),
    x=>x.self_nodes[0].label='Renamed']){
    const dirty=state(edit);
    for(const k of ['pool:P','exit:Game'])assert(dirty.has(k),k);
    for(const k of ['pool:Q','exit:Other'])assert(!dirty.has(k),k);
  }
  assert(state(x=>x.subs[0].label='Standby').has('exit:Game'));
  assert.equal(state(()=>{}).size,0);
});

test('a saved overview resolves pool overrides before the landing node relay',()=>{
  const {d,H}=fixture(),p=d.self_pools[0],n=d.self_nodes[2];
  n.mode='relay';n.via={upstream:'s1'};
  assert.equal(H.savedFront(d,p),'F');
  p.front_group='';p.front='direct';
  assert.equal(H.savedFront(d,p),'');
  delete p.front;n.via={front_group:'F'};
  assert.equal(H.savedFront(d,p),'F');
  n.via={upstream:'s1',region:'JP'};
  assert.equal(H.savedFront(d,p),'Main · JP');
  p.nodes.push('F2');
  assert.equal(H.savedFront(d,p),'Mixed relays');
  d.self_nodes[1].via={upstream:'s2'};
  assert.equal(H.savedFront(d,p),'Multiple relays');
});

test('usage follows the same fields from node, front group, landing, exit and standby subscription',()=>{
  const {d,H}=fixture(),index=H.usageIndex(d),before=structuredClone(d);
  for(const from of ['node:F1','front:F','node:A','pool:P','exit:Game']){
    const rows=index(from),keys=new Map(rows.map(row=>[row.key,row]));
    assert.equal(keys.size,rows.length);
    for(const key of ['parent:g','rule:voice:exit','rule:voice:dns','rule:fixed:exit','service:telegram',
      'part:downloads','part:downloads_extra','custom:0:dns','dns:login.voice.example'])
      assert.equal(keys.get(key).rank,0,from+' → '+key);
    assert.equal(keys.get('rule:pay:fallback').rank,1);
    assert.equal(keys.get('parent:other').rank,2); // all children fixed
    assert.equal(keys.get('rule:off:exit').rank,3);
    assert.notEqual(keys.get('parent:g').name,keys.get('parent:other').name);
    assert.notEqual(keys.get('rule:fixed:exit').name,keys.get('rule:voice:exit').name);
  }
  for(const from of ['node:F2','sub:s1'])assert.equal(index(from).find(x=>x.key==='rule:voice:exit').rank,1);
  const text=H.nodeImpact(d,['F1','F2']).join('\n');
  for(const phrase of ['No backup first hop','Affected landing pool · Landing','Inherited','Pinned','Independent DNS',
    'Exact DNS','Default service exit','Disabled','#1 · DNS','Team (East)','Voice (EU)'])assert.ok(text.includes(phrase),phrase);
  assert.deepEqual(d,before);
});

test('a paused service keeps all route references dormant, except exact DNS shared with another service',()=>{
  const {d,H}=fixture();
  d.business.groups[0].disabled=true;
  const rank=key=>H.usageIndex(d)('node:F1').find(x=>x.key===key).rank;
  for(const key of ['parent:g','rule:voice:exit','rule:voice:dns','dns:login.voice.example'])assert.equal(rank(key),3);
  assert.equal(rank('rule:fixed:exit'),0);
  d.business.rules[1].domain='voice.example';
  assert.equal(rank('dns:login.voice.example'),0);
});

test('a default with no inherited traffic remains visible without claiming any active child',()=>{
  const {d,H}=fixture();
  for(const r of d.business.rules){r.exit='DIRECT';r.dns='follow';delete r.inherit;delete r.fallback;}
  const rows=H.usageIndex(d)('node:F1');
  assert.equal(rows.filter(x=>x.owner&&x.rank===2).length,2);
  assert.ok(!rows.some(x=>x.rule));
  assert.match(H.nodeImpact(d,['F1']).join('\n'),/Retained.*Default service exit/);
});

test('pool front overrides, regional first hops and exclusions do not propagate to unrelated landings',()=>{
  const {d,H}=fixture();
  d.self_nodes[2]={id:'A',mode:'relay',via:{role:'low_cost',region:'HK'}};
  const uses=sub=>H.usageIndex(d)('sub:'+sub).some(x=>x.key==='pool:P');
  assert.ok(!uses('s1')&&!uses('s2'));
  delete d.self_pools[0].front_group;
  assert.ok(!uses('s1')&&uses('s2'));
  d.self_pools[0].front='direct';
  assert.ok(!uses('s1')&&!uses('s2'));
  d.front_groups=[];
  d.self_pools[0].auto={exclude:['F1']};
  d.self_pools[0].nodes=[];
  const rows=H.usageIndex(d)('node:F1');
  assert.deepEqual(Array.from(rows,x=>x.key),['exclude:P']);
});

test('inspection jumps by business ID and field, with no active query on nodes or read-only views',async()=>{
  const {d,S,open,els,log}=fixture();
  const before=structuredClone(d);
  await open('node:F1');
  const html=els.lnUsers.innerHTML;
  assert.match(html,/data-ln-biz="other" data-ln-ref="parent:other"/);
  assert.match(html,/data-ln-biz="g" data-ln-rule="voice" data-ln-ref="rule:voice:dns"/);
  assert.match(html,/data-ln-biz="g" data-ln-rule="voice" data-ln-ref="dns:login.voice.example"/);
  assert.match(html,/data-ln-biz="" data-ln-rule="telegram"/);
  assert.deepEqual(log,[]);
  els.lnUsers.onclick({target:{closest:()=>({dataset:{lnBiz:'other',lnRule:'fixed'}})}});
  assert.deepEqual(log,[['focus','other','fixed'],['go','[data-tab="biz"]']]);
  S.businessWrite=false;
  await open('exit:Game');
  assert.equal(els.lnWhere.textContent,'Paths unknown');
  assert.deepEqual(log.filter(x=>x[0]==='paths'),[]);
  S.businessWrite=true;
  await open('AI');
  assert.match(els.lnWhere.innerHTML,/Reject, no DNS requests/);
  await open('exit:Game');
  assert.match(els.lnWhere.innerHTML,/F1 → A/);
  assert.deepEqual(d,before);
  d.exit_groups[0].members=[];
  await open('exit:Game');
  assert.match(els.lnWhere.textContent,/Needs correction/);
  await open('pool:missing');
  assert.equal(els.lnWhere.textContent,'Not configured');
  assert.equal(log.filter(x=>x[0]==='paths').length,2);
});

test('session, draft and modal changes invalidate pending usage results and stale scope edits',async()=>{
  for(const change of ['session','draft','modal']){
    const {H,d,S,open,els}=fixture();
    let finish;
    H.api.inspectPaths=()=>new Promise(done=>{finish=done;});
    const guard=H.lineGuard(d);
    const reading=open('exit:Game');
    if(change==='session')S.session='second';
    if(change==='draft')d.business.rules.reverse();
    if(change==='modal')els.lnWhere.isConnected=false;
    finish({paths:{saved:{state:'direct'},draft:{state:'reject'}}});
    await reading;
    assert.equal(els.lnWhere.innerHTML,undefined);
    if(change!=='modal')assert.equal(guard(),false);
  }
});

test('replacement always reviews the selected candidate and will not spend consent on a different scope',async()=>{
  const {H,d,S,els}=fixture();
  const requests=[];
  H.api.inspectPaths=(_,to)=>new Promise(done=>requests.push({done,to}));
  const pick=els.lnPick={value:'PROXY'},btn=els.lnReplace={isConnected:true};
  els.lnPreview={replaceChildren(){els.lnExpand={checked:false};}};
  H.replaceLine(d,'exit:Game');
  const first=pick.onchange();
  pick.value='LOW_COST';
  const second=pick.onchange();
  assert.deepEqual(requests.map(x=>x.to),['PROXY','LOW_COST']);
  const result={paths:{saved:{state:'direct'},draft:{state:'direct'},expanded:true}};
  requests[1].done(result);
  await second;
  const pending=btn.onclick;
  requests[0].done(result);
  await first;
  assert.equal(btn.onclick,pending);
  els.lnExpand.checked=true;
  els.lnExpand.onchange();
  pick.value='PROXY';
  const third=pick.onchange();
  pending();
  assert.equal(S.draft,d);
  requests[2].done(result);
  await third;
  assert.equal(btn.disabled,true);
  btn.onclick();
  assert.equal(S.draft,d);
  els.lnExpand.checked=true;
  els.lnExpand.onchange();
  S.session='changed';
  btn.onclick();
  assert.equal(S.draft,d);
  assert.equal(S.draft.business.groups[0].exit,'exit:Game');
});

test('a multi-edit review projects once against the old document and visits each side only once',()=>{
  const {H,S,d}=fixture(),old=S.saved;
  old.custom_rules=d.custom_rules=[];
  d.subs[0].label='Edited';
  d.self_pools[0].label='Other pool';
  d.front_groups[0].members.reverse();
  d.exit_groups[0].members.reverse();
  const view=structuredClone(d);
  view.self_nodes[2].label='Updated on the wire';
  let reads=0;
  H.api.routeView=(doc,base)=>{
    reads++;
    assert.equal(base,old);
    assert.equal(doc,d);
    return view;
  };
  const affected=H.affected,visited=[];
  H.affected=(doc,keys)=>{
    visited.push(doc);
    assert.deepEqual(Array.from(keys),['node:A','pool:P','sub:s1','front:F','exit:Game']);
    return affected(doc,keys);
  };
  H.recordChanges(old,d);
  assert.equal(reads,1);
  assert.equal(visited.length,2);
  assert.equal(visited[0],old);
  assert.equal(visited[1],view);
  const text=S.changeLog[0].rows.find(([label])=>label==='可能影响')[1];
  assert.match(text,/Independent DNS/);
  assert.match(text,/Exact DNS/);
});

test('a reread of the confirmed revision keeps the editor, a new baseline invalidates it',()=>{
  const {H,S,d}=fixture();
  let stamp=S.savedStamp='r8/first';
  H.api.savedStamp=()=>stamp;
  const valid=H.lineGuard(d);
  S.saved=structuredClone(S.saved);
  assert.equal(valid(),true);
  stamp='r9/other';
  assert.equal(valid(),false);
  S.savedStamp=stamp;
  assert.equal(valid(),false);
});

test('subscription order and explicit roles bound backup scope to the selected front',()=>{
  const {H,d}=fixture(),pool=d.self_pools[0];
  delete pool.front_group;
  pool.front='low_cost';
  const rank=id=>H.usageIndex(d)('sub:'+id).find(x=>x.key==='pool:P')?.rank;
  assert.equal(rank('s2'),0);
  assert.equal(rank('s1'),1);
  pool.front='low_cost_only';
  assert.equal(rank('s1'),undefined);
  assert.equal(rank('s2'),0);
  pool.front='standard';
  assert.equal(rank('s1'),0);
  assert.equal(rank('s2'),1);
});

test('manual direct-first selectors expose potential proxy users, not independent DNS',()=>{
  const {d,H}=fixture();
  d.custom_rules=[{target:'CHINA',dns_target:'DIRECT'},{target:'DIRECT_FIRST'}];
  const rows=new Map(H.usageIndex(d)('sub:s1').map(row=>[row.key,row]));
  for(const key of ['custom:0','custom:1','service:apple','service:microsoft','part:apple_cdn'])
    assert.equal(rows.get(key)?.rank,1,key);
  assert.ok(!rows.has('custom:0:dns'));
});

test('overview localizes route fragments without translating names or changing the route',()=>{
  const {d,H,window}=fixture();
  d.front_groups[0].label='钱包（日常）';
  d.self_pools[0].label='备用';
  d.subs[0].label='上游 (HK)';
  const route=()=>H.routePath(d,'exit:Game');
  const [_,via,fail]=route();
  assert.match(via,/备用（钱包（日常） \[F1 → F2 · Reject connections\] → A） \/ Backup · 上游 \(HK\) · Hong Kong/);
  assert.equal(fail,'Reject connections');
  delete d.self_pools[0].front_group;
  for(const [front,label] of [['direct','Direct'],['standard','Standard relay'],['low_cost','Low-cost relay · Fall back to the standard front'],['low_cost_only','Low-cost relay · Reject connections']]){
    d.self_pools[0].front=front;
    const snap=structuredClone(d);
    assert.ok(route()[1].includes('备用（'+label+' → A）'));
    assert.deepEqual(d,snap);
  }
  d.self_pools[0].strategy='load-balance';
  assert.ok(route()[1].includes('备用 · Load balance'));
  d.self_pools[0].strategy='fallback';
  d.self_pools[0].nodes=[];
  assert.ok(route()[1].includes('备用（No matching nodes）'));
  window.HomeNetI18n.lang=()=>'zh';
  assert.ok(route()[1].includes('备用（无匹配节点） / 备用 · 上游 (HK) · 香港'));
  assert.equal(route()[2],'拒绝连接');
});
