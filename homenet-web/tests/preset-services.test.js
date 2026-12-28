// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const {join} = require('node:path');
const vm = require('node:vm');
const {PKG} = require('./paths.js');

const source = ['services','sources','groups','paths','pools','rule-sets','policies','impact'].map(name =>
  readFileSync(join(PKG,'assets','routes',name+'.js'),'utf8')).join('\n');

const serviceCatalog = JSON.parse(readFileSync(join(PKG,'assets','services.json'),'utf8'))
  .map(([label,ids])=>[label,ids.split(' ')]);

function setup(preset) {
  const d = {
    business:{preset,rules:[]}, service_routes:{}, general:{business_rules:false},
    subs:[{id:'s1',label:'Base',role:'standard'}], front_groups:[], self_nodes:[], sensitive:{ai:{pools:[],fail_closed:true},hq_ip:{pools:[],fail_closed:true}}, self_pools:[], exit_groups:[], custom_rules:[]
  };
  const requests = [];
  const H = {biz05:{t:zh=>zh,exits:()=>[]},api:{routeView:d=>d,query:async (method,{plan})=>{
    assert.equal(method,'service_rules');
    requests.push(JSON.parse(JSON.stringify(plan)));
    return {conflicts:{},take:{}};
  }}};
  const context = {
    H, S:{draft:d}, window:{HomeNetServiceData:{serviceCatalog},HomeNetMessages:{serviceTitles:{ads:'Ads',unknown:'Unknown'},TARGET_ZH:{STREAM:'海外流媒体'}}},
    hasCap:()=>true
  };
  vm.runInNewContext(source+'\nObject.assign(H,{wholeService,defaults,assignedServices,serviceSummary,servicePlan,mountServices,dependents,lineRefs});',context);
  return {H,d,requests};
}

test('balanced and dedicated owners use preset bindings, explicit routes win and disabled ones stay off',()=>{
  for (const preset of ['balanced','dedicated']) {
    const {H,d} = setup(preset);
    const dedicated = preset === 'dedicated';
    const owners = Object.fromEntries(H.assignedServices(d).map(([id,,target])=>[id,target]));
    assert.deepEqual(owners,{
      openai:'AI',anthropic:'AI',paypal:'HQ_IP',telegram:dedicated?'HQ_IP':'PROXY',
      google:dedicated?'HQ_IP':'PROXY',github:'PROXY',apple:dedicated?'LOW_COST':'DIRECT_FIRST',
      discord:'PROXY',docker:dedicated?'LOW_COST':'PROXY'
    });
    d.general.business_rules = true;
    d.service_routes = {google:'DIRECT',youtube:'DIRECT',telegram:'DIRECT'};
    d.general.disabled_rules = {telegram:true,openai:true};
    assert.equal(H.serviceSummary(d,'DIRECT'),'google、youtube、bilibili');
    assert.equal(H.serviceSummary(d,'AI'),'anthropic');
    assert.equal(H.defaults(d).google,owners.google);
    assert.ok(!H.assignedServices(d).some(([id])=>id==='apple-cn'));
  }
});

test('service takeover projects preset owners through existing fields without changing the draft',async()=>{
  const {H,d,requests} = setup('dedicated');
  d.service_routes = {youtube:'DIRECT',google:'PROXY'};
  d.general.disabled_rules = {google:true,telegram:true};
  const original = JSON.stringify(d);
  await H.servicePlan(d,'PROXY',d.service_routes,'google');
  assert.equal(JSON.stringify(d),original);
  const [request] = requests;
  assert.deepEqual(Object.keys(request).sort(),['business','disabled','parent','pools','profile','routes','target']);
  assert.equal(request.routes.google,'PROXY');
  assert.equal(request.routes.youtube,'DIRECT');
  assert.equal(request.routes.telegram,'HQ_IP');
  assert.equal(request.routes.docker,'LOW_COST');
  assert.equal(request.business,true);
  assert.deepEqual(request.disabled,{telegram:true});
  assert.equal(request.routes.netflix,undefined);
  assert.equal(request.routes.microsoft,undefined);
});

test('blank preset has no selectable provider owners or inherited download dependencies',async()=>{
  const {H,d,requests} = setup('blank');
  d.general.business_rules = true;
  d.service_routes = {google:'PROXY'};
  assert.equal(H.assignedServices(d).length,0);
  assert.equal(Object.keys(H.defaults(d)).length,0);
  assert.deepEqual(Array.from(H.affected(d,'sub','s1')),['日常默认','成本优化']);
  assert.equal(typeof H.mountServices('AI'),'function');
  await assert.rejects(H.servicePlan(d,'PROXY',d.service_routes,'google'));
  assert.equal(requests.length,0);
});

test('download subparts inherit the configured route in an enabled preset and honor independent switches',()=>{
  const {H,d} = setup('balanced');
  d.general.business_parts = {downloads:'PROXY'};
  const hits = () => H.affected(d,'sub','s1');
  assert.ok(hits().includes('大文件下载') && hits().includes('补充下载'));
  d.general.disabled_rules = {'@downloads_extra':true};
  assert.ok(hits().includes('大文件下载') && !hits().includes('补充下载'));
});

test('provider rows are distinct from presets and manual choices, including disabled sources',()=>{
  const {H,d}=setup('balanced');
  const ids=view=>H.assignedServices(d,view).map(([id])=>id);
  assert.equal(ids().length,9);
  assert.equal(ids('catalog').length,19);
  assert.equal(ids('active').length,17);
  assert.equal(H.serviceSummary(d,'YOUTUBE'),'youtube');
  d.service_routes.youtube='LOW_COST';
  assert.equal(H.serviceSummary(d,'YOUTUBE'),'未分配服务');
  assert.ok(ids('active').includes('youtube'));
  d.general.rule_profile='minimal';
  for(const key of ['netflix','youtube','spotify'])assert.ok(!ids('active').includes(key));
  d.general.rule_profile='standard';
  d.general.disabled_rules={youtube:true};
  assert.ok(!ids('active').includes('youtube'));
  assert.equal(d.service_routes.youtube,'LOW_COST');
  delete d.service_routes.youtube;
  delete d.general.disabled_rules;
  assert.equal(H.serviceSummary(d,'YOUTUBE'),'youtube');
  assert.equal(ids().length,9);
});

test('only referenced selectors affect subscription users, including independent references',()=>{
  const {H,d}=setup('balanced');
  const hits=()=>H.affected(d,'sub','s1');
  for(const id of ['YouTube','Netflix','海外流媒体','spotify'])assert.ok(hits().includes(id));
  d.general.rule_profile='minimal';
  d.service_routes.youtube='DIRECT';
  for(const id of ['YouTube','Netflix','海外流媒体','spotify','youtube'])assert.ok(!hits().includes(id));
  d.general.rule_profile='standard';
  d.general.disabled_rules={netflix:true,spotify:true};
  assert.ok(!hits().includes('YouTube')&&!hits().includes('Netflix')&&!hits().includes('海外流媒体'));
  d.service_routes.viu='MEDIA_HK';
  assert.ok(hits().includes('viu')&&hits().includes('海外流媒体')&&!hits().includes('spotify'));
  d.general.disabled_rules.viu=true;
  assert.ok(!hits().includes('viu')&&!hits().includes('海外流媒体'));
  d.custom_rules=[{target:'STREAM'}];
  assert.ok(hits().includes('海外流媒体')&&hits().includes('#1'));
  d.custom_rules[0].disabled=true;
  assert.ok(!hits().includes('海外流媒体'));
});

test('regional media fallback traverses the real STREAM pool for usage, path diff, DNS and failure policy',()=>{
  const {H,d}=setup('balanced');
  d.general.disabled_rules={spotify:true};
  d.service_routes.youtube='MEDIA_HK';
  d.general.media_exits={stream:{members:['pool:fixed'],fail_closed:true}};
  d.front_groups=[{id:'F',members:['sub:s1:HK'],fallback:'reject'}];
  d.self_nodes=[{id:'n1',label:'Landing'},{id:'n2',label:'Home'}];
  d.self_pools=[{id:'fixed',label:'Fixed',front_group:'F',nodes:['n1']}];
  for(const key of ['front:F','pool:fixed']){
    const refs=H.dependents(d,key);
    assert.ok(refs.some(s=>s.includes('youtube'))&&!refs.some(s=>s.includes('spotify')));
  }
  assert.ok(H.affected(d,'pool','fixed').includes('youtube'));
  assert.equal(H.lineRefs(d,'pool:fixed').length,1);
  const next=structuredClone(d);
  assert.equal(H.routeChanges(d,next).length,0);
  next.front_groups[0].members=['node:n2'];
  let flows=H.routeChanges(d,next);
  assert.equal(flows.length,1);
  const [row]=flows;
  assert.equal(row.ids.join(), 'youtube');
  assert.match(row.before[2],/海外流媒体.*Fixed.*Base.*香港.*Landing.*拒绝连接/);
  assert.match(row.after[2],/海外流媒体.*Home.*Landing.*拒绝连接/);
  assert.equal(row.after[3],'跟随 · 香港流媒体');
  next.general.media_exits.stream.fail_closed=false;
  assert.match(H.routeChanges(d,next)[0].after[2],/回落日常默认/);
  d.service_routes.youtube=next.service_routes.youtube='DIRECT';
  assert.equal(H.routeChanges(d,next).length,0);
  assert.ok(!H.affected(d,'pool','fixed').includes('youtube'));
});

test('only a single covered, assignable provider can replace a domain rule',()=>{
  for(const preset of ['balanced','dedicated','blank']){
    const {d,H,requests}=setup(preset);
    const available=preset!=='blank';
    const match={service:'discord',full:true,peer:0};
    const rule={type:'DOMAIN-SUFFIX',target:'DIRECT'};
    const choose=(id,flags={})=>H.wholeService(d,rule,{matches:[{...match,service:id,...flags}]});
    for(const id of ['discord','docker','youtube','google-gemini'])
      assert.equal(choose(id),available?id:undefined);
    for(const id of ['ads','ads_domain','sk_download','sk_download_extra','private','unknown','constructor',''])
      assert.equal(choose(id),undefined);
    assert.equal(choose('discord',{peer:1}),undefined);
    assert.equal(choose('discord',{full:false}),undefined);
    assert.equal(H.wholeService(d,rule,{matches:[match],limited:true}),undefined);
    assert.equal(H.wholeService(d,rule,{matches:[match,match]}),undefined);
    assert.equal(H.wholeService(d,{...rule,dns_target:'DIRECT'},{matches:[match]}),undefined);
    d.general.disabled_rules={discord:true};
    assert.equal(choose('discord'),undefined);
    d.general.rule_profile='minimal';
    d.service_routes={youtube:'PROXY',docker:'LOW_COST'};
    assert.equal(choose('youtube'),undefined);
    assert.equal(choose('docker'),available?'docker':undefined);
    assert.equal(requests.length,0);
  }
});

test('conflict messages translate fixed labels and preserve user names in both languages',()=>{
  const file=name=>readFileSync(join(PKG,'assets',name),'utf8');
  const window={HomeNetServiceData:{serviceCatalog},HomeNetMessages:JSON.parse(file('messages.json'))};
  const H={biz05:{t:(zh,en)=>window.HomeNetI18n.lang()==='en'?en:zh}};
  const probe=vm.createContext({window,H,esc:String});
  vm.runInContext([file('lang.js'),source,file('routes/rules.js'),
    'Object.assign(H,{routeText,conflictText,overlapText,sourceSummary})'].join('\n'),probe);
  const lang=window.HomeNetI18n;
  lang.setDict(JSON.parse(file('en.json')));
  const d={self_pools:[{id:'p',label:'备用（AI）'}],custom_rules:[{target:'DIRECT'}]};
  const r=d.custom_rules[0], m={earlier:true,service:'google-gemini',target:'AI',full:true,dns_conflict:true};
  const same={sources:[{provider:'sk_download',reason:'target',index:1,target:'AI'}]};
  assert.equal(H.routeText(d,r),'直连 · DNS 国内解析');
  assert.match(H.conflictText(d,r,m),/先匹配 Gemini → AI 专用/);
  lang.setLang('en',{documentElement:{setAttribute(){}}});
  assert.equal(H.routeText(d,r),'Direct · DNS Domestic DNS');
  const conflict=H.conflictText(d,r,m);
  assert.match(conflict,/Gemini matches first → AI only/);
  assert.doesNotMatch(conflict+H.overlapText(d,m),/[\u3400-\u9fff，。]/);
  assert.match(H.sourceSummary(same,d),/matches first → AI only\. .* → Direct/);
  assert.match(H.overlapText(d,{...m,target:'pool:p'}),/备用（AI）/);
});
