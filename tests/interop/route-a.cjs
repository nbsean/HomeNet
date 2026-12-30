// SPDX-License-Identifier: GPL-3.0-or-later
// Run in the isolated OpenWrt container's network namespace, password over stdin.
const {chromium} = require('playwright');
const fs = require('node:fs');
const assert = require('node:assert/strict');
const password = fs.readFileSync(0, 'utf8').trim();
const acl = require('../../contracts/acl-groups.json');
const empty = '0'.repeat(32);
const standalone = 'http://127.0.0.1:8090';
const luci = 'http://127.0.0.1:8081';

async function call(base, sid, object, method, params = {}) {
  const response = await fetch(base + '/ubus', {method:'POST', headers:{'Content-Type':'application/json'},
    body:JSON.stringify({jsonrpc:'2.0',id:1,method:'call',params:[sid,object,method,params]})});
  const j = await response.json();
  if (j.error?.code === -32002 || j.result?.[0] === 6) return null;
  assert.equal(j.result?.[0], 0, object + '.' + method);
  return j.result[1];
}

async function main() {
  assert.ok(password.length >= 24);
  let host;
  for (const [unit, base] of [['homenet-web',standalone], ['luci-app-homenet',luci]]) {
    for (const [rank,role] of ['read','diag','admin'].entries()) {
      const login = await call(base,empty,'session','login',{username:unit+'-'+role,password});
      const sid = login?.ubus_rpc_session;
      assert.ok(sid && sid !== empty, 'login '+unit+'-'+role);
      for (const [level,name] of ['read','diag','admin'].entries()) {
        for (const method of acl.groups[name].methods) {
          const grant = await call(base,sid,'session','access',{scope:'ubus',object:'homenet',function:method});
          assert.equal(grant?.access,rank>=level,role+' '+method);
        }
      }
      assert.ok((await call(base,sid,'homenet','status'))?.ok);
      assert.ok((await call(base,sid,'homenet','web_config'))?.present);
      for(const [m,p,allowed] of [['task_start_probe',{scope:'not_a_scope'},rank>=1],
        ['web_config_set',{enabled:true,port:80},rank>=2]]) {
        const r = await call(base,sid,'homenet',m,p);
        assert.equal(r !== null,allowed,role+' '+m);
        if(allowed) assert.equal(r.ok,false,'invalid test request should never mutate');
      }
      if(unit === 'homenet-web') {
        await call(base,sid,'session','destroy',{});
        assert.equal(await call(base,sid,'homenet','status'),null);
      } else host=sid;
    }
    console.log(unit,'3 roles x 40 grants and direct calls passed');
  }
  if (process.env.CARD) {
    const replies = {};
    for (const method of ['status','audit_v4','web_config']) {
      const r = await call(luci,host,'homenet',method);
      assert.equal(r?.ok,true,method);
      const {ok,envelope:{v,code}} = r;
      const fields = method==='status' ? {contract:r.contract,contract_max:r.contract_max,
        capabilities:{web_config:r.capabilities.web_config},runtime:{state:r.runtime.state}} :
        method==='audit_v4' ? {mode:r.mode,summary:r.summary} :
          {present:r.present,port:r.port,enabled:r.enabled,running:r.running};
      replies[method] = {ok,envelope:{v,ok,code},...fields};
    }
    fs.writeFileSync(process.env.CARD,JSON.stringify(replies));
  }
  const browser = await chromium.launch({args:['--no-sandbox']});
  try {
    const page = await browser.newPage();
    await page.goto(standalone);
    await page.fill('#inpUser','homenet-web-admin');
    await page.fill('#inpPass',password);
    await page.click('#btnLogin');
    await page.waitForFunction(()=>window.HomeNetUI?.S.status?.contract >= 4);
    await page.goto(luci+'/cgi-bin/luci/admin/services/homenet');
    await page.fill('input[name=luci_username]','root');
    await page.fill('input[name=luci_password]',password);
    await page.press('input[name=luci_password]','Enter');
    await page.waitForFunction(()=>document.querySelector('iframe')?.contentWindow?.HomeNetUI?.S.status?.contract >= 4,null,{timeout:12000});
    console.log('Installed LuCI 2 native login and embedded session passed');
    await page.goto(luci+'/luci-static/resources/homenet-web/asset.txt');
    await page.evaluate(sid=>{
      document.body.innerHTML='<div id="view"></div>';
      window.L={env:{sessionid:sid,ubuspath:'/ubus'},resource:(...parts)=>'/luci-static/resources/'+parts.join('/').replace(/\/$/,'')};
    },host);
    await page.addScriptTag({path:require.resolve('../ui/stub/luci2-stub.js')});
    await page.waitForFunction(()=>document.querySelector('iframe')?.contentWindow?.HomeNetUI?.S.status?.contract >= 4);
    console.log('Installed standalone and LuCI 2 embedded session passed');
  } finally { await browser.close(); }
}
main().catch(e=>{console.error(e.stack.split('\n').slice(0,5).join('\n'));process.exitCode=1;});
