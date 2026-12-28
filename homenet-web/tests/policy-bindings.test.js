// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const test=require('node:test'),assert=require('node:assert/strict');
const {readFileSync}=require('node:fs'),{join}=require('node:path'),vm=require('node:vm');
const {PKG}=require('./paths.js');
const read=name=>readFileSync(join(PKG,'assets',name),'utf8');
const services=JSON.parse(read('services.json')).map(([group,ids])=>[group,ids.split(' ')]);
const routes=['services','sources','groups','paths','pools','rule-sets','policies','impact'].map(name=>
  read('routes/'+name+'.js')).join('\n');

function fixture(kind){
  const key=kind+':old',replacement=kind+':new';
  const pool=id=>({id,label:id,nodes:['home'],mode:'direct'});
  const group=id=>({id,name:'Play (Asia)',icon:'game',exit:key});
  const rule=(id,owner='g')=>({id,owner,name:'Game',kind:'personal',domain:id+'.example',match:'suffix',
    enabled:id!=='off',exit:key,dns:key,...(id==='pay'?{}:{inherit:true})});
  const original={
    business:{preset:'balanced',groups:[group('g'),group('other')],
      rules:[rule('game'),rule('pay'),rule('voice','other'),rule('off')],
      standalone:[{domain:'login.game.example',exit:key}]},
    general:{},custom_rules:[],service_routes:{},front_groups:[],subs:[],sensitive:{},
    self_nodes:[{id:'home',label:'Home',mode:'direct'}],self_pools:[pool('old'),pool('new')],
    exit_groups:kind==='pool'?[]:['old','new'].map(id=>({id,label:id,members:['pool:'+id],fail_closed:true}))
  };
  original.business.rules[0].dedicated_exit=key;
  const S={draft:structuredClone(original),saved:original},els={lnScope:{},lnPreview:{replaceChildren(){}},
    lnPick:{value:replacement},lnReplace:{isConnected:true},lnExpand:{checked:false}};
  const H={S,taskRunning:()=>false,api:{isAuthed:()=>true,routeView:d=>d,inspectPaths:async(next,to,from)=>{
    assert.equal(from,key);
    assert.equal(to,replacement);
    return {paths:{expanded:true,saved:{state:'direct'},draft:{state:'direct'}}};
  }}};
  const window={HomeNetUI:H,HomeNetServiceData:{serviceCatalog:services},HomeNetI18n:{lang:()=>'en'},
    HomeNetMessages:{serviceTitles:{},TARGET_ZH:{}}};
  const ctx=vm.createContext({H,S,window,TextEncoder,esc:String,hasCap:()=>true,$:id=>els[id],closeModal(){},render(){},
    openModal(title,body,foot,init){
      assert.match(body,/Independent DNS/);
      assert.match(body,new RegExp('value="'+replacement+'"'));
      assert.doesNotMatch(body,/value="REJECT"/);
      init();
    }});
  for(const file of ['api.js','business-review.js','business-groups.js','business-dns.js'])vm.runInContext(read(file),ctx);
  vm.runInContext(routes+'\nObject.assign(H,{lineRefs,scopedCopy,scopeBox,replaceLine,savedLineKey});',ctx);
  const business=next=>structuredClone(window.HomeNetApi._adapter.wireIntent(next,original,original).business);
  return {original,S,els,H,key,replacement,business,field:kind==='pool'?'self_pools':'exit_groups'};
}

for(const kind of ['pool','exit']){
  test('F07 '+kind+' scoped copy follows explicit inheritance and pins only a selected exit',()=>{
    const {original,els,H,key,business,field}=fixture(kind);
    const menu=H.scopeBox(original,key);
    assert.match(menu,/Copy for default and inherited groups · Play \(Asia\) \(g\)/);
    assert.match(menu,/Copy and pin this group · Game \(off\)/);
    assert.match(menu,/Copy only for · Game \(pay\)/);
    const refs=H.lineRefs(original,key);
    for(const target of ['g','game','off','pay','dedicated_exit','dns']){
      const next=structuredClone(original),expected=structuredClone(original.business);
      const index=refs.findIndex(x=>x.group?.id===target||x.field==='exit'&&x.rule?.id===target||x.field===target);
      assert.notEqual(index,-1);
      els.lnScope.value=String(index);
      assert.ok(H.scopedCopy(next,key,{...original[field][0],label:'Copy'}));
      const id=kind+':'+next[field].at(-1).id;
      assert.notEqual(id,key);
      if(target==='g'){
        expected.groups[0].exit=expected.rules[0].exit=expected.rules[3].exit=id;
      }else if(target==='dedicated_exit'||target==='dns')expected.rules[0][target]=id;
      else{
        const row=expected.rules.find(x=>x.id===target);
        row.exit=id;delete row.inherit;
      }
      assert.deepEqual(business(next),expected);
    }
  });
  test('F07 '+kind+' replace-all preserves inheritance, rebinds DNS and waits for scope confirmation',async()=>{
    const {original,S,els,H,key,replacement,business,field}=fixture(kind);
    H.replaceLine(S.draft,key);
    await els.lnPick.onchange();
    assert.equal(els.lnReplace.disabled,true);
    els.lnReplace.onclick();
    assert.deepEqual(S.draft,original);
    els.lnExpand.checked=true;
    els.lnExpand.onchange();
    els.lnReplace.onclick();
    assert.equal(S.draft[field].length,1);
    const expected=structuredClone(original.business);
    for(const g of expected.groups)g.exit=replacement;
    for(const r of expected.rules)r.exit=r.dns=replacement;
    expected.rules[0].dedicated_exit=expected.standalone[0].exit=replacement;
    assert.deepEqual(business(S.draft),expected);
  });
}

test('a scoped copy respects listener IDs, pending resources and the UTF-8 label limit',()=>{
  for(const kind of ['pool','exit'])for(const label of ['游戏专用优质固定线路','A🎮🎮🎮🎮🎮🎮七','HK-北岸线路-支付测试']){
    const {original,els,H,key,field}=fixture(kind);
    const next=structuredClone(original);
    next.inbound={enabled:false,listeners:[{id:kind+'_1'}]};
    next.tunnelIDs=[kind+'_2'];
    next.front_groups.push({id:kind+'_3',members:[]});
    const group=next[field][0];
    group.label=label;
    els.lnScope.value=String(H.lineRefs(next,key).findIndex(r=>r.rule?.id==='game'&&r.field==='exit'));
    assert.equal(H.scopedCopy(next,key,group),true);
    const copy=next[field].at(-1);
    assert.equal(copy.id,kind+'_4');
    assert.ok(copy.label.endsWith(' · '+copy.id)&&Buffer.byteLength(copy.label)<=32);
    assert.equal(Buffer.from(copy.label).toString(),copy.label);
    assert.equal(group.label,label);
  }
});

test('only the matching saved resource can be a path comparison baseline',()=>{
  for(const kind of ['pool','exit']){
    const {H,original,key,field}=fixture(kind);
    assert.equal(H.savedLineKey(original,key),key);
    const next=structuredClone(original);
    next[field]=next[field].filter(g=>g.id!=='old');
    assert.equal(H.savedLineKey(next,key),undefined);
    assert.equal(H.savedLineKey(original,kind+':newDraft'),undefined);
    assert.equal(H.savedLineKey(original,''),undefined);
  }
});
