// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const read = require('../assets/read-source.cjs');
const catalog = require('../assets/services.json').map(([name, ids]) => [name,ids.split(' ')]);
const names = ['WhatsApp','Signal','Slack','Notion','LINE','GitLab'];
const scripts = ['business-review','business-icons','business-page','public-apply','public-context','public-update']
  .map(name => new vm.Script(read(name+'.js'),{filename:name+'.js'}));

// Use the actual editor and private task reader. Only local registration
// and preview responses are provided, never a write or a network transport.
function screen(lang,preset='balanced') {
  const saved = {business:{preset,rules:[]},general:{},sensitive:{},subs:[{}],service_routes:{}};
  const draft = structuredClone(saved);
  draft.business.rules.push({kind:'personal',id:'keep',name:'My (draft)',domain:'local.example'});
  const reg = {ok:true,baseline:'registered',saved_differs:false,saved_revision:3,saved_prefix:'f'.repeat(12),
    active_generation:'active',head:'a'.repeat(64),active_index:'b'.repeat(64)};
  const comparison = {state:'incomplete',missing:[],changes:null,requires_permission:false,
    evidence:[{sources:[]},{sources:[]}]};
  const calls = [];
  let request,cleanup;
  const body = {innerHTML:'',setAttribute(){},removeAttribute(){},closest:()=>({focus(){}})};
  const fields = {viewHost:{},biz05:{contains:()=>true},bzSearch:{value:''},bzDirectory:{},
    modalBody:body,modalFoot:{},bzFixed:{},bzSave:{},bzResult:{},bzAssign:{},bzFixedExit:{}};
  const html = () => body.innerHTML+fields.modalFoot.innerHTML;
  const $ = id => fields[id] || (html().includes('id="'+id+'"') ? fields[id]={} : null);
  const H = {
    S:{saved,draft,planAdmin:true,status:{},generation:'active',audit:{plan_mode:'controlled'}},
    $,esc:x=>String(x).replaceAll('<','&lt;'),symbol:()=>'',serviceOmitted:()=>false,hasCap:()=>true,
    taskRunning:()=>false,diffCount:()=>1,dirtyCount:()=>1,merge:{observe(){}},refreshAfterTask:async()=>{},
    onClick:(id,fn)=>{$(id).onclick=fn;},
    openModal(title,content,footer,mount,close) {
      cleanup=close;
      body.innerHTML=content;
      fields.modalFoot.innerHTML=footer;
      if(mount){
        fields.bzAssign={value:'preset',querySelector(){return this;}};
        fields.bzFixedExit={value:'',selectedOptions:[{}]};
        mount();
      }
    },
    closeModal(){cleanup?.();body.innerHTML=fields.modalFoot.innerHTML='';},
    api:{isAuthed:()=>true,planSession:()=>1,savedStamp:()=>reg.saved_revision+'-'+reg.saved_prefix,
      async planCall(session,method,arg) {
        if(method==='task_start_public'){
          request=arg;
          calls.push(structuredClone(arg));
          return {task_id:'local'};
        }
        if(method==='task_status')return {state:'succeeded'};
        assert.equal(method,'public_result');
        if(request.action==='read')return {outcome:reg};
        if(request.action==='review_saved')return {outcome:{ok:true,state:'correction_recheck_required',reason:'overlap_recheck_required'}};
        assert.equal(request.action,'preview');
        return {outcome:{...reg,state:comparison.state,current_index:reg.active_index,candidate_index:'c'.repeat(64),
          fingerprint:'d'.repeat(64),change_count:0,offset:0,page_size:8,comparison}};
      }}
  };
  const window = {HomeNetUI:H,HomeNetMessages:require('../assets/messages.json'),
    HomeNetServiceData:{serviceCatalog:catalog,brands:{}},HomeNetI18n:{lang:()=>lang}};
  const ctx = vm.createContext({window,setInterval(){},clearInterval(){}});
  for(const script of scripts)script.runInContext(ctx);
  H.render = H.renderBusiness;
  const click=dataset=>fields.biz05.onclick({target:{closest:()=>({dataset})}});
  function open(id){
    fields.bzSearch.value=id;
    fields.bzSearch.oninput();
    click({editSvc:id});
    return fields.bzDirectory.innerHTML;
  }
  H.render();
  click({bzgo:'catalog'});
  async function review(){H.savedPlan.open(true);await new Promise(resolve=>setImmediate(resolve));}
  return {H,$,reg,calls,draft,saved,open,html,review,comparison};
}

for(const lang of ['zh','en']){
  const en=lang==='en';
  test('a saved group handoff must explain the overlap and offer no approval · '+lang,async()=>{
    const f=screen(lang),before=structuredClone(f.draft);
    f.reg.saved_differs=true;
    f.reg.sealed=true;
    f.H.savedPlan.open();
    await new Promise(resolve=>setImmediate(resolve));
    assert.deepEqual(f.calls.map(x=>x.action),['read','review_saved']);
    assert.match(f.html(),en?/owner or DNS changed.*consent no longer applies.*overlapping personal rules/:/业务归属或 DNS 已变化.*原授权不适用.*个人业务核对同域规则/);
    assert.doesNotMatch(f.html(),/id="planApply"/);
    assert.deepEqual(f.draft,before);
  });
  test('only the six local sources carry an advance notice, including in Blank · '+lang,()=>{
    const f=screen(lang,'blank'),before=structuredClone(f.draft);
    const marked=catalog.flatMap(([,ids])=>ids).filter(id=>f.H.biz05.onDemand(id));
    assert.deepEqual(marked.sort(),names.map(x=>x.toLowerCase()).sort());
    for(const name of [...names,'Discord','Docker']){
      const id=name.toLowerCase(),row=f.open(id);
      assert.ok(row.includes('data-edit-svc="'+id+'"'));
      assert.equal(row.includes(en?'Extra rules required':'需额外规则'),names.includes(name));
      assert.equal(f.html().includes('aria-describedby="bzSourceHint"'),names.includes(name));
      if(names.includes(name))assert.match(f.html(),en?/registered device.*switch.*before enabling/:/已登记设备.*先复核并切换.*再启用/);
      assert.match(f.html(),/value="fixed" disabled/);
      f.$('bzAssign').value='fixed';
      f.$('bzFixedExit').value='PROXY';
      f.$('bzSave').onclick();
      assert.equal(f.$('bzSave').disabled,true);
      f.H.closeModal();
    }
    assert.deepEqual(f.draft,before);
    assert.deepEqual(f.calls,[]);
  });

  test('the manual choice explains Minimal and cannot save an unavailable exit · '+lang,()=>{
    const f=screen(lang);
    f.H.serviceOmitted=(_,id)=>id==='youtube';
    f.draft.service_routes.youtube='PROXY';
    const before=structuredClone(f.draft);
    f.open('youtube');
    const mode=f.$('bzAssign'), target=f.$('bzFixedExit');
    mode.value='fixed';
    target.value='PROXY';
    mode.onchange();
    assert.match(f.$('bzResult').textContent,en?/Off in Minimal/:/精简模式/);
    target.selectedOptions[0].disabled=true;
    f.$('bzSave').onclick();
    assert.equal(f.$('bzSave').disabled,true);
    assert.match(f.$('bzResult').textContent,en?/cannot be selected/:/无法选择/);
    assert.deepEqual(f.draft,before);
    assert.deepEqual(f.calls,[]);
  });

  test('one opt-in stays in the draft and pending registration cannot be silently updated · '+lang,async()=>{
    const f=screen(lang,'dedicated');
    f.open('signal');
    f.$('bzAssign').value='fixed';
    f.$('bzFixedExit').value='DIRECT';
    f.$('bzSave').onclick();
    assert.deepEqual(f.draft.service_routes,{signal:'DIRECT'});
    assert.deepEqual(f.saved.service_routes,{});
    const before=structuredClone(f.draft);
    f.open('signal');
    f.$('bzAssign').value='disabled';
    f.$('bzAssign').onchange();
    assert.match(f.$('bzResult').textContent,en?/after deactivation/:/停用生效后/);
    f.H.closeModal();
    f.saved.service_routes={signal:'DIRECT'};
    f.reg.saved_differs=true;
    await f.review();
    assert.match(f.html(),en?/private copy.*manually.*registered values/:/私下保留.*手动.*登记值/);
    assert.doesNotMatch(f.html(),/pkPreview|planApply/);
    assert.deepEqual(f.calls,[{action:'read'}]);
    assert.deepEqual(f.draft,before);
  });

  test('missing sources carry both IDs and names without attributing a gap to either slot · '+lang,async()=>{
    const f=screen(lang),before=structuredClone(f.draft);
    f.comparison.missing=names.map(x=>x.toLowerCase()+'_domain').concat('other_domain');
    f.comparison.evidence[en?1:0].sources=[{id:'signal_domain',active:true,status:'META',sha256:'f'.repeat(64)}];
    await f.review();
    await f.$('pkPreview').onclick();
    const html=f.html();
    for(const name of names)assert.ok(html.includes(name+' ('+name.toLowerCase()+'_domain)'));
    assert.equal(html.match(/other_domain/g).length,1);
    assert.match(html,en?/version unspecified.*each approved revision.*locks and receipts.*traffic and DNS/:/未区分缺失版本.*各自批准.*锁与回执.*流量和 DNS/);
    assert.match(html,en?/recover the original version with its proof/:/恢复原版本及凭据/);
    assert.doesNotMatch(html,/planApply|pkFix|本页没有命中差异|No match changes|<b>变更<|<b>Changed</);
    await f.$('pkBack').onclick();
    f.H.closeModal();
    assert.deepEqual(f.calls,[{action:'read'},{action:'preview',head:f.reg.head,proposal:{},offset:0}]);
    assert.deepEqual(f.draft,before);
  });
}

test('one missing source stays local and cannot be approved on a contradictory receipt',async()=>{
  const f=screen('en');
  f.comparison.missing=['whatsapp_domain'];
  f.comparison.evidence=[0,1].map(()=>({verified_domain_stream:true,sources:[{active:true,status:'META'}]}));
  await f.review();
  await f.$('pkPreview').onclick();
  assert.match(f.html(),/WhatsApp \(whatsapp_domain\)/);
  assert.doesNotMatch(f.html(),/Signal|GitLab|Slack|Notion|LINE|planApply/);
  await f.$('pkBack').onclick();
  f.comparison.state='reviewable';
  await f.$('pkPreview').onclick();
  assert.match(f.html(),/E_MALFORMED/);
  assert.doesNotMatch(f.html(),/planApply/);
  assert.deepEqual(f.calls.map(x=>x.action),['read','preview','preview']);
});
