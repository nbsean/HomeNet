// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const assert=require('node:assert/strict'),test=require('node:test'),vm=require('node:vm');
const read=require('../assets/read-source.cjs');
const H={S:{},esc:String,biz05:{t:(zh,en)=>language==='zh'?zh:en}};
const window={HomeNetUI:H},ctx=vm.createContext({H,window,TextEncoder});
const app=read('app.js');
let language='en';
vm.runInContext('H.diffCount='+app.slice(app.indexOf('function diffCount'),app.indexOf('function dirtyCount')),ctx);
for(const file of ['api.js','routes/policies.js','routes/combinations.js','draft-merge.js'])
  vm.runInContext(read(file),ctx,{filename:file});
H.Api=window.HomeNetApi;
const {viewIntent,wireIntent}=H.Api._adapter;
const raw={self_nodes:['f1','f2','a','b'].map(id=>({id,mode:'direct',label:id,via:null,node_ref:'ref_'+id}))};
const base=structuredClone(viewIntent(raw,[]));
H.api={sameNode:(a,b)=>a===b,routeView:d=>viewIntent(wireIntent(d,raw,base),[])};
function compose(d,label,service,front,landing){
  const plan=H.combinations.plan(d,{label,fail_closed:true,paths:[{front:'node:'+front,landing:'node:'+landing}]});
  const draft=structuredClone(plan.draft);
  draft.service_routes[service]=plan.target;
  return draft;
}
const run=(a,b,c,choices=new Map())=>structuredClone(H.merge.merge(a,b,c,null,new Set(),choices));

test('independent new paths cannot acquire the other tab’s service bindings',()=>{
  const game=compose(base,'Game','telegram','f1','a'),pay=compose(base,'Pay','paypal','f2','b');
  const before=structuredClone({base,game,pay});
  for(const [mine,live] of [[game,pay],[pay,game]]){
    const choices=new Map(['front_groups','self_pools','exit_groups'].map(k=>[JSON.stringify([k,mine[k][0].id]),'mine']));
    const out=run(base,mine,live,choices);
    assert.ok(out.conflict);
    assert.equal(out.draft,undefined);
    Object.assign(H.S,{draft:mine,saved:live});
    H.merge.track(base,'controlled','A',true);
    for(language of ['zh','en']){
      let body;
      H.merge.dialog({saved_revision:2,active_generation:'B'},{
        draw:(html,buttons)=>{body=html;assert.equal(buttons,undefined);},
        note:String,item:(label,id)=>label+' '+id,commit:()=>assert.fail('unexpected commit')
      });
      assert.match(body,language==='zh'?/草稿已保留.*变更预览.*放弃修改/:/draft is intact.*Preview changes.*Discard changes/);
      assert.ok(body.includes(out.conflict));
      assert.doesNotMatch(body,/ref_|mgNext|mgChoice/);
      assert.equal(H.S.draft,mine);
      assert.ok(H.merge.pending());
    }
    H.merge.reset();
  }
  assert.deepEqual({base,game,pay},before);
  const recreated=compose(pay,'Game','telegram','f1','a');
  const saved=wireIntent(recreated,wireIntent(pay,raw,base),pay);
  assert.notEqual(saved.service_routes.telegram,saved.service_routes.paypal);
  assert.deepEqual(Array.from(saved.front_groups,g=>g.members[0]),['node:f2','node:f1']);
});

test('each new resource must agree, including order and the failure policy',()=>{
  const mine=compose(base,'Game','telegram','f1','a');
  for(const [key,edit] of [
    ['front_groups',g=>g.members=['node:f2']],['front_groups',g=>g.fallback='direct'],
    ['self_pools',p=>p.nodes=['b']],['self_pools',p=>p.strategy='url-test'],
    ['exit_groups',g=>g.fail_closed=false],['exit_groups',g=>g.members.reverse()]
  ]){
    const first=structuredClone(mine);
    if(key==='exit_groups')first.exit_groups[0].members.push('sub:spare');
    const live=structuredClone(first);
    edit(live[key][0]);
    assert.equal(run(base,first,live).conflict,first[key][0].id);
  }
});

test('new path IDs share the global namespace with other resources, but not rule sets',()=>{
  const d=compose(base,'Game','telegram','f1','a');
  for(const key of ['front_groups','self_pools','exit_groups']){
    const id=d[key][0].id;
    for(const field of ['front_groups','self_pools','exit_groups','subs','self_nodes','listeners','tunnelIDs']){
      if(field===key)continue;
      const other=structuredClone(base);
      if(field==='listeners')other.inbound.listeners.push({id});
      else other[field].push(field==='tunnelIDs'?id:{id});
      assert.equal(run(base,d,other).conflict,id,field);
      assert.equal(run(base,other,d).conflict,id,field);
    }
    const separate=structuredClone(base);
    separate.rule_sets.push({id});
    assert.equal(run(base,d,separate).draft.rule_sets[0].id,id);
  }
});

test('equivalent new paths use the saved row and ordinary changes keep their merge choices',()=>{
  const mine=compose(base,'Shared','telegram','f1','a'),saved=wireIntent(mine,raw,base);
  saved.service_routes={paypal:mine.service_routes.telegram};
  const live=structuredClone(viewIntent(saved,[]));
  const merged=run(base,mine,live);
  assert.deepEqual(merged.changes,[]);
  assert.deepEqual(merged.draft.self_pools,live.self_pools);
  assert.deepEqual(structuredClone(wireIntent(merged.draft,saved,live).service_routes),
    {...mine.service_routes,...saved.service_routes});
  const a=structuredClone(mine),b=structuredClone(mine);
  a.front_groups[0].label='First';
  b.front_groups[0].label='Second';
  const pending=run(mine,a,b);
  assert.equal(pending.changes.length,1);
  const keep=run(mine,a,b,new Map([[pending.changes[0].id,'mine']]));
  assert.deepEqual(keep.draft,a);
});
