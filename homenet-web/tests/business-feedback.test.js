// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const source = require('../assets/read-source.cjs');

test('a repeated save renews just its own notice while an independent error expires normally',()=>{
  const app=source('app.js'), clock=new Set(),live=new Set();
  const document={createElement:()=>({remove(){ live.delete(this); }})};
  const host={appendChild(el){live.add(el);}};
  const toast=vm.runInNewContext(app.slice(app.indexOf('const notices ='),app.indexOf('function copyText('))+'toast',{
    document,$:id=>id==='toastHost'&&host,
    setTimeout(fn,delay){assert.equal(delay,3200);clock.add(fn);return fn;},
    clearTimeout(id){clock.delete(id);}
  });
  toast('saved');
  const [first]=clock;
  toast('read failed');
  for(let i=0;i<4;i++)toast('saved');
  assert.equal(clock.size,2);
  assert(!clock.has(first));
  const text=()=>Array.from(live,x=>x.textContent);
  assert.deepEqual(text(),['saved','read failed']);
  const [error,last]=clock;
  error();assert.deepEqual(text(),['saved']);
  last();assert.deepEqual(text(),[]);
});
