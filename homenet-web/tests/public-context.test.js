// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const test=require('node:test'),assert=require('node:assert/strict');
const {readFileSync}=require('node:fs'),{join}=require('node:path'),vm=require('node:vm');
const ad={domain:'pay.example',source:'ads_domain',owner:'paypal_domain'};
const call={domain:'call.game.example',source:'sk_download',owner:'rule:G.call'};
const patch={domain:'patch.game.example',source:'sk_download_extra',owner:'rule:G.patch'};
const watcher={...patch,domain:'cdn.game.example'};
function hit(source,target='PROXY',dns='DIRECT',hidden){
  return {traffic:{source,target,hidden},dns:{source,target:dns,hidden}};
}
function change(x,trial){
  return {domain:x.domain,before:hit(x.owner),after:hit(x.source,'LOW_COST','LOW_COST',x.owner),
    ...(trial==='exact_download'?{trial_limit:trial}:{trial})};
}
const opts={state:'blocked',changes:[change(ad,'exact'),change(call,'exact_download'),change(patch,'order')]};
// Script only the responses of the existing admin task. No domain matching
// or approval generator in the fixture.
function fixture(en=false){
  const reg={head:'h',active_generation:'g',active_index:'A',baseline:'registered',saved_differs:false,saved_revision:2};
  const cfg={...opts},req=[],links=[],state={planAdmin:true,generation:'g',route:'biz',saved:{},draft:{unrelated:'keep'}};
  let session=1,html,fields,navigation;
  const button=(id,text)=>'<button id="'+id+'">'+text+'</button>';
  function draw(body,footer=''){
    html=body+footer;
    fields={modalBody:{querySelectorAll:()=>links}};
    for(const [,id] of html.matchAll(/ id="([^"]+)"/g))fields[id]={click:()=>fields[id].onclick(),focus(){}};
    links.splice(0);
    for(const [,pkOwner,pkDomain] of html.matchAll(/data-pk-owner="([^"]+)" data-pk-domain="([^"]+)"/g))
      links.push({dataset:{pkOwner,pkDomain}});
  }
  const run=async request=>{
    req.push(structuredClone(request));
    if(request.action==='read')return reg;
    const c={requires_permission:true,evidence:[0,1].map(()=>({verified_domain_stream:true,sources:[{active:true,status:'META'}]})),...cfg};
    return {head:'h',active_generation:'g',saved_revision:2,current_index:'A',candidate_index:cfg.slot||'B',
      change_count:c.changes.length,fingerprint:'private',challenge:'private',state:c.state,comparison:c};
  };
  const host={S:state,esc:String,biz05:{t:(zh,english)=>en?english:zh},api:{planSession:()=>session,savedStamp:()=>2},
    validHost:x=>/^[a-z0-9.-]+$/.test(x),savedPlan:{source:x=>x,open:(a,b,c,selection)=>open(selection)},merge:{observe(){}},
    $:id=>fields[id],onClick:(id,handler)=>{fields[id].onclick=handler;},dirtyCount:()=>1,refreshAfterTask:async()=>{},
    lookupDecision:(label,hit,d,paths)=>JSON.stringify([label,hit,paths]),render(){},closeModal(){},focusBusiness:(...x)=>navigation=x,
    personalRows:()=>[{id:'G.call',owner:'G'},{id:'G.patch',owner:'G'}]};
  const w={HomeNetUI:host,HomeNetServiceData:{serviceCatalog:[['PAY',['paypal']]]}};
  for(const f of ['public-context.js','public-update.js'])
    vm.runInNewContext(readFileSync(join(__dirname,'..','assets',f),'utf8'),{window:w});
  const open=selection=>host.updateRules({selection,run,act:fn=>fn(),draw,alive:()=>true,settled(){},current(){},pending:()=>false,
    btn:button,must:b=>assert.ok(b),key:2,stamp:r=>r.saved_revision,digest:Boolean,note:String,problem:String,item:(k,v)=>k+v,
    source:x=>x,section:(k,v)=>k+v,nextPage:()=>0,projected:()=>false,consent:body=>draw(body,button('planApply','Save')),
    routes:(c,action)=>c.changes.map(x=>x.domain+(action?action(x):'')).join('')}).inspect();
  const click=id=>{assert.ok(fields[id],id+' absent');return fields[id].click();};
  const query=domain=>{fields.pkDomain.value=domain;return click('pkLookup');};
  return {open,click,query,reg,req,cfg,links,state,plan:host.savedPlan,context:host.updateContext,
    last:()=>req.at(-1),html:()=>html,fields:()=>fields,navigate:()=>navigation,expire:()=>session++};
}

test('F07 domain and service return use the original candidate, never a consent or a private draft',async()=>{
  const f=fixture(),draft=structuredClone(f.state.draft);
  await f.plan.service(ad.owner);
  const input=f.fields().pkDomain;
  input.value='pay.example';input.onkeydown({key:'Enter',isComposing:true});
  for(const s of ['bad','*.example.com','1.1.1.1','2001:db8::1'])await f.query(s);
  assert.deepEqual(f.req,[{action:'read'}]);
  f.cfg.query=change(ad,'exact');
  await f.query('PAY.Example.');
  assert.equal(f.last().domain,ad.domain);
  f.cfg.changes=[change(call,'exact_download'),change(patch,'order')];
  await f.click('pkFix0');
  assert.deepEqual(f.last().proposal,{exceptions:[ad]});
  f.links.find(x=>x.dataset.pkOwner===call.owner).onclick();
  assert.deepEqual(f.navigate(),['G','G.call']);
  assert.match(f.plan.returnLink(),/pkResume/);
  f.cfg.query=change(call,'exact_download');
  await f.plan.resume();
  assert.deepEqual(f.last(),{action:'preview',head:'h',domain:call.domain,offset:0,proposal:{exceptions:[ad]}});
  await f.click('pkFix0');
  assert.deepEqual(f.last().proposal,{exceptions:[ad,call]});
  assert.equal(JSON.stringify(f.context.current()).includes('private'),false);
  assert.deepEqual(f.state.draft,draft);
  f.expire();
  assert.equal(f.plan.returnLink(),'');
  assert.ok(!f.context.current());
});

test('F07 wrong ownership, a new slot and cancellation do not replace a previous trial',async()=>{
  const f=fixture(true);
  await f.open();await f.click('pkPreview');await f.click('pkFix0');
  const held=structuredClone(f.context.current());
  await f.plan.service(call.owner);
  f.cfg.query=change(ad,'exact');
  await f.query(ad.domain);
  assert.match(f.html(),/Ownership not verified/);
  assert.doesNotMatch(f.html(),/id="pkFix|planApply/);
  f.cfg.slot='C';
  await f.plan.resume();
  assert.match(f.html(),/candidate changed/);
  await f.click('pkBack');await f.click('pkPreview');
  assert.match(f.html(),/Preview current files/);
  const n=f.req.length;
  await f.click('pkBack');
  assert.equal(f.req.length,n);
  delete f.cfg.query;
  await f.click('pkPreview');await f.click('pkFresh');await f.click('pkFix0');
  assert.deepEqual(structuredClone(f.context.current()),held);
  assert.ok(f.req.every(x=>['read','preview'].includes(x.action)));
  f.reg.head='changed';
  await f.plan.resume();
  assert.equal(f.last().action,'read');
  assert.ok(!f.context.current());
});

test('F07 only compiler-identified temporary keeps are absorbed. Undo retains the ad and the other download',async()=>{
  const f=fixture(),other={...watcher,domain:'other.game.example',source:'sk_download'};
  await f.open();
  f.context.remember(f.reg,'B',{exceptions:[ad,other,watcher]},ad.domain,ad.owner);
  f.cfg.query=change(ad,'exact');
  f.cfg.changes=[change(patch,'order')];
  await f.plan.resume();
  await f.click('pkAll');
  f.cfg.state='reviewable';
  f.cfg.preserve={...patch,replaced_keep:watcher.domain};
  f.cfg.changes=[];
  await f.click('pkFix0');
  assert.deepEqual(f.last().proposal,{exceptions:[ad,other,watcher],preserve:patch});
  assert.match(f.html(),/替代临时保留项/);
  assert.deepEqual(structuredClone(f.context.current().proposal),{exceptions:[ad,other],preserve:patch});
  await f.click('pkUndo2');
  assert.deepEqual(f.last().proposal,{exceptions:[ad,other]});
});

test('F07 an ad suffix, unproven ownership and inactive controls cannot present an exact action',async()=>{
  const f=fixture();
  f.cfg.changes=[{...change(ad,''),trial_limit:'ad_suffix'},{...change(patch,''),branch_example:true}];
  await f.open();await f.click('pkPreview');
  assert.match(f.html(),/不能单点放行/);
  assert.doesNotMatch(f.html(),/id="pkFix/);
  f.reg.saved_differs=true;
  await f.plan.service(ad.owner);
  assert.match(f.html(),/已保存但未生效/);
  assert.doesNotMatch(f.html(),/id="pkLookup|id="pkPreview/);
  f.reg.saved_differs=false;f.reg.baseline='ordinary';
  await f.plan.service(call.owner);
  assert.match(f.html(),/首次纳管/);
  assert.doesNotMatch(f.html(),/id="pkLookup/);
});

test('F07 service removal selects the exact active point with its source and no unrelated choices',async()=>{
  const f=fixture();
  f.reg.active_recipe={cuts:[ad,call],order:patch};
  f.reg.draft={sequence:1,current_index:'A',candidate_index:'B',proposal:{exceptions:[ad]}};
  await f.plan.service(call.owner);
  assert.match(f.html(),/pkDrop0/);
  assert.doesNotMatch(f.html(),/pkDrop1/);
  f.cfg.slot='A';
  await f.click('pkDrop0');
  assert.deepEqual(f.last(),{action:'review_withdraw',head:'h',domain:call.domain,offset:0,remove:{exceptions:[call]}});
  assert.match(f.html(),/继续保留/);
  assert.match(f.html(),/pay\.example/);
  assert.match(f.html(),/patch\.game\.example/);
  assert.deepEqual(f.reg.draft.proposal,{exceptions:[ad]});
});

test('F07 selected service can only stage the witnessed domain. A later retry preserves other choices',async()=>{
  const f=fixture();
  await f.plan.service(call.owner,call.domain);
  f.cfg.query=change(call,'exact_download');
  await f.query(call.domain);
  assert.match(f.html(),/试算单域保留/);
  assert.doesNotMatch(f.html(),/试算精确豁免|试算整组调序/);
  f.cfg.changes=[change(ad,'exact'),change(patch,'order')];
  await f.click('pkFix0');
  assert.deepEqual(f.last().proposal,{exceptions:[call]});
  const prior=structuredClone(f.context.current());
  f.cfg.state='invalid_exception';
  await f.click('pkFix0');
  assert.deepEqual(structuredClone(f.context.current()),prior);
  await f.click('pkBack');
  assert.deepEqual(f.last().proposal,{exceptions:[call]});
});

test('F07 search prefers a proven visible service, never a hidden download or an ambiguous owner',()=>{
  const f=fixture(),affected=(kind,source,hidden,owner)=>f.plan.affected({before:{traffic:{kind,source,hidden,owner}}});
  assert.equal(affected('business',call.owner,call.source,'G'),call.owner);
  assert.equal(affected('business',call.owner,call.source,'other'),'');
  assert.equal(affected('fixed',ad.owner,ad.source),ad.owner);
  assert.equal(affected('service',ad.owner),ad.owner);
  assert.equal(affected('ad',ad.source,ad.owner),ad.owner);
  assert.equal(affected('download',call.source,call.owner),call.owner);
  assert.equal(affected('ad',ad.source,call.owner+','+ad.owner),'');
  assert.equal(affected('download',call.source,'rule:gone'),'');
  assert.equal(affected('system','MATCH'),'');
});
test('F07 a suffix witness authorizes a group trial only, never an exact bypass',async()=>{
  const f=fixture();
  f.cfg.changes=[change(patch,'order')];
  f.cfg.query=change(patch,'order');
  await f.plan.service(patch.owner,patch.domain);
  assert.ok(f.html().includes('value="'+patch.domain+'"'));
  await f.query(patch.domain);
  assert.doesNotMatch(f.html(),/试算单域保留|试算精确豁免/);
  await f.click('pkFix0');
  assert.deepEqual(f.last().proposal,{preserve:patch});
});

test('F07 both hidden lanes are reachable, mismatched point evidence never replaces the prior trial',async()=>{
  const f=fixture(),entry=change(ad,'exact');
  entry.after.dns.hidden=call.owner;
  f.cfg.changes=[entry];
  await f.open();await f.click('pkPreview');
  assert.deepEqual(f.links.map(b=>b.dataset.pkOwner),[ad.owner,call.owner]);
  await f.click('pkFix0');
  const held=structuredClone(f.context.current());
  await f.plan.service(ad.owner);
  f.cfg.query=change({...ad,domain:'different.example'},'exact');
  await assert.rejects(f.query(ad.domain));
  assert.deepEqual(structuredClone(f.context.current()),held);
});

test('F07 rechecking prior approval scope retains unrelated trials and preserves the entered host on return',async()=>{
  const f=fixture();
  f.reg.active_recipe={cuts:[ad],order:patch};
  f.reg.draft={sequence:1,current_index:'A',candidate_index:'B',proposal:{exceptions:[call]}};
  f.cfg.state='correction_recheck_required';
  f.cfg.changes=[];
  f.cfg.query=change(call,'exact_download');
  f.cfg.continuity=[ad,patch].map(x=>({...x,state:'confirmation_required'}));
  await f.plan.service(call.owner);
  await f.query(call.domain);
  await f.click('pkBack');
  assert.ok(f.html().includes('value="'+call.domain+'"'));
  await f.query(call.domain);
  await f.click('pkFix0');
  assert.deepEqual(f.last().proposal,{exceptions:[ad,call],preserve:patch});
  assert.deepEqual(f.reg.draft.proposal,{exceptions:[call]});
});

test('F07 inspecting an existing exception cannot clear the service ownership block',async()=>{
  const f=fixture(true),other={...ad,domain:'other.example'};
  f.context.remember(f.reg,'B',{exceptions:[ad]},ad.domain,ad.owner);
  const original=structuredClone(f.context.current());
  f.cfg.state='reviewable';
  f.cfg.query=change(other,'exact');
  await f.plan.service(call.owner,call.domain);
  await f.query(other.domain);
  assert.match(f.html(),/Ownership not verified/);
  f.cfg.query=change(ad,'exact');
  await f.click('pkSee0');
  assert.match(f.html(),/Ownership not verified/);
  assert.doesNotMatch(f.html(),/id="pkFix|pkUndo|planApply/);
  assert.deepEqual(structuredClone(f.context.current()),original);
  await f.click('pkAll');
  assert.ok(f.fields().planApply&&f.fields().pkUndo0);
  assert.ok(f.req.every(x=>x.action==='read'||x.action==='preview'));
});

test('a blocked ad trial does not freeze download caches or allow a second correction on the same domain',async()=>{
  for(const en of [false,true]){
    const f=fixture(en);
    const raw=hit(ad.source,'REJECT','BLOCK',ad.owner);
    const before=hit(ad.owner);
    const override=hit(call.source,'LOW_COST','LOW_COST',ad.owner);
    await f.plan.service(ad.owner);
    f.cfg.changes=[f.cfg.query={domain:ad.domain,before,after:raw,trial:'exact'}];
    await f.query(ad.domain);
    f.cfg.changes=[f.cfg.query={domain:ad.domain,before,after:override,uncorrected:raw,trial_limit:'exact_download'}];
    await f.click('pkFix0');
    assert.match(f.html(),en?/does not freeze dynamic rules/:/阻止候选不会冻结动态规则/);
    assert.match(f.html(),en?/reroute traffic and DNS/:/流量和 DNS 仍可能改道/);
    assert.match(f.html(),/sk_download/);
    assert.ok(f.fields().pkUndo0);
    assert.doesNotMatch(f.html(),/id="pkFix|planApply/);
    assert.deepEqual(f.last().proposal,{exceptions:[ad]});
    assert.ok(f.req.every(x=>['read','preview'].includes(x.action)));
  }
});

test('F07 only a return to both original sources can explain a continued business rejection',async()=>{
  for(const en of [false,true]){
    const original=hit(ad.owner,'REJECT','BLOCK'),raw=hit(ad.source,'REJECT','BLOCK',ad.owner);
    for(const [after,returned] of [[original,true],[hit('other','REJECT','BLOCK'),false],
      [{...original,dns:raw.dns},false],[hit(ad.owner,'REJECT','DIRECT'),false],[raw,false]]){
      const f=fixture(en);
      await f.plan.service(ad.owner);
      f.cfg.query={domain:ad.domain,before:original,uncorrected:raw,after};
      await f.query(ad.domain);
      assert.equal(/归属已交还业务|regains ownership/.test(f.html()),returned);
      assert.ok(f.req.every(x=>['read','preview'].includes(x.action)));
    }
  }
});
