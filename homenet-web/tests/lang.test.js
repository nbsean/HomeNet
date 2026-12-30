// SPDX-License-Identifier: GPL-3.0-or-later
// zh / en guard: the English dictionary covers exactly the Chinese
// segments of the shipped sources, so a new hard-coded Chinese string without
// a translation (or a stale entry) fails here. Non-translatable technical
// tokens are never keys: a segment is a key only when it contains Chinese.
'use strict';

const test = require('node:test');
const assert = require('node:assert');
const { sourceKeys, loadBundle, pieces } = require('./lang-keys.js');

const { keys, ctx } = sourceKeys();
const I = ctx.HomeNetI18n;
const EN = (() => {
  let dict;
  loadBundle({ TextDecoder, console, HomeNetI18n: { setDict(x) { dict = x; } } });
  return dict;
})();

test('offline bundle preserves every translation, service grouping and SVG byte', () => {
  const { PKG } = require('./paths.js');
  const asset = name => JSON.parse(require('node:fs').readFileSync(
    require('node:path').join(name === 'markup' ? require('./paths').GENERATED : PKG, 'assets', name + '.json'), 'utf8'));
  assert.deepStrictEqual(JSON.parse(JSON.stringify(ctx.HomeNetMessages)), asset('messages'));
  assert.deepStrictEqual(JSON.parse(JSON.stringify(ctx.HomeNetFragments)), asset('markup'));
  const data = ctx.HomeNetServiceData;
  assert.deepStrictEqual(JSON.parse(JSON.stringify(EN)), asset('en'));
  assert.deepStrictEqual(JSON.parse(JSON.stringify(data.brands)), asset('brands'));
  assert.deepStrictEqual(JSON.parse(JSON.stringify(data.serviceCatalog)),
    asset('services').map(([name, ids]) => [name, ids.split(' ')]));
});

test('stale, partial or extra static data is rejected before the UI starts', () => {
  const { WWW } = require('./paths.js');
  const bytes = require('node:fs').readFileSync(WWW + '/static.bin');
  const stale = Buffer.from(bytes);
  stale[100] ^= 1;
  for (const bad of [stale, bytes.subarray(1), Buffer.concat([bytes, Buffer.alloc(1)])]) {
    const context = { TextDecoder };
    assert.throws(() => loadBundle(context, bad), /Resource (length|mismatch)/);
    assert.strictEqual(context.HomeNetFragments, undefined);
    assert.strictEqual(context.HomeNetServiceData, undefined);
  }
});

test('the local English dictionary loads exactly once and only for translation', () => {
  const fs = require('node:fs'), vm = require('node:vm');
  const { WWW } = require('./paths.js');
  const c = vm.createContext({ TextDecoder });
  const run = file => vm.runInContext(fs.readFileSync(WWW + '/' + file, 'utf8'), c);
  run('lang.js');
  const i18n = c.HomeNetI18n;
  const defer = i18n.deferDict;
  let requests = 0, lookups = 0;
  i18n.deferDict = load => {
    requests++;
    defer(() => {
      lookups++;
      const dict = load();
      assert.deepStrictEqual(Object.entries(dict), Object.entries(EN));
      return dict;
    });
  };
  loadBundle(c);
  assert.equal(requests, 1);
  assert.equal(i18n.tr('HomeNet'), 'HomeNet');
  assert.ok(Object.keys(c.HomeNetFragments).length);
  assert.equal(lookups, 0);
  assert.equal(i18n.tr('总览'), 'Home');
  assert.equal(i18n.tr('总览'), 'Home');
  assert.equal(lookups, 1);
});

test('the offline bundle restores the complete stylesheet in source order', () => {
  const { PKG, WWW } = require('./paths.js');
  const read = file => require('node:fs').readFileSync(file, 'utf8');
  const sheet = { cssRules: [], insertRule(rule, i) { this.cssRules.splice(i, 0, rule); } };
  const c = { TextDecoder, document: { querySelector: () => ({ sheet }) }, HomeNetI18n: { setDict() {} } };
  loadBundle(c);
  const normalize = s => s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/\s/g, '').replace(/;}/g, '}');
  const loaded = read(WWW + '/app.css') + sheet.cssRules.join('');
  assert.equal(normalize(loaded), normalize(['app','business-review','business-editor','business-page'].map(n=>read(PKG + '/assets/'+n+'.css')).join('\n')));
});

test('dictionary keys == Chinese segments of app.js / api.js / index.html (both directions)', () => {
  const dict = new Set(Object.keys(EN));
  const missing = [...keys].filter((k) => !dict.has(k)).sort();
  const stale = [...dict].filter((k) => !keys.has(k)).sort();
  assert.deepStrictEqual(missing, [], 'Chinese UI text without an English entry (add it to assets/en.json)');
  assert.deepStrictEqual(stale, [], 'English entries no longer used by the sources');
  assert.ok(keys.size > 500, 'derivation found too little: ' + keys.size);
});

test('every English value is non-empty and contains no Chinese; technical tokens are not keys', () => {
  for (const [k, v] of Object.entries(EN)) {
    assert.ok(typeof v === 'string' && v.trim().length > 0, 'empty value for ' + k);
    assert.doesNotMatch(v, /[\u3400-\u9fff]/, 'Chinese left in value of ' + k);
  }
  // allowlist by construction: protocol names, wire keys, CIDRs, versions, units never become keys
  for (const tok of ['VLESS-Reality', 'hysteria2', 'airports', 'contract_max', '192.0.2.0/24', 'v1.4.0', '13–19', 'MiB', 'ss2022']) {
    assert.deepStrictEqual(Array.from(I.keysOf(tok)), [], tok + ' must not be a key');
  }
});

test('planted: a new hard-coded Chinese string is detected', () => {
  const planted = pieces("x.innerHTML = '<span>新加的提示文字</span>';", 'js');
  const ks = planted.flatMap((p) => Array.from(I.keysOf(p)));
  assert.deepStrictEqual(ks, ['新加的提示文字']);
  assert.ok(!Object.prototype.hasOwnProperty.call(EN, '新加的提示文字'));
});

test('tr(): exact segments only, numbers kept, user data untouched', () => {
  I.setDict(EN);
  assert.strictEqual(I.tr('总览'), 'Home');
  assert.strictEqual(I.tr('查看改动并应用'), 'Review and apply');
  assert.strictEqual(I.tr('已放弃本地修改'), 'Local changes discarded');
  assert.strictEqual(I.tr('上游订阅（2/8）'), 'Upstream subscription (2/8)');
  assert.strictEqual(I.tr('QA 节点 1'), 'QA 节点 1');            // a user label is not a key: unchanged
  assert.strictEqual(I.tr('home.example.com'), 'home.example.com');
  assert.strictEqual(I.tr('默认落地池：直连池').startsWith('Default landing pool: '), true);
});

test('a dash placeholder at a segment edge does not block the translation', () => {
  assert.strictEqual(I.tr('最近拉取 —'), 'Last pull —');
});

test('a rule / rule set target after " ⟶ " translates on its own; menu paths with "→" stay one sentence', () => {
  assert.strictEqual(I.tr('ruleset.example.invalid · text ⟶ 海外流媒体'), 'ruleset.example.invalid · text ⟶ ' + EN['海外流媒体']);
  assert.strictEqual(I.tr('域名后缀 ⟶ 国内'), EN['域名后缀'] + ' ⟶ ' + EN['国内']);
  const k = '可在「更新与体检 → 快照与系统维护 → 管理凭据」中清理';
  assert.ok(EN[k] && I.tr(k).indexOf('Updates & checks') >= 0, 'menu path translated as a whole');
});
