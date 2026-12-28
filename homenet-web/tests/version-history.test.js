// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const assert=require('node:assert/strict'),test=require('node:test');
const fs=require('node:fs'),vm=require('node:vm'),path=require('node:path');
function history(){
  let session=1;
  const calls=[],nodes={viewHost:{},pageTitle:{},versionRows:{focus(opts){this.scroll=opts.preventScroll}}};
  const H={S:{route:'inbound',versions:true,generation:'C'},$:key=>nodes[key],
    biz05:{t:(a,b)=>b},esc:String,mark:()=>'',hasCap:()=>true,closeModal(){},
    api:{planSession:()=>session,savedStamp:()=>1},
    savedPlan:{unavailable(){},open(...args){calls.push(args)}},
    previous:{reason:r=>r.reason,card:()=>'',bind(){}}};
  const ctx=vm.createContext({window:{HomeNetUI:H}});
  vm.runInContext(fs.readFileSync(path.join(__dirname,'../assets/version-history.js'),'utf8'),ctx);
  const item={index:'sealed',generation_id:'B',state:'needs_review'};
  const reg={active_generation:'C',head:'head',saved_revision:4};
  const show=(state='needs_review',head='head')=>{
    nodes.historyPrevious={};nodes.historyReview={};
    H.versions.display(reg,{history:[{...item,state,reason:'missing_files'}],head},
      {state:'reviewable',predecessor:{...item,generation_id:'A'},after:{generation_id:'A'},head:'head',challenge:'SECRET'},
      x=>assert(x),x=>x==='sealed');
  };
  return {H,nodes,calls,show,logout(){session++}};
}
test('history links and passive redraw do not start tasks or carry prior approvals',()=>{
  const {H,nodes,calls,show,logout}=history();
  assert.match(H.versions.link(),/aria-current="page"/);
  H.versions.page();show();H.versions.page();
  assert.equal(nodes.versionRows.scroll,true);assert.deepEqual(calls,[]);
  nodes.historyPrevious.onclick();nodes.historyReview.onclick();
  assert.deepEqual(calls.map(a=>[a[2],a[3].id]),[[true,'A'],['history','B']]);
  assert(!JSON.stringify(calls).includes('SECRET'));
  logout();nodes.versionRows.innerHTML='';H.versions.page();
  assert.equal(nodes.versionRows.innerHTML,'');
  assert.doesNotMatch(nodes.viewHost.innerHTML,/historyReview/);
});
test('record-only and stale history cannot issue restoration requests',()=>{
  const {H,nodes,calls,show}=history();
  show('record_only');
  assert.match(nodes.versionRows.innerHTML,/Record only/);
  assert.doesNotMatch(nodes.versionRows.innerHTML,/historyReview/);
  assert.throws(()=>show('needs_review','other'));
  assert.deepEqual(calls,[]);
  H.hasCap=()=>false;
  assert.equal(H.versions.link(),'');
});
