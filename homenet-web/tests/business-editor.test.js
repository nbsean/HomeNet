// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const source = require('../assets/read-source.cjs');

const host = 'call.voice.game.example';
const rule = {id:'G.call',owner:'G',kind:'personal',domain:'voice.game.example',match:'suffix',
  enabled:true,exit:'PROXY',dns:'DIRECT'};
const config = () => ({preset:'balanced', rules:[{...rule}], standalone:[{domain:host,exit:'PROXY'}]});
const group = {id:'G',name:'Games (test)',icon:'game',exit:'PROXY'};

function screen(cfg,lang='en') {
  const draft = {business:cfg,subs:[{}],general:{},sensitive:{ai:{fail_closed:true,pools:[]}}};
  const S = {draft};
  let session = 1, stamp = 'saved', fields, defaults;
  const $ = id => fields[id];
  const ui = {S,$,esc:String,taskRunning:()=>false,api:{isAuthed:()=>true,planSession:()=>session,savedStamp:()=>stamp},
    openModal(title,body,foot,mount) {
      fields = {};
      for (const [,id] of (body+foot).matchAll(/id="(bz\w+)"/g)) {
        fields[id] = {id,value:'',checked:false,isConnected:true,focus(){},setAttribute(){},
          querySelectorAll:()=>[],closest:()=>({classList:{add(){}}})};
      }
      for (const [id,v] of Object.entries(defaults)) $('bz'+id)[typeof v === 'boolean' ? 'checked' : 'value'] = v;
      mount();
    },
    closeModal(){ $('bzEditor').isConnected=false; }, render(){},focusBusiness(){},
    businessParent:(rows,id)=>rows.find(r=>r.id===id)};
  const ctx = vm.createContext({window:{HomeNetUI:ui,crypto:require('node:crypto').webcrypto,HomeNetI18n:{lang:()=>lang}}, TextEncoder});
  for (const name of ['review','groups','dns','editor'])
    new vm.Script(source('business-'+name+'.js')).runInContext(ctx);
  const B = ui.biz05;
  B.icons = {game:'Game',person:'Person',wallet:'Payment'};
  B.icon = id => id;
  B.group = (d,id) => d.business.groups?.find(g=>g.id===id);
  function open(r=cfg.rules[0]){
    defaults = {Template:r.template||'service',Domain:r.domain,Match:r.match,Name:r.name||'',Exit:r.inherit?'_inherit':r.exit,
      Dns:r.dns,Enabled:r.enabled,Priority:String(r.priority||0),Layer:String(r.layer||9),Exclude:(r.exclude||[]).join(',')};
    ui.openBusinessEditor(r.owner,r.id);
  }
  function parent(){
    defaults = {Name:group.name,Icon:group.icon,Exit:group.exit};
    ui.editBusinessGroup('G');
  }
  const el = key => $('bz'+key);
  function change(key,value){
    const target = el(key);
    target[typeof value === 'boolean' ? 'checked' : 'value']=value;
    el('Editor').oninput?.({target});
    target.onchange?.();
  }
  function action(name,domain=host) {
    el('DnsRows').onclick({target:{closest:()=>({dataset:{['dns'+name]:domain}})}});
  }
  const click = key => el(key).onclick();
  return {ui,draft,B,el,open,parent,change,action,click,logout(){session++;},refresh(){stamp='other';}};
}

test('group DNS risk follows the active exit and clears for same, follow, disabled and rejected rules',()=>{
  for(const lang of ['zh','en']){
    const cfg=config();
    cfg.groups=[{...group}];
    cfg.rules[0].inherit=true;
    const original=structuredClone(cfg);
    const {open,el,change}=screen(cfg,lang);
    open();
    const warning=lang==='zh'?/独立 DNS 仍可能外发.*跟随出口/:/Independent DNS queries may still go out.*Follow exit/;
    const check=warn=>assert.equal(warning.test(el('Impact').textContent),warn);
    check(true);
    change('Dns','follow'); check(false);
    change('Dns','PROXY'); check(false);
    change('Exit','DIRECT'); check(true);
    change('Exit','AI'); check(false);
    change('Exit','REJECT'); check(false);
    assert.match(el('Impact').textContent,lang==='zh'?/DNS 不外发/:/DNS stays blocked/);
    change('Exit','DIRECT'); check(true);
    change('Enabled',false); check(false);
    assert.deepEqual(cfg,original);
    cfg.groups[0].disabled=true;
    open(); check(false);
  }
});

test('an independent exact DNS warning remains in the visible summary until the override no longer applies',()=>{
  for(const lang of ['zh','en']){
    const cfg=config();
    cfg.rules[0].dns='follow';
    cfg.standalone[0].exit='DIRECT';
    const original=structuredClone(cfg);
    const {open,el,change,action}=screen(cfg,lang);
    open();
    const warning=lang==='zh'?/精确域名的独立 DNS 仍可能外发/:/exact DNS override may still send queries/;
    const check=warn=>assert.equal(warning.test(el('Impact').textContent),warn);
    check(true);
    change('Exit','DIRECT'); check(false);
    change('Exit','REJECT'); check(false);
    assert.match(el('Impact').textContent,lang==='zh'?/DNS 不外发/:/DNS stays blocked/);
    change('Exit','PROXY'); check(true);
    change('Domain','other.game.example'); check(false);
    change('Domain',rule.domain); check(true);
    action('Remove'); check(false);
    action('Restore'); check(true);
    assert.deepEqual(cfg,original);
  }
});

test('exact DNS under a suffix can be added, edited, removed and restored without changing traffic or other overrides',()=>{
  const cfg=config(), original=structuredClone(cfg);
  cfg.standalone.push({domain:'other.example',exit:'DIRECT'});
  const {open,el,action,click,draft}=screen(cfg);
  open();
  assert.match(el('DnsRows').innerHTML,/data-dns-edit="call.voice.game.example"/);
  assert.doesNotMatch(el('DnsRows').innerHTML,/other.example/);
  action('Edit');
  el('DnsExit').value='DIRECT';
  click('Save');
  assert.match(el('Error').textContent,/cancel the DNS edit/);
  click('DnsAdd');
  assert.match(el('DnsRows').innerHTML,/Local direct/);
  action('Restore');
  action('Remove');
  assert.match(el('DnsRows').innerHTML,/Will remove/);
  action('Restore');
  el('DnsDomain').value='Side.VOICE.game.example.';
  el('DnsExit').value='DIRECT';
  click('DnsAdd');
  assert.deepEqual(cfg.standalone[0],original.standalone[0]);
  assert.equal(cfg.standalone.length,2);
  click('Save');
  assert.deepEqual(draft.business.rules[0],original.rules[0]);
  assert.deepEqual(structuredClone(draft.business.standalone),[...cfg.standalone,{domain:'side.voice.game.example',exit:'DIRECT'}]);
});

test('wrong scope, excluded subtrees, wildcard, address, blocked target and duplicate DNS are refused',()=>{
  const cfg=config();
  cfg.rules[0].exclude=['test.voice.game.example'];
  const {open,el,click,draft,ui}=screen(cfg);
  open();
  for(const [name,target] of [['game.example','DIRECT'],['a.test.voice.game.example','DIRECT'],
    ['*.voice.game.example','DIRECT'],['127.0.0.1','DIRECT'],['side.voice.game.example','REJECT'],
    ['side.voice.game.example','AI'],[host.toUpperCase()+'.','DIRECT']]){
    el('DnsDomain').value=name;
    el('DnsExit').value=target;
    click('DnsAdd');
    assert(el('Error').textContent);
    assert.equal(el('DnsDomain').value,name);
    click('DnsCancel');
  }
  ui.closeModal();
  assert.deepEqual(draft.business,cfg);
  assert.equal(cfg.standalone.length,1);
});

test('narrowing, exclusion, disabling and deletion hold the draft until both dangling entries are resolved',()=>{
  for(const [key,value] of [['Match','exact'],['Exclude',host],['Enabled',false],['Delete']]){
    const cfg=config();
    cfg.groups=[group];
    const ad='ad.'+host;
    cfg.rules.push({...rule,kind:'ad',id:'ads',domain:ad,match:'exact',exit:'REJECT',dns:'follow'});
    cfg.exceptions=[{domain:ad,owner:rule.id,source:'ads',kind:'ads'}];
    const original=structuredClone(cfg);
    const {open,change,click,el,action,draft}=screen(cfg);
    open();
    if(key==='Delete')click(key);else change(key,value);
    const save=key==='Delete'?'DeleteConfirm':'Save';
    click(save);
    assert.match(el('Error').textContent,/unmatched DNS/);
    action('Remove');
    click(save);
    assert.match(el('Error').textContent,/exceptions/);
    assert.deepEqual(cfg,original);
    assert.equal(draft.business,cfg);
    change('Revoke',true);
    click(save);
    assert(!Object.hasOwn(draft.business,"exceptions"));
    assert(!Object.hasOwn(draft.business,"standalone"));
    if(key==='Delete') assert(!Object.hasOwn(draft.business,'groups'));
    else assert.equal(draft.business.groups.length,1);
    assert.deepEqual(cfg,original);
  }
});

test('a second valid declaration preserves a shared DNS entry while a blank inactive preset cannot',()=>{
  const cfg=config(), old=cfg.rules[0];
  cfg.rules.push({...rule,id:'app',kind:'builtin',owner:'app'});
  let rows=screen(cfg).B.dns.records(cfg,old).entries(null);
  assert.equal(rows[0].orphan,false);
  cfg.preset='blank';
  rows=screen(cfg).B.dns.records(cfg,old).entries(null);
  assert.equal(rows[0].orphan,true);
  cfg.rules[1].fixed=true;
  assert.equal(screen(cfg).B.dns.records(cfg,old).entries(null)[0].orphan,false);
});

test('back from deletion restores the prior in-dialog override, canceling the whole editor still discards it',()=>{
  const cfg=config(), {open,click,action,el,ui,draft}=screen(cfg);
  open();
  action('Edit');
  el('DnsExit').value='DIRECT';
  click('DnsAdd');
  click('Delete');
  action('Remove');
  assert.match(el('DnsRows').innerHTML,/Will remove/);
  click('Keep');
  assert.match(el('DnsRows').innerHTML,/Local direct/);
  assert.doesNotMatch(el('DnsRows').innerHTML,/Will remove/);
  ui.closeModal();
  assert.deepEqual(draft.business,config());
});

test('rejecting the parent clears a pending exact DNS sync without dropping the independent DNS setting',()=>{
  const cfg=config();
  cfg.groups=[group];
  cfg.rules[0].inherit=true;
  const {parent,change,el,click,draft}=screen(cfg);
  parent();
  change('Exit','LOW_COST');
  el('Sync0').checked=true;
  change('Exit','REJECT');
  assert(el('Sync0').disabled);
  assert(!el('Sync0').checked);
  assert(!el('Blocked').hidden);
  click('Save');
  assert.equal(draft.business.rules[0].exit,'REJECT');
  assert.equal(draft.business.rules[0].dns,'DIRECT');
  assert.deepEqual(draft.business.standalone,cfg.standalone);
});

test('only explicit inheritors move with the default including inactive groups, independent DNS changes are opt-in',()=>{
  for(const sync of [false,true]){
    const cfg=config();
    cfg.groups=[group];
    cfg.rules[0].inherit=true;
    cfg.rules.push({...rule,id:'pinned',domain:'another.example'},
      {...rule,id:'off',inherit:true,enabled:false});
    const {parent,change,click,el,draft}=screen(cfg);
    parent();
    change('Exit','LOW_COST');
    assert(!el('Sync0').disabled);
    if(sync) {el('Sync0').checked=true;el('Follow0').checked=true;}
    click('Save');
    const {rules,standalone}=draft.business;
    assert.equal(rules[0].exit,'LOW_COST');
    assert.equal(rules[0].dns,sync?'follow':'DIRECT');
    assert.equal(standalone[0].exit,sync?'LOW_COST':'PROXY');
    assert.equal(rules[1],cfg.rules[1]);
    assert.equal(rules[2].exit,'LOW_COST');
    assert.equal(rules[2].dns,'DIRECT');
    assert.equal(cfg.rules[0].exit,'PROXY');
  }
});

test('creating metadata never infers inheritance and an explicit choice of the same exit stays pinned',()=>{
  const cfg=config();
  const {parent,change,click,draft,open}=screen(cfg);
  parent();
  change('Exit','DIRECT');
  click('Save');
  assert.equal(draft.business.rules[0],cfg.rules[0]);
  assert.equal(draft.business.groups[0].name,group.name);
  open();
  change('Exit','_inherit');
  click('Save');
  assert.equal(draft.business.rules[0].inherit,true);
  assert.equal(draft.business.rules[0].exit,'DIRECT');
  open(draft.business.rules[0]);
  change('Exit','DIRECT');
  click('Save');
  assert(!draft.business.rules[0].inherit);
  assert.equal(draft.business.rules[0].exit,'DIRECT');
});

test('changed session, changed revision and replacement of the business object keep an old editor from committing',()=>{
  for(const mutate of [s=>s.logout(),s=>s.refresh(),s=>s.draft.business=structuredClone(s.draft.business)]){
    const s=screen(config());
    s.open();
    s.action('Remove');
    mutate(s);
    s.click('Save');
    assert(s.el('Error').textContent);
    assert.deepEqual(s.draft.business,config());
  }
});
