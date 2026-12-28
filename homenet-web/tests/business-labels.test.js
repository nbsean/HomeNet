// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const read = require('../assets/read-source.cjs');

function services(language = 'en', write = true) {
  const groups = ['p_first0077777', 'p_second077777'].map(id =>
    ({id, name:'Garden (A)', icon:'game', exit:'PROXY'}));
  const rules = groups.map(({id},i) => ({
    id:'g_' + i + 'a'.repeat(61), name:'Pay (fixed)', owner:id, kind:'personal',
    enabled:!i, domain:'pay'+i+'.audit.example', match:'exact', exit:'DIRECT', dns:'PROXY'
  }));
  const draft = {general:{}, sensitive:{}, subs:[{}], business:{rules,groups}};
  const host = {}, root = {};
  let modal;
  const ui = {
    S:{draft,planAdmin:write,businessWrite:write}, $:id=>id==='viewHost'?host:root,
    api:{isAuthed:()=>true}, savedPlan:{updates:()=>'',returnLink:()=>''},
    taskRunning:()=>false, diffCount:()=>0, hasCap:k=>k==='network_review',
    openModal:(title,body)=>{ modal=body; }, symbol:()=>'<svg></svg>',
    esc:s=>String(s).replaceAll('<','&lt;').replaceAll('>','&gt;')
  };
  const ctx = vm.createContext({window:{HomeNetUI:ui, HomeNetI18n:{lang:()=>language},
    HomeNetServiceData:{brands:{},serviceCatalog:[]}, HomeNetMessages:{serviceTitles:{}}}});
  for (const file of ['review','icons','groups','dns','editor','page'])
    vm.runInContext(read('business-'+file+'.js'),ctx);
  ui.focusBusiness();
  return {ui,groups,rules,render(){ ui.renderBusiness(); return host.innerHTML; },dialog:()=>modal};
}

const visible = html => html.replace(/<details\b.*?<\/details>/gs,'').replace(/<[^>]+>/g,'');

test('personal labels retain original spelling and separate duplicate names independent of list order',()=>{
  const {ui,groups,rules}=services();
  const items=[...rules,...groups,{id:'unnamed'},{id:'h1',name:'长期 (Group)'}];
  const names=ui.biz05.labels(items);
  assert.equal(names.get('unnamed'),'unnamed');
  assert.equal(names.get('h1'),'长期 (Group)');
  assert.equal(new Set(names.values()).size,items.length);
  const reverse=ui.biz05.labels(items.slice().reverse());
  for(const {id,name} of items){
    assert.equal(reverse.get(id),names.get(id));
    assert.ok(names.get(id).startsWith(name||id));
    if(id.length>10)assert.ok(!names.get(id).includes(id));
  }
});

test('list and both editors keep full service/group IDs available without placing generated IDs ahead of routing',()=>{
  const {ui,groups,rules,render,dialog}=services();
  const snapshot=structuredClone(ui.S.draft);
  const html=render();
  const {id,owner,domain}=rules[0];
  assert.ok(html.includes('data-bzpack="'+owner+'" tabindex="-1"'));
  assert.ok(html.includes('data-edit-sg="'+id+'"'));
  assert.ok(html.includes('data-rule-review="rule:'+id+'" data-domain="'+domain+'"'));
  assert.ok(!html.includes('data-rule-review="rule:'+rules[1].id+'"'));
  assert.ok(visible(html).includes('Default exit · Daily proxy'));
  assert.ok(visible(html).includes(domain));
  assert.ok(visible(html).includes('DNS Independent · Daily proxy'));
  ui.editBusinessGroup(owner);
  const parent=dialog();
  ui.openBusinessEditor(owner,id);
  const child=dialog();
  for(const body of [html,parent,child]){
    assert.match(body,/<details class="bzIds"><summary tabindex="0">Full IDs<\/summary>/);
    for(const key of [owner,id]){
      assert.ok(body.includes('<code>'+key+'</code>'));
      assert.ok(!visible(body).includes(key));
    }
  }
  assert.ok(child.includes('value="Pay (fixed)"'));
  assert.ok(child.includes(ui.biz05.labels(groups).get(owner)));
  assert.ok(visible(parent).includes(ui.biz05.ruleLabels(rules).get(id)));
  assert.deepEqual(ui.S.draft,snapshot);
});

test('read-only services still expose full IDs and escape literal names in both summary and detail',()=>{
  const {groups,rules,render}=services('zh',false);
  groups[0].name='主机 (A) <b>';
  rules[0].name='通话 (B) <img>';
  const html=render();
  assert.match(html,/主机 \(A\) &lt;b&gt;/);
  assert.equal(html.match(/通话 \(B\) &lt;img&gt;/g).length,2);
  assert.ok(html.includes('完整标识'));
  assert.ok(html.includes('默认出口 · 日常代理'));
  assert.ok(html.includes('<code>'+rules[0].id+'</code>'));
  assert.ok(html.includes('data-edit-sg="'+rules[0].id+'" disabled'));
  assert.doesNotMatch(html,/data-rule-review|<img>/);
});
