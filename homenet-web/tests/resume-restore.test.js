// SPDX-License-Identifier: GPL-3.0-or-later
// Exercise the maintenance dialog, RPC adapter and task refresh together.
// Only task polling, unrelated cards and the DOM are synthetic.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const source = require('../assets/read-source.cjs');
const scripts = ['api.js','app.js','page-maintenance.js'].map(name=>new vm.Script(source(name),{filename:name}));
const publicPlan = new vm.Script(source('public-apply.js'),{filename:'public-apply.js'});
const adopt = 'adopt_restore:'+'a'.repeat(64), rollback = 'rollback:'+'1'.repeat(64);
const markers = (retry=adopt,pending=true,state=false)=>({pending_present:pending,state_present:state,retry});
const settle = ()=>new Promise(done=>setImmediate(done));

async function screen(tx=markers(),admin=true,en=false){
  let poll;
  const events=[], writes=[], ids={}, session={sessionid:'first'}, stored={};
  const board={tx,admin,mode:'v4',findings:tx.pending_present||tx.state_present?[{code:'recovery_pending',severity:'fail',path:'tx'}]:[]};
  const element=()=>({
    addEventListener(type,fn){this['on'+type]=fn;},
    set innerHTML(html){
      this.html=html;
      for(const id of this.children||[])delete ids[id];
      this.children=[];
      for(const [,id,attrs,text] of html.matchAll(/\bid="(\w+)"([^>]*)>([^<]*)/g)){
        this.children.push(id);
        ids[id]=Object.assign(element(),{textContent:text,disabled:/\bdisabled\b/.test(attrs)});
      }
      this.firstChild=this.children.length>0;
    },
    remove(){this.removed=true;},removeChild(){this.innerHTML='';},insertAdjacentHTML(){},querySelector:()=>null,querySelectorAll:()=>[],appendChild(){}
  });
  for(const id of ['prefs','selTheme','viewHost','sessionBox','brandPill','taskBannerHost','modalHost','dirtyBarHost','toastHost'])ids[id]=element();
  const snapshot=Object.assign(element(),{dataset:{id:'snap-selected'}});
  const document={readyState:'loading',getElementById:id=>ids[id],querySelector:()=>null,
    querySelectorAll:selector=>selector==='.btn-rb'&&ids.viewHost.html.includes('btn-rb')?[snapshot]:[],
    addEventListener(){},createElement:element,body:{setAttribute(){}}};
  const fetch=async (_,request)=>{
    const [,object,method,params]=JSON.parse(request.body).params;
    if(object==='session')return {json:async()=>({result:[0,{access:board.admin}]})};
    events.push(method);
    let result={method,contract:4,contract_max:4,ok:true,envelope:{v:1,ok:true,code:'ok'}};
    if(method==='status'){
      result.tx={...board.tx};
      await settle(); // Allow a concurrent change before delivering this reply.
      if(board.readError)throw Error('offline');
    }else if(method==='intent_get'){
      const present=board.mode!=='unmanaged';
      Object.assign(result,{present,valid:true,revision:present?1:0,secrets_meta:[],intent:present?{schema_version:5}:null});
    }else if(method==='audit_v4'){
      Object.assign(result,{mode:board.mode,findings:board.findings,plan_mode:'unknown',
        generation_id:board.generation,pass:board.findings.length===0});
    }else if(method.startsWith('task_start_')){
      writes.push([method,params]);
      Object.assign(result,{action:method.slice(11),task_id:'t-20261226T121212Z-01234567'});
    }
    return {json:async()=>({result:[0,result]})};
  };
  const context=vm.createContext({document,fetch,HomeNetMessages:JSON.parse(source('messages.json')),
    addEventListener(){},parent:{L:{env:session}},setTimeout(){},clearTimeout(){},history:{replaceState(data){Object.assign(stored,data);}}});
  context.window=context.top=context;
  for(const script of scripts)script.runInContext(context);
  const ui=context.HomeNetUI,{S,api}=ui, noop=()=>{}, blank=()=>'';
  api.subscribeTask=(_,cb)=>{poll=cb;return noop;};
  Object.assign(ui,{biz05:{t:(zh,english)=>en?english:zh,title:String},quickLinks:noop,nodesBlock:blank,bindNodes:noop,sections:noop,
    versions:{link:blank,reset:noop},previous:{card:blank,bind:noop},
    merge:{pending:()=>false,reset:noop,forget:noop,track:noop},subInvalidate:noop,subResetReads:noop});
  publicPlan.runInContext(context);
  S.route='maintenance';
  await ui.refreshAfterTask();
  await settle();
  events.length=0;
  return {S,ui,ids,board,events,writes,stored,session,snapshot,
    open(){ids.resumeRollback.onclick();return ids.retryRestore;},
    async finish(ok,action='adopt_restore'){
      poll({state:ok?'ok':'failed',wire_state:ok?'succeeded':'recovery_failed',action,log_tail:[]});
      await settle();
      await settle();
    }};
}

test('both markers block normal use, only a well formed matching retry enables confirmation',async()=>{
  for(const retry of ['',undefined,null,42,{},[adopt],'other:'+'a'.repeat(64),adopt.slice(1),adopt+'a',adopt+'\n',adopt.toUpperCase()]){
    const s=await screen({...markers(),retry});
    assert.equal(s.S.status.retry,'');
    assert.match(s.ids.viewHost.html,/无法核实原恢复目标/);
    assert.match(s.ids.viewHost.html,/id="resumeRollback"[\s\S]*id="maintRules"/);
    assert.ok(s.ids.resumeRollback.disabled);
    assert.equal(s.open(),undefined);
    assert.deepEqual(s.writes,[]);
  }
  for(const tx of [markers(adopt,true,true),markers(adopt,false,true),markers(rollback,false,false),
    markers(rollback,'true',false),{pending_present:true,retry:adopt},{state_present:true,retry:rollback}]){
    const s=await screen(tx);
    assert.ok(s.ids.resumeRollback.disabled);
    assert.equal(s.open(),undefined);
  }
  const reader=await screen(markers(),false);
  assert.equal(reader.S.planAdmin,false);
  assert.ok(reader.ids.resumeRollback.disabled);
  assert.match(reader.ids.viewHost.html,/需要管理员权限/);
  assert.equal(reader.open(),undefined);
  assert.deepEqual(reader.writes,[]);
});

test('same session, same restore, one confirmation and no retry material in the page or history',async()=>{
  for(const tx of [markers(),markers(rollback),markers(rollback,true,true),markers(rollback,false,true)]){
    const s=await screen(tx,true,true),confirm=s.open();
    assert.equal(s.S.status.pending_tx,true);
    assert.equal(s.S.generation,'');
    assert.match(s.ui.driftLines()[1].text,/有未完成事务/);
    assert.match(s.ui.findingText('recovery_pending'),/快照与回滚/);
    assert.match(s.ui.errText({code:'E_RECOVERY_REQUIRED'}),tx.retry===adopt?/Undoing adoption/:/Recovery incomplete/);
    assert.match(s.ui.savedPlan.unavailable(),/Snapshots and rollback/);
    assert.equal(s.ui.auditState().cls,'red');
    assert.match(s.ids.modalHost.html,tx.retry===adopt?/Resume undoing adoption/:/Resume snapshot rollback/);
    assert.deepEqual(s.events,[]);
    await Promise.all([confirm.onclick(),confirm.onclick()]);
    const method=tx.retry===adopt?'task_start_adopt_restore':'task_start_rollback';
    assert.deepEqual(s.events,['status',method]);
    assert.deepEqual(s.writes,[[method,{retry:tx.retry}]]);
    assert.ok(!JSON.stringify([s.stored,s.ids.viewHost.html,s.ids.taskBannerHost.html]).includes(tx.retry));
  }
});

test('fresh read does not reuse in-flight status or follow a different or disappearing restore',async()=>{
  for(const next of [markers(rollback),markers('adopt_restore:'+'b'.repeat(64)),markers('',false,false),markers(adopt,true,true)]){
    const s=await screen(),confirm=s.open();
    const earlier=s.ui.api.getStatus();
    s.board.tx=next;
    await Promise.all([earlier,confirm.onclick()]);
    assert.ok(s.events.filter(x=>x==='status').length>=2);
    assert.deepEqual(s.writes,[]);
    assert.equal(s.ids.retryRestore,undefined);
  }
  const s=await screen(markers(rollback));
  s.board.tx=markers(rollback,false,true);
  await s.open().onclick();
  assert.deepEqual(s.writes,[]);
});

test('cancel, session and permission changes, or unreadable status cannot dispatch a task',async()=>{
  for(const change of [s=>s.ui.closeModal(),s=>s.session.sessionid='second',s=>s.S.planAdmin=false,
    s=>s.board.readError=true,s=>s.S.status={...s.S.status,retry:rollback}]){
    const s=await screen(),confirm=s.open();
    const flight=confirm.onclick();
    change(s);
    await flight;
    assert.deepEqual(s.writes,[]);
  }
});

test('failure keeps the same retry; success rereads the intent, audit and status before onboarding',async()=>{
  const s=await screen();
  await s.open().onclick();
  await s.finish(false);
  assert.ok(!s.ids.resumeRollback.disabled);
  assert.equal(s.writes.length,1);
  await s.open().onclick();
  assert.equal(s.writes.length,2);
  s.board.mode='unmanaged';s.board.findings=[];s.board.tx=markers('',false,false);
  s.events.length=0;
  await s.finish(true);
  assert.deepEqual(s.events,['status','intent_get','audit_v4']);
  assert.ok(s.ids.onboarding);
  assert.equal(s.ids.resumeRollback,undefined);
  assert.equal(s.S.generation,'');
});

test('old managed evidence never becomes a ready state after adoption ended',async()=>{
  for(const readError of [true,false]){
    const s=await screen();
    s.S.audit={pass:true,summary:{},generation_id:'gen-old'};
    assert.notEqual(s.ui.auditState().cls,'green');
    await s.open().onclick();
    Object.assign(s.board,{readError,findings:[],generation:'gen-old',tx:markers('',false,false)});
    await s.finish(true);
    assert.ok(s.ids.retryRead);
    assert.equal(s.S.audit,null);
    assert.equal(s.S.generation,'');
    assert.equal(s.ids.onboarding,undefined);
  }
});

test('rereading after undo requires a clean unmanaged state before a later adoption can be shown',async()=>{
  for(const readError of [false,true]){
    const s=await screen();
    await s.open().onclick();
    Object.assign(s.board,{readError,findings:[],generation:'gen-previous',tx:markers('',false,false)});
    await s.finish(true);
    s.ids.btnDismissTask.onclick();
    s.board.readError=false;
    for(let i=0;i<2;i++){
      s.ids.retryRead.onclick();
      await settle();await settle();
      assert.ok(s.ids.retryRead);
      assert.equal(s.S.generation,'');
      assert.equal(s.S.audit,null);
      assert.notEqual(s.ui.driftLines()[1].cls,'green');
    }
    await s.ui.refreshAfterTask();
    assert.ok(s.ids.retryRead);
    assert.deepEqual(s.writes,[['task_start_adopt_restore',{retry:adopt}]]);

    Object.assign(s.board,{mode:'unmanaged',generation:null});
    s.ids.retryRead.onclick();
    await settle();await settle();
    assert.ok(s.ids.onboarding);
    assert.equal(s.S.audit.mode,'unmanaged');
    await s.ui.runTask('Adopt','task_start_adopt',{confirm:true});
    Object.assign(s.board,{mode:'v4',generation:'gen-next'});
    await s.finish(true,'adopt');
    assert.equal(s.S.readError,null);
    assert.equal(s.S.generation,'gen-next');
    assert.equal(s.ui.driftLines()[1].cls,'green');
    assert.equal(s.ids.onboarding,undefined);
  }
});

test('opening a dialog clears prior notices without hiding a new error',async()=>{
  const s=await screen(markers('',false,false)), notices=[];
  s.ids.toastHost.appendChild=item=>notices.push(item);
  s.ui.toast('previous');
  s.ui.openModal('review','','',()=>s.ui.toast('new error'));
  assert.equal(notices[0].removed,true);
  assert.equal(notices[1].textContent,'new error');
  assert.notEqual(notices[1].removed,true);
});

test('ordinary named rollback stays explicit and cannot supersede a pending transaction',async()=>{
  const s=await screen(markers('',false,false));
  s.S.audit.plan_mode='ordinary';
  s.S.snapshots=[{id:s.snapshot.dataset.id}];
  s.ui.renderMaintenance();
  assert.equal(s.ids.resumeRollback,undefined);
  s.snapshot.onclick();
  assert.deepEqual(s.writes,[]);
  s.S.status.pending_tx=true;
  s.ids.rbGo.onclick();
  assert.deepEqual(s.writes,[]);
  s.ui.closeModal();
  s.S.status.pending_tx=false;
  s.snapshot.onclick();
  s.ids.rbGo.onclick();
  await settle();
  assert.deepEqual(s.writes,[['task_start_rollback',{snapshot:'snap-selected'}]]);
});

test('an expired restore dialog closes with feedback after refresh, login change or permission loss',async()=>{
  for(const retry of [adopt,rollback]){
    for(const change of ['refresh','login','permission']){
      const s=await screen(markers(retry),true,retry===rollback), old=s.open(), notices=[];
      s.ids.toastHost.appendChild=item=>notices.push(item.textContent);
      if(change==='login')s.session.sessionid='new';
      else{
        if(change==='permission')s.board.admin=false;
        await s.ui.refreshAfterTask();
      }
      await old.onclick();
      assert.equal(s.ids.retryRestore,undefined);
      assert.equal(old.disabled,true);
      assert.match(notices[0],retry===rollback?/expired/:/确认已失效/);
      assert.deepEqual(s.writes,[]);
    }
  }
});

test('a late response to a cancelled confirmation cannot close, disable or warn in the new dialog',async()=>{
  for(const readError of [false,true]){
    const s=await screen(),notices=[];
    s.ids.toastHost.appendChild=item=>notices.push(item.textContent);
    const pending=s.open().onclick();
    s.ui.closeModal();
    const fresh=s.open();
    s.board.readError=readError;
    await pending;
    assert.equal(s.ids.retryRestore,fresh);
    assert.ok(!fresh.disabled);
    assert.deepEqual(notices,[]);
    assert.deepEqual(s.writes,[]);
    s.board.readError=false;
    await fresh.onclick();
    assert.deepEqual(s.writes,[['task_start_adopt_restore',{retry:adopt}]]);
  }
});

function holdStart(s){
  let release;
  const gate=new Promise(resolve=>{release=resolve;});
  const real=s.ui.api.startTask;
  s.ui.api.startTask=async(...args)=>{
    const receipt=await real(...args);
    await gate;
    return receipt;
  };
  return release;
}

test('named rollback rechecks an older dialog while another task is starting',async()=>{
  const s=await screen(markers('',false,false));
  s.S.audit.plan_mode='ordinary';s.S.snapshots=[{id:s.snapshot.dataset.id}];
  s.ui.renderMaintenance();s.snapshot.onclick();
  const old=s.ids.rbGo, release=holdStart(s);
  const flight=s.ui.runTask('update','task_start_data_refresh',{});
  old.onclick();
  release();await flight;
  assert.ok(old.disabled);
  assert.deepEqual(s.writes,[['task_start_data_refresh',{}]]);
});

test('both recovery actions stay exclusive across redraws while reads remain available',async()=>{
  for(const retry of [adopt,rollback]){
    const s=await screen(markers(retry));
    const release=holdStart(s), flight=s.open().onclick();
    await settle();await settle();
    assert.equal(s.writes.length,1);
    s.ui.renderMaintenance();
    assert.equal(s.ids.resumeRollback.disabled,true);
    assert.equal(s.open(),undefined);
    await s.ui.api.getStatus(true);
    await assert.rejects(s.ui.runTask('other','task_start_nezha_pull',{}),e=>e.code==='E_BUSY');
    release();await flight;
    s.ui.renderMaintenance();
    assert.equal(s.open(),undefined);
    assert.equal(s.writes.length,1);
  }
});

test('late receipt cannot start polling or unlock a new session',async()=>{
  const s=await screen(), original=s.ui.api.startTask;
  const previous=holdStart(s);
  const old=s.ui.runTask('old','task_start_rollback',{retry:rollback});
  s.session.sessionid='fresh';
  s.ui.api.startTask=original;
  const finish=holdStart(s);
  const current=s.ui.runTask('fresh','task_start_rollback',{retry:rollback});
  previous();await old;
  assert.ok(!s.S.activeTask);
  await assert.rejects(s.ui.runTask('duplicate','task_start_rollback',{retry:rollback}),e=>e.code==='E_BUSY');
  finish();await current;
  assert.equal(s.S.activeTask.title,'fresh');
  assert.equal(s.writes.length,2);
});

test('named rollback requires write access both on opening and at confirmation',async()=>{
  for(const admin of [false,true]){
    const s=await screen(markers('',false,false),admin);
    s.S.audit.plan_mode='ordinary';
    s.S.snapshots=[{id:s.snapshot.dataset.id}];
    s.ui.renderMaintenance();
    if(!admin)assert.match(s.ids.viewHost.html,/btn-rb[^>]*disabled/);
    s.snapshot.onclick();
    if(admin){
      const old=s.ids.rbGo;
      s.S.businessWrite=false;
      old.onclick();
      assert.ok(old.disabled);
    }
    assert.equal(s.ids.rbGo,undefined);
    assert.deepEqual(s.writes,[]);
  }
});
