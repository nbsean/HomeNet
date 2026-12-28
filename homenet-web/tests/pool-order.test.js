// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const {join} = require('node:path');
const vm = require('node:vm');
const {PKG} = require('./paths.js');

// Exercise the shared preview/save helper without reproducing the editor.
const source = readFileSync(join(PKG,'assets','routes','pools.js'),'utf8');
const fn = source.match(/function orderedPoolMembers\([\s\S]*?\n  \}/);
assert.ok(fn);
const order = vm.runInNewContext('('+fn[0]+')');
const inventory = Object.freeze(['n1','n2','n3']);
const pool = Object.freeze({id:'primary',strategy:'fallback',nodes:Object.freeze(['n2','n1'])});

test('manual membership preserves failover priority on add, remove and replace',()=>{
  assert.deepEqual(Array.from(order(pool,inventory,null)),['n2','n1','n3']);
  const edited={...pool,nodes:['n3','n2','n1']};
  assert.deepEqual(Array.from(order(edited,['n1','n3'],null)),['n3','n1']);
  assert.deepEqual(Array.from(order(pool,['n2','n3'],null)),['n2','n3']);
  assert.deepEqual(Array.from(order(pool,[],null)),[]);
});

test('a fork keeps its own ordered list without mutating the source',()=>{
  const copy={...pool,id:'copy'};
  const same=order(copy,['n1','n2'],null);
  assert.deepEqual(Array.from(same),['n2','n1']);
  assert.notEqual(same,pool.nodes);
  const members=order(copy,inventory,null);
  assert.deepEqual(Array.from(members),['n2','n1','n3']);
  assert.deepEqual(pool.nodes,['n2','n1']);
});

test('new and automatic selections use inventory order',()=>{
  assert.deepEqual(Array.from(order(null,inventory,null)),inventory);
  assert.deepEqual(Array.from(order(pool,inventory,{})),inventory);
  assert.deepEqual(Array.from(order({...pool,auto:{}},inventory,null)),inventory);
});
