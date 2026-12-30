// SPDX-License-Identifier: GPL-3.0-or-later
// Two offline snapshot directories. Never log request data, credentials or traces.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const {spawn} = require('node:child_process');
const {randomBytes,createHash} = require('node:crypto');
const {once} = require('node:events');
const {chromium} = require('playwright');
const path = require('node:path');
// Use the same reviewed HomeNet-web checkout as the LuCI harness.
assert.ok(path.isAbsolute(process.env.HN_WEB_SOURCE || ''), 'set HN_WEB_SOURCE');
const {contracts} = require(path.join(process.env.HN_WEB_SOURCE, 'homenet-web', 'tests', 'schema-lite.js'));
const origin = 'http://127.0.0.1:18821';
const hash = data => createHash('sha256').update(data).digest('hex');

function snapshot(root, digest) {
  const bytes = fs.readFileSync(path.join(root,'lock.json'));
  assert.equal(hash(bytes),digest,'wrong combination digest');
  const lock = JSON.parse(bytes);
  for(const [name,sha] of Object.entries(lock.files)) {
    assert.equal(hash(fs.readFileSync(path.join(root,name))),sha,'snapshot drift '+name);
  }
  return {root,lock};
}

async function exercise(browser, ui, backend) {
  const token = randomBytes(32).toString('hex');
  const service = spawn(backend.root+'/serve',['--listen','127.0.0.1:18821','--www',ui.root+'/www',
    '--homenet',backend.root+'/core'],{env:{PATH:process.env.PATH,HOMENET_SERVE_TOKEN:token},stdio:'ignore'});
  const page = await browser.newPage();
  try {
    await page.goto(origin,{timeout:5000}).catch(async()=>{
      await new Promise(resolve=>setTimeout(resolve,500));
      await page.goto(origin);
    });
    const rpc = async (method,auth) => fetch(origin+'/api/v1/call/'+method,{
      method:'POST',body:'{}',headers:{Authorization:'Bearer '+auth,'Content-Type':'application/json'}
    });
    assert.equal((await rpc('status','invalid')).status,401);
    const model = contracts(ui.root+'/contracts');
    for(const method of ['status','intent_get','web_config','access_status','nezha_status','sub_status']) {
      const reply = await (await rpc(method,token)).json();
      assert.equal(reply.ok,true,method);
      if(model.set['rpc-success.schema.json'])
        assert.equal(model.checkNode('rpc-success.schema.json',{$ref:'#/$defs/'+method},reply),'',method);
      else if(model.set[method+'.schema.json']) assert.equal(model.check(method+'.schema.json',reply),'',method);
    }
    await page.fill('#inpPass',token);
    await page.click('#btnLogin');
    await page.waitForFunction(()=>window.HomeNetUI?.S.status?.contract >= 4 && window.HomeNetUI.S.saved);
    assert.equal(await page.evaluate(()=>window.HomeNetUI.S.readError),null);
    assert.equal((await (await rpc('web_config_set',token)).json()).ok,false);
    if (model.set['compatibility.json']) {
      let simulated = 0;
      await page.route('**/api/v1/call/status',async route=>{
        const response = await route.fetch();
        const status = await response.json();
        simulated++;
        await route.fulfill({response,json:{...status,contract:5,contract_max:6}});
      });
      await page.reload();
      await page.fill('#inpPass',token);
      await page.click('#btnLogin');
      await page.waitForFunction(()=>window.HomeNetUI?.S.readError === '需要升级后端',{},{timeout:8000});
      assert.ok(simulated);
      assert.equal(await page.evaluate(()=>!!window.HomeNetUI.S.saved),false);
    }
    console.log('Route B',ui.lock.label,backend.lock.label,'passed');
  } finally {
    await page.close();
    if(service.exitCode===null) {const stopped=once(service,'exit');service.kill();await stopped;}
  }
}

async function main() {
  const [now, nowHash, old, oldHash] = process.argv.slice(2);
  const n = snapshot(now,nowHash), previous = snapshot(old,oldHash);
  assert.throws(()=>snapshot(now,oldHash),/wrong combination/);
  assert.throws(()=>snapshot(old,nowHash),/wrong combination/);
  function acl({root,lock}) {
    const key = 'contracts/acl-groups.json';
    assert.ok(lock.files[key],key);
    const groups = JSON.parse(fs.readFileSync(path.join(root,key),'utf8'));
    delete groups.$comment;
    return groups;
  }
  assert.deepEqual(acl(n),acl(previous),'acl-groups.json');
  const rpc = 'contracts/rpc-methods.json';
  assert.equal(n.lock.files[rpc],previous.lock.files[rpc],'rpc-methods.json');
  const baseline = contracts(previous.root+'/contracts');
  const samples = contracts(n.root+'/contracts').set['rpc-samples.json'];
  let shared = 0;
  for (const [method,body] of Object.entries(samples.success)) {
    const file = method.startsWith('task_start_') ? 'task_accepted.schema.json' : method+'.schema.json';
    if (!baseline.set[file]) continue;
    assert.equal(baseline.check(file,body),'',method);
    shared++;
  }
  assert.equal(shared,18);
  console.log("Verified 18 shared models and both mismatched snapshot digests");
  const browser = await chromium.launch({args:['--no-sandbox']});
  try {
    for(const [ui,core] of [[n,n],[previous,n],[n,previous],[previous,previous]]) await exercise(browser,ui,core);
  } finally {await browser.close();}
}
main().catch(e=>{console.error(e.name, e.stack.split('\n').filter(s=>s.includes('route-b.cjs:')).join('\n'));process.exitCode=1;});
