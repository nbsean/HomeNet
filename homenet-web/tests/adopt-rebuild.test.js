// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const vm=require('node:vm');
const source=require('../assets/read-source.cjs');
const messages=require('../assets/messages.json');

function setup(){
  const el={}, tasks=[], calls=[];
  const make=(key,checked=false)=>el[key]={checked,classList:{toggle(){}},disabled:true,dataset:{},closest(){return {classList:{toggle(){}}}},addEventListener(k,fn){this[k]=fn},toggle(){this.checked=!this.checked;this.change({target:this})}};
  const S={audit:{mode:'unmanaged'},status:{},businessWrite:true};
  const ui={S, $:id=>el[id], ROLE_ZH:{},biz05:{t:(zh,en)=>en},esc:String,
    all:()=>[el.sign],taskRunning:()=>false,showError:e=>{throw e},toast(){},
    closeModal(){el.modalHost.firstChild=null},
    openModal(_,body,footer,wire){
      el.modalHost.firstChild=true;
      ui.body=body;
      make('adoptWinWrap');make('adoptWin');make('adoptGo');
      make('adoptClean',body.includes('id="adoptClean" type="checkbox" checked'));
      make('sign').dataset.k='s:discard_expanded';
      wire();
    },
    async runTask(_,method,params){tasks.push({method,...params})},
    api:{isAuthed:()=>true,planSession:()=>1,async query(method,p){
      calls.push([method,p.clean]);
      const clean=!!p.clean;
      return {report:{counts:{custom_rules:0},confirm:clean?'new':'old',blockers:clean?0:1,
        drops:clean?[]:[{severity:'blocker',code:'too_many_rules',id:'rules'}],
        signoff:clean?['discard_expanded']:[],rebuild:{source:301,expanded:300,clean_available:true,clean,discarded:clean?300:0}}};
    }}};
  make('modalHost');
  const code=source('page-maintenance.js').replace('Object.assign(H, { renderMaintenance','Object.assign(H, { openAdopt, renderMaintenance');
  new vm.Script(code).runInNewContext({window:{HomeNetUI:ui,HomeNetMessages:messages}});
  return {el,S,ui,calls,tasks};
}

test('clean adoption requires a new preview, separate loss and maintenance checks',async()=>{
  const {el,ui,calls,tasks}=setup();
  await ui.openAdopt({type:'click'});
  assert.equal(el.adoptClean.checked,false);
  assert.match(ui.body,/300/);
  el.adoptWin.toggle();
  assert.equal(el.adoptGo.disabled,true);
  const stale=el.adoptGo;
  el.adoptClean.toggle();
  await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(calls,[['adopt_preview',undefined],['adopt_preview',true]]);
  assert.equal(el.adoptWin.checked,false);
  assert.equal(el.adoptClean.checked,true);
  el.adoptWin.toggle();
  assert.equal(el.adoptGo.disabled,true);
  el.sign.toggle();
  assert.equal(el.adoptGo.disabled,false);
  stale.click();
  assert.equal(tasks.length,0);
  el.adoptGo.click();
  assert.deepEqual(tasks,[{method:'task_start_adopt',confirm:'new',confirm_window:'1',clean:'1'}]);
});
test('status change invalidates signed preview',async()=>{
  const {el,ui,S,tasks}=setup();
  await ui.openAdopt(true);
  el.adoptWin.toggle(); el.sign.toggle();
  S.status={pending_tx:true};
  el.adoptGo.click();
  assert.equal(tasks.length,0);
});
