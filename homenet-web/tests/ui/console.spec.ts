// SPDX-License-Identifier: GPL-3.0-or-later
// homenet-web console QA against the local /ubus stub (stub/server.js).
import { test as base, expect, Page, Request } from '@playwright/test';
import { createHash } from 'node:crypto';
import { once } from 'node:events';
import type { Server } from 'node:http';

// Playwright isolates workers in separate processes. Keep the mutable stub
// inside its worker and let the OS allocate a free loopback port.
const test = base.extend<{}, { stubOrigin: string }>({
  stubOrigin: [async ({}, use) => {
    const server: Server = require('./stub/server.js');
    server.listen(0, '127.0.0.1');
    try {
      await once(server, 'listening');
      const addr = server.address();
      if (!addr || typeof addr === 'string') throw Error('No loopback address');
      await use(`http://127.0.0.1:${addr.port}`);
    } finally {
      server.close();
      server.closeAllConnections();
    }
  }, { scope: 'worker' }],
  baseURL: async ({ stubOrigin }, use) => use(stubOrigin)
});

const packageVersion = require('../paths.js').packageVersion();
const PASS = 'qa-fixture-pw';

/* low-frequency groups collapsed in memory only */
async function openMore(page: Page, area: "nodes" | "system" = "system") {
  await page.click(area === 'nodes' ? '[data-section=maintNodes]' : '[data-section=maintSystem]');
  const d = page.locator(area === 'nodes' ? '#nodeMore' : '#maintMore');
  const trigger = d.locator(':scope > summary');
  await expect(trigger).toBeVisible();
  if (!(await d.evaluate(e => (e as HTMLDetailsElement).open))) await trigger.click();
  await expect(d).toHaveJSProperty('open', true);
}
async function preference(page: Page, id: string, value: string) {
  const mobile = await page.locator('#prefs').isVisible();
  if (mobile && !await page.locator(id).isVisible()) await page.click('#prefs');
  await page.selectOption(id, value);
  if (mobile) await page.click('#prefs');
}
async function logout(page: Page) {
  if (await page.locator('#prefs').isVisible() && !await page.locator('#btnLogout').isVisible()) await page.click('#prefs');
  await page.click('#btnLogout');
}
async function openSection(page: Page, id: 'strategy' | 'sourcePanel' | 'customPanel') {
  if (!await page.locator('#'+id).isVisible()) await page.click('[data-section="'+id+'"]');
  await expect(page.locator('#'+id)).toBeVisible();
}
async function routeMore(page: Page, action: string) {
  const item = page.locator(action).first();
  if (!await item.isVisible()) {
    const menu = page.locator('.rowMore').filter({has:page.locator(action)}).first();
    await menu.locator(':scope > summary').click();
  }
  await expect(item).toBeVisible();
}
async function editSource(page: Page, i: number) {
  await openSection(page,'sourcePanel');
  const selector = '.btn-edit-ap[data-idx="'+i+'"]';
  await routeMore(page,selector);
  await page.click(selector);
}
async function openServiceSources(page: Page) {
  if (!await page.locator('#biz05').isVisible()) {
    await expect(page.locator('#serviceDetails')).toHaveCount(0);
    await page.click('[data-tab=biz]');
    await expect(page.locator('#biz05')).toBeVisible();
  }
  const area=page.locator('#serviceDetails');
  if (!await area.isVisible()) await page.click('[data-bzgo=preset]');
  if (!await area.evaluate((e:HTMLDetailsElement)=>e.open)) await area.locator(':scope > summary').click();
  await expect(page.locator('#cardServices')).toBeVisible();
  await page.evaluate(()=>(window as any).HomeNetUI.pendingBusinessPreview());
}
async function openRules(page: Page) {
  await openSection(page,'customPanel');
  if (!await page.locator('#btnAddRule').isVisible()) await page.click('#ruleDetails > summary');
}
async function openRoutesMore(page: Page) {
  await openSection(page,'customPanel');
  const d = page.locator('#routesMore');
  await d.waitFor({ state: 'attached' });
  if (!(await d.evaluate((e) => (e as HTMLDetailsElement).open))) await page.click('#routesMore > summary');
}
async function openNodesMore(page: Page) {
  await openSection(page,'sourcePanel');
  const d = page.locator('#routesNodesMore');
  await d.waitFor({ state: 'attached' });
  if (!(await d.evaluate((e) => (e as HTMLDetailsElement).open))) await page.click('#routesNodesMore > summary');
}
async function reset(page: Page, over: Record<string, unknown> = {}) {
  await page.request.post('/__ctl/reset', { data: over });
}
async function state(page: Page) {
  return (await (await page.request.get('/__ctl/state')).json()) as { counts: Record<string, number>; sessions: number };
}
async function subPolls(page: Page): Promise<number> {
  const st = (await (await page.request.get('/__ctl/state')).json()) as { counts: Record<string, number> };
  return st.counts.sub_status || 0;
}

async function pollSubscriptionOnce(page: Page) {
  // The mock clock advances timers, not /ubus responses. A second tick while
  // the first read is still in flight is deliberately skipped by the console.
  const readAt = () => page.evaluate(() => (window as any).HomeNetUI.S.subReadAt as number);
  const previous = await readAt();
  const count = await subPolls(page);
  await page.clock.runFor(45000);
  await expect.poll(readAt, { message: 'console processed the subscription result' }).toBeGreaterThan(previous);
  expect(await subPolls(page), 'one subscription request per tick').toBe(count + 1);
}

async function login(page: Page, opts: { theme?: string; hash?: string } = {}) {
  await page.goto('/' + (opts.hash || '#/overview'));
  await expect(page.locator('#inpUser')).toHaveValue('root');
  await page.fill('#inpPass', PASS);
  await page.click('#btnLogin');
  await expect(page.locator('#authHost')).toBeEmpty();
  await expect(page.locator('#viewHost .stack')).toBeVisible();
  if (opts.theme) await preference(page, '#selTheme', opts.theme);
}

/* WCAG contrast of every visible text node and every disabled button */
async function contrastFailures(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    function rgb(s: string): number[] | null {
      const m = s.match(/rgba?\(([^)]+)\)/);
      if (!m) return null;
      const p = m[1].split(',').map((x) => parseFloat(x));
      return [p[0], p[1], p[2], p.length > 3 ? p[3] : 1];
    }
    function lum(c: number[]) {
      const f = (v: number) => { v /= 255; return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); };
      return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]);
    }
    function bgOf(el: Element | null): number[] {
      const stack: number[][] = [];
      while (el) {
        const c = rgb(getComputedStyle(el).backgroundColor);
        if (c && c[3] > 0) { stack.push(c); if (c[3] >= 1) break; }
        el = el.parentElement;
      }
      let out = [255, 255, 255];
      for (let i = stack.length - 1; i >= 0; i--) {
        const c = stack[i];
        out = [0, 1, 2].map((k) => c[k] * c[3] + out[k] * (1 - c[3]));
      }
      return out;
    }
    const bad: string[] = [];
    const els = Array.from(document.querySelectorAll('body *')) as HTMLElement[];
    for (const el of els) {
      const own = Array.from(el.childNodes).some((n) => n.nodeType === 3 && (n.textContent || '').trim().length > 0);
      const isDisabledBtn = el.tagName === 'BUTTON' && (el as HTMLButtonElement).disabled;
      if (!own && !isDisabledBtn) continue;
      const r = el.getBoundingClientRect();
      const cs = getComputedStyle(el);
      if (!r.width || !r.height || cs.visibility === 'hidden' || cs.display === 'none') continue;
      if (el.closest('.sr-only, svg, option')) continue;
      let op = 1;
      for (let e: HTMLElement | null = el; e; e = e.parentElement) op *= parseFloat(getComputedStyle(e).opacity);
      const fg = rgb(cs.color);
      if (!fg) continue;
      const bg = bgOf(el);
      const a = fg[3] * op;
      const mix = [0, 1, 2].map((k) => fg[k] * a + bg[k] * (1 - a));
      const L1 = lum(mix), L2 = lum(bg);
      const ratio = (Math.max(L1, L2) + 0.05) / (Math.min(L1, L2) + 0.05);
      if (ratio < 4.5) bad.push(`${el.tagName}#${el.id}.${el.className} "${(el.textContent || '').trim().slice(0, 30)}" ${ratio.toFixed(2)}`);
    }
    return bad;
  });
}

async function noHorizontalOverflow(page: Page) {
  const o = await page.evaluate(() => ({ sw: document.documentElement.scrollWidth, cw: document.documentElement.clientWidth }));
  expect(o.sw, 'horizontal overflow').toBeLessThanOrEqual(o.cw + 1);
}

test.beforeEach(async ({ page }) => { await reset(page); });

test.describe('themes x viewports', () => {
  for (const theme of ['light', 'dark']) {
    for (const width of [1440, 800, 390]) {
      test(`${theme} @ ${width}px: every page readable, no overflow`, async ({ page }) => {
        await page.setViewportSize({ width, height: 900 });
        await login(page, { theme });
        await expect(page.locator('body')).toHaveAttribute('data-theme', theme === 'dark' ? 'argon-dark' : 'argon-light');
        for (const route of ['overview', 'biz', 'routes', 'maintenance', 'inbound']) {
          await page.goto('/#/' + route);
          await expect(page.locator(`.nav-tab[data-tab="${route}"]`)).toHaveClass(/active/);
          await expect(page.locator('#viewHost .stack')).toBeVisible();
          if (width === 390) await noHorizontalOverflow(page);
          expect(await contrastFailures(page), `${theme} ${width} ${route}`).toEqual([]);
        }
        await page.goto('/#/maintenance');
        await page.click('[data-section=maintNodes]');
        await page.locator('.btn-mn-add').first().click(); /* the per-VPS new-node form (from the VPS status) */
        await expect(page.locator('#mnGo')).toBeDisabled();
        expect(await contrastFailures(page), 'deploy modal').toEqual([]);
        if (width === 390) await noHorizontalOverflow(page);
      });
    }
  }
});

test('static data: a mismatched bundle blocks startup and the retry loads the lazy inbound page', async ({ page }) => {
  await reset(page);
  let assets = 0, calls = 0;
  page.on('request', r => { if (new URL(r.url()).pathname === '/ubus') calls++; });
  await page.route(/\/static\.bin\?v=[a-f0-9]{16}$/, async route => {
    if (++assets > 2) return route.continue();
    const response = await route.fetch();
    const body = Buffer.from(await response.body());
    body[0] ^= 1;
    await route.fulfill({ response, body });
  });
  await page.goto('/');
  const retry = page.locator('#viewHost > button');
  await expect(retry).toBeVisible();
  await expect(page.locator('#inpPass')).toHaveCount(0);
  expect(calls).toBe(0);
  await retry.click();
  await page.fill('#inpPass', PASS);
  await page.click('#btnLogin');
  await page.locator('.nav-tab[data-tab=inbound]').click();
  await expect(page.locator('#viewHost .stack')).toBeVisible();
  expect(assets).toBe(3);
});

test('a missing asset ID during downgrade cannot open login or invoke RPC',async({page})=>{
  await reset(page);
  const calls=homenetCalls(page);
  let count=0;
  await page.route('**/asset.txt',route=>{
    count++;
    return route.fulfill({status:404});
  });
  await page.goto('/#/overview');
  await expect(page.locator('#viewHost > button')).toBeVisible();
  expect(count).toBe(2);
  expect(page.url()).toContain('?v=legacy#/overview');
  await expect(page.locator('#inpPass')).toHaveCount(0);
  expect(calls).toEqual([]);
});

for (const failure of ['stale', 'bare304', 'legacy']) test('static revalidation recovers once: '+failure, async ({page}) => {
  await reset(page);
  await page.addInitScript(kind => {
    const native = window.fetch.bind(window);
    const modes:string[] = (window as any).assetModes = [];
    window.fetch = async (url, init) => {
      if (String(url).includes('/static.bin?')) {
        modes.push(String(init?.cache));
        if (modes.length === 1) {
          if (kind === 'legacy') throw new TypeError('unsupported cache mode');
          if (kind === 'bare304') return new Response(null,{status:304});
          return new Response('stale');
        }
      }
      return native(url,init);
    };
  }, failure);
  await page.goto('/');
  await expect(page.locator('#inpPass')).toBeVisible();
  expect(await page.evaluate(() => (window as any).assetModes)).toEqual(['no-cache','no-store']);
});

test('login: username prefilled root and editable; wrong password rejected', async ({ page }) => {
  await page.goto('/');
  const user = page.locator('#inpUser');
  await expect(user).toHaveValue('root');
  await expect(user).toBeEditable();
  await user.fill('operator');
  await page.fill('#inpPass', PASS);
  await page.click('#btnLogin');
  await expect(page.locator('#loginErr')).toHaveText('用户名或密码错误');
  await user.fill('root');
  await page.click('#btnLogin');
  await expect(page.locator('#authHost')).toBeEmpty();
  await expect(page.locator('#brandPill')).toHaveText('运行中');
});

test('session id stays in memory: no storage, no cookie, logout destroys', async ({ page }) => {
  await login(page);
  const leaks = await page.evaluate(() => ({ ls: localStorage.length, ss: sessionStorage.length, ck: document.cookie, url: location.href }));
  expect(leaks.ls).toBe(0);
  expect(leaks.ss).toBe(0);
  expect(leaks.ck).toBe('');
  expect(leaks.url).not.toMatch(/[0-9a-f]{32}/);
  await logout(page);
  await expect(page.locator('#inpUser')).toBeVisible();
  expect((await state(page)).counts.destroy).toBe(1);
});

test('-32002 re-login modal, then exactly one retry of the failed call', async ({ page }) => {
  await login(page);
  const sent = homenetCalls(page);
  const before = (await state(page)).counts.task_start_probe || 0;
  await page.request.post('/__ctl/expire');
  await page.click('#btnProbeNow');
  await expect(page.locator('#authHost .modal-title')).toHaveText('会话已过期，请重新登录');
  await expect(page.locator('#inpUser')).toHaveValue('root');
  await page.fill('#inpPass', PASS);
  await page.click('#btnLogin');
  await expect(page.locator('#authHost')).toBeEmpty();
  await expect(page.locator('.task-banner.run')).toBeVisible();
  const accepted = await page.evaluate(() => (window as any).HomeNetUI.S.activeTask.id);
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  expect(sent.filter(x => x.m === 'task_start_probe')).toHaveLength(2);
  expect(sent.filter(x => x.m === 'task_status').map(x => x.p.task_id)).toEqual([accepted, accepted]);
  const after = await state(page);
  expect(after.counts.task_start_probe - before).toBe(1);
  expect(after.counts.login).toBe(2);
});

test('capabilities gating: no capabilities object hides every optional control', async ({ page }) => {
  await reset(page, { caps: false });
  await login(page, { hash: '#/maintenance' });
  await expect(page.locator('#noCapsNotice')).toBeVisible();
  await expect(page.locator('#cardAcme')).toHaveCount(0);
  await expect(page.locator('#cardCa')).toHaveCount(0);
  await expect(page.locator('.btn-cln')).toHaveCount(0);
  await page.goto('/#/routes');
  await expect(page.locator('input[name="preset"]')).toHaveCount(0);
});

test('contract 3: a reply without a valid envelope is refused, never read as data', async ({ page }) => {
  await reset(page, { envelope: 'bad' });
  await page.goto('/#/overview');
  await page.fill('#inpPass', PASS);
  await page.click('#btnLogin');
  await expect(page.locator('#viewHost .stack')).toHaveCount(0);
  await expect(page.locator('body')).toContainText('E_MALFORMED');
});
test('capabilities gating: capabilities show the optional controls', async ({ page }) => {
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await expect(page.locator('#noCapsNotice')).toHaveCount(0);
  await expect(page.locator('#cardAcme')).toBeVisible();
  await openMore(page, 'nodes');
  await expect(page.locator('#cardCa')).toBeVisible();
  await expect(page.locator('.btn-cln')).toHaveCount(0); /* removal is per node in the node list */
  await page.locator('.btn-mn-add').first().click(); /* one new-node form; methods and protocols come from the VPS */
  expect((await page.locator('#mnMethod option').allTextContents()).join('|')).toContain('宿主机');
});

test('weak preset copy: interval floor + url-test tolerance, default settings shown separately', async ({ page }) => {
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  const weak = page.locator('label.check-pill', { has: page.locator('input[value="weak"]') });
  await expect(weak).toContainText('探测间隔下限 600 秒');
  await expect(weak).toContainText('延迟相差不到 100 毫秒时优先保留当前线路');
  for (const gone of ['超时 8 s', '失败 3 次', 'TCP']) await expect(weak).not.toContainText(gone);
  const defs = page.locator('#presetDefaults');
  for (const s of ['延迟加载', '5 秒超时', '常规组失败 5 次触发检查', '错峰探测']) await expect(defs).toContainText(s);
  await weak.click();
  await expect(page.locator('#brandPill')).toHaveText('有待应用');
  await page.setViewportSize({width:320,height:740});
  await preference(page, '#selLang', 'en');
  const pill = page.locator('#brandPill');
  await expect(pill).toHaveText('Pending apply');
  expect(await pill.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
});

test('overview reports free memory, keeps zero distinct from unknown and reads exit status only on request', async ({ page }) => {
  const fixture = [
    { free:'65536', pct:'25' }, { free:'196608', pct:'75' },
    { free:'0', pct:'0' }, { free:'', pct:null }
  ];
  let available = '', reads = 0;
  await page.route('**/ubus', async route => {
    const rpc = route.request().postDataJSON();
    expect(rpc.params[2]).not.toBe('access_manage');
    if (rpc.params[2] === 'access_status') {
      expect(rpc.params[3]).toEqual({});
      reads++;
      await route.fulfill({ json:{ jsonrpc:'2.0', id:rpc.id, result:[6] } });
    } else if (rpc.params[2] === 'status') {
      const response = await route.fetch();
      const json = await response.json();
      json.result[1].memory = { state:'loaded', available_kb:available, total_kb:'262144' };
      await route.fulfill({ response, json });
    } else await route.continue();
  });
  await page.setViewportSize({ width:320, height:700 });
  for (const row of fixture) {
    available = row.free;
    await login(page);
    await expect(page.locator('.metrics-grid .metric-label svg')).toHaveCount(4);
    if (row.pct===null) {
      await expect(page.locator('#memBar')).toHaveCount(0);
      await expect(page.locator('#hnMemory')).toHaveText('未知');
    } else {
      await expect(page.getByRole('meter')).toHaveAttribute('aria-valuenow',row.pct);
      expect(await page.locator('#memBar').evaluate(el=>el.style.width)).toBe(row.pct+'%');
    }
    await expect(page.locator('#exitState')).toHaveText('未检测');
    expect(reads).toBe(0);
    if (row!==fixture[fixture.length-1]) await logout(page);
  }
  await page.click('#exitRead');
  await expect(page.locator('#exitState')).toHaveText('无权限');
  expect(reads).toBe(1);
  await page.click('[data-tab=biz]');
  await expect(page.locator('#bzServices')).toBeVisible();
  await expect(page.locator('#bzReview,#btnValidateApply')).toHaveCount(0);
  await expect(page.locator('#viewHost input,#viewHost select')).toHaveCount(0);
  await openServiceSources(page);
  await expect(page.locator('#serviceDetails')).toHaveAttribute('open','');
});

test('Desktop shortcuts open the intended route section and keep unsaved edits', async ({page})=>{
  await page.setViewportSize({width:1360,height:800});
  await login(page);
  const rail=page.locator('#railLinks');
  await expect(rail).toBeHidden();
  await page.click('#resources summary');
  await expect(rail.locator('[data-short="poolList"] small')).toHaveText('2');
  await rail.locator('[data-short="ruleDetails"]').click();
  await expect(page.locator('#ruleDetails')).toHaveAttribute('open','');
  await expect(page.locator('#ruleDetails summary').first()).toBeInViewport();
  await openRoutesMore(page);
  await page.locator('label.check-pill',{has:page.locator('input[value="weak"]')}).click();
  await page.click('[data-tab="overview"]');
  await page.click('#resources summary');
  await rail.locator('[data-short="poolList"]').click();
  await expect(page.locator('#poolList')).toBeInViewport();
  await expect(page.locator('#brandPill')).toHaveText('有待应用');
  await openSection(page,'sourcePanel');
  await expect(page.locator('.sources .card-head')).toBeInViewport();
  await page.setViewportSize({width:390,height:820});
  await expect(rail).toBeHidden();
  await expect(page.locator('[data-tab="routes"]')).toHaveAttribute('aria-current','page');
});

test('topbar shows runtime status; protocol metadata only in technical details', async ({ page }) => {
  await login(page);
  await expect(page.locator('.topbar')).not.toContainText('contract');
  const det = page.locator('#techDetails');
  await expect(det).not.toHaveAttribute('open', '');
  await det.locator('summary').click();
  /* plain words, no protocol jargon */
  await expect(det).toContainText('HomeNet 版本');
  await expect(det).toContainText(packageVersion);
  await expect(det).toContainText('与后端匹配');
  await expect(det).not.toContainText('contract');
  await expect(det).not.toContainText('vps_protocols');
});

test('ACME status comes from capabilities + node export + renew task result', async ({ page }) => {
  const calls: string[] = [];
  page.on('request', (r: Request) => { if (r.url().endsWith('/ubus')) calls.push(JSON.parse(r.postData() || '{}').params?.[2]); });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await expect(page.locator('#acmeState')).toHaveText('未检查');
  await expect(page.locator('#cardAcme')).toContainText('edge.example.invalid');
  await page.locator('.btn-renew').first().click();
  await page.fill('#rnPat', ['nzp', 'qa'.repeat(13)].join('_'));
  await page.click('#rnGo');
  await expect(page.locator('.task-banner')).toContainText('该服务器有其他操作正在进行，请稍后再试');
  await expect(page.locator('#acmeState')).toContainText('该服务器有其他操作正在进行，请稍后再试');
  expect(calls).not.toContain('acme');
  expect(calls.filter((m) => /acme/.test(m || ''))).toEqual(['task_start_acme_renew']);
});

test('no external request, no prototype chrome, theme switch is memory only', async ({ page }) => {
  const external: string[] = [];
  page.on('request', (r: Request) => { if (!r.url().startsWith('http://127.0.0.1')) external.push(r.url()); });
  await login(page, { theme: 'dark' });
  await expect(page.locator('.proto-bar, #pbTheme, #pbCaps, #pbFault')).toHaveCount(0);
  await expect(page.locator('body')).toHaveAttribute('data-theme', 'argon-dark');
  await page.reload();
  await expect(page.locator('body')).toHaveAttribute('data-theme', /argon-(light|dark)/);
  await expect(page.locator('#selTheme')).toHaveValue('auto');
  expect(external).toEqual([]);
});

test('apply flow: intent_set -> sync -> render_report -> apply with generation_id', async ({ page }) => {
  const sent: Array<{ m: string; p: Record<string, unknown> }> = [];
  page.on('request', (r: Request) => {
    if (!r.url().endsWith('/ubus')) return;
    const b = JSON.parse(r.postData() || '{}');
    if (b.params?.[1] === 'homenet') sent.push({ m: b.params[2], p: b.params[3] });
  });
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.locator('label.check-pill', { has: page.locator('input[value="weak"]') }).click();
  await page.click('#btnValidateApply');
  await expect(page.locator('#vaApplyNow')).toBeVisible();
  // the fixture routes every relay pool through one subscription: ack required
  await expect(page.locator('#vaApplyNow')).toBeDisabled();
  await page.check('#chkSpofAck');
  await expect(page.locator('#vaApplyNow')).toBeEnabled();
  await page.click('#vaApplyNow');
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  const set = sent.find((x) => x.m === 'intent_set')!;
  expect((set.p.intent as any).general.network_preset).toBe('weak');
  expect((set.p.intent as any).airports.map((a: any) => a.id)).toEqual(['s1', 's2']);
  expect(sent.find((x) => x.m === 'render_report')!.p.task_id).toMatch(/^t-/);
  expect(sent.find((x) => x.m === 'task_start_apply')!.p).toEqual({ generation_id: 'g4-20260101T000000Z-0000000a' });
});

/* Apply, review and route selection */
async function openAudit(page: Page) {
  await page.click('#btnToggleAudit');
  await expect(page.locator('#auditPill')).toBeVisible();
}
function homenetCalls(page: Page) {
  const sent: Array<{ m: string; p: any }> = [];
  page.on('request', (r: Request) => {
    if (!r.url().endsWith('/ubus')) return;
    const b = JSON.parse(r.postData() || '{}');
    if (b.params?.[1] === 'homenet') sent.push({ m: b.params[2], p: b.params[3] });
  });
  return sent;
}

test('A1 audit: fail only is red "N 项失败", never green', async ({ page }) => {
  await reset(page, { audit: 'fail' });
  await login(page);
  await expect(page.locator('#btnToggleAudit')).toContainText('1 项失败');
  await openAudit(page);
  await expect(page.locator('#auditPill')).toHaveText('1 项失败');
  await expect(page.locator('#auditPill')).toHaveClass(/red/);
  await expect(page.locator('#auditPill')).not.toHaveClass(/green/);
  await expect(page.locator('#viewHost')).not.toContainText('全部合规通过');
});

test('A1 audit: fail + warn keeps fail precedence and both counts', async ({ page }) => {
  await reset(page, { audit: 'failwarn' });
  await login(page);
  await expect(page.locator('#btnToggleAudit')).toContainText('1 项失败 · 1 项告警');
  await openAudit(page);
  await expect(page.locator('#auditPill')).toHaveText('1 项失败 · 1 项告警');
  await expect(page.locator('#auditPill')).toHaveClass(/red/);
  await expect(page.locator('.clean-table tbody tr')).toHaveCount(3);
});

test('A1 audit: a request error is "审计不可用", not green and not an empty list', async ({ page }) => {
  for (const [audit, code] of [['error', 'E_INTERNAL'], ['malformed', 'E_MALFORMED']]) {
    await reset(page, { audit });
    await login(page);
    await expect(page.locator('#btnToggleAudit')).toContainText('（不可用）');
    await openAudit(page);
    await expect(page.locator('#auditPill')).toHaveText(`审计不可用（${code}）`);
    await expect(page.locator('#auditPill')).not.toHaveClass(/green/);
    await expect(page.locator('#auditErr')).toBeVisible();
    await expect(page.locator('#viewHost .clean-table')).toHaveCount(0);
    await expect(page.locator('#driftRun')).toContainText('审计不可用');
    await logout(page);
  }
});

test('A1 audit: pass only is green "全部合规通过"', async ({ page }) => {
  await reset(page, { audit: 'pass' });
  await login(page);
  await expect(page.locator('#btnToggleAudit')).toHaveText('展开安全审计明细 通过');
  await expect(page.locator('#auditBadge')).toHaveClass(/green/); /* the result as a badge */
  await openAudit(page);
  await expect(page.locator('#auditPill')).toHaveText('全部合规通过');
  await expect(page.locator('#auditPill')).toHaveClass(/green/);
});

test('A2 drift: save + sync without apply, then reload shows "尚未生效", not "无漂移"', async ({ page }) => {
  await login(page);
  await expect(page.locator('#driftRun')).toHaveText('已生效（与运行中一致）');
  await page.goto('/#/routes');
  await openRoutesMore(page);
  await page.locator('label.check-pill', { has: page.locator('input[value="weak"]') }).click();
  await page.goto('/#/overview');
  await expect(page.locator('#driftDraft')).toHaveText(/^\d+ 项未保存改动$/);
  await page.click('#btnValidateApply');
  await expect(page.locator('#vaApplyNow')).toBeVisible();   // saved + synced
  await page.click('#vaCancel2');                             // not applied
  await expect(page.locator('#driftRun')).toHaveText('已保存/已同步，尚未生效（与运行中不一致）');
  await expect(page.locator('#driftDraft')).toHaveText('草稿与已保存一致');
  await page.reload();
  await page.fill('#inpPass', PASS);
  await page.click('#btnLogin');
  await expect(page.locator('#driftRun')).toHaveText('已保存/已同步，尚未生效（与运行中不一致）');
  await expect(page.locator('#viewHost')).not.toContainText('无漂移');
  await expect(page.locator('#driftRun .dot')).toHaveClass(/amber/);
});

test('A2 drift: never applied, in sync and pending transaction', async ({ page }) => {
  await reset(page, { applied: false });
  await login(page);
  await expect(page.locator('#driftRun')).toHaveText('已保存，尚未生效');
  await expect(page.locator('#brandPill')).toHaveClass(/amber/);
  await expect(page.locator('.generation div')).toHaveText('尚未生效');
  await expect(page.locator('.metric-card:nth-child(3)')).toContainText('待生效');
  await expect(page.locator('.metric-card:nth-child(3)')).not.toContainText('#');
  await expect(page.locator('#driftDraft')).toHaveText('草稿与已保存一致');
  await logout(page);
  await reset(page, { pendingTx: true });
  await login(page);
  await expect(page.locator('#driftRun')).toHaveText('运行状态待确认（有未完成事务）');
  await expect(page.locator('#driftRun .dot')).toHaveClass(/amber/);
  await expect(page.locator('#driftRun')).not.toContainText('已生效（');
  await expect(page.locator('#driftTx')).toHaveText('有未完成事务');
});

test('A2 drift: a config / live.* fail finding is a red running-config mismatch, never "一致"', async ({ page }) => {
  for (const [audit, code] of [['fail', 'config_drift'], ['livefail', 'i3_relay_dialer']]) {
    await reset(page, { audit });
    await login(page);
    const run = page.locator('#driftRun');
    await expect(run).toHaveText(`运行配置与已生效版本不一致（${code}）`);
    await expect(run).not.toContainText('已生效（');
    await expect(run).not.toContainText('与运行中一致');
    await expect(run.locator('.dot')).toHaveClass(/red/);
    await logout(page);
  }
});

test('A2 drift: the same fail finding with a pending transaction stays red', async ({ page }) => {
  await reset(page, { audit: 'fail', pendingTx: true });
  await login(page);
  await expect(page.locator('#driftRun .dot')).toHaveClass(/red/);
  await expect(page.locator('#driftRun')).toContainText('config_drift');
  await expect(page.locator('#brandPill')).toHaveClass(/red/);
  await expect(page.locator('#driftTx')).toBeVisible();
});

test('A2 drift: a non-live fail (compile) keeps the running line separate from the red audit pill', async ({ page }) => {
  await reset(page, { audit: 'compile' });
  await login(page);
  await expect(page.locator('#driftRun')).toHaveText('已生效（与运行中一致）');
  await expect(page.locator('#btnToggleAudit')).toContainText('1 项失败');
});

test('A3 via: an upstream change keeps both pinned relay regions; the region warning blocks until acknowledged', async ({ page }) => {
  await reset(page, { pins: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await routeMore(page,'.sel-via');
  await page.locator('.sel-via').first().selectOption('s2');
  await page.click('#btnValidateApply');
  const warn = page.locator('#viaRisk');
  await expect(warn).toBeVisible();
  await expect(page.locator('#modalBody')).toContainText('QA 节点 2');
  await expect(page.locator('#modalBody')).toContainText('QA 节点 3');
  await expect(page.locator('#modalBody')).toContainText('JP');
  await expect(page.locator('#modalBody')).toContainText('SG');
  expect(sent.filter((x) => x.m === 'intent_set')).toHaveLength(0);   // blocking
  await page.click('#vrBack');
  expect(sent.filter((x) => x.m === 'intent_set')).toHaveLength(0);
  await page.click('#btnValidateApply');
  await page.click('#vrGo');
  await expect(page.locator('#vaApplyNow')).toBeVisible();
  const set = sent.find((x) => x.m === 'intent_set')!;
  const nodes = Object.fromEntries((set.p.intent.self_nodes as any[]).map((n) => [n.id, n]));
  expect(nodes.n2).toMatchObject({ mode: 'relay', via: { airport: 's2', region: 'JP' } });
  expect(nodes.n3).toMatchObject({ mode: 'relay', via: { airport: 's2', region: 'SG' } });
  expect(nodes.n1).toMatchObject({ mode: 'direct', via: null });
});

test('A3 via: direct -> relay without a prior via writes the auto front (pinning stays optional)', async ({ page }) => {
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await routeMore(page,'.sel-mode');
  await page.locator('.sel-mode').first().selectOption('relay');
  await page.click('#btnValidateApply');
  await expect(page.locator('#viaRisk')).toHaveCount(0);
  await expect(page.locator('#vaApplyNow')).toBeVisible();
  const n1 = (sent.find((x) => x.m === 'intent_set')!.p.intent.self_nodes as any[]).find((n) => n.id === 'n1');
  expect(n1).toMatchObject({ mode: 'relay', via: { role: 'standard' } });
  expect(Object.keys(n1.via)).toEqual(['role']);
});

test('Naive self node preserves credentials and forbids Caddy UoT', async ({page}) => {
  const sent=homenetCalls(page);
  await login(page,{hash:'#/maintenance'});
  await openMore(page,'nodes');
  await page.click('#btnCaReplace');
  await page.selectOption('#nfProto','naive');
  await expect(page.locator('#nf_transport')).toHaveValue('https');
  await expect(page.locator('#nf_uot_version')).toHaveValue('off');
  await page.selectOption('#nf_uot_version','2');
  await page.selectOption('#nf_backend','caddy');
  await expect(page.locator('#nf_uot_version')).toBeDisabled();
  await expect(page.locator('#nf_uot_version')).toHaveValue('off');
  await page.selectOption('#nf_transport','quic');
  const fields={server:'dial.invalid',port:'443',sni:'name.invalid',username:'user-sentinel',password:' padded-sentinel ',ca_pem:'synthetic-CA-sentinel'};
  for(const [key,value] of Object.entries(fields)) await page.fill('#nf_'+key,value);
  await page.click('#nfSave');
  await expect(page.locator('#modalHost')).toBeEmpty();
  expect(sent.find(x=>x.m==='secret_set')?.p).toMatchObject({type:'node',fields:{...fields,protocol:'naive',transport:'quic',backend:'caddy',uot_version:'off'}});
  await expect(page.locator('body')).not.toContainText('sentinel');
  await openMore(page,'nodes');
  await page.click('#btnCaReplace');
  await page.selectOption('#nfProto','naive');
  for(const key of Object.keys(fields)) await expect(page.locator('#nf_'+key)).toHaveValue('');
});
test('Naive VPS backend controls at mobile width',async({page})=>{
  await login(page,{hash:'#/maintenance'});
  await page.setViewportSize({width:360,height:760});
  await openMore(page,'nodes');
  await page.locator('.btn-mn-add').first().click();
  await page.selectOption('#mnProto',{label:'Naive'});
  await expect(page.locator('#mnF_site')).toBeHidden();
  await expect(page.locator('#mnF_uot_version')).toBeDisabled();
  await page.selectOption('#mnF_backend','custom');
  await expect(page.locator('#mnF_artifact')).toBeVisible();
  await expect(page.locator('#mnF_uot_version')).toBeEnabled();
  await page.selectOption('#mnF_uot_version','2');
  await page.selectOption('#mnF_backend','sing-box');
  await expect(page.locator('#mnF_uot_version')).toHaveValue('off');
  await expect(page.locator('#mnF_uot_version')).toBeDisabled();
  await page.selectOption('#mnF_backend','caddy');
  await expect(page.locator('#mnF_artifact')).toBeHidden();
  await expect(page.locator('#mnF_uot_version')).toBeDisabled();
  await expect(page.locator('#mnF_site')).toBeVisible();
});

test('CA fingerprint: write-only ca_sha256 on anytls / vless-ws-tls, hidden for hysteria2 / reality', async ({ page }) => {
  const sent = homenetCalls(page);
  await login(page, { hash: '#/maintenance' });
  await openMore(page, 'nodes');
  await page.click('#btnCaReplace');
  for (const [proto, shown] of [['anytls', true], ['vless-ws-tls', true], ['hysteria2', false], ['vless-reality', false]] as const) {
    await page.selectOption('#nfProto', proto);
    await expect(page.locator('#caInp')).toHaveCount(shown ? 1 : 0);
    if (shown) await expect(page.locator('#caInp')).toHaveAttribute('type', 'password');
    else await expect(page.locator('#caNa')).toBeVisible();
  }
  await page.selectOption('#nfProto', 'anytls');
  const pin = 'ab'.repeat(32);
  await page.fill('#nf_server', 'edge.example.invalid');
  await page.fill('#nf_port', '443');
  await page.fill('#nf_password', 'qa-synthetic-pw');
  await page.fill('#caInp', pin.slice(0, 10));
  await expect(page.locator('#caErr')).toBeVisible();
  await page.fill('#caInp', pin.match(/../g)!.join(':').toUpperCase());
  await expect(page.locator('#caErr')).toBeHidden();
  await page.click('#nfSave');
  await expect(page.locator('#modalHost')).toBeEmpty();
  const set = sent.find((x) => x.m === 'secret_set')!;
  expect(set.p).toMatchObject({ type: 'node', fields: { protocol: 'anytls', ca_sha256: pin } });
  expect(await page.locator('body').innerText()).not.toContain(pin.slice(0, 16));
  // reopening never shows a stored value
  await openMore(page, 'nodes');
  await page.click('#btnCaReplace');
  await expect(page.locator('#caInp')).toHaveValue('');
});

test('CA fingerprint: the hysteria2 form never sends ca_sha256', async ({ page }) => {
  const sent = homenetCalls(page);
  await login(page, { hash: '#/maintenance' });
  await openMore(page, 'nodes');
  await page.click('#btnCaReplace');
  await page.selectOption('#nfProto', 'hysteria2');
  await page.fill('#nf_server', 'edge.example.invalid');
  await page.fill('#nf_port', '443');
  await page.fill('#nf_password', 'qa-synthetic-pw');
  await page.fill('#nf_fingerprint', 'cd'.repeat(32));
  await page.click('#nfSave');
  await expect(page.locator('#modalHost')).toBeEmpty();
  expect(sent.find((x) => x.m === 'secret_set')!.p.fields).not.toHaveProperty('ca_sha256');
});

test('inbound entry menus hide less common actions and close without changing the draft', async ({ page }) => {
  await page.setViewportSize({width:320,height:800});
  await login(page,{hash:'#/inbound'});
  const card=page.locator('.listener-card').first();
  const more=card.locator('.rowMore > summary');
  await expect(card.locator('.btn-exp')).toBeVisible();
  await expect(card.locator('.btn-edit-ln')).toBeVisible();
  await expect(card.locator('.btn-rot')).toBeHidden();
  await expect(card.locator('.btn-del-ln')).toBeHidden();
  await more.focus();
  await page.keyboard.press('Enter');
  await expect(card.locator('.btn-rot')).toBeVisible();
  await noHorizontalOverflow(page);
  await page.keyboard.press('Escape');
  await expect(more).toBeFocused();
  await expect(card.locator('.btn-rot')).toBeHidden();
  await more.click();
  await card.locator('h3').click();
  await expect(card.locator('.btn-del-ln')).toBeHidden();
  await expect(page.locator('#dirtyBarHost')).toBeEmpty();
});

test('maintenance keeps a pending restore visible across sections',async({page})=>{
  await reset(page,{pendingTx:true});
  await login(page,{hash:'#/maintenance'});
  const calls=homenetCalls(page);
  for(const pane of ['maintNodes','maintSystem','maintRules']){
    await page.click('[data-section='+pane+']');
    await expect(page.locator('#resumeRollback')).toBeVisible();
    await expect(page.locator('.btn-rb')).toHaveCount(0);
  }
  expect(calls.filter(x=>x.m.startsWith('task_start_'))).toEqual([]);
});

test('inbound rotate: disabled with a hint when the listener has no cred_ref', async ({ page }) => {
  await login(page, { hash: '#/inbound' });
  const rot = page.locator('.btn-rot');
  await expect(rot).toHaveCount(2);
  await expect(rot.nth(0)).toBeEnabled();
  await expect(rot.nth(1)).toBeDisabled();
  await expect(page.locator('#rotHint1')).toHaveText('该入站未保存凭据引用，无法轮换');
  await expect(rot.nth(1)).toHaveAttribute('aria-describedby', 'rotHint1');
  await expect(page.locator('#rotHint0')).toHaveCount(0);
});

test('ACME status label says it is this session only', async ({ page }) => {
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await expect(page.locator('#acmeScope')).toHaveText('仅展示本次打开页面后的续期记录，刷新后清空');
  await page.locator('.btn-renew').first().click();
  await page.fill('#rnPat', ['nzp', 'qa'.repeat(13)].join('_'));
  await page.click('#rnGo');
  await expect(page.locator('#cardAcme .item-meta').first()).toContainText('本次会话内最近一次续期结果');
});
test('rework states stay readable in both themes at 390px (audit fail / error, drift, CA form)', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 900 });
  for (const theme of ['light', 'dark']) {
    for (const over of [{ audit: 'failwarn', pendingTx: true }, { audit: 'error', applied: false }]) {
      await reset(page, over);
      await login(page, { theme });
      await openAudit(page);
      await noHorizontalOverflow(page);
      expect(await contrastFailures(page), `${theme} ${over.audit}`).toEqual([]);
      await logout(page);
    }
    await reset(page, { pins: true });
    await login(page, { theme, hash: '#/routes' });
    await routeMore(page,'.sel-via');
    await page.locator('.sel-via').first().selectOption('s2');
    await page.click('#btnValidateApply');
    await expect(page.locator('#viaRisk')).toBeVisible();
    expect(await contrastFailures(page), `${theme} via risk`).toEqual([]);
    await page.click('#vrBack');
    await page.goto('/#/maintenance');
    await openMore(page, 'nodes');
    await page.click('#btnCaReplace');
    expect(await contrastFailures(page), `${theme} CA form`).toEqual([]);
    await noHorizontalOverflow(page);
    await page.click('#caCancel');
    await logout(page);
  }
});

/* Configuration controls */
test('classic (Bootstrap-like) theme @ 1440 / 800 / 390: every page readable, no overflow', async ({ page }) => {
  for (const width of [1440, 800, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await reset(page);
    await login(page, { theme: 'classic' });
    await expect(page.locator('body')).toHaveAttribute('data-theme', 'bootstrap');
    for (const route of ['overview', 'biz', 'routes', 'maintenance', 'inbound']) {
      await page.goto('/#/' + route);
      await expect(page.locator(`.nav-tab[data-tab="${route}"]`)).toHaveClass(/active/);
      await noHorizontalOverflow(page);
      expect(await contrastFailures(page), `classic ${width} ${route}`).toEqual([]);
    }
    await logout(page);
  }
});

async function focusRing(page: Page) {
  return page.evaluate(() => {
    const e = document.activeElement as HTMLElement | null;
    if (!e || e === document.body) return { id: '', tag: '', ring: false };
    const cs = getComputedStyle(e);
    const ring = cs.outlineStyle !== 'none' && parseFloat(cs.outlineWidth) >= 2;
    return { id: e.id || e.getAttribute('data-tab') || '', tag: e.tagName, ring };
  });
}

test('keyboard: login and topbar focus order, every focused control shows a 2px ring', async ({ page }) => {
  for (const theme of ['light', 'dark', 'classic']) {
    await reset(page);
    await page.goto('/#/overview');
    await expect(page.locator('#inpPass')).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    expect(await focusRing(page)).toEqual({ id: 'inpUser', tag: 'INPUT', ring: true });
    await page.keyboard.press('Tab');
    await page.keyboard.type(PASS);
    await page.keyboard.press('Tab');
    expect(await focusRing(page)).toEqual({ id: 'btnLogin', tag: 'BUTTON', ring: true });
    await page.keyboard.press('Enter');
    await expect(page.locator('#authHost')).toBeEmpty();
    await preference(page, '#selTheme', theme);
    // keyboard entry point: the first nav tab, then Tab through the topbar and the overview controls
    // The preference dialog was closed with the mouse. Enter the first tab
    // with the keyboard so :focus-visible is tested in keyboard modality.
    await page.locator('.nav-tab[data-tab="biz"]').focus();
    await page.keyboard.press('Shift+Tab');
    const order: string[] = [];
    for (let i = 0; i < 11; i++) {
      if (i) await page.keyboard.press('Tab');
      const f = await focusRing(page);
      expect(f.ring, `${theme}: visible focus on ${f.tag}#${f.id}`).toBe(true);
      order.push(f.id || f.tag);
    }
    expect(order).toEqual(['overview', 'biz', 'routes', 'maintenance', 'inbound', 'fastLookup', 'fastHealth', 'prefs', 'A', 'exitRead', 'routeLookup']);
    // Enter on a focused nav tab switches the route
    await page.locator('.nav-tab[data-tab="maintenance"]').focus();
    await page.keyboard.press('Enter');
    await expect(page.locator('.nav-tab[data-tab="maintenance"]')).toHaveClass(/active/);
    await logout(page);
  }
});

// One staging slot. Capture the successful sync and vary only its later report
// or the point at which the backend discovers staleness.
for (const edge of ['blocked','other-failure','return','entry','locked','window','wrong-generation','missing-permission']) {
  test('ordinary staged confirmation: '+edge, async ({page}) => {
    const calls=homenetCalls(page);
    await reset(page);
    await login(page);
    await page.click('.nav-tab[data-tab="routes"]');
    await openRoutesMore(page);
    await page.locator('label.check-pill',{has:page.locator('input[value="weak"]')}).click();
    const fake='t-20261226T073524Z-0464d8a7';
    let reports=0, task='', gen='', audits=0;
    await page.route('**/ubus',async route=>{
      const req=route.request().postDataJSON(), [,obj,m,p]=req.params;
      if(obj!=='homenet')return route.continue();
      const reply=(body:object)=>route.fulfill({json:{jsonrpc:'2.0',id:req.id,result:[0,{method:m,...body}]}});
      const error=(code:string)=>reply({ok:false,code,envelope:{v:1,code,ok:false}});
      if(m==='audit_v4')audits++;
      if(m==='render_report'){
        reports++;
        if(edge==='return' && reports>1){
          expect(p.task_id).toBe(task);
          return error('E_NOT_FOUND');
        }
        const resp=await route.fetch(), data=await resp.json(), r=data.result[1];
        task=p.task_id;gen=r.generation_id;
        if(edge==='blocked')Object.assign(r,{can_apply:false,findings:[{code:'stale_generation',path:'generation',severity:'fail'}]});
        if(edge==='other-failure')Object.assign(r,{can_apply:false,findings:[{code:'graph_limit',path:'graph',severity:'fail'}]});
        if(edge==='wrong-generation')r.generation_id='g4-20000101T000000Z-00000000';
        if(edge==='missing-permission')delete r.can_apply;
        return route.fulfill({response:resp,json:data});
      }
      if(m==='task_start_apply'){
        expect(p.generation_id).toBe(gen);
        if(edge==='entry')return error('E_STALE');
        return reply({ok:true,envelope:{v:1,ok:true,code:'ok'},task_id:fake,state:'queued',action:'apply',accepted_at:'2026-12-26T07:35:24Z'});
      }
      if(m==='task_status' && p.task_id===fake)
        return reply({ok:true,envelope:{v:1,ok:true,code:'ok'},task_id:fake,state:'failed',action:'apply',
          result_code:edge==='window'?'ERROR':'E_STALE',exit_code:1,log_tail:[],
          reason:edge==='window'?'maintenance_window_required':'stale_generation'});
      return route.continue();
    });
    const submitted=['entry','locked','window'].includes(edge);
    await page.click('#btnValidateApply');
    const body=page.locator('#modalBody'), button=page.locator('#vaApplyNow');
    if(submitted || edge==='return'){
      await expect(button).toBeVisible();
      await page.check('#chkSpofAck');
      if(submitted){
        await button.click();
        await expect(page.locator('#toastHost')).toContainText(edge==='window'?'请勾选维护窗口':'预检结果已过期');
        await expect.poll(()=>audits).toBeGreaterThan(0);
        await expect(page.locator('#modalHost')).toBeEmpty();
      }else{
        await page.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')));
        await expect(body).toContainText('预检结果已过期');
      }
    }else{
      await expect(body.locator('.notice.red').first()).toBeVisible();
      if(edge==='other-failure')await expect(button).toBeDisabled();
    }
    await expect(body.locator('.notice.green')).toHaveCount(0);
    await expect(page.locator('#vaApplyNow:enabled')).toHaveCount(0);
    expect(reports).toBe(edge==='return'?2:1);
    expect(calls.filter(x=>x.m==='task_start_apply')).toHaveLength(submitted?1:0);
    expect(calls.filter(x=>x.m==='task_start_sync')).toHaveLength(1);
    expect(calls.filter(x=>x.m==='intent_set').map(x=>x.p.business_review.mode)).toEqual(['preview','confirm']);
    expect(calls.some(x=>x.m==='task_start_rollback')).toBe(false);
  });
}

test('end to end: login -> overview -> routes edit -> check and apply -> task banner -> overview', async ({ page }) => {
  const sent = homenetCalls(page);
  // render_report replies as the browser received them (generation the apply must bind to)
  const reports: Array<Record<string, unknown>> = [];
  page.on('response', async (r) => {
    if (!r.url().endsWith('/ubus')) return;
    const req = JSON.parse(r.request().postData() || '{}');
    if (req.params?.[1] !== 'homenet' || req.params?.[2] !== 'render_report') return;
    const j = await r.json().catch(() => null);
    if (j && Array.isArray(j.result) && j.result[0] === 0) reports.push(j.result[1]);
  });
  await login(page);
  await expect(page.locator('.nav-tab[data-tab="overview"]')).toHaveClass(/active/);
  await expect(page.locator('#brandPill')).toHaveText('运行中');
  await page.click('.nav-tab[data-tab="routes"]');
  await expect(page).toHaveURL(/#\/routes$/);
  await openRoutesMore(page);
  await page.locator('label.check-pill', { has: page.locator('input[value="weak"]') }).click();
  await expect(page.locator('#brandPill')).toHaveText('有待应用');
  await page.click('#btnValidateApply');
  await expect(page.locator('#vaApplyNow')).toBeVisible();
  expect(await contrastFailures(page), 'apply modal').toEqual([]);
  await page.check('#chkSpofAck');
  await page.click('#vaApplyNow');
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  await page.click('.nav-tab[data-tab="overview"]');
  await expect(page.locator('#viewHost .stack')).toBeVisible();
  await expect(page.locator('#brandPill')).not.toHaveText('有待应用');
  const order = sent.map((x) => x.m).filter((m) => ['intent_set', 'render_report', 'task_start_apply'].includes(m));
  expect(order).toEqual(['intent_set', 'intent_set', 'render_report', 'task_start_apply']);
  const writes=sent.filter(x=>x.m==='intent_set');
  expect(writes.map(x=>x.p.business_review.mode)).toEqual(['preview','confirm']);
  expect(writes[1].p.intent).toEqual(writes[0].p.intent);
  expect(sent.filter((x) => x.m === 'task_start_apply')).toHaveLength(1);
  // payloads: intent_set carries the weak preset on the wire intent and the
  // revision it was based on; task_start_apply binds exactly the generation
  // that render_report reported (never a client-made id)
  const set = writes[1];
  expect(set.p.intent.general.network_preset).toBe('weak');
  expect(typeof set.p.base_revision).toBe('number');
  expect(reports).toHaveLength(1);
  const gen = reports[0].generation_id as string;
  expect(gen).toMatch(/^g4-\d{8}T\d{6}Z-[0-9a-f]{8}$/);
  expect(sent.find((x) => x.m === 'task_start_apply')!.p).toEqual({ generation_id: gen });
});

test('-32002 again on the retried call: one re-login, exactly one retry, no loop', async ({ page }) => {
  await login(page);
  const sent = homenetCalls(page);
  // the stub kills every session now, and the new session too at its next probe
  await page.request.post('/__ctl/expire?again=task_start_probe');
  await page.click('#btnProbeNow');
  await expect(page.locator('#authHost .modal-title')).toHaveText('会话已过期，请重新登录');
  await page.fill('#inpPass', PASS);
  await page.click('#btnLogin');
  await expect(page.locator('#toastHost')).not.toBeEmpty();
  await page.waitForTimeout(1000);
  // original call + exactly one retry; the second -32002 is surfaced, not re-tried
  expect(sent.filter((x) => x.m === 'task_start_probe')).toHaveLength(2);
  expect((await state(page)).counts.login).toBe(2);
  await expect(page.locator('.task-banner')).toHaveCount(0);
});

for (const [lang,theme,height] of [['en','dark',568],['zh','light',632]] as const) {
  test('inbound export: narrow QR and clear action stay accessible '+lang,async ({page})=>{
    await page.setViewportSize({width:320,height});
    await login(page,{theme,hash:'#/inbound'});
    await preference(page,'#selLang',lang);
    await page.locator('.btn-exp').first().click();
    const button=page.locator('#btnCloseExp'), svg=page.locator('.qr-white-frame svg');
    await expect(svg).toBeVisible();
    await expect(button).toBeInViewport({ratio:1});
    await svg.evaluate(el=>el.scrollIntoView({block:'center'}));
    await expect(svg).toBeInViewport({ratio:1});
    await expect(button).toBeInViewport({ratio:1});
    await noHorizontalOverflow(page);
    await button.click();
    await expect(svg).toHaveCount(0);
    await expect(page.locator('body')).not.toContainText('qa-fixture-not-a-real-key');
  });
}

test('inbound export: offline QR + YAML tab, readable, closing clears the bundle', async ({ page }) => {
  const external: string[] = [];
  page.on('request', (r: Request) => { if (!r.url().startsWith('http://127.0.0.1')) external.push(r.url()); });
  for (const [theme, width] of [['light', 1440], ['dark', 390]] as const) {
    await page.setViewportSize({ width, height: 900 });
    await reset(page);
    await login(page, { theme, hash: '#/inbound' });
    await page.locator('.btn-exp').first().click();
    await expect(page.locator('.qr-white-frame svg')).toBeVisible();
    await expect(page.locator('.uri-box')).toContainText('hnqa://export/qa-fixture-not-a-real-key@192.0.2.1:24443');
    const qr = await page.locator('.qr-white-frame svg').boundingBox();
    expect(qr && qr.width >= 160 && qr.x >= 0 && qr.x + qr.width <= width).toBeTruthy();
    expect(await contrastFailures(page), `${theme} ${width} qr`).toEqual([]);
    if (width === 390) await noHorizontalOverflow(page);
    await page.locator('.tab-strip [data-t="yaml"]').click();
    await expect(page.locator('pre.code-block')).toContainText('type: ss');
    expect(await contrastFailures(page), `${theme} ${width} yaml`).toEqual([]);
    await page.click('#btnCloseExp');
    await expect(page.locator('#modalHost')).toBeEmpty();
    await expect(page.locator('body')).not.toContainText('qa-fixture-not-a-real-key');
    await logout(page);
  }
  expect(external).toEqual([]);
});
/* General settings */
async function saveAndCapture(page: Page, reviewBusiness = false) {
  // The services page projects the current draft and, after saving, its new revision.
  const services=await page.locator('#bzServices').isVisible();
  const settle=()=>page.evaluate(()=>(window as any).HomeNetUI.pendingBusinessPreview());
  if (services) await settle();
  const sent = homenetCalls(page);
  await page.click('#btnValidateApply');
  if (reviewBusiness) await page.click('#brConfirm');
  await expect(page.locator('#vaApplyNow')).toBeVisible();
  if (services) await settle();
  const writes = sent.filter(x=>x.m==='intent_set');
  const modes=['preview','confirm'];
  if (services) modes.push('preview');
  expect(writes.map(x=>x.p.business_review.mode)).toEqual(modes);
  if (services) expect(writes[2].p.base_revision).toBe(writes[1].p.base_revision+1);
  expect(writes[0].p.intent).toEqual(writes[1].p.intent);
  return writes[1].p.intent;
}

test('B1 general: IPv6 off -> on is the only change written; untouched keys round-trip byte-for-byte', async ({ page }) => {
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await expect(page.locator('#cardGeneral')).toContainText('IPv6 关');
  await page.click('#btnGeneral');
  await expect(page.locator('#gen0')).not.toBeChecked();
  await page.locator('label.switch', { has: page.locator('#gen0') }).click();
  await page.click('#genSave');
  await expect(page.locator('#modalHost')).toBeEmpty();
  await expect(page.locator('#cardGeneral')).toContainText('IPv6 开');
  const doc = await saveAndCapture(page);
  expect(doc.general).toEqual({ default_landing_pool: 'p1', low_cost_pool: 'p2', ipv6: true, geodata_loader: 'memconservative', health_interval_s: 300 });
  // sections the console does not edit are preserved exactly
  expect(doc.sensitive).toEqual({ ai: { pools: ['p2'], fail_closed: false, fallback: 'PROXY' }, hq_ip: { pools: ['p2'], fail_closed: true, fallback: 'REJECT' } }); /* untouched: stub value as is */
  expect(doc.nezha).toEqual({ enabled: true, panel_ref: 'nz_panel', pat_ref: 'nz_pat', vps_whitelist: [7, 8] });
  expect(doc.inbound.listeners.map((l: any) => l.id)).toEqual(['l1', 'l2']);
});

test('B1 general: options come from intent_get enums; absent keys are not invented', async ({ page }) => {
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.click('#btnGeneral');
  expect(await page.locator('#gen1 option').evaluateAll((o) => o.map((x) => (x as HTMLOptionElement).value))).toEqual(['memconservative', 'standard']);
  expect(await page.locator('#gen2 option').evaluateAll((o) => o.map((x) => (x as HTMLOptionElement).value))).toEqual(['off', 'strict', 'always']);
  await expect(page.locator('#gen2')).toHaveValue('off');      // absent find_process_mode shows the default
  await page.selectOption('#gen4', 'minimal');
  await page.click('#genSave');
  const doc = await saveAndCapture(page);
  expect(doc.general.rule_profile).toBe('minimal');
  expect('find_process_mode' in doc.general).toBe(false);      // default value not written back
});

test('B1 general: an out-of-range interval is refused in the form and nothing is saved', async ({ page }) => {
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.click('#btnGeneral');
  await page.fill('#gen3', '30');
  await page.click('#genSave');
  await expect(page.locator('#gen3E')).toHaveText('范围 60–3600');
  await expect(page.locator('#modalHost .modal-card')).toBeVisible();
  await page.fill('#gen3', '600');
  await page.click('#genSave');
  const doc = await saveAndCapture(page);
  expect(doc.general.health_interval_s).toBe(600);
});

test('B1 general: cancel discards; layout fits at 1440x900 and 390x844 in both themes', async ({ browser }) => {
  for (const [w, h] of [[1440, 900], [390, 844]]) {
    for (const theme of ['light', 'dark']) {
      const page = await browser.newPage({ viewport: { width: w, height: h } }); // fresh in-memory session per case
      await reset(page);
      await login(page, { hash: '#/routes', theme });
      await openRoutesMore(page);
      await page.click('#btnGeneral');
      await expect(page.locator('#modalHost .modal-card')).toBeVisible();
      await noHorizontalOverflow(page);
      expect(await contrastFailures(page), `general ${theme} ${w}`).toEqual([]);
      const box = await page.locator('#modalHost .modal-card').boundingBox();
      expect(box!.x).toBeGreaterThanOrEqual(0);
      expect(box!.x + box!.width).toBeLessThanOrEqual(w + 1);
      await page.locator('label.switch', { has: page.locator('#gen0') }).click(); // edit, then cancel
      await page.locator('#modalFoot [data-close]').click();
      await expect(page.locator('#modalHost')).toBeEmpty();
      await expect(page.locator('#dirtyBarHost')).toBeEmpty(); // cancel wrote nothing into the draft
      await expect(page.locator('#cardGeneral')).toContainText('IPv6 关');
      await page.close();
    }
  }
});
/* Inbound LAN allowlist and listeners */
const QA_KEY_BODY = 'QUFLRVlDQU5BUllRQUtFWUNBTkFSWQ==';
const QA_CERT = '-----BEGIN CERTIFICATE-----\nUUFDRVJUQ0FOQVJZ\n-----END CERTIFICATE-----';
const QA_KEY = '-----BEGIN ' + 'PRIVATE KEY-----\n' + QA_KEY_BODY + '\n-----END ' + 'PRIVATE KEY-----';

/* the page HTML, every form control value and both storages must be free of the secret */
async function noSecretInPage(page: Page, needles: string[]) {
  const html = await page.content();
  const vals = await page.evaluate(() => Array.from(document.querySelectorAll('input, textarea, select'))
    .map((e) => (e as HTMLInputElement).value).join('\n') + JSON.stringify(localStorage) + JSON.stringify(sessionStorage));
  for (const n of needles) {
    expect(html.includes(n), 'secret in DOM: ' + n.slice(0, 12)).toBe(false);
    expect(vals.includes(n), 'secret in a control / storage: ' + n.slice(0, 12)).toBe(false);
  }
}

test('Tailscale publishes and withdraws only after a fresh confirmation',async({page})=>{
  await reset(page);
  await login(page,{hash:'#/inbound'});
  const calls=homenetCalls(page);
  await page.click('#btnTS');
  await expect(page.locator('#tsBody')).toContainText('1 / 1');
  await expect(page.locator('#tsBody')).toContainText('新增一条');
  await expect(page.locator('#tsBody')).toContainText('远程管理也需等待');
  await expect(page.locator('#tsApply')).toBeDisabled();
  await expect(page.locator('#tsSure')).toBeHidden();
  await page.click('#tsPublish > summary');
  await page.check('#tsSure');
  await page.click('#tsApply');
  await expect(page.locator('#tsBody')).toContainText('已发布，待批准');
  await expect(page.locator('#tsSure')).not.toBeChecked();
  await expect(page.locator('#tsSure')).toBeHidden();
  await page.click('#tsPublish > summary');
  await page.check('#tsSure');
  await page.click('#tsApply');
  await expect(page.locator('#tsBody')).toContainText('未发布');
  expect(calls.filter(c=>c.m==='access_manage'&&c.p.request.confirm).map(c=>c.p.request)).toEqual([
    {action:'enable_exit',revision:'ts0',confirm:true},{action:'disable_exit',revision:'ts1',confirm:true}
  ]);
  expect(calls.some(c=>c.m==='intent_set'||c.m==='task_start_apply')).toBe(false);
});

test('Tailscale readiness uses local evidence only and withdraw can be finished',async({page})=>{
  await reset(page,{tsPending:'withdraw',tsProtected:'dns'});
  await login(page,{hash:'#/inbound'});
  const calls=homenetCalls(page);
  await page.click('#btnTS');
  await expect(page.locator('#tsBody')).toContainText('已暂停出口转发');
  await page.click('#tsPrep summary');
  await expect(page.locator('#tsPrep')).toContainText('本机 DNS');
  await expect(page.locator('#tsPrep')).toContainText('需检查');
  await expect(page.locator('#tsApply')).toBeDisabled();
  await expect(page.locator('#tsSure')).toBeVisible();
  await page.check('#tsSure');
  await page.click('#tsApply');
  await expect(page.locator('#tsApply')).toHaveText('发布为出口');
  expect(calls.filter(x=>x.m==='access_manage').map(x=>x.p.request.action)).toEqual(['status','inspect','finish_exit']);
});
test('Tailscale external publication identifies separate zones without changing them',async({page})=>{
  await page.setViewportSize({width:375,height:730});
  await reset(page,{tsOn:true,tsApproved:true,tsExternal:true,tsSplit:true,tsReason:'firewall'});
  await login(page,{hash:'#/inbound'});
  const calls=homenetCalls(page);
  await page.click('#btnTS');
  await expect(page.locator('#tsBody')).toContainText('系统已发布出口，HomeNet 未接管');
  await expect(page.locator('#tsApply')).toHaveText('撤销系统发布');
  await expect(page.locator('#tsBody')).toContainText('IPv4 / IPv6 分开转发');
  await expect(page.locator('#tsBody')).not.toContainText('在手机的 Tailscale 出口节点中选择');
  await expect(page.locator('#tsApply')).toBeDisabled();
  expect(calls.filter(c=>c.m==='access_manage').map(c=>c.p.request.action)).toEqual(['status']);
});
test('Tailscale old interfaces keep diagnosis without sending unsupported actions',async({page})=>{
  await reset(page,{tsLegacy:true,tsOn:true,tsApproved:true});
  await login(page,{hash:'#/inbound'});
  const calls=homenetCalls(page);
  await page.click('#btnTS');
  await page.click('#tsQuality summary');
  await expect(page.locator('#tsExit')).toBeHidden();
  await expect(page.locator('#tsQuality')).toContainText('同步升级管理接口');
  await expect(page.locator('#tsTest')).toBeEnabled();
  expect(calls.filter(c=>c.m==='access_manage').map(c=>c.p.request.action)).toEqual(['status']);
});
test('Tailscale approval during boot is not a working exit',async({page})=>{
  await reset(page,{tsOn:true,tsApproved:true,tsProtected:'waiting'});
  await login(page,{hash:'#/inbound'});
  await page.click('#btnTS');
  await expect(page.locator('#tsBody')).toContainText('等待启动或操作完成');
  await expect(page.locator('#tsBody .pill.green')).toHaveCount(0);
  await expect(page.locator('#tsBody')).not.toContainText('在手机的 Tailscale 出口节点中选择');
});
test('Tailscale short captures show earlier evidence and fold overflow without more requests',async({page})=>{
  await page.setViewportSize({width:375,height:730});
  await reset(page,{tsOn:true,tsApproved:true,tsBurst:true});
  await login(page,{hash:'#/inbound'});
  const calls=homenetCalls(page);
  await page.click('#btnTS');
  await page.click('#tsQuality summary');
  await page.click('#tsExit');
  const r=page.locator('#tsQuality [role=status]');
  await expect(r).toContainText('末次未见');
  await expect(r).toContainText('仅保留最近 24 项');
  await expect(r.locator('summary')).toContainText('其余记录 · 18');
  await expect(r.locator('details')).toHaveJSProperty('open',false);
  await r.locator('summary').click();
  await expect(r).toContainText('Tail <b>24</b>');
  await expect(r.locator('b')).toHaveCount(0);
  expect(await page.locator('#tsBody').evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBeTruthy();
  expect(calls.filter(c=>c.m==='access_manage' && c.p.request.confirm).map(c=>c.p.request.action)).toEqual(['exits']);
});
test('Tailscale exits show only requested connection evidence and keep old paths separate',async({page})=>{
  await page.setViewportSize({width:375,height:730});
  await reset(page,{tsOn:true,tsApproved:true});
  await login(page,{hash:'#/inbound'});
  const calls=homenetCalls(page);
  await page.click('#btnTS');
  await page.click('#tsQuality summary');
  const result=page.locator('#tsQuality [role=status]');
  expect(calls.some(c=>c.p?.request?.action==='exits')).toBe(false);
  await page.click('#tsExit');
  await expect(result).toContainText('Tokyo <b>01</b>');
  await expect(result.locator('b')).toHaveCount(0);
  await expect(result).toContainText('旧解析');
  await page.click('#tsExit');
  await expect(result).toContainText('新连接 · Smart · JP 02');
  await expect(result).toContainText('已有连接 · Smart · Tokyo');
  await expect(page.locator('#tsApply')).toBeDisabled();
  expect(await page.locator('#tsBody').evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBeTruthy();
  expect(calls.filter(c=>c.m==='access_manage'&&c.p.request.confirm).map(c=>c.p.request.action)).toEqual(['exits','exits']);
});
test('Tailscale quality is explicit and never changes the exit',async({page})=>{
  await page.setViewportSize({width:375,height:730});
  await reset(page,{tsOn:true,tsApproved:true});
  await login(page,{hash:'#/inbound'});
  const calls=homenetCalls(page);
  await page.click('#btnTS');
  await page.click('#tsQuality summary');
  expect(calls.some(c=>c.p?.request?.action==='diagnose')).toBe(false);
  await page.click('#tsTest');
  await expect(page.locator('#tsQuality')).toContainText('750 ms / 超时');
  await expect(page.locator('#tsQuality')).toContainText('中继连接经代理');
  await expect(page.locator('#tsQuality')).toContainText('6 / 0');
  await expect(page.locator('#tsQuality')).toContainText('该设备网页握手重传 · 2');
  await expect(page.locator('#tsQuality')).toContainText('全机隧道收 / 发 · 11 / 29');
  await expect(page.locator('#tsApply')).toBeDisabled();
  await expect(page.locator('#tsTest')).toBeEnabled();
  expect(await page.locator('#tsBody').evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBeTruthy();
  expect(calls.filter(c=>c.m==='access_manage'&&c.p.request.confirm).map(c=>c.p.request.action)).toEqual(['diagnose']);
});

test('Tailscale installs only the matching management component after explicit confirmation',async({page})=>{
  await page.setViewportSize({width:375,height:740});
  await reset(page,{tsMissing:true,tsInstall:true});
  await login(page,{hash:'#/inbound'});
  const calls=homenetCalls(page);
  await page.click('#btnTS');
  const b=page.locator('#tsInstall');
  await expect(b).toBeEnabled();
  await expect(page.locator('#tsBody')).toContainText('不会发布出口');
  await expect(page.locator('#tsBody')).toContainText('homenet-access '+require('../paths.js').packageVersion());
  expect(await page.locator('#tsBody').evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBeTruthy();
  expect(calls.filter(c=>c.m==='access_manage').map(c=>c.p.request.action)).toEqual(['status']);
  await b.evaluate(el=>{(el as HTMLButtonElement).click();(el as HTMLButtonElement).click()});
  await expect(page.locator('#tsBody')).toContainText('未发布');
  await expect(page.locator('#tsApply')).toBeDisabled();
  expect(calls.filter(c=>c.m==='access_manage').map(c=>c.p.request)).toEqual([
    {action:'status'},{action:'install',confirm:true,revision:'package-pin'},{action:'status'}]);
});

for(const interrupted of [false,true]){
  test('Tailscale installation resumes on reopening without duplicate requests '+(interrupted?'after interruption':'through proxy'), async({page})=>{
    await page.clock.install();
    await reset(page,{tsMissing:true,tsInstall:true,tsAsync:true,tsInterrupted:interrupted});
    await login(page,{hash:'#/inbound'});
    const calls=homenetCalls(page);
    await page.click('#btnTS');
    await page.click('#tsInstall');
    await expect(page.locator('#tsBody')).toContainText('关闭窗口后仍会继续');
    await expect(page.locator('#tsRefresh')).toBeDisabled();
    await page.keyboard.press('Escape');
    await expect(page.locator('#tsBody')).not.toBeVisible();
    await page.clock.runFor(5000);
    expect(calls.filter(c=>c.m==='access_manage')).toHaveLength(2);
    await page.click('#btnTS');
    await expect(page.locator('#tsBody')).toContainText('本机代理');
    await page.clock.runFor(2100);
    await expect(page.locator('#tsBody')).toContainText(interrupted?'上次安装中断':'未发布');
    if(interrupted)await expect(page.locator('#tsInstall')).toBeEnabled();
    await expect(page.locator('#tsRefresh')).toBeEnabled();
    await page.clock.runFor(5000);
    expect(calls.filter(c=>c.m==='access_manage').map(c=>c.p.request.action)).toEqual(['status','install','status','status']);
  });
}

for(const [state,label] of [['version','管理接口版本不匹配'],['stopped','请在路由器上启动 Tailscale'],['login','请在路由器后台登录']]){
  test('Tailscale status gives a safe next step '+state,async({page})=>{
    await reset(page,state==='version'?{tsMismatch:true}:{tsService:state});
    await login(page,{hash:'#/inbound'});
    const calls=homenetCalls(page);
    await page.click('#btnTS');
    await expect(page.locator('#tsBody')).toContainText(label);
    await expect(page.locator('#tsInstall')).toHaveCount(0);
    expect(calls.filter(c=>c.m==='access_manage').map(c=>c.p.request.action)).toEqual(['status']);
  });
}

test('Tailscale management responds after install even when the daemon is unavailable',async({page})=>{
  await page.clock.install();
  await reset(page,{tsMissing:true,tsInstall:true,tsAsync:true,tsUnknown:true});
  await login(page,{hash:'#/inbound'});
  const calls=homenetCalls(page);
  await page.click('#btnTS');
  await page.click('#tsInstall');
  await expect(page.locator('#tsBody')).toContainText('关闭窗口后仍会继续');
  await page.clock.runFor(2100);
  await expect(page.locator('#tsBody')).toContainText('本机代理');
  await page.clock.runFor(2100);
  await expect(page.locator('#tsBody')).toContainText('管理接口已响应。无法确认 Tailscale 状态');
  await expect(page.locator('#tsInstall,#tsApply')).toHaveCount(0);
  await expect(page.locator('#tsRefresh')).toBeEnabled();
  await page.clock.runFor(5000);
  expect(calls.filter(c=>c.m==='access_manage').map(c=>c.p.request.action)).toEqual(['status','install','status','status']);
});

test('Tailscale blocked install and integrity failure stay local and allow refresh',async({page})=>{
  await reset(page,{tsMissing:true,tsInstall:true,tsBadFile:true});
  await login(page,{hash:'#/inbound'});
  await page.click('#btnTS');
  await page.click('#tsInstall');
  await expect(page.locator('#tsBody')).toContainText('校验失败');
  await expect(page.locator('#tsRefresh')).toBeEnabled();
  await expect(page.locator('#tsApply')).toHaveCount(0);
  await page.click('#tsRefresh');
  await expect(page.locator('#tsInstall')).toBeEnabled();
});

test('Tailscale shows automatic recovery without re-testing on read',async({page})=>{
  await reset(page,{tsOn:true,tsApproved:true,tsRecovery:'reconnected'});
  await login(page,{hash:'#/inbound'});
  const calls=homenetCalls(page);
  await page.click('#btnTS');
  await expect(page.locator('#tsQuality')).toContainText('上次自动检查 · 重建中继后隧道复测通过');
  await page.click('#tsRefresh');
  await expect(page.locator('#tsQuality')).toContainText('重建中继后隧道复测通过');
  expect(calls.filter(c=>c.m==='access_manage').every(c=>c.p.request.action==='status')).toBeTruthy();
});

test('Tailscale keeps the last incident and mobile path evidence separate',async({page})=>{
  await page.setViewportSize({width:375,height:730});
  await reset(page,{tsOn:true,tsApproved:true,tsRecovery:'answered',
    tsIncident:{at:1797555200,elapsed_ms:22157,action:'rebuild',result:'reconnected',before:'relay',after:'relay'},
    tsRoam:{at:1797555800,elapsed_ms:5911,action:'discover',result:'direct',before:'relay',after:'direct'}});
  await login(page,{hash:'#/inbound'});
  const calls=homenetCalls(page);
  await page.click('#btnTS');
  await page.click('#tsRecent summary');
  for (const s of ['连接持续重传','重建中继','22.2 s','手机网络变化','中继 → 直连','已确认双向直连','5.9 s']) {
    await expect(page.locator('#tsRecent')).toContainText(s);
  }
  expect(calls.filter(c=>c.m==='access_manage').every(c=>c.p.request.action==='status')).toBeTruthy();
  expect(await page.locator('#tsBody').evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBeTruthy();
});

test('Tailscale shows the initial failure separately from a successful retry',async({page})=>{
  await reset(page,{tsResumed:true});
  await login(page,{hash:'#/inbound'});
  await page.click('#btnTS');
  await page.click('#tsQuality summary');
  await page.click('#tsTest');
  for (const text of ['超时 / 超时','未确认 → 中继','780 ms · 中继','隧道复测 · 384 ms','全机中继数据只发未收']) {
    await expect(page.locator('#tsQuality')).toContainText(text);
  }
});

test('Tailscale stale device selection restores controls without changing exit',async({page})=>{
  await reset(page,{tsOn:true,tsApproved:true,tsQualityStale:true});
  await login(page,{hash:'#/inbound'});
  await page.click('#btnTS');
  await page.click('#tsQuality summary');
  await page.click('#tsTest');
  await expect(page.locator('#tsQuality')).toContainText('请刷新设备状态');
  for (const id of ['tsPeer','tsTest','tsRefresh','tsSure']) await expect(page.locator('#'+id)).toBeEnabled();
  await expect(page.locator('#tsApply')).toBeDisabled();
  await page.click('#tsRefresh');
  await expect(page.locator('#tsBody')).toContainText('已获批准');
});

test('Tailscale stale confirmation can refresh and retry on mobile',async({page})=>{
  await page.setViewportSize({width:375,height:730});
  await reset(page,{tsStale:true});
  await login(page,{hash:'#/inbound'});
  await page.click('#btnTS');
  await expect(page.locator('#tsSure')).toBeHidden();
  await page.click('#tsPublish > summary');
  await page.check('#tsSure');
  await page.click('#tsApply');
  await expect(page.locator('#tsBody')).toContainText('操作未确认');
  await page.click('#tsRefresh');
  await expect(page.locator('#tsApply')).toBeDisabled();
  expect(await page.locator('#tsBody').evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBeTruthy();
});

for(const [scenario,text] of [
  [{tsReason:'firewall'},'隧道单独分区'],[{tsMissing:true},'homenet-access'],
  [{tsOn:true,tsApproved:true},'已获批准']] as const){
  test('Tailscale status '+text,async({page})=>{
    await reset(page,scenario);
    await login(page,{hash:'#/inbound'});
    await page.click('#btnTS');
    await expect(page.locator('#tsBody')).toContainText(text);
    if(text!=='已获批准')await expect(page.locator('#tsApply')).toHaveCount(0);
  });
}

test('Batch import is explicit, single-source, and never submits a deployment token',async({page})=>{
  await login(page,{hash:'#/maintenance'});
  await page.click('[data-section=maintNodes]');
  const calls=homenetCalls(page);
  await page.click('.batchImport[data-v="7"][data-src="discovered"]');
  await expect(page.locator('#manyImport')).toBeDisabled();
  const items=page.locator('#modalBody input[type=checkbox]');
  await expect(items).toHaveCount(2);
  for(const item of await items.all())await item.check();
  await page.click('#manyImport');
  await expect.poll(()=>calls.filter(x=>x.m==='nezha_import').length).toBe(1);
  expect(calls.find(x=>x.m==='nezha_import')?.p).toEqual({vps_id:7,nodes:['ex_vr_9443','ex_vm_38080'],source:'discovered'});
});

test('Network recovery separates earlier streams from new traffic without a probe',async({page})=>{
  await reset(page,{streamSwitch:true});
  await login(page);
  const calls=homenetCalls(page);
  await page.click('#networkHealth');
  await expect(page.locator('#networkReview')).toContainText('旧连接仍在接收，新连接已有收发');
  await expect(page.locator('#networkReview')).toContainText('切换后 DNS 未确认');
  await expect(page.locator('#networkReview')).toContainText('已切换，恢复待确认');
  await expect(page.locator('#networkReview')).toContainText('UDP · IPv6 · 已有双向流量');
  await expect(page.locator('#networkReview')).toContainText('默认拒绝客户端 UDP/443');
  expect(calls.filter(x=>x.m==='network_review').map(x=>x.p.query)).toEqual(['recovery:']);
  expect(calls.some(x=>x.p?.dns_probe||x.m==='task_start_probe')).toBe(false);
});

test('Network review separates saved policy, draft and returning connections without saving', async ({page})=>{
  await reset(page, {pendingHealth:true});
  await login(page);
  const calls=homenetCalls(page);
  await page.click('#networkHealth');
  await expect(page.locator('#networkReview')).toContainText('有待应用');
  await expect(page.locator('#networkReview')).not.toContainText(/62 ms|连续失败 3/);
  await expect(page.locator('#networkReview')).toContainText('暂停复核');
  await page.click('#modalCloseBtn');
  await page.click('#routeLookup');
  await page.fill('#routeQuery','test.example.org');
  await page.click('#routeGo');
  await expect(page.locator('#routeResult')).toContainText('生效版本未确认');
  await expect(page.locator('#routeResult')).toContainText('内核规则预计出口');
  await expect(page.locator('#routeResult')).toContainText('已生成待应用');
  expect(calls.some(x=>x.p?.dns_probe)).toBe(false);
  await expect(page.getByRole('button',{name:'IPv6 DNS'})).toHaveCount(0);
  await expect(page.getByRole('button',{name:'实测 DNS'})).toHaveCount(0);
  await page.fill('#routeQuery','allowed.example.org');
  await page.click('#routeGo');
  await page.getByRole('button',{name:'IPv6 DNS'}).click();
  await expect(page.locator('#routeResult')).toContainText('已解析');
  expect(calls.filter(x=>x.p?.dns_probe).map(x=>x.p.query)).toEqual(['aaaa:allowed.example.org']);
  await page.getByRole('button',{name:'实测 DNS'}).click();
  await expect(page.locator('#routeResult')).toContainText('已解析');
  await expect(page.locator('#routeResult')).toContainText('已有连接继续收发');
  await expect(page.locator('#routeResult')).toContainText('旧解析路径仍有流量');
  await page.getByRole('button',{name:'重建此组 DNS 连接'}).click();
  expect(calls.some(x=>x.m==='dns_reconnect')).toBe(false);
  await page.getByRole('button',{name:'确认重建'}).click();
  await expect(page.locator('#routeResult')).toContainText('已关闭旧解析连接');
  expect(calls.find(x=>x.m==='dns_reconnect')?.p).toEqual({group:'AI',confirm:true});
  await page.selectOption('#routeBasis','draft');
  await page.click('#routeGo');
  await expect(page.locator('#routeResult')).toContainText('仅部分规则可判定');
  expect(calls.filter(x=>x.m==='network_review' && x.p.draft)).toHaveLength(1);
  expect(calls.some(x=>x.m==='intent_set')).toBe(false);
});

test('Preview lists unsaved changes and VPS naming uses local form data only',async({page})=>{
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  await openRoutesMore(page);
  await page.locator('label.check-pill',{has:page.locator('input[value="weak"]')}).click();
  await page.click('#previewChanges');
  await expect(page.locator('#modalBody')).toContainText('常规设置');
  await page.click('#modalCloseBtn');
  await page.click('[data-tab=maintenance]');
  await page.click('[data-section=maintNodes]');
  await page.click('.btn-mn-add[data-id="7"]');
  await page.click('#suggestNode');
  await expect(page.locator('#mnF_name')).toHaveValue(/^[a-z]{2}_[a-z0-9]+_1$/);
  expect(calls.some(x=>x.m==='intent_set'||x.m==='task_start_vps_nodes')).toBe(false);
});

test('Client export modes isolate service choices and fail closed by default', async ({page}) => {
  await reset(page);
  const sent = homenetCalls(page);
  await login(page, {hash:'#/inbound'});
  await page.locator('.btn-exp').first().click();
  await page.click('[data-t="yaml"]');
  const text = page.locator('#clientText');
  await expect(text).toContainText('GEOIP,CN,DIRECT');
  await expect(text).toContainText('MATCH,HomeNet-l1');
  await page.selectOption('#clientMode','all');
  await expect(text).not.toContainText('DIRECT');
  await page.selectOption('#clientMode','pick');
  await expect(page.locator('#btnCopyYaml')).toBeDisabled();
  const picker = page.locator('#clientServices');
  await expect(picker.locator('img')).toHaveCount(24);
  await picker.locator('[data-group="AI"]').check();
  await picker.locator('[data-service="cursor"]').uncheck();
  await expect(text).toContainText('GEOSITE,openai,HomeNet-l1');
  await expect(text).not.toContainText('GEOSITE,cursor');
  await expect(text).toContainText('MATCH,DIRECT');
  await expect(text).not.toContainText('fallback');
  await picker.locator('[data-service="telegram"]').check();
  await expect(text).toContainText('GEOIP,telegram,HomeNet-l1,no-resolve');
  await page.check('#clientLan');
  await page.selectOption('#clientFail','direct');
  await expect(text).toContainText('IP-CIDR,192.0.2.0/24,HomeNet-l1,no-resolve');
  await expect(text).toContainText('"type":"fallback"');
  await expect(text).toContainText('GEOSITE,openai,HomeNet"');
  await page.click('[data-t="qr"]');
  await page.click('[data-t="yaml"]');
  await expect(text).toContainText('GEOSITE,openai');
  await page.click('#btnCloseExp');
  await expect(page.locator('#dirtyBarHost')).toBeEmpty();
  expect(sent.some(x=>['service_rules','intent_set','secret_set'].includes(x.m))).toBe(false);
});
test('Client export search and download use the same local selection on phones', async ({page}) => {
  await reset(page);await page.setViewportSize({width:390,height:844});
  await login(page,{hash:'#/inbound'});
  await page.locator('.btn-exp').first().click();
  await page.click('[data-t="yaml"]');
  await page.selectOption('#clientMode','pick');
  await page.click('#clientServices details summary');
  await page.fill('#clientServices input[type="search"]','baidu');
  await page.locator('#clientServices details [data-service="baidu"]').check();
  await expect(page.locator('#clientText')).toContainText('GEOSITE,baidu,HomeNet-l1');
  await noHorizontalOverflow(page);
  const dl=page.waitForEvent('download');
  await page.click('#btnDlYaml');
  const file=await dl;
  expect(require('node:fs').readFileSync(await file.path(),'utf8')).toBe(await page.locator('#clientText').textContent());
  await page.click('#btnCloseExp');
  await expect(page.locator('#clientText')).toHaveCount(0);
});

test('Quick inbound IPv6 with DDNS preserves routing and skips occupied ports', async ({page}) => {
  await reset(page);
  const sent = homenetCalls(page);
  await login(page, { hash: '#/inbound' });
  await page.click('#btnQuick');
  await expect(page.locator('#qHost')).toHaveValue('2001:db8::5');
  await page.selectOption('#qHost', 'home.example.invalid');
  await page.selectOption('#qRoute', 'home_direct');
  await page.click('#qSave');
  await expect(page.locator('.listener-card')).toHaveCount(3);
  await noSecretInPage(page, ['QA-ONE-TIME-CANARY-0001']);
  expect(sent.find(x => x.m === 'secret_batch')!.p.items[0].fields.host).toBe('home.example.invalid');
  await saveAll(page, sent);
  const doc = intentOf(sent);
  expect(doc.inbound.listeners[2]).toMatchObject({ listen:'::', protocol:'ss2022', mode:'public', port:24444, route_mode:'home_direct' });
  expect(doc.tunnels).toEqual([]);
  expect(doc.inbound.lan_allow).toEqual(['192.0.2.0/24']);
});

test('Quick inbound VPN registers only one explicitly approved address', async ({page}) => {
  await reset(page, {entryNet:{available:true, vpn:['100.100.100.5'],ports:[25000]}});
  await login(page, {hash:'#/inbound'});
  await page.click('#btnQuick');
  await expect(page.locator('#qSave')).toBeDisabled();
  await page.check('#qConsent');
  await page.click('#qSave');
  await expect(page.locator('.listener-card')).toHaveCount(3);
  const doc = await saveAndCapture(page);
  expect(doc.inbound.listeners[2]).toMatchObject({mode:'local', listen:'100.100.100.5'});
  expect(doc.tunnels[0].cidrs).toEqual(['100.100.100.5/32']);
  expect(doc.tunnels[0].id).not.toBe(doc.inbound.listeners[2].id);
  expect(doc.inbound.lan_allow).toEqual(['192.0.2.0/24']);
});

test('Inbound validation sends the user to the affected entry, even before lazy load', async ({page}) => {
  await reset(page, {valFailPath:'inbound.listeners[0].id'});
  await login(page,{hash:'#/routes'});
  await openRules(page);
  await page.click('#btnAddRule');
  await page.fill('#ruleValue','err.example.invalid');
  await page.click('#ruleSave');
  await page.click('#btnValidateApply');
  await expect(page.locator('#pcErr')).toContainText('系统与回连');
  await page.getByText('定位修改',{exact:true}).click();
  await expect(page.locator('.btn-edit-ln').first()).toBeFocused();
});

test('Inbound validation locates LAN ranges on the current page', async ({page}) => {
  await reset(page, {valFailPath:'inbound.lan_allow[0]'});
  await login(page, {hash:'#/inbound'});
  await page.locator('label.switch').filter({has:page.locator('#chkInbound')}).click();
  await page.click('#btnValidateApply');
  await expect(page.locator('#pcErr')).toContainText('系统与回连');
  await page.getByText('定位修改',{exact:true}).click();
  await expect(page.locator('#btnLanAllow')).toBeFocused();
});

test('Manual inbound blocks cross-section ID reuse before writing credentials', async ({page}) => {
  await reset(page);
  const calls = homenetCalls(page);
  await login(page, {hash:'#/inbound'});
  await page.click('#btnAddLn');
  await page.fill('#ln0', 's1');
  await page.fill('#ln4', '25000');
  await page.click('#lnSave');
  await expect(page.locator('#ln0E')).toContainText('ID 已被占用');
  await expect(page.locator('#lnSave')).toBeEnabled();
  expect(calls.some(x => ['secret_set','secret_batch','intent_set'].includes(x.m))).toBe(false);
});

test('Quick inbound no address and no traffic never reports success', async ({page}) => {
  await reset(page,{entryNet:{available:true,ports:[25000]}});
  const calls = homenetCalls(page);
  await login(page,{hash:'#/inbound'});
  await page.click('#btnQuick');
  await expect(page.locator('#qManual')).toBeVisible();
  await expect(page.locator('#qSave')).toHaveCount(0);
  await page.click('#modalCloseBtn');
  await page.locator('.listener-card').filter({has:page.locator('.verify-entry')}).first().locator('.rowMore summary').click();
  await page.locator('.verify-entry').first().click();
  await page.click('#verifyNow');
  await expect(page.locator('#verifyResult')).toContainText('暂未观察');
  expect(calls.some(x=>['secret_batch','secret_set','intent_set','inbound_rotate'].includes(x.m))).toBe(false);
});

test('Quick inbound dual-stack and cancellation on mobile', async ({page}) => {
  await reset(page,{entryNet:{available:true,addresses:['192.0.2.8','2001:db8::8'],ports:[25000]}});
  await page.setViewportSize({width:390,height:844});
  await login(page,{hash:'#/inbound'});
  await page.click('#btnQuick');
  await page.selectOption('#qMode','1');
  await expect(page.locator('#qHost')).toHaveValue('192.0.2.8');
  await noHorizontalOverflow(page);
  await page.click('#modalCloseBtn');
  await expect(page.locator('#dirtyBarHost')).toBeEmpty();
});

test('B2 inbound: add a public trojan listener; exact payloads; certificate and one-time credential never kept', async ({ page }) => {
  const sent = homenetCalls(page);
  await login(page, { hash: '#/inbound' });
  await page.click('#btnAddLn');
  await page.fill('#ln0', 'tj');
  await page.selectOption('#ln1', 'public');
  await page.selectOption('#ln2', 'trojan');
  await page.fill('#ln3', '::');
  await page.fill('#ln4', '24445');
  await expect(page.locator('#lnCertBox')).toBeVisible();
  await expect(page.locator('#lnw6')).toBeHidden();               // reality-only fields hidden for trojan
  await page.fill('#lnCert', QA_CERT);
  await page.fill('#lnKey', QA_KEY);
  await page.fill('#lnEpHost', 'home.example.com');
  for (const port of ['0', '65536', '0443']) {
    await page.fill('#lnEpPort', port);
    await page.click('#lnSave');
    await expect(page.locator('#lnEpE')).toBeVisible();
    await expect(page.locator('#lnSave')).toBeEnabled();
    expect(sent.filter(x => ['secret_batch', 'secret_set', 'inbound_rotate'].includes(x.m))).toHaveLength(0);
  }
  await page.fill('#lnEpPort', '40445');
  await page.click('#lnSave');
  await expect(page.locator('#modalHost')).toBeEmpty();
  await expect(page.locator('.listener-card')).toHaveCount(3);
  const batch = sent.filter(x => x.m === 'secret_batch');
  expect(batch).toHaveLength(1);
  expect(sent.filter(x => ['secret_set', 'inbound_rotate'].includes(x.m))).toHaveLength(0);
  const ss = batch[0].p.items;
  expect(ss.map((x: any) => [x.ref, x.type])).toEqual([['cert_tj', 'pem_pair'], ['ep_tj', 'endpoint']]);
  expect(ss[1].fields).toEqual({ host: 'home.example.com', external_port: '40445' });
  expect(batch[0].p.rotate).toEqual({ ref: 'in_tj', protocol: 'trojan' });
  await noSecretInPage(page, [QA_KEY_BODY, 'QA-ONE-TIME-CANARY-0001']);
  const doc = await saveAndCapture(page);
  const tj = doc.inbound.listeners.find((l: any) => l.id === 'tj');
  expect(tj).toEqual({ id: 'tj', mode: 'public', protocol: 'trojan', listen: '::', port: 24445, cert_ref: 'cert_tj', endpoint_ref: 'ep_tj', cred_ref: 'in_tj' });
  // the two existing listeners are byte-identical to the fixture
  expect(doc.inbound.listeners.slice(0, 2)).toEqual([
    { id: 'l1', mode: 'public', protocol: 'ss2022', listen: '0.0.0.0', port: 24443, route_mode: 'split_isolated', cred_ref: 'in_l1' },
    { id: 'l2', mode: 'local', protocol: 'mixed', listen: '192.0.2.1', port: 7892, route_mode: 'split_isolated' }]);
});

test('B2 inbound: early refusals (reserved / duplicate port, public + local-only protocol, missing cert); nothing sent', async ({ page }) => {
  const sent = homenetCalls(page);
  await login(page, { hash: '#/inbound' });
  await page.click('#btnAddLn');
  await page.fill('#ln0', 'bad');
  await page.fill('#ln4', '443');
  await page.click('#lnSave');
  await expect(page.locator('#ln4E')).toHaveText('范围 1024–65535');  // backend schema: 1024-65535
  await page.fill('#ln4', '9090');
  await page.click('#lnSave');
  await expect(page.locator('#ln4E')).toHaveText('保留端口，不可使用');
  await page.fill('#ln4', '24443');
  await page.click('#lnSave');
  await expect(page.locator('#ln4E')).toHaveText('端口已被其它入口使用');
  await page.fill('#ln4', '24446');
  await page.selectOption('#ln1', 'public');
  await page.click('#lnSave');                                   // mixed is not a public protocol
  await expect(page.locator('#ln2E')).toContainText('公网直连只支持');
  await page.selectOption('#ln2', 'anytls');
  await page.fill('#ln3', '0.0.0.0');
  await page.click('#lnSave');
  await expect(page.locator('#lnCertE')).toHaveText('该协议需要证书与私钥（两项都填）');
  expect(sent.filter((x) => ['secret_batch', 'secret_set', 'inbound_rotate', 'intent_set'].includes(x.m))).toEqual([]);
});

test('B2 inbound: edit keeps the credential unless the protocol changes; reality fields only for vless-reality', async ({ page }) => {
  const sent = homenetCalls(page);
  await login(page, { hash: '#/inbound' });
  await page.locator('.btn-edit-ln').nth(0).click();               // l1 ss2022 public
  await expect(page.locator('#ln0')).toBeDisabled();
  await page.fill('#ln4', '24450');
  await page.click('#lnSave');
  expect(sent.filter((x) => x.m === 'inbound_rotate')).toEqual([]);
  await page.locator('.btn-edit-ln').nth(0).click();
  await page.selectOption('#ln2', 'vless-reality');
  await expect(page.locator('#lnw6')).toBeVisible();
  await page.fill('#ln6', 'www.example.com:443');
  await page.fill('#ln7', 'www.example.com\ncdn.example.com');
  await page.click('#lnSave');
  expect(sent.find((x) => x.m === 'inbound_rotate')!.p).toEqual({ ref: 'in_l1_2', protocol: 'vless-reality' });
  const doc = await saveAndCapture(page);
  expect(doc.inbound.listeners[0]).toEqual({ id: 'l1', mode: 'public', protocol: 'vless-reality', listen: '0.0.0.0', port: 24450,
    route_mode: 'split_isolated', cred_ref: 'in_l1_2', reality_dest: 'www.example.com:443', reality_server_names: ['www.example.com', 'cdn.example.com'] });
});

test('B2 inbound: lan_allow edit validates CIDRs; delete removes a listener; untouched inbound round-trips', async ({ page }) => {
  await login(page, { hash: '#/inbound' });
  await page.click('#btnLanAllow');
  await page.fill('#lan0', '192.0.2.0/24\n10.0.0.0/33');
  await page.click('#lanSave');
  await expect(page.locator('#lan0E')).toHaveText('格式不正确：10.0.0.0/33');
  await page.fill('#lan0', '192.0.2.0/24\n198.51.100.0/24\nfd00::/64');
  await page.click('#lanSave');
  await page.locator('.listener-card .rowMore > summary').nth(1).click();
  await page.locator('.btn-del-ln').nth(1).click();
  await page.click('#lnDelGo');
  await expect(page.locator('.listener-card')).toHaveCount(1);
  const doc = await saveAndCapture(page);
  expect(doc.inbound.lan_allow).toEqual(['192.0.2.0/24', '198.51.100.0/24', 'fd00::/64']);
  expect(doc.inbound.listeners.map((l: any) => l.id)).toEqual(['l1']);
});

test('B2 inbound: an unrelated edit leaves the inbound section byte-identical', async ({ page }) => {
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.locator('label.check-pill', { has: page.locator('input[value="weak"]') }).click();
  const doc = await saveAndCapture(page);
  expect(doc.inbound).toEqual({ enabled: true, lan_allow: ['192.0.2.0/24'], listeners: [
    { id: 'l1', mode: 'public', protocol: 'ss2022', listen: '0.0.0.0', port: 24443, route_mode: 'split_isolated', cred_ref: 'in_l1' },
    { id: 'l2', mode: 'local', protocol: 'mixed', listen: '192.0.2.1', port: 7892, route_mode: 'split_isolated' }] });
});

test('B2 inbound: listener modal fits at 390x844 and 1440x900 in both themes', async ({ browser }) => {
  for (const [w, h] of [[1440, 900], [390, 844]]) {
    for (const theme of ['light', 'dark']) {
      const page = await browser.newPage({ viewport: { width: w, height: h } });
      await reset(page);
      await login(page, { hash: '#/inbound', theme });
      await noHorizontalOverflow(page);
      expect(await contrastFailures(page), `inbound ${theme} ${w}`).toEqual([]);
      await page.click('#btnAddLn');
      await page.selectOption('#ln2', 'anytls');
      await noHorizontalOverflow(page);
      expect(await contrastFailures(page), `listener modal ${theme} ${w}`).toEqual([]);
      await page.close();
    }
  }
});
/* Nezha and credential management */
const QA_PAT = 'nzp_' + 'QAREADONLYTOKENCANARY0001';

test('B3 nezha: card shows stored metadata only; empty secret fields send nothing; whitelist edit writes only that key', async ({ page }) => {
  const sent = homenetCalls(page);
  await login(page, { hash: '#/maintenance' });
  await openMore(page, 'nodes');
  await expect(page.locator('#cardNezha')).toContainText('已启用');
  await expect(page.locator('#cardNezha')).toContainText('p***.invalid');
  await expect(page.locator('#savedReview')).toHaveCount(0);
  await expect(page.locator('#cardNezha')).toContainText('7、8');
  await page.click('#btnNezhaCfg');
  await expect(page.locator('#nzUrl')).toHaveValue('');
  await expect(page.locator('#nzTok')).toHaveValue('');
  await expect(page.locator('#nzTok')).toHaveAttribute('type', 'password');
  await expect(page.locator('#modalBody')).toContainText('meta.whoami');            // tools shown read-only
  await page.fill('#nz1', '7\n8\n9');
  await page.click('#nzSave');
  await expect(page.locator('#modalHost')).toBeEmpty();
  expect(sent.filter((x) => x.m === 'secret_set')).toEqual([]);
  const doc = await saveAndCapture(page);
  expect(doc.nezha).toEqual({ enabled: true, panel_ref: 'nz_panel', pat_ref: 'nz_pat', vps_whitelist: [7, 8, 9] });
});

test('B3 nezha: the narrow English dialog keeps both actions visible while its fields scroll',async({page})=>{
  await page.setViewportSize({width:320,height:720});
  await login(page,{hash:'#/maintenance',theme:'dark'});
  await preference(page,'#selLang','en');
  await openMore(page,'nodes');
  await page.click('#btnNezhaCfg');
  const footer=page.locator('#modalFoot'), cancel=footer.locator('[data-close]'), save=footer.locator('#nzSave');
  const visibleActions=async()=>{
    for(const button of [cancel,save]){
      await expect(button).toBeInViewport({ratio:1});
      expect(await button.evaluate(el=>{
        const r=el.getBoundingClientRect(), card=el.closest('.modal-card')!.getBoundingClientRect();
        return r.top>=card.top && r.bottom<=card.bottom && r.left>=card.left && r.right<=card.right &&
          el.contains(document.elementFromPoint(r.left+r.width/2,r.top+r.height/2));
      })).toBe(true);
    }
  };
  await visibleActions();
  const box=await footer.boundingBox();
  await page.click('#modalBody details > summary');
  await page.locator('#modalBody details .pill').last().scrollIntoViewIfNeeded();
  await expect(page.locator('#modalBody details .pill').last()).toBeInViewport();
  expect(await page.locator('#modalBody').evaluate(el=>el.scrollTop>0 && el.scrollWidth<=el.clientWidth)).toBe(true);
  expect(await footer.boundingBox()).toEqual(box);
  await visibleActions();
  await cancel.click();
  await expect(page.locator('#modalHost')).toBeEmpty();
});

test('B3 nezha: new URL + token go to secret_batch once, are never kept, and refs stay', async ({ page }) => {
  const sent = homenetCalls(page);
  await login(page, { hash: '#/maintenance' });
  await openMore(page, 'nodes');
  await page.click('#btnNezhaCfg');
  await page.fill('#nzUrl', 'https://panel.example.com');
  await page.fill('#nzTok', 'bad-token');
  await page.click('#nzSave');
  await expect(page.locator('#nzTokE')).toContainText('格式不正确');
  await expect(page.locator('#nzSave')).toBeEnabled();
  expect(sent.filter(x => ['secret_set', 'secret_batch'].includes(x.m))).toHaveLength(0);
  await page.fill('#nzTok', QA_PAT);
  await page.click('#nzSave');
  await expect(page.locator('#modalHost')).toBeEmpty();
  const batch = sent.filter(x => x.m === 'secret_batch');
  expect(batch).toHaveLength(1);
  expect(sent.filter(x => x.m === 'secret_set')).toHaveLength(0);
  expect(batch[0].p.items).toEqual([{ ref: 'nz_panel', type: 'url', value: 'https://panel.example.com' }, { ref: 'nz_pat', type: 'token', value: QA_PAT }]);
  await noSecretInPage(page, [QA_PAT, 'panel.example.com']);
  await page.click('#btnNezhaCfg');
  await expect(page.locator('#nzTok')).toHaveValue('');                          // never re-filled
  await page.locator('#modalFoot [data-close]').click();
  await noSecretInPage(page, [QA_PAT]);
});

test('B3 nezha: enabling without URL/token is refused; a bad whitelist is refused; nothing sent', async ({ page }) => {
  const sent = homenetCalls(page);
  await reset(page, { nezhaOff: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await expect(page.locator('#cardNezha')).toBeVisible();
  await expect(page.locator('#btnPull')).toBeDisabled();
  await page.click('#btnNezhaCfg');
  await page.locator('label.switch', { has: page.locator('#nz0') }).click();
  await page.click('#nzSave');
  await expect(page.locator('#nzTokE')).toHaveText('启用前需要面板地址与日常拉取令牌');
  await page.fill('#nz1', '7\nabc');
  await page.click('#nzSave');
  await expect(page.locator('#nz1E')).toHaveText('每行一个正整数');
  expect(sent.filter((x) => ['secret_set', 'intent_set'].includes(x.m))).toEqual([]);
});

test('B3 credentials: only unused references can be deleted, with typed confirmation; in-use ones have no delete control', async ({ page }) => {
  const sent = homenetCalls(page);
  await login(page, { hash: '#/maintenance' });
  await expect(page.locator('.btn-sdel[data-ref="nz_pat"]')).toHaveCount(0); // label instead of a disabled button
  await openMore(page);
  await expect(page.locator('#cardSecrets .item-row', { hasText: 'nz_pat' }).locator('.sdel-locked')).toBeVisible();
  const unused = page.locator('.btn-sdel[data-ref="old_unused"]');
  await expect(unused).toBeEnabled();
  await unused.click();
  await expect(page.locator('#sdGo')).toBeDisabled();
  await page.fill('#sdIn', 'old_unused');
  await page.click('#sdGo');
  await expect(page.locator('#modalHost')).toBeEmpty();
  expect(sent.find((x) => x.m === 'secret_delete')!.p).toEqual({ ref: 'old_unused' });
  await expect(page.locator('.btn-sdel[data-ref="old_unused"]')).toHaveCount(0);
});

test('B3 credentials: pending deletion locks confirmation, respects a replacement dialog and retries on failure',async({page})=>{
  const sent=homenetCalls(page);
  await login(page,{hash:'#/maintenance'});
  await openMore(page);
  const unused=page.locator('.btn-sdel[data-ref="old_unused"]');
  const calls=()=>sent.filter(x=>x.m==='secret_delete').length;
  for(const phase of ['retry','late-error','late-success']){
    let release!:()=>void, finished!:()=>void;
    const wait=new Promise<void>(r=>release=r), done=new Promise<void>(r=>finished=r);
    const handle=async(route:any)=>{
      const req=route.request().postDataJSON();
      if(req.params[2]!=='secret_delete')return route.continue();
      await wait;
      if(phase==='late-success')await route.continue();
      else await route.fulfill({json:{jsonrpc:'2.0',id:req.id,result:[0,{ok:false,error:'E_IN_USE'}]}});
      finished();
    };
    await page.route('**/ubus',handle);
    await unused.click();
    await page.fill('#sdIn','old_unused');
    const expected=calls()+1;
    await page.click('#sdGo');
    await expect.poll(calls).toBe(expected);
    await expect(page.locator('#sdIn')).toBeDisabled();
    await expect(page.locator('#modalCloseBtn')).toBeDisabled();
    await page.locator('#sdIn').dispatchEvent('input');
    await expect(page.locator('#sdGo')).toBeDisabled();
    await page.locator('#sdGo').dispatchEvent('click');
    expect(calls()).toBe(expected);
    if(phase!=='retry'){
      // Simulate replacement while the mutation is outstanding.
      await page.evaluate(()=>(window as any).HomeNetUI.openModal('Synthetic','<input id="replacement">',''));
      await page.fill('#replacement','keep');
    }
    const response=page.waitForResponse(r=>r.url().endsWith('/ubus')&&r.request().postDataJSON().params[2]==='secret_delete');
    release();
    await done;
    await (await response).finished();
    await page.unroute('**/ubus',handle);
    if(phase==='retry'){
      await expect(page.locator('#modalHost')).toBeEmpty();
      await expect(unused).toBeEnabled();
    }else{
      await expect(page.locator('#replacement')).toHaveValue('keep');
      await page.keyboard.press('Escape');
    }
    expect(calls()).toBe(expected);
  }
});

for(const scenario of ['success','error','metadata','newer','login']){
  test('B3 credentials: leaving the dialog by browser history · '+scenario,async({page})=>{
    await login(page);
    const old=page.locator('.btn-sdel[data-ref=old_unused]');
    const sent=homenetCalls(page);
    await page.click('[data-tab=maintenance]');
    await openMore(page);
    const gate=['success','error'].includes(scenario)?'secret_delete':'secret_list';
    let release!:()=>void, captured!:()=>void, held=false;
    const wait=new Promise<void>(r=>release=r), started=new Promise<void>(r=>captured=r);
    await page.route('**/ubus',async route=>{
      const req=route.request().postDataJSON(),method=req.params[2];
      if(method===gate&&!held){
        held=true;
        const reply=scenario==='error'?{jsonrpc:'2.0',id:req.id,result:[0,{ok:false,code:'E_IN_USE'}]}:await (await route.fetch()).json();
        captured();
        await wait;
        return route.fulfill({json:reply});
      }
      if((scenario==='newer'||scenario==='login')&&['secret_list','intent_get'].includes(method)){
        const json=await (await route.fetch()).json(), v=json.result[1];
        (v.secrets_meta||v.secrets).push({ref:'old_unused',type:'token',fingerprint:'aabbccdd1234',configured:true,in_use_by:['new']});
        return route.fulfill({json});
      }
      return route.continue();
    });
    await old.click();
    await page.fill('#sdIn','old_unused');
    await page.click('#sdGo');await started;
    await page.goBack();
    await expect(page.locator('#modalHost')).toBeEmpty();
    if(scenario==='login'){
      await logout(page);
      await page.fill('#inpPass',PASS);
      await page.click('#btnLogin');
      await expect(page.locator('#authHost')).toBeEmpty();
    }
    await page.click('[data-tab=maintenance]');
    await openMore(page);
    if(scenario!=='login')await expect(old).toBeDisabled();
    if(scenario==='newer'){
      await page.evaluate(async()=>{
        const h=(window as any).HomeNetUI;
        h.S.secrets=(await h.api.query('secret_list')).items;h.render();
      });
    }
    await page.click('#btnWebCfg');
    await page.fill('#webPort','9234');
    const response=page.waitForResponse(r=>r.url().endsWith('/ubus')&&r.request().postDataJSON().params[2]===gate);
    release();await (await response).finished();
    if(scenario==='error')await expect(old).toBeEnabled();
    else if(scenario==='newer'||scenario==='login'){
      await expect(page.locator('#cardSecrets .item-row').filter({hasText:'old_unused'}).locator('.sdel-locked')).toBeVisible();
    }else await expect(old).toHaveCount(0);
    await expect(page.locator('#webPort')).toHaveValue('9234');
    expect(sent.filter(x=>x.m==='secret_delete')).toHaveLength(1);
  });
}

test('B3 maintenance: nezha + credentials cards and modal fit at 1440x900 / 390x844 in both themes', async ({ browser }) => {
  for (const [w, h] of [[1440, 900], [390, 844]]) {
    for (const theme of ['light', 'dark']) {
      const page = await browser.newPage({ viewport: { width: w, height: h } });
      await reset(page);
      await login(page, { hash: '#/maintenance', theme });
      await noHorizontalOverflow(page);
      expect(await contrastFailures(page), `maintenance ${theme} ${w}`).toEqual([]);
      await openMore(page, 'nodes');
      await page.click('#btnNezhaCfg');
      await noHorizontalOverflow(page);
      expect(await contrastFailures(page), `nezha modal ${theme} ${w}`).toEqual([]);
      await page.close();
    }
  }
});
/* homenet-serve REST and SSE */
const ROUTE_B_TOKEN = 'qa' + '0'.repeat(62);

test('B4 route B: marked document; token login; REST calls; task streamed over SSE; never /ubus; no storage', async ({ page }) => {
  await reset(page, { routeB: true });
  const ubus: string[] = [];
  const rest: string[] = [];
  page.on('request', (r: Request) => {
    if (r.url().endsWith('/ubus') || r.url().includes('/api/v1/health')) ubus.push(r.url());
    if (r.url().includes('/api/v1/call/')) {
      rest.push(r.url().split('/api/v1/call/')[1] + ' ' + (r.headers()['authorization'] || '').slice(0, 9) + (r.headers()['authorization'] === 'Bearer ' + ROUTE_B_TOKEN ? 'OK' : 'BAD'));
      expect(r.url()).not.toContain(ROUTE_B_TOKEN);
    }
  });
  await page.goto('/#/overview');
  await expect(page.locator('label[for="inpPass"]')).toHaveText('访问令牌');
  await expect(page.locator('#inpUser')).toBeHidden();
  await page.fill('#inpPass', 'b'.repeat(64));
  await page.click('#btnLogin');
  await expect(page.locator('#loginErr')).toHaveText('访问令牌无效');
  await page.fill('#inpPass', ROUTE_B_TOKEN);
  await page.click('#btnLogin');
  await expect(page.locator('#authHost')).toBeEmpty();
  await expect(page.locator('#viewHost .stack')).toBeVisible();
  await page.goto('/#/maintenance');
  await page.click('[data-section=maintNodes]');
  await page.click('#btnPull');
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  const st = await state(page);
  expect((st.counts as any).sse).toBeGreaterThanOrEqual(1);
  expect(ubus).toEqual([]);
  expect(rest[0]).toBe('status Bearer bbBAD');                  // the rejected token attempt
  expect(rest.slice(1).every((x) => x.endsWith('Bearer qaOK'))).toBe(true);
  expect(rest).toContain('task_start_nezha_pull Bearer qaOK');
  const stored = await page.evaluate(() => JSON.stringify(localStorage) + JSON.stringify(sessionStorage) + document.cookie);
  expect(stored).not.toContain(ROUTE_B_TOKEN);
  expect(await page.content()).not.toContain(ROUTE_B_TOKEN);
});

test('B4 route A: /ubus login with user + password without probing REST', async ({ page }) => {
  const rest: string[] = [];
  page.on('request', r => { if (r.url().includes('/api/v1/')) rest.push(r.url()); });
  await login(page);
  await expect(page.locator('#viewHost .stack')).toBeVisible();
  expect(rest).toEqual([]);
  expect(((await state(page)).counts as any).rest).toBeUndefined();
});
/* Language switching */
/* visible UI text left in Chinese (user data and technical fields excluded) */
async function chineseLeft(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const out: string[] = [];
    const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    let n: Node | null;
    while ((n = w.nextNode())) {
      const el = n.parentElement!;
      if (el.closest('script,style,textarea,input,pre,code,.mono,[translate="no"]')) continue;
      const r = el.getBoundingClientRect();
      if (!r.width || !r.height || getComputedStyle(el).visibility === 'hidden') continue;
      const t = (n.nodeValue || '').trim();
      if (/[\u3400-\u9fff]/.test(t) && !/QA |订阅 [A-Z]|自建|节点 \d/.test(t)) out.push(t.slice(0, 40));
    }
    for (const el of Array.from(document.querySelectorAll('[placeholder],[aria-label],[title]'))) {
      for (const a of ['placeholder', 'aria-label', 'title']) {
        const v = el.getAttribute(a);
        if (v && /[\u3400-\u9fff]/.test(v) && !el.closest('[translate="no"]')) out.push(a + ':' + v.slice(0, 30));
      }
    }
    return out;
  });
}

test('B5 en: every page and the main modals show no Chinese UI text; geometry holds at 390x844', async ({ browser }) => {
  const page = await browser.newPage({ viewport: { width: 390, height: 844 } });
  await reset(page);
  await login(page, { theme: 'light' });
  await preference(page, '#selLang', 'en');
  await expect(page.locator('html')).toHaveAttribute('lang', 'en');
  for (const route of ['overview', 'biz', 'routes', 'maintenance', 'inbound']) {
    await page.goto('/#/' + route);
    await expect(page.locator('#viewHost .stack')).toBeVisible();
    expect(await chineseLeft(page), 'en ' + route).toEqual([]);
    await noHorizontalOverflow(page);
    expect(await contrastFailures(page), 'en contrast ' + route).toEqual([]);
  }
  for (const [route, btn] of [['routes', '#btnGeneral'], ['inbound', '#btnAddLn'], ['maintenance', '#btnNezhaTop'], ['maintenance', '.btn-mn-add']]) {
    await page.goto('/#/' + route);
    if (route === 'maintenance') await page.click('[data-section=maintNodes]');
    if (btn === '#btnGeneral') await openRoutesMore(page);
    await page.locator(btn).first().click();
    await expect(page.locator('#modalHost .modal-card')).toBeVisible();
    expect(await chineseLeft(page), 'en modal ' + btn).toEqual([]);
    await noHorizontalOverflow(page);
    await page.keyboard.press('Escape');
  }
  await page.close();
});

test('B5 zh <-> en: switching back restores the Chinese text exactly; inputs and user labels never change', async ({ page }) => {
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await preference(page, '#selLang', 'zh');
  const zh = await page.locator('#viewHost').innerText();
  await preference(page, '#selLang', 'en');
  await expect(page.locator('#cardGeneral h2')).toHaveText('General settings');
  await expect(page.locator('#viewHost')).toContainText('QA 直连池');        // user label untouched
  await preference(page, '#selLang', 'zh');
  await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
  expect(await page.locator('#viewHost').innerText()).toBe(zh);
});

test('B5 en: the login dialog is translated before sign-in', async ({ browser, baseURL }) => {
  const ctx = await browser.newContext({ locale: 'en-US', baseURL });
  const page = await ctx.newPage();
  await reset(page);
  await page.goto('/#/overview');
  await expect(page.locator('#btnLogin')).toHaveText('Sign in');
  await expect(page.locator('label[for="inpPass"]')).toHaveText('Password');
  expect(await chineseLeft(page)).toEqual([]);
  await ctx.close();
});
/* Credential and snapshot rendering */
test('credentials: in-use rows have no delete control (no misleading disabled button); unused rows keep it', async ({ page }) => {
  await login(page, { hash: '#/maintenance' });
  await expect(page.locator('.btn-sdel[data-ref="nz_pat"]')).toHaveCount(0);
  await openMore(page);
  const row = page.locator('#cardSecrets .item-row', { hasText: 'nz_pat' });
  await expect(row.locator('.sdel-locked')).toHaveText('使用中，不可删除');
  await expect(page.locator('.btn-sdel[data-ref="old_unused"]')).toBeEnabled();
  expect(await page.locator('#cardSecrets button[disabled]').count()).toBe(0);
});

test('snapshots: backend mtime with nanoseconds and offset is shown as YYYY-MM-DD HH:MM:SS UTC', async ({ page }) => {
  await reset(page, { snapMtime: '2026-12-04 11:25:27.197742078 +0000' });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintSystem]');
  await page.click('#snapshotList > summary');
  await expect(page.locator('#viewHost')).toContainText('2026-12-04 11:25:27 UTC');
  await expect(page.locator('#viewHost')).not.toContainText('197742078');
});
/* Precheck errors */
test('Precheck waits for memory before core validation and shows both timings', async ({ page }) => {
  await reset(page, { checkTiming: true, taskPolls: 4 });
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.click('#btnGeneral');
  await page.fill('#gen3', '600');
  await page.click('#genSave');
  await page.click('#btnValidateApply');
  await expect(page.locator('#pcS3.active')).toContainText('等待内存释放');
  await expect(page.locator('#pcS3.active')).toContainText('内核语法预检');
  await expect(page.locator('#modalBody')).toContainText('等待内存释放 12.1 秒');
  await expect(page.locator('#modalBody')).toContainText('内核语法预检 4.3 秒');
});

const precheckStopped='[homenet][WARN] 内存余量下降，已停止候选预检，现有配置未变';
const precheckDropped='[homenet][ERR] 内核静态预检未通过，已丢弃暂存代际 g4-20260101T000000Z-00000001';
for(const lang of ['zh','en'])test('Low memory precheck: resume the saved revision without a second save · '+lang,async({page})=>{
  const en=lang==='en';
  await page.setViewportSize({width:320,height:568});
  await reset(page,{taskPolls:1});
  await login(page,{hash:'#/routes'});
  await preference(page,'#selLang',lang);
  await openRoutesMore(page);await page.click('#btnGeneral');
  await page.fill('#gen3','600');await page.click('#genSave');
  const calls=homenetCalls(page), button=page.locator('#btnValidateApply');
  let stop=true;
  await page.route('**/ubus',async route=>{
    if(!stop||route.request().postDataJSON().params[2]!=='task_status')return route.continue();
    const response=await route.fetch(),json=await response.json(),snap=json.result[1];
    if(snap.action==='sync'){
      stop=false;
      Object.assign(snap,{state:'failed',exit_code:1,result_code:'ERROR',result:null,generation_id:null,log_tail:[
        '[homenet] [precheck:core] 正在校验候选配置','[homenet] precheck_core_ms=175',
        precheckStopped+'（可用内存 10921 KiB，剩余交换空间 128 / 4096 KiB）',precheckDropped]});
    }
    await route.fulfill({response,json});
  });
  await button.click();
  const issue=page.locator('#pcErr .notice.red');
  await expect(issue).toContainText(en?'Low memory':'内存不足');
  await expect(page.locator('#modalTitle')).toHaveText(en?'Pre-check stopped':'预检已停止');
  await expect(page.locator('#modalBody')).not.toContainText(/正在保存并检查|Saving and checking/);
  await expect(issue).toContainText(en?'settings are saved':'设置已保存');
  await expect(issue).toContainText(en?'unchanged':'当前生效配置未变');
  await expect(issue).toContainText(en?'Continue checks and apply':'继续检查并生效');
  await expect(issue).not.toContainText(/404|ERR|g4-|KiB/);
  if(en)await expect(page.locator('#modalMask')).not.toContainText(/[\u3400-\u9fff]/);
  await expect(page.locator('#vaApplyNow')).toHaveCount(0);
  await expect(issue).toBeInViewport({ratio:1});
  await page.click('#vaCancel');
  await expect(button).toHaveText(en?'Continue checks and apply':'继续检查并生效');
  const confirmed=()=>calls.filter(x=>x.m==='intent_set'&&x.p.business_review.mode==='confirm');
  expect(confirmed()).toHaveLength(1);
  expect(calls.filter(x=>x.m==='task_start_sync')).toHaveLength(1);
  await button.click();
  await expect(page.locator('#vaApplyNow')).toBeVisible();
  expect(confirmed()).toHaveLength(1);
  expect(calls.filter(x=>x.m==='task_start_sync')).toHaveLength(2);
  expect(calls.some(x=>x.m==='task_start_apply')).toBe(false);
});

test('Low memory precheck: waiting and unrelated errors do not prove a memory stop',async({page})=>{
  await reset(page,{applied:false,taskPolls:1,syncFailLog:[
    '[homenet][WARN] [precheck:wait] 可用内存与交换空间不足，等待内核回收（最多 135 秒）',
    precheckStopped+' (other)',precheckDropped]});
  await login(page);
  await page.click('#btnValidateApply');
  await expect(page.locator('#pcErr .notice.red')).toContainText('内核静态预检未通过');
  await expect(page.locator('#pcErr .notice.red')).not.toContainText('内存不足');
});

test('Low memory precheck: a confirmed saved revision needs no new save even if only the warning remains',async({page})=>{
  await reset(page,{applied:false,taskPolls:1,syncFailLog:[precheckStopped]});
  await login(page);
  const calls=homenetCalls(page);
  await page.click('#btnValidateApply');
  await expect(page.locator('#pcErr .notice.red')).toContainText('无需重复保存');
  await page.click('#vaCancel');
  await expect(page.locator('#btnValidateApply')).toHaveText('继续检查并生效');
  expect(calls.filter(x=>x.m==='task_start_sync')).toHaveLength(1);
  expect(calls.some(x=>x.m==='intent_set'&&x.p.business_review?.mode!=='preview'||x.m==='task_start_apply')).toBe(false);
});

test('Low memory precheck: an invalid unsaved draft cannot claim it was saved',async({page})=>{
  await reset(page,{valFailPath:'general.health_interval_s',syncFailLog:[precheckStopped,precheckDropped]});
  await login(page,{hash:'#/routes'});
  await openRoutesMore(page);await page.click('#btnGeneral');
  await page.fill('#gen3','600');await page.click('#genSave');
  const calls=homenetCalls(page);
  await page.click('#btnValidateApply');
  await expect(page.locator('#pcErr')).toContainText('general.health_interval_s');
  await expect(page.locator('#pcErr')).not.toContainText('设置已保存');
  expect(calls.some(x=>x.m==='task_start_sync'||x.m==='task_start_apply')).toBe(false);
});

test('failed pre-check names the blocking finding and the core requirement; never a bare "ERROR"', async ({ page }) => {
  await reset(page, { syncFailLog: [
    '[homenet] === [sync] 意图编译 -> DFS 不变量 I-1~I-5 -> 规则序 C1-C10 -> 暂存代际 ===',
    '[homenet][WARN] WAN 端口 24462 未见放行规则，须手动放行；本工具绝不修改防火墙',
    '[homenet][ERR] 意图编译未通过: inbound_core_version@core,new_code@groups.💎 高质量IP专用'] });
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.click('#btnGeneral');
  await page.fill('#gen3', '600');
  await page.click('#genSave');
  await page.click('#btnValidateApply');
  const err = page.locator('#pcErr');
  await expect(err).toContainText('代理内核版本过低', { timeout: 20000 });
  await expect(err).toContainText('外部回连入口');
  await expect(err).toContainText('WAN 端口 24462 未见放行规则');
  await expect(err.locator('bdi')).toHaveText(['inbound_core_version@core', 'new_code@groups.💎 高质量IP专用']);
  await expect(err).not.toContainText('ERROR · ERROR');
});
/* Smart toggle and recovery reasons */
test('Smart core mode field only with the capability; keep / on / off payloads', async ({ page, browser }) => {
  const p0 = await browser.newPage();
  await reset(p0, { caps: false });
  await login(p0, { hash: '#/routes' });
  await openRoutesMore(p0);
  await p0.click('#btnGeneral');
  await expect(p0.locator('#modalHost')).not.toContainText('Smart 内核模式');
  await p0.close();

  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.click('#btnGeneral');
  await expect(page.locator('#modalHost')).toContainText('Smart 内核模式');
  await page.selectOption('#gen5', 'off');
  await page.click('#genSave');
  await page.click('#btnValidateApply');
  await expect.poll(() => sent.some((x) => x.m === 'intent_set')).toBe(true);
  expect(sent.find((x) => x.m === 'intent_set')!.p.intent.general.smart_core).toBe('off');
});

test('untouched General form never writes smart_core; keep after on removes it', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.click('#btnGeneral');
  await page.fill('#gen3', '600');
  await page.click('#genSave');
  await page.click('#btnGeneral');
  await page.selectOption('#gen5', 'on');
  await page.click('#genSave');
  await page.click('#btnGeneral');
  await page.selectOption('#gen5', '');
  await page.click('#genSave');
  await page.click('#btnValidateApply');
  await expect.poll(() => sent.some((x) => x.m === 'intent_set')).toBe(true);
  const g = sent.find((x) => x.m === 'intent_set')!.p.intent.general;
  expect(g.health_interval_s).toBe(600);
  expect('smart_core' in g).toBe(false);
});

for (const lang of ['zh', 'en']) test('smart_core_mismatch finding is explained in ' + lang, async ({ page }) => {
  await reset(page, { caps: true, syncFailLog: ['[homenet][ERR] 意图编译未通过: smart_core_mismatch@core',
    '[homenet][ERR] 意图编译未通过: inbound_router_addrs@inbound（无法只读获取路由器自身地址，拒绝生成外部回连入站）'] });
  await login(page, { hash: '#/routes' });
  if (lang === 'en') await preference(page, '#selLang', lang);
  await openRoutesMore(page);
  await page.click('#btnGeneral');
  await page.fill('#gen3', '600');
  await page.click('#genSave');
  await page.click('#btnValidateApply');
  const err = page.locator('#pcErr');
  await expect(err).toContainText(lang === 'en' ? 'The Smart setting does not match the installed proxy core' : 'Smart 设置与已安装的代理内核不符', { timeout: 20000 });
  await expect(err).toContainText(lang === 'en' ? 'could not read the router’s own addresses, inbound listener generation was stopped' : '无法读取路由器自身地址，已停止生成外部回连入口');
  await expect(err.locator('bdi')).toHaveText(['smart_core_mismatch@core', 'inbound_router_addrs@inbound']);
  await page.click('#vaCancel');
  await expect(page.locator('#routesMore')).toHaveJSProperty('open', true);
});

test('a failed recovery shows the settled-health reason, not a generic toast', async ({ page }) => {
  await reset(page, { caps: true, applyRecoveryFailed: 'proxy_disabled_after_restore' });
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.click('#btnGeneral');
  await page.fill('#gen3', '600');
  await page.click('#genSave');
  await page.click('#btnValidateApply');
  await expect(page.locator('#vaApplyNow')).toBeVisible({ timeout: 20000 });
  if (await page.locator('#chkSpofAck').count()) await page.check('#chkSpofAck');
  await page.click('#vaApplyNow');
  await expect(page.locator('#modalHost')).toContainText('恢复后代理插件被自身停用', { timeout: 30000 });
  await expect(page.locator('#modalHost')).toContainText('RESTORE_FAILED');
});
/* Embedded LuCI 2 and console entry */
const HOST_SID = '0123456789abcdef0123456789abcdef';
test('embedded in LuCI 2 it uses the host session and ubus path, no login, no logout', async ({ page }) => {
  // Even a marked frame must defer to its LuCI host.
  await reset(page, { hostSession: HOST_SID, routeB: true });
  const rest: string[] = [];
  page.on('request', r => { if (r.url().includes('/api/v1/')) rest.push(r.url()); });
  await page.goto('/__luci2-host.html');
  const f = page.frameLocator('#hn');
  await expect(f.locator('#viewHost .stack')).toBeVisible();
  await expect(f.locator('#authHost')).toBeEmpty();
  await expect(f.locator('#btnLogout')).toHaveCount(0);
  await expect(f.locator('body')).toHaveAttribute('data-embed', 'luci');
  const st = await state(page);
  expect(st.counts.login || 0).toBe(0);
  expect(st.counts.ubusSlash || 0).toBeGreaterThan(0);
  expect(rest).toEqual([]);
  const html = await page.frame({ url: /index\.html/ })!.content();
  expect(html).not.toContain(HOST_SID);
});

test('embedded session expiry asks to reload the router page (no second login form)', async ({ page }) => {
  await reset(page, { hostSession: HOST_SID });
  await page.goto('/__luci2-host.html');
  const f = page.frameLocator('#hn');
  await expect(f.locator('#viewHost .stack')).toBeVisible();
  await f.locator('a.nav-tab[data-tab="maintenance"]').click();
  await f.locator('[data-section=maintNodes]').click();
  // Entering maintenance now performs its own authenticated reads.
  await expect(f.locator('#btnPull')).toBeVisible();
  await page.request.post('/__ctl/expire');
  await f.locator('#btnPull').click();
  await expect(f.locator('#btnHostReload')).toBeVisible({ timeout: 15000 });
  await expect(f.locator('#inpPass')).toHaveCount(0);
});

test('console entry card toggles and changes the port; conflicts are refused', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintSystem]');
  await expect(page.locator('#cardWeb')).toContainText('控制台入口');
  await expect(page.locator('#webState')).toContainText('已启用');
  await page.click('#btnWebCfg');
  await page.fill('#webPort', '7893');
  await page.click('#webSave');
  await expect(page.locator('#webPortE')).toContainText('该端口已被占用或保留');
  expect((await state(page)).counts.webSet || 0).toBe(0);
  await page.fill('#webPort', '8443');
  await page.click('#webSave');
  await expect(page.locator('#cardWeb')).toContainText(':8443/');
  await page.click('#btnWebCfg');
  await page.locator('label.switch', { has: page.locator('#webEn') }).click();
  await page.click('#webSave');
  await expect(page.locator('#webState')).toContainText('已关闭');
  expect((await state(page)).counts.webSet).toBe(2);
});

test('console entry disappears while saving a stale port form', async ({ page }) => {
  await reset(page, { caps: true, webRemoved: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintSystem]');
  await page.click('#btnWebCfg');
  await page.fill('#webPort', '8443');
  await page.click('#webSave');
  await expect(page.locator('#toastHost')).toContainText('请核对软件包后刷新');
  await expect(page.locator('#webState')).toContainText('未安装或组件不完整');
  await expect(page.locator('#cardWeb .mono')).toHaveCount(0);
  await expect(page.locator('#cardWeb')).not.toContainText(/:8090|:8443/);
  await expect(page.locator('#btnWebCfg, #webSave')).toHaveCount(0);
  expect((await state(page)).counts.webSet).toBe(1);
});

test('console entry hidden without the capability', async ({ page }) => {
  await reset(page, { caps: false });
  await login(page, { hash: '#/maintenance' });
  await expect(page.locator('#cardWeb')).toHaveCount(0);
});
/* Pool, node and subscription editors */
function intentOf(sent: Array<{ m: string; p: any }>) { return sent.filter((x) => x.m === 'intent_set').pop()!.p.intent; }
async function saveAll(page: Page, sent: Array<{ m: string; p: any }>) {
  await page.click('#btnValidateApply');
  await expect.poll(() => sent.some((x) => x.m === 'intent_set')).toBe(true);
}

test('add a landing pool with members and strategy; edit and delete it', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await page.click('#btnAddPool');
  await page.fill('#poolId', 'p3');
  await page.fill('#poolLabel', 'QA 新池');
  await page.check('#poolM_n1');
  await page.check('#poolM_n2');
  await page.selectOption('#poolStrategy', 'url-test');
  await page.click('#poolSave');
  await expect(page.locator('#viewHost')).toContainText('QA 新池');
  // edit: drop n2, rename
  await page.locator('.btn-edit-pool[data-id="p3"]').click();
  await expect(page.locator('#modalBody > details')).toHaveJSProperty('open', true);
  await page.uncheck('#poolM_n2');
  await page.fill('#poolLabel', 'QA 新池 2');
  await page.click('#poolSave');
  await saveAll(page, sent);
  const doc = intentOf(sent);
  const p3 = doc.self_pools.find((p: any) => p.id === 'p3');
  expect(p3).toEqual({ id: 'p3', members: ['n1'], strategy: 'url-test', label: 'QA 新池 2' });
  expect(doc.self_pools.find((p: any) => p.id === 'p1')).toEqual({ id: 'p1', members: ['n1'], strategy: 'fallback', label: 'QA 直连池' });
});

test('a pool in use as default / low-cost cannot be deleted; an unused one can', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await expect(page.locator('.btn-del-pool[data-id="p1"]')).toHaveCount(0);
  await expect(page.locator('[data-ln-remove="pool:p1"]')).toBeAttached();
  await page.click('#btnAddPool');
  await page.fill('#poolId', 'p9');
  await page.check('#poolM_n1');
  await page.click('#poolSave');
  await page.locator('.rowMore:has(.btn-del-pool[data-id="p9"]) > summary').click();
  await page.locator('.btn-del-pool[data-id="p9"]').click();
  await page.click('#lnReplace');
  await expect(page.locator('#viewHost')).not.toContainText('p9');
  await openRoutesMore(page);
  await page.click('#btnGeneral'); await page.fill('#gen3', '600'); await page.click('#genSave');
  await saveAll(page, sent);
  expect(intentOf(sent).self_pools.map((p: any) => p.id)).toEqual(['p1', 'p2']);
});

test('pool form validation (id pattern, duplicate, members required)', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await page.click('#btnAddPool');
  await page.fill('#poolId', 'P-1');
  await page.click('#poolSave');
  await expect(page.locator('#poolIdE')).toBeVisible();
  await page.fill('#poolId', 'p1');
  await page.click('#poolSave');
  await expect(page.locator('#poolIdE')).toContainText('已存在');
  await page.fill('#poolId', 'p5');
  await page.click('#poolSave');
  await expect(page.locator('#poolMembersE')).toBeVisible();
});

test('node editor sets mode / upstream / region / label; only that node changes', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await openNodesMore(page);
  await page.locator('.btn-edit-node[data-id="n1"]').click();
  await page.selectOption('#nodeMode', 'relay');
  await page.selectOption('#nodeVia', 's2');
  await page.selectOption('#nodeRegion', 'SG');
  await page.fill('#nodeLabel', 'QA 节点 1b');
  await page.click('#nodeSave');
  await saveAll(page, sent);
  const doc = intentOf(sent);
  expect(doc.self_nodes[0]).toEqual({ id: 'n1', region: 'SG', node_ref: 'node_n1', mode: 'relay', via: { airport: 's2' }, label: 'QA 节点 1b' });
  expect(doc.self_nodes[1]).toEqual({ id: 'n2', region: 'JP', node_ref: 'node_n2', mode: 'relay', via: { airport: 's1' }, label: 'QA 节点 2' });
});

test('node set back to direct clears the upstream', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await openNodesMore(page);
  await page.locator('.btn-edit-node[data-id="n2"]').click();
  await page.selectOption('#nodeMode', 'direct');
  await expect(page.locator('#nodeVia')).toBeDisabled();
  await page.click('#nodeSave');
  await saveAll(page, sent);
  expect(intentOf(sent).self_nodes[1]).toMatchObject({ id: 'n2', mode: 'direct', via: null });
});

test('subscription role and priority do not imply an active route from list order', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await editSource(page, 1);
  await page.selectOption('#apRole', 'standard');
  await page.click('#apEditSave');
  await editSource(page, 0);
  await page.selectOption('#apRole', 'fallback');
  await page.click('#apEditSave');
  for (const lang of ['zh', 'en']) {
    if (lang === 'en') await preference(page, '#selLang', lang);
    await openSection(page, 'sourcePanel');
    const rows = page.locator('#sourcePanel .sourceId');
    await expect(rows.locator('.nameLine')).toHaveText(['QA 订阅 A', 'QA 订阅 B']);
    await expect(rows.locator('.sourceMeta')).toHaveText(lang === 'zh'
      ? ['备用兜底 · 优先级 1', '标准前置 · 优先级 2']
      : ['Fallback · Priority 1', 'Standard relay · Priority 2']);
  }
});

test('subscription edit (label, role, replace URL write-only) and delete', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await editSource(page,1);
  await page.fill('#apLabel', 'QA 订阅 B2');
  await page.selectOption('#apRole', 'low_cost');
  await page.fill('#apUrl', 'https://sub.example.invalid/new');
  await page.click('#apEditSave');
  await expect(page.locator('#viewHost')).toContainText('QA 订阅 B2');
  const ss = sent.filter((x) => x.m === 'secret_set').pop()!;
  expect(ss.p).toEqual({ ref: 'sub_spare', type: 'url', value: 'https://sub.example.invalid/new',fields:{base:'1',replace:'s2',match:'0f1e2d3c'} });
  await saveAll(page, sent);
  const doc = intentOf(sent);
  expect(doc.airports[1]).toEqual({ id: 's2', role: 'low_cost', priority: 2, subscription_ref: 'sub_spare', label: 'QA 订阅 B2' });
  expect(await page.locator('#apUrl').count()).toBe(0);
});

test('editors in English at 390 px have no overflow', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await openNodesMore(page);
  await preference(page, '#selLang', 'en');
  for (const open of ['#btnAddPool', '.btn-edit-node[data-id="n1"]', '.btn-edit-ap[data-idx="0"]']) {
    await openSection(page,open==='#btnAddPool'?'strategy':'sourcePanel');
    if(open.startsWith('.btn-edit-ap'))await routeMore(page,open);
    await page.locator(open).first().click();
    await expect(page.locator('#modalHost .modal-card')).toBeVisible();
    const over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(over).toBeLessThanOrEqual(0);
    await page.keyboard.press('Escape');
  }
});

test('disabled custom rule menus stay clickable after moving up past a disabled neighbour', async ({page}) => {
  await page.setViewportSize({width:1440,height:900});
  await reset(page,{caps:true});
  await login(page,{hash:'#/routes'});
  await openRules(page);
  const rows = page.locator('.rule-row.muted .mono');
  const first = 'row-a.example', second = 'row-b.example';
  for (const domain of [first, second]) {
    await page.click('#btnAddRule');
    await page.selectOption('#ruleType','DOMAIN');
    await page.fill('#ruleValue',domain);
    await page.selectOption('#ruleTarget','REJECT');
    await page.check('#ruleOff');
    await page.click('#ruleSave');
  }
  await expect(rows).toHaveText([first,second]);
  await routeMore(page,'.btn-rule-up[data-idx="1"]');
  await page.click('.btn-rule-up[data-idx="1"]');
  await expect(rows).toHaveText([second,first]);
  const down = '.btn-rule-down[data-idx="0"]';
  await routeMore(page,down);
  const action = page.locator(down);
  await action.scrollIntoViewIfNeeded();
  await expect.poll(() => action.evaluate(button => {
    const r = button.getBoundingClientRect();
    return button.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2));
  })).toBe(true);
  await action.click();
  await expect(rows).toHaveText([first,second]);
  await page.click('#btnDiscardDraft');
  await expect(rows).toHaveCount(0);
});

/* Custom rules and validation findings */
test('custom rules add / edit / reorder / delete; order is kept in the saved intent', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await expect(page.locator('#cardRules')).toContainText('自定义规则（0/256）');
  const add = async (type: string, value: string, target: string) => {
    await openRules(page); await page.click('#btnAddRule');
    await page.selectOption('#ruleType', type);
    await page.fill('#ruleValue', value);
    await page.selectOption('#ruleTarget', target);
    await page.click('#ruleSave');
  };
  await add('DOMAIN-SUFFIX', 'Example.COM', 'DIRECT');
  await add('IP-CIDR', '198.51.100.7/24', 'pool:p2');
  await add('DST-PORT', '5000-5100', 'REJECT');
  await expect(page.locator('.rule-row')).toHaveCount(3);
  await routeMore(page,'.btn-rule-up[data-idx="2"]');
  await page.locator('.btn-rule-up[data-idx="2"]').click();          // REJECT rule moves above the CIDR rule
  await page.locator('.btn-edit-rule[data-idx="0"]').click();
  await page.selectOption('#ruleTarget', 'PROXY');
  await page.click('#ruleSave');
  await routeMore(page,'.btn-del-rule[data-idx="2"]');
  await page.locator('.btn-del-rule[data-idx="2"]').click();         // drop the CIDR rule
  await page.click('#btnValidateApply');
  await expect.poll(() => sent.some((x) => x.m === 'intent_set')).toBe(true);
  expect(sent.filter((x) => x.m === 'intent_set').pop()!.p.intent.custom_rules).toEqual([
    { type: 'DOMAIN-SUFFIX', value: 'example.com', target: 'PROXY', priority: 'normal' },
    { type: 'DST-PORT', value: '5000-5100', target: 'REJECT', priority: 'normal' }
  ]);
});

test('rule validation per type, no_resolve only for IP rules, PROCESS-NAME needs process matching', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await openRules(page); await page.click('#btnAddRule');
  for (const [type, value] of [['DOMAIN', 'bad domain'], ['IP-CIDR', '2001:db8::/32'], ['IP-CIDR6', '10.0.0.0/8'], ['DST-PORT', '70000'], ['GEOIP', 'c n'], ['DOMAIN-KEYWORD', 'a,b']]) {
    await page.selectOption('#ruleType', type);
    await page.fill('#ruleValue', value);
    await page.click('#ruleSave');
    await expect(page.locator('#ruleValueE')).toBeVisible();
  }
  await page.selectOption('#ruleType', 'DOMAIN');
  await expect(page.locator('#ruleNoResolve')).toBeDisabled();
  await page.selectOption('#ruleType', 'IP-CIDR');
  await expect(page.locator('#ruleNoResolve')).toBeEnabled();
  await page.selectOption('#ruleType', 'PROCESS-NAME');
  await expect(page.locator('#ruleTypeE')).toContainText('按进程匹配');
});

test('findings show readable text (pre-check pills and audit table) in zh and en', async ({ page }) => {
  await reset(page, { caps: true, auditFindings: [{ code: 'relay_spof', severity: 'warn', path: 'self_pools' }, { code: 'tls_bypass', severity: 'fail', path: 'self_nodes[0]' }] });
  await login(page, { hash: '#/overview' });
  await page.click('#btnToggleAudit');
  await expect(page.locator('#viewHost')).toContainText('全部中转池经由同一个上游订阅');
  await expect(page.locator('#viewHost')).toContainText('跳过了 TLS 证书校验');
  await preference(page, '#selLang', 'en');
  await expect(page.locator('#viewHost')).toContainText('All relay pools go through the same upstream subscription');
});

test('every compiler and audit code has zh copy and an en translation', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/overview' });
  const missing = await page.evaluate(() => (window as any).__hnFindingCopyGaps && (window as any).__hnFindingCopyGaps());
  expect(missing).toEqual([]);
});

/* Adoption preview, sign-off and maintenance window */
test('onboarding: a managed router never shows the onboarding or an adoption card', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/maintenance' });
  await expect(page.locator('#onboarding')).toHaveCount(0);
  await expect(page.locator('#cardAdopt')).toHaveCount(0);
});

test('onboarding: an unmanaged router offers adopt and create, on every page', async ({ page }) => {
  await reset(page, { caps: true, unmanaged: true });
  for (const hash of ['#/overview', '#/routes', '#/maintenance']) {
    await login(page, { hash });
    await expect(page.locator('#onboarding')).toBeVisible();
    await expect(page.locator('#btnOnbAdopt')).toBeEnabled();
    await expect(page.locator('#btnOnbFresh')).toBeEnabled();
    await logout(page);
  }
});

test('onboarding: without the adopt capability only create stays enabled', async ({ page }) => {
  await reset(page, { caps: true, unmanaged: true, noAdopt: true });
  await login(page);
  await expect(page.locator('#btnOnbAdopt')).toBeDisabled();
  await expect(page.locator('#btnOnbFresh')).toBeEnabled();
});

test('onboarding: create stores the link write-only, writes revision 1, opens check-and-apply', async ({ page }) => {
  await reset(page, { caps: true, unmanaged: true });
  await login(page);
  await page.click('#btnOnbFresh');
  await page.fill('#inpFreshUrl', 'http://not-https.invalid/x');
  await page.click('#freshSave');
  await expect(page.locator('#freshErr')).toBeVisible();
  await page.fill('#inpFreshUrl', 'https://sub.example.invalid/api?token=QA-FRESH-CANARY');
  await page.click('#freshSave');
  await expect(page.locator('#brConfirm')).toBeEnabled();
  await expect(page.locator('#onboarding')).toHaveCount(1);
  expect(await page.content()).not.toContain('QA-FRESH-CANARY');
  await page.click('#brConfirm');
  await expect(page.locator('#onboarding')).toHaveCount(0);
  await expect(page.locator('#modalHost .modal-card')).toContainText('查看改动并应用');
  expect(await page.content()).not.toContain('QA-FRESH-CANARY');
  const st = (await (await page.request.get('/__ctl/state')).json()) as { counts: Record<string, number> };
  expect(st.counts.secret_batch).toBe(2); // preview followed by an explicit confirmation
  expect(st.counts.secret_set || 0).toBe(0);
});

test('onboarding: self-hosted only keeps the preset and confirms a fresh pair after failure', async ({ page }) => {
  await reset(page, { caps:true, unmanaged:true, rejectBatchOnce:true });
  const sent = homenetCalls(page);
  await login(page);
  await page.click('#btnOnbFresh');
  await expect(page.locator('#brPreset option')).toHaveText(['日常均衡','专线优先','空白起步']);
  await page.selectOption('#brPreset','dedicated');
  await page.selectOption('#freshSource','node');
  await expect(page.locator('#brPreset')).toHaveValue('dedicated');
  await expect(page.locator('#inpFreshUrl')).toHaveCount(0);
  await page.fill('#freshNodeLabel','Home (HK)');
  await page.selectOption('#freshRegion','HK');
  await page.fill('#nf_server','192.0.2.7');
  await page.fill('#nf_port','443');
  await page.fill('#nf_password','QA-ONLY-CANARY');
  await page.click('#freshSave');
  await expect(page.locator('#brConfirm')).toBeEnabled();
  await expect(page.locator('#modalBody')).toContainText('Home (HK)');
  expect(await page.content()).not.toContain('QA-ONLY-CANARY');
  await page.click('#brBack');
  await expect(page.locator('#nf_password')).toHaveValue('QA-ONLY-CANARY');
  await page.click('#freshSave');
  await page.click('#brConfirm');
  await expect(page.locator('#brError')).toBeVisible();
  await page.click('#brRetry');
  await page.click('#brConfirm');
  await expect(page.locator('#onboarding')).toHaveCount(0);
  const calls=sent.filter(x=>x.m==='secret_batch').map(x=>x.p);
  expect(calls.map(p=>p.business_review.mode)).toEqual(['preview','preview','confirm','preview','confirm']);
  for(const p of calls) {
    expect(p.items).toHaveLength(1);
    expect(p.items[0].type).toBe('node');
    expect(p.initial.airports).toEqual([]);
    expect(p.initial.general.default_landing_pool).toBe(p.initial.self_pools[0].id);
    expect(p.initial.self_pools[0].members).toEqual([p.initial.self_nodes[0].id]);
  }
  expect(sent.filter(x=>['secret_set','intent_set','task_start_apply'].includes(x.m))).toHaveLength(0);
});

for (const lang of ['zh','en']) test('onboarding: clean import requires a fresh signature in '+lang, async ({page})=>{
  await page.setViewportSize({width:lang==='en'?320:1440,height:820});
  await reset(page,{caps:true,unmanaged:true,expanded:true,expectWindow:true});
  await login(page);
  if(lang==='en')await preference(page,'#selLang',lang);
  await page.click('#btnOnbAdopt');
  await expect(page.locator('#adoptClean')).not.toBeChecked();
  await page.check('#adoptWin');
  await expect(page.locator('#adoptGo')).toBeDisabled();
  await page.check('#adoptClean');
  const loss=page.locator('.adopt-sign');
  await expect(loss).toContainText(lang==='en'?'discard':'舍弃');
  await expect(page.locator('#adoptClean')).toBeChecked();
  await expect(page.locator('#adoptWin')).not.toBeChecked();
  await page.check('#adoptWin');
  await expect(page.locator('#adoptGo')).toBeDisabled();
  await loss.locator('input').check();
  await page.click('#adoptGo');
  await expect.poll(async()=> (await (await page.request.get('/__ctl/state')).json()).adoptConfirm).toBe('f6e5d4c3b2a1');
});

test('onboarding: adoption preview shows hashes only; every sign-off + window gates the start', async ({ page }) => {
  await reset(page, { caps: true, unmanaged: true, expectWindow: true });
  await login(page);
  await page.click('#btnOnbAdopt');
  const modal = page.locator('#modalHost .modal-card');
  await expect(modal).toBeVisible();
  const text = await modal.innerText();
  expect(text).toContain('#1a2b3c4d');
  expect(text).not.toMatch(/https?:\/\//);
  const go = page.locator('#adoptGo');
  await expect(go).toBeDisabled();
  const signs = page.locator('.adopt-sign input');
  const n = await signs.count();
  expect(n).toBe(5);                                                     // 3 sign-offs + 2 sign-off drops
  for (let i = 0; i < n; i++) await signs.nth(i).check();
  await expect(go).toBeDisabled();                                       // window not confirmed yet
  await page.check('#adoptWin');
  await expect(go).toBeEnabled();
  await signs.nth(0).uncheck();
  await expect(go).toBeDisabled();
  await signs.nth(0).check();
  await go.click();
  await expect.poll(async () => (await (await page.request.get('/__ctl/state')).json()).adoptConfirm).toBe('a1b2c3d4e5f6');
});

for (const lang of ['zh', 'en']) test('inline relay matched template in ' + lang, async ({ page }) => {
  await page.setViewportSize({ width: lang === 'en' ? 320 : 1440, height: 800 });
  await reset(page, { caps: true, unmanaged: true, inlineMatched: true });
  await login(page);
  if (lang === 'en') await preference(page, '#selLang', lang);
  await page.click('#btnOnbAdopt');
  const notice = page.locator('.adopt-sign').filter({ hasText: '× 5' });
  await expect(notice).toContainText(lang === 'en' ? 'shared upstream' : '共享前置');
  await expect(notice).toContainText(lang === 'en' ? 'REJECT first' : '拒绝优先');
  await expect(notice).toContainText(lang === 'en' ? 'health check schedule' : '探活计划');
  for (const el of await page.locator('.adopt-sign input:not([data-k="s:inline_relay_matched"])').all()) await el.check();
  await page.check('#adoptWin');
  await expect(page.locator('#adoptGo')).toBeDisabled();
  await notice.locator('input').check();
  await expect(page.locator('#adoptGo')).toBeEnabled();
  expect((await state(page)).counts.adopt || 0).toBe(0);
});

test('inline relay unsupported transport is localized at 320', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 800 });
  await reset(page, { caps: true, unmanaged: true, inlineRelay: true, inlineEndpoint: true });
  await login(page);
  await preference(page, '#selLang', 'en');
  await page.click('#btnOnbAdopt');
  const blocker = page.locator('#adoptBlockers');
  await expect(blocker).toContainText('× 5');
  await expect(blocker).toContainText('transport, certificate, region and shared upstream');
  await expect(blocker).not.toContainText(/[\u3400-\u9fff]/);
  await expect(page.locator('#adoptGo')).toBeDisabled();
});

for (const lang of ['zh', 'en']) test('inline relay adoption guard in ' + lang, async ({ page }) => {
  await page.setViewportSize({ width: lang === 'en' ? 320 : 1440, height: 800 });
  await reset(page, { caps: true, unmanaged: true, inlineRelay: true });
  await login(page);
  if (lang === 'en') await preference(page, '#selLang', lang);
  await page.click('#btnOnbAdopt');
  const notice = page.locator('#adoptBlockers');
  await expect(notice).toContainText('× 5');
  await expect(notice).toContainText(lang === 'en' ? 'routing and rejection rules' : '前置、分流和拒绝策略');
  await expect(notice).toContainText(lang === 'en' ? 'back it up' : '保留原配置并备份');
  for (const el of await page.locator('.adopt-sign input').all()) await el.check();
  await page.check('#adoptWin');
  await expect(page.locator('#adoptGo')).toBeDisabled();
  expect((await state(page)).counts.adopt || 0).toBe(0);
});

test('onboarding: a blocker keeps the adoption disabled', async ({ page }) => {
  await reset(page, { caps: true, unmanaged: true, adoptBlocker: true });
  await login(page);
  await page.click('#btnOnbAdopt');
  await expect(page.locator('#adoptBlockers')).toBeVisible();
  const signs = page.locator('.adopt-sign input');
  await expect(signs).toHaveCount(5);
  for (const el of await signs.all()) await el.check();
  await page.check('#adoptWin');
  await expect(page.locator('#adoptGo')).toBeDisabled();
  expect((await state(page)).counts.adopt || 0).toBe(0);
});
test('apply sends confirm_window only when ticked', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.locator('label.check-pill', { has: page.locator('input[value="weak"]') }).click();
  await page.click('#btnValidateApply');
  await expect(page.locator('#vaApplyNow')).toBeVisible();
  await page.check('#chkSpofAck');
  await expect(page.locator('#chkWindow')).toBeVisible();
  await page.check('#chkWindow');
  await page.click('#vaApplyNow');
  await expect.poll(async () => (await (await page.request.get('/__ctl/state')).json()).lastApply).toMatchObject({ confirm_window: '1' });
});

test('onboarding + adoption preview in English at 390 px have no overflow', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await reset(page, { caps: true, unmanaged: true });
  await login(page);
  await preference(page, '#selLang', 'en');
  await expect(page.locator('#onboarding')).toContainText('Welcome to HomeNet');
  let over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(over).toBeLessThanOrEqual(0);
  await page.click('#btnOnbAdopt');
  await expect(page.locator('#modalHost .modal-card')).toContainText('Confirm each item');
  over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(over).toBeLessThanOrEqual(0);
});test('overview flow: a relay pool reached by front role shows the role, never an empty hop', async ({ page }) => {
  await reset(page, { roleVia: true });
  await login(page);
  const eco = page.locator('.flow-chain').nth(1);
  await expect(eco).toContainText('低成本前置');
  await expect(eco.locator('.flow-chip')).toHaveText(['家庭设备', '低成本前置', 'QA 中转池', '目标网站']);
  for (const chip of await page.locator('.flow-chain .flow-chip').allInnerTexts()) expect(chip.trim()).not.toBe('');
});

test('data refresh card: status line, failure reason, run now starts the task', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/maintenance' });
  await expect(page.locator('#refreshState')).toHaveText('尚未运行');
  await expect(page.locator('#cardRefresh')).toBeVisible();
  await expect(page.locator('#refreshLast')).toContainText('每周自动更新：已开启');
  await page.click('#btnRefreshNow');
  await expect.poll(async () => (await state(page)).counts.task_start_data_refresh || 0).toBe(1);
  await logout(page);
  await reset(page, { caps: true, refreshFail: true });
  await login(page, { hash: '#/maintenance' });
  await expect(page.locator('#refreshState')).toHaveText('上次失败');
  await expect(page.locator('#refreshLast')).toContainText('下载失败（可能没有可用的出口）');
});

test('general settings: LightGBM toggle is stored only when on', async ({ page }) => {
  await reset(page, { caps: true });
  const sent: Array<{ m: string; p: any }> = [];
  page.on('request', (r) => { if (r.url().endsWith('/ubus') && r.postData()) { const b = JSON.parse(r.postData()!); sent.push({ m: b.params[2], p: b.params[3] }); } });
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.click('#btnGeneral');
  const lg = page.getByRole('checkbox', { name: 'Smart 组使用 LightGBM 模型' });
  await expect(lg).not.toBeChecked();
  await lg.evaluate((el) => (el as HTMLInputElement).click());
  await page.click('#genSave');
  await page.click('#btnValidateApply');
  await expect.poll(() => sent.some((x) => x.m === 'intent_set')).toBe(true);
  expect(sent.find((x) => x.m === 'intent_set')!.p.intent.general.smart_lightgbm).toBe(true);
});

/* Runtime and subscription details */
test('runtime card shows the HomeNet version', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page);
  await expect(page.locator('#hnVersion')).toHaveText('HomeNet ' + packageVersion);
});

test('rule sets: add (public inline, private to vault), batch import, delete removes its rule', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.click('#btnRsAdd');
  await page.fill('#rsUrl', 'https://rules.example.invalid/List/non_ip/ai.conf');
  await expect(page.locator('#rsId')).toHaveValue('ai');
  await expect(page.locator('#rsPriv')).not.toBeChecked();
  await page.selectOption('#rsTarget', 'AI');
  await expect(page.locator('#rsLate')).toHaveCount(0);
  await expect(page.locator('#rsPriority')).toHaveValue('normal');
  await page.selectOption('#rsPriority', 'force');
  await page.click('#rsSave');
  await page.click('#btnRsBatch');
  await page.fill('#rsBatch', 'https://rules.example.invalid/List/domainset/reject.conf,REJECT\nhttps://rules.example.invalid/api/v1/client/subscribe?token=abc,下载,dl_priv\nnot a line');
  await page.click('#rsBatchSave');
  await expect(page.locator('#rsBatchE')).toContainText('缺少 https 链接');
  await page.fill('#rsBatch', 'https://rules.example.invalid/List/domainset/reject.conf,REJECT\nhttps://rules.example.invalid/sub/abc,成本优化出口,dl_priv');
  await expect(page.locator('#rsBatchLate')).toHaveCount(0);
  await expect(page.locator('#rsBatchPriority')).toHaveValue('normal');
  await page.selectOption('#rsBatchPriority', 'extra');
  await page.click('#rsBatchSave');
  await expect(page.locator('#cardRuleSets .item-row')).toHaveCount(3);
  await expect(page.locator('#cardRuleSets')).toContainText('私密链接');
  expect(sent.filter((x) => x.m === 'secret_set').map((x) => x.p.ref)).toEqual(['rs_dl_priv']);
  await saveAll(page, sent);
  const doc = intentOf(sent);
  expect(doc.rule_sets).toEqual([
    { id: 'ai', behavior: 'classical', format: 'text', url: 'https://rules.example.invalid/List/non_ip/ai.conf' },
    { id: 'reject', behavior: 'domain', format: 'text', url: 'https://rules.example.invalid/List/domainset/reject.conf' },
    { id: 'dl_priv', behavior: 'classical', format: 'text', url_ref: 'rs_dl_priv' }]);
  expect(doc.custom_rules).toEqual([
    { type: 'RULE-SET', value: 'ai', target: 'AI', priority: 'force' },
    { type: 'RULE-SET', value: 'reject', target: 'REJECT', priority: 'extra' },
    { type: 'RULE-SET', value: 'dl_priv', target: 'LOW_COST', priority: 'extra' }]);
  expect(JSON.stringify(doc)).not.toContain('token=');
});

test('Rule inspection previews changes without saving the router', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  for (const value of ['api.example.invalid', 'old.example.invalid']) {
    await openRules(page); await page.click('#btnAddRule');
    await page.fill('#ruleValue', value);
    if (value.startsWith('old')) await page.check('#ruleOff');
    await page.click('#ruleSave');
    if (value === 'api.example.invalid') await page.getByRole('button', {name:'保留顺序并加入草稿'}).click();
  }
  await page.click('#btnInspect');
  await expect(page.locator('.inspect-pick[value="1"]')).not.toBeChecked();
  const off=page.locator('.inspect-pick[value="2"]');
  await expect(off).not.toBeChecked();
  await expect(page.locator('#inspectNext')).toBeDisabled();
  await off.locator('xpath=ancestor::details/summary').click();
  await off.check();
  await page.click('#inspectNext');
  await expect(page.locator('#inspectSummary')).toContainText('DNS 策略不变');
  await page.click('#modalCloseBtn');
  await expect(page.locator('.rule-row')).toHaveCount(2);
  await page.click('#btnInspect');
  await off.locator('xpath=ancestor::details/summary').click();
  await off.check();
  await page.click('#inspectNext');
  await expect(page.locator('#inspectNext')).toHaveText('加入草稿');
  await page.click('#inspectNext');
  await expect(page.locator('.rule-row')).toHaveCount(1);
  expect(sent.filter(x => x.m === 'intent_set')).toHaveLength(0);
  await saveAll(page, sent);
  expect(intentOf(sent).custom_rules.map((x: any) => x.value)).toEqual(['api.example.invalid']);
});

test('Business conflicts require a verified repair preview and explicit draft confirmation', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  for (const value of ['audit.example', 'other.example']) {
    await openRules(page);
    await page.click('#btnAddRule');
    await page.fill('#ruleValue', value);
    await page.click('#ruleSave');
  }
  await expect(page.locator('#cardRules .rule-row')).toHaveCount(2);
  let unknown = false;
  await page.route('**/ubus', async route => {
    const [, , method, args] = route.request().postDataJSON().params;
    if (method !== 'service_rules' || !args.plan?.inspect) return route.continue();
    const response = await route.fetch(), json = await response.json();
    const body = json.result[1];
    if (args.plan.remove?.join() === '1') {
      Object.assign(body, {partial:true, dns_unknown:true});
      if (unknown) delete body.dns_changed; // reject contradictory replies first
    } else {
      json.result[1] = {method, ok:false, code:'E_VALIDATION', envelope:{v:1, ok:false, code:'E_VALIDATION'},
        errors:[{path:'business', code:'FORCED_DENY_CONFLICT'}]};
    }
    await route.fulfill({response,json});
  });
  const check = (n:number) => page.locator('.inspect-pick[value="'+n+'"]');
  const next = page.locator('#inspectNext'), summary = page.locator('#inspectSummary');
  await page.click('#btnInspect');
  await expect(page.locator('#modalBody')).toContainText('与强制拒绝冲突');
  await expect(next).toBeDisabled();
  await check(2).check();
  await next.click();
  await expect(summary).toContainText('与强制拒绝冲突');
  await check(2).uncheck();
  await check(1).check();
  await next.click();
  await expect(summary).toContainText('预览失败');
  unknown = true;
  await next.click();
  await expect(summary).toContainText('DNS 策略变化未知');
  await page.click('#modalCloseBtn');
  await expect(page.locator('.rule-row')).toHaveCount(2);
  await page.click('#btnInspect');
  await check(1).check();
  await next.click();
  await expect(next).toHaveText('加入草稿');
  await next.click();
  await expect(page.locator('.rule-row')).toHaveCount(1);
  await expect(page.locator('.rule-row')).toContainText('other.example');
  expect(sent.filter(x => x.m === 'intent_set')).toHaveLength(0);
});

test('long rule list: collapsed over 12, search and target filter, disabled extra rules', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  for (let i = 0; i < 14; i++) {
    await openRules(page); await page.click('#btnAddRule');
    await page.fill('#ruleValue', 'r' + i + '.example.invalid');
    await page.selectOption('#ruleTarget', i % 2 ? 'REJECT' : 'DIRECT');
    if (i === 3) { await page.check('#ruleOff'); await page.selectOption('#rulePriority', 'extra'); }
    await page.click('#ruleSave');
  }
  await expect(page.locator('#cardRules .rule-row')).toHaveCount(12);
  await expect(page.locator('#btnRulesMore')).toContainText('14');
  await page.fill('#ruleQ', 'r1');
  await expect(page.locator('#cardRules .rule-row')).toHaveCount(5); /* r1, r10..r13 */
  await page.fill('#ruleQ', '');
  await page.selectOption('#ruleT', 'REJECT');
  await expect(page.locator('#cardRules .rule-row')).toHaveCount(7);
  await page.selectOption('#ruleT', '');
  await page.click('#btnRulesMore');
  await expect(page.locator('#cardRules .rule-row')).toHaveCount(14);
  await expect(page.locator('#cardRules .rule-row').nth(3)).toContainText('已停用');
  await expect(page.locator('#cardRules .rule-row').nth(3)).toContainText('补充');
  await saveAll(page, sent);
  expect(intentOf(sent).custom_rules[3]).toEqual({ type: 'DOMAIN-SUFFIX', value: 'r3.example.invalid', target: 'REJECT', priority: 'extra', disabled: true });
});

test('relay via: auto failover is the default; explicit cross-subscription region writes {region}; fixed keeps one subscription', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await openNodesMore(page);
  await page.click('.btn-edit-node[data-id="n2"]');
  await expect(page.locator('#nodeVia')).toHaveValue('s1');
  await page.selectOption('#nodeVia', 'role:standard');
  await page.click('#nodeSave');
  await saveAll(page, sent);
  expect(intentOf(sent).self_nodes[1].via).toEqual({ role: 'standard' });
  await page.click('#modalCloseBtn');
  await page.click('.btn-edit-node[data-id="n2"]');
  await expect(page.locator('#nodeVia')).toHaveValue('role:standard');
  await page.selectOption('#nodeVia', 'any');
  await page.selectOption('#nodeViaRegion', 'JP');
  await page.click('#nodeSave');
  await expect(page.locator('#viewHost')).toContainText('多订阅故障切换');
});

test('landing pools by use: four rows, per-use edit, refuse / proxy written per group, pool badges, bound pool not deletable', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await expect(page.locator('#useList .item-row')).toHaveCount(4);
  await expect(page.locator('#use_def')).toContainText('QA 直连池');
  await expect(page.locator('#use_eco')).toContainText('QA 中转池');
  await expect(page.locator('#use_ai')).toContainText('失效改走代理');
  await expect(page.locator('#use_hq_ip')).toContainText('失效即拒绝');
  await expect(page.locator('.btn-del-pool[data-id="p2"]')).toHaveCount(0);
  await expect(page.locator('[data-ln-remove="pool:p2"]')).toBeAttached();
  await expect(page.locator('.btn-edit-pool[data-id="p2"]').locator('xpath=ancestor::div[contains(@class,"item-row")]')).toContainText('AI 专用');
  await page.click('.btn-edit-use[data-k="ai"]');
  await expect(page.locator('#modalBody > details')).toHaveJSProperty('open', true);
  await page.uncheck('#useP_p2');
  await page.check('#useReject');
  await page.click('#useSave');
  await expect(page.locator('#useE')).toContainText('至少选择一个落地池');
  await page.check('#useP_p1');
  await page.check('#useP_p2');
  await page.click('#useSave');
  await expect(page.locator('#use_ai')).toContainText('失效即拒绝');
  await page.click('.btn-edit-use[data-k="def"]');
  await page.selectOption('#useSel', 'p2');
  await page.click('#useSave');
  await page.click('.btn-edit-use[data-k="eco"]');
  await page.selectOption('#useSel', '');
  await page.click('#useSave');
  await expect(page.locator('#use_eco')).toContainText('未指定');
  await saveAll(page, sent);
  const doc = intentOf(sent);
  expect(doc.sensitive.ai).toEqual({ pools: ['p1', 'p2'], fail_closed: true, fallback: 'REJECT' });
  expect(doc.sensitive.hq_ip).toEqual({ pools: ['p2'], fail_closed: true, fallback: 'REJECT' });
  expect(doc.general.default_landing_pool).toBe('p2');
  expect(doc.general.low_cost_pool).toBeNull();
});

// Release each scheduled poll only after its preceding response. Keep
// the production delays and count visible to the test, outside wall time.
async function controlTimers(page: Page, delays: number[]) {
  await page.evaluate(values => {
    const w = window as any, schedule = window.setTimeout.bind(window);
    w.pendingTimers = [];
    w.setTimeout = (fn: (...args: any[]) => void, ms: number, ...args: any[]) => {
      if (values.includes(ms)) {
        w.pendingTimers.push({ms, fire:()=>fn(...args)});
        return -w.pendingTimers.length;
      }
      return schedule(fn, ms, ...args);
    };
  }, delays);
  return async () => {
    for (const ms of delays) {
      await expect.poll(()=>page.evaluate(()=>(window as any).pendingTimers[0]?.ms)).toBe(ms);
      await page.evaluate(()=>(window as any).pendingTimers.shift().fire());
    }
    expect(await page.evaluate(()=>(window as any).pendingTimers.length)).toBe(0);
  };
}

test('while an apply runs, the bottom bar is locked (no second check-and-apply, no discard)', async ({ page }) => {
  await reset(page, { caps: true, taskPolls: 6 });
  const sent = homenetCalls(page);
  const starts: string[] = [];
  page.on('request', (r: Request) => {
    if (!r.url().endsWith('/ubus')) return;
    const b = JSON.parse(r.postData() || '{}');
    if (b.params?.[1] === 'homenet' && String(b.params[2]).startsWith('task_start_')) starts.push(b.params[2]);
  });
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.locator('label.check-pill', { has: page.locator('input[value="weak"]') }).click();
  await page.click('#btnValidateApply');
  await page.check('#chkSpofAck');
  const finish = await controlTimers(page,[1000,1000,1000,1000,1000]);
  await page.click('#vaApplyNow');
  await expect(page.locator('#modalHost')).toBeEmpty();
  await expect(page.locator('#btnValidateApply')).toBeDisabled();
  await expect(page.locator('#btnDiscardDraft')).toBeDisabled();
  await expect(page.locator('#dirtyBarHost')).toContainText('正在生效');
  await page.locator('#btnValidateApply').click({ force: true });
  await expect(page.locator('#modalHost')).toBeEmpty();
  await finish();
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  const counts = new Map();
  for (const {p} of sent.filter(x=>x.m==='task_status')) counts.set(p.task_id,(counts.get(p.task_id)||0)+1);
  expect([...counts.values()]).toEqual([6,6]);
  expect(starts).toEqual(['task_start_sync','task_start_apply']);
  expect(starts.filter((m) => m === 'task_start_apply')).toHaveLength(1);
  await expect(page.locator('#dirtyBarHost')).toBeEmpty(); /* applied: no pending changes left */
});

test('partial subscription snapshots keep healthy counts and label the cached row until recovery', async ({ page }) => {
  await page.clock.install();
  await reset(page, { caps: true, subStatus: 'partial' });
  const calls = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  const first = page.locator('#subSt_s1'), second = page.locator('#subSt_s2');
  const tick = async (mode: string) => {
    await page.request.post('/__ctl/substatus', { data: {mode} });
    await pollSubscriptionOnce(page);
  };
  await expect(first).toContainText('节点 90（在线 80）');
  await expect(second).toContainText('状态不完整');
  await expect(second).not.toContainText(/上次缓存|没有节点|尚未生效|控制器不可达/);
  await tick('ok');
  await expect(second).toContainText('节点 117（在线 114）');
  await tick('partial');
  await expect(first).toContainText('节点 92（在线 85）');
  await expect(first).not.toContainText('上次缓存');
  await expect(second).toContainText('上次缓存');
  await expect(second).toContainText('节点 117（在线 114）');
  await tick('both');
  await expect(first).toContainText('上次缓存');
  await expect(second).toContainText('上次缓存');
  await tick('ok');
  await expect(first).not.toContainText('上次缓存');
  await expect(second).not.toContainText('上次缓存');
  expect(calls.some(x=>/^task_start|intent_set|secret_set/.test(x.m)||x.p.dns_probe)).toBe(false);
});

test('lost controller labels cached counts and clears region evidence on the first failure', async ({page})=>{
  await page.clock.install();
  await reset(page,{caps:true});
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  await page.click('#mediaGroup summary');
  await page.click('[data-media=youtube]');
  await page.selectOption('#exitAdd','sub:s1');
  const jp=page.locator('#exitRegion option[value=JP]'), de=page.locator('#exitRegion option[value=DE]');
  const row=page.locator('#subSt_s1');
  await expect(jp).toContainText('9/10');
  await expect(de).toBeDisabled();
  for(const mode of ['down','error','ok']){
    await page.request.post('/__ctl/substatus',{data:{mode}});
    await pollSubscriptionOnce(page);
    if(mode!=='ok'){
      await expect(row).toContainText(/内核状态读取失败 · 上次缓存 \d\d:\d\d/);
      await expect(jp).not.toContainText('9/10');
      await expect(de).toBeEnabled();
    }else{
      await expect(row).not.toContainText('上次缓存');
      await expect(jp).toContainText('9/10');
      await expect(de).toBeDisabled();
    }
  }
  expect(calls.some(x=>/^task_start|intent_set|secret_set/.test(x.m)||x.p.dns_probe)).toBe(false);
});

test('invalid subscription response is distinct from an unreachable controller', async ({page}) => {
  await reset(page, {caps:true, subStatus:'invalid'});
  await login(page, {hash:'#/routes'});
  await expect(page.locator('#subSt_s1')).toContainText('状态不完整');
  await expect(page.locator('#subSt_s1')).not.toContainText('控制器不可达');
});

test('one unreadable poll answer does not stop the refresh', async ({ page }) => {
  await page.clock.install();
  await reset(page, { caps: true, subStatus: 'down' });
  await login(page, { hash: '#/routes' });
  await page.clock.runFor(10);
  const line = page.locator('#subSt_s1');
  await expect(line).toContainText('状态暂不可读');
  await pollSubscriptionOnce(page);
  await expect(line).toContainText('状态暂不可读');
  await page.request.post('/__ctl/substatus', { data: { mode: 'ok' } });
  await pollSubscriptionOnce(page);
  await expect(line).toContainText('节点 92（在线 85）');
});

test('a failed first status read recovers on the next poll', async ({ page }) => {
  await page.clock.install();
  await reset(page, { caps: true, subStatus: 'error' });
  await login(page, { hash: '#/routes' });
  await page.clock.runFor(10);
  const line = page.locator('#subSt_s1');
  await expect(line).toContainText('状态暂不可读');    // the row stays, so it can fill in later
  const before = await subPolls(page);
  await page.request.post('/__ctl/substatus', { data: { mode: 'ok' } });
  await page.clock.runFor(46000);
  await expect.poll(() => subPolls(page)).toBeGreaterThan(before);
  await expect(line).toContainText('节点 92（在线 85）');
});

test('logging out and back in keeps the poll running', async ({ page }) => {
  await page.clock.install();
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await page.clock.runFor(10);
  const line = page.locator('#subSt_s1');
  await expect(line).toContainText('节点 90（在线 80）');
  await logout(page);
  await expect(page.locator('#inpPass')).toBeVisible();
  await page.fill('#inpPass', PASS);
  await page.click('#btnLogin');
  await expect(page.locator('#viewHost .stack')).toBeVisible();
  await page.clock.runFor(10);
  const before = await subPolls(page);
  await page.request.post('/__ctl/substatus', { data: { mode: 'ok' } });
  await page.clock.runFor(46000);                     // the poll must be running again
  await expect.poll(() => subPolls(page)).toBeGreaterThan(before);
  await expect(line).toContainText('节点 92（在线 85）');
});

test('the subscription status refreshes on its own while the page stays open', async ({ page }) => {
  await page.clock.install();
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await page.clock.runFor(10);                        // let the boot timer settle under the mocked clock
  const line = page.locator('#subSt_s1');
  await expect(line).toContainText('节点 90（在线 80）');
  await page.request.post('/__ctl/substatus');       // the core now knows newer numbers
  await page.clock.runFor(46000);                    // one poll tick
  await expect(line).toContainText('节点 92（在线 85）');
  await expect(line).toContainText('更新于');
  const st = (await (await page.request.get('/__ctl/state')).json()) as { counts: Record<string, number> };
  expect(st.counts.task_start_sub_update || 0, 'the poll must not start a task').toBe(0);
});

test('subscription poll pauses after 4 min without user activity and wakes on interaction', async ({ page }) => {
  await page.clock.install();
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await page.clock.runFor(10);
  await page.clock.runFor(241000);                   // cross the 4-min idle cutoff without any interaction
  await new Promise((r) => setTimeout(r, 60));       // let the 225 s tick settle
  const idleBase = await subPolls(page);
  await page.request.post('/__ctl/substatus');       // newer numbers exist on the core
  await page.clock.runFor(95000);                    // two more 45 s ticks pass while unattended
  await new Promise((r) => setTimeout(r, 60));
  expect(await subPolls(page), 'unattended tab must stop keeping the rpcd session alive').toBe(idleBase);
  await expect(page.locator('#subSt_s1')).toContainText('节点 90（在线 80）');
  await page.locator('#viewHost').dispatchEvent('pointerdown');  // user returns and touches the page
  await expect.poll(() => subPolls(page)).toBeGreaterThan(idleBase);
  await expect(page.locator('#subSt_s1')).toContainText('节点 92（在线 85）');
});

test('returning to a tab hidden for over 4 min refreshes immediately without clicking', async ({ page }) => {
  await page.clock.install();
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await page.clock.runFor(10);
  await page.evaluate(() => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => true });
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await page.clock.runFor(300000);                   // hidden for 5 min (> 4-min idle cutoff)
  await new Promise((r) => setTimeout(r, 60));
  const hiddenBase = await subPolls(page);
  await page.request.post('/__ctl/substatus');
  await page.evaluate(() => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => false });
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await expect.poll(() => subPolls(page)).toBeGreaterThan(hiddenBase);
  await expect(page.locator('#subSt_s1')).toContainText('节点 92（在线 85）');
  const afterWake = await subPolls(page);
  await page.clock.runFor(46000);                    // periodic ticks also resume in the fresh active window
  await expect.poll(() => subPolls(page)).toBeGreaterThan(afterWake);
});

test('a late E_AUTH from an older session poll cannot disable polling in the new session', async ({ page }) => {
  await page.clock.install();
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await page.clock.runFor(10);
  let holdNext = true;
  let heldSeen!: () => void;
  let releaseHeld!: () => void;
  const heldReady = new Promise<void>((r) => { heldSeen = r; });
  const releaseGate = new Promise<void>((r) => { releaseHeld = r; });
  await page.route('**/ubus', async (route) => {
    const b = JSON.parse(route.request().postData() || '{}');
    if (holdNext && b.params?.[1] === 'homenet' && b.params?.[2] === 'sub_status') {
      holdNext = false;
      heldSeen();
      await releaseGate;
    }
    await route.continue();
  });
  await page.clock.runFor(46000);                    // start an in-flight poll under session 1
  await heldReady;
  await logout(page);                    // destroys session 1 on rpcd
  await expect(page.locator('#inpPass')).toBeVisible();
  await page.fill('#inpPass', PASS);
  await page.click('#btnLogin');                     // logs in as session 2 and restarts polling
  await expect(page.locator('#viewHost .stack')).toBeVisible();
  await page.clock.runFor(10);
  releaseHeld();                                     // now the old session-1 poll returns -32002 -> E_AUTH
  await new Promise((r) => setTimeout(r, 80));
  const before = await subPolls(page);
  await page.request.post('/__ctl/substatus');
  await page.clock.runFor(46000);                    // session-2 polling must still be alive
  await expect.poll(() => subPolls(page)).toBeGreaterThan(before);
  await expect(page.locator('#subSt_s1')).toContainText('节点 92（在线 85）');
});

test('an expired session during background subscription polling does not pop re-login until user acts', async ({ page }) => {
  await page.clock.install();
  await reset(page, { caps: true });
  let subReqs = 0;
  page.on('request', (r: Request) => {
    if (!r.url().endsWith('/ubus')) return;
    const b = JSON.parse(r.postData() || '{}');
    if (b.params?.[1] === 'homenet' && b.params?.[2] === 'sub_status') subReqs++;
  });
  await login(page, { hash: '#/routes' });
  await page.clock.runFor(10);
  await page.request.post('/__ctl/expire');
  const before = subReqs;
  await page.clock.runFor(46000);                    // background poll hits -32002 silently
  await expect.poll(() => subReqs).toBe(before + 1);
  await new Promise((r) => setTimeout(r, 60));
  await expect(page.locator('#authHost')).toBeEmpty();
  await page.clock.runFor(46000);                    // does not hammer ubus once known expired
  await new Promise((r) => setTimeout(r, 60));
  expect(subReqs).toBe(before + 1);
  await page.evaluate(() => { location.hash = '#/overview'; });
  await expect(page.locator('#viewHost')).not.toContainText('请先登录以读取路由器状态');
  await page.evaluate(() => { location.hash = '#/routes'; });
  await openSection(page,'sourcePanel');
  await page.locator('.btn-sub-update[data-id="s1"]').click();   // real user action prompts re-login
  await expect(page.locator('#authHost')).toContainText('会话已过期');
  await page.fill('#inpPass', PASS);
  await page.click('#btnLogin');
  await expect(page.locator('#authHost')).toBeEmpty();
});
test('subscription status per row (nodes, update time, traffic, expiry warnings) and 立即更新 through a task', async ({ page }) => {
  // Match the subscription snapshot date used by the stub.
  await page.clock.setFixedTime(new Date('2026-12-06T14:05:00Z'));
  await reset(page, { caps: true });
  const sent: Array<{ m: string; p: Record<string, unknown> }> = [];
  page.on('request', (r: Request) => {
    if (!r.url().endsWith('/ubus')) return;
    const b = JSON.parse(r.postData() || '{}');
    if (b.params?.[1] === 'homenet') sent.push({ m: b.params[2], p: b.params[3] });
  });
  await login(page, { hash: '#/routes' });
  await expect(page.locator('#subSt_s1')).toContainText('节点 90（在线 80）');
  await expect(page.locator('#subSt_s1')).toContainText('已用 12.2 GB / 1000 GB');
  await expect(page.locator('#subSt_s1 .pill')).toHaveCount(0);
  await expect(page.locator('#subSt_s2')).toContainText('5 天后到期');
  await expect(page.locator('#subSt_s2')).toContainText('流量即将用完');
  await openSection(page,'sourcePanel');
  await page.click('.btn-sub-update[data-id="s1"]');
  await expect(page.locator('.btn-sub-update[data-id="s2"]')).toBeDisabled();
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  await expect(page.locator('#subSt_s1')).toContainText('节点 92（在线 85）');
  await expect(page.locator('#subSt_s1')).toContainText('新增 5 · 移出 3');
  const start = sent.filter((x) => x.m === 'task_start_sub_update');
  expect(start).toHaveLength(1);
  expect(start[0].p).toEqual({ sub: 's1' });
  expect(sent.some((x) => x.m === 'intent_set')).toBe(false); /* nothing saved: no draft change */
});

test('subscription status unavailable / update failure keep the console usable', async ({ page }) => {
  await reset(page, { caps: true, subStatus: 'down', subUpdateFail: true });
  await login(page, { hash: '#/routes' });
  await expect(page.locator('#subSt_s1')).toContainText('状态暂不可读');
  await openSection(page,'sourcePanel');
  await page.click('.btn-sub-update[data-id="s1"]');
  await expect(page.locator('.task-banner.fail')).toBeVisible();
  await expect(page.locator('#toastHost')).toContainText('订阅更新失败');
});

test('discover existing nodes on a VPS (one-time PAT); they appear in the node list and import from there', async ({ page }) => {
  await reset(page, { caps: true });
  const sent: Array<{ m: string; p: Record<string, unknown> }> = [];
  page.on('request', (r: Request) => {
    if (!r.url().endsWith('/ubus')) return;
    const b = JSON.parse(r.postData() || '{}');
    if (b.params?.[1] === 'homenet') sent.push({ m: b.params[2], p: b.params[3] });
  });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await page.click('.btn-disc[data-id="7"]');
  await expect(page.locator('#dsGo')).toBeDisabled();
  await page.selectOption('#dsRegion', 'JP');
  await page.fill('#dsPat', 'nzp_' + 'abcdefghijklmnop0123');
  await page.click('#dsGo');
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  const start = sent.find((x) => x.m === 'task_start_vps_discover')!;
  expect(start.p).toEqual({ vps_id: 7, region: 'JP', deploy_pat: 'nzp_' + 'abcdefghijklmnop0123' });
  await expect(page.locator('.disc-list, .btn-disc-imp')).toHaveCount(0); /* no separate list */
  await page.click('.btn-mn-imp[data-name="ex_vr_9443"]');
  const imp = sent.find((x) => x.m === 'nezha_import')!;
  expect(imp.p).toEqual({ vps_id: 7, nodes: ['ex_vr_9443'], source: 'discovered' });
  expect(sent.some((x) => x.m === 'task_start_apply')).toBe(false); /* importing never applies */
});
async function nodeCalls(page: Page) {
  const sent: Array<{ m: string; p: Record<string, unknown> }> = [];
  page.on('request', (r: Request) => {
    if (!r.url().endsWith('/ubus')) return;
    const b = JSON.parse(r.postData() || '{}');
    if (b.params?.[1] === 'homenet') sent.push({ m: b.params[2], p: b.params[3] });
  });
  return sent;
}
const NPAT = 'nzp_' + 'abcdefghijklmnop0123';

test('one node list: every source with its actions; new node form comes from the VPS (method + protocol + typed fields)', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = await nodeCalls(page);
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await expect(page.locator('.mn-row')).toHaveCount(4);
  await expect(page.locator('.mn-row[data-name="r1"]')).toContainText('Docker');
  await expect(page.locator('.mn-row[data-name="ws1"]')).toContainText('宿主机');
  await expect(page.locator('.mn-row[data-name="ex_vr_9443"]')).toContainText('第三方');
  await expect(page.locator('.btn-dep, .btn-cln, .disc-list, #dGo')).toHaveCount(0); /* the old deploy / cleanup UI is gone */
  // host method: only its protocols, port required
  await page.click('.btn-mn-add[data-id="7"]');
  await page.selectOption('#mnMethod', '1');
  expect(await page.locator('#mnProto option').allTextContents()).toEqual(['Hysteria2']);
  await page.fill('#mnF_name', 'h9');
  await page.fill('#mnPat', NPAT);
  await page.click('#mnGo');
  await expect(page.locator('#mnErr')).toContainText('端口');
  await page.fill('#mnF_port', '8443');
  await page.click('#mnGo');
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  const call = sent.filter((x) => x.m === 'task_start_vps_nodes').pop()!;
  expect(call.p).toEqual({ vps_id: 7, action: 'add', options: { method: 'host', proto: 'hysteria2', name: 'h9', region: 'US', port: '8443' }, deploy_pat: NPAT });
  await expect(page.locator('.mn-row')).toHaveCount(5);
  expect(sent.some((x) => x.m === 'task_start_apply')).toBe(false);
});

test('third-party node: edit warns about the whole group, takes it over first; delete disables the group; restore', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = await nodeCalls(page);
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await page.click('.btn-mn-act[data-name="ex_vr_9443"][data-act="edit"]');
  await expect(page.locator('.modal-card .notice')).toContainText('不是 HomeNet 部署的节点');
  await expect(page.locator('.modal-card .notice')).toContainText('ex_vm_38080');
  await page.fill('#mnE_port', '9444');
  await page.fill('#mnPat', NPAT);
  await page.click('#mnGo');
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  let call = sent.filter((x) => x.m === 'task_start_vps_nodes').pop()!;
  expect(call.p).toEqual({ vps_id: 7, action: 'edit', options: { name: 'ex_vr_9443', port: '9444' }, deploy_pat: NPAT });
  await expect(page.locator('.mn-row[data-name="ex_vm_38080"]')).toContainText('Docker');
  // restore the group, then delete (= disable) it
  await page.click('.mn-row[data-name="ex_vm_38080"] .rowMore > summary');
  await page.click('.btn-mn-act[data-name="ex_vm_38080"][data-act="restore"]');
  await page.fill('#mnPat', NPAT);
  await page.click('#mnGo');
  await expect(page.locator('.mn-row[data-name="ex_vm_38080"]')).toContainText('第三方');
  await page.click('.mn-row[data-name="ex_vm_38080"] .rowMore > summary');
  await page.click('.btn-mn-act[data-name="ex_vm_38080"][data-act="remove"]');
  await expect(page.locator('.modal-card .notice')).toContainText('不删除任何文件');
  await page.fill('#mnPat', NPAT);
  await page.click('#mnGo');
  call = sent.filter((x) => x.m === 'task_start_vps_nodes').pop()!;
  expect(call.p).toEqual({ vps_id: 7, action: 'remove', options: { name: 'ex_vm_38080' }, deploy_pat: NPAT });
  await expect(page.locator('.mn-row[data-name="ex_vr_9443"]')).toContainText('已停用');
  await expect(page.locator('.mn-row[data-name="ex_vr_9443"] .btn-mn-act')).toHaveText(['还原']);
  await expect(page.locator('.mn-row[data-name="ex_vr_9443"] button[disabled]').first()).toHaveAttribute('title', '已停用，先还原');
  // import a discovered node from the same list
  await page.click('.btn-mn-imp[data-name="ws1"]');
  const imp = sent.filter((x) => x.m === 'nezha_import').pop()!;
  expect(imp.p).toEqual({ vps_id: 7, nodes: ['ws1'] });
});

test('node edit: region stays unless chosen, empty edit starts nothing, ports match the router', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = await nodeCalls(page);
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  const starts = () => sent.filter((x) => x.m === 'task_start_vps_nodes').length;

  // a port-only edit must not submit the region (the form defaults to "keep")
  let before = starts();
  await page.click('.btn-mn-act[data-name="ex_vr_9443"][data-act="edit"]');
  await expect(page.locator('#mnE_region option').first()).toHaveText('保持原地区');
  await page.fill('#mnE_port', '9444');
  await page.fill('#mnPat', NPAT);
  await page.click('#mnGo');
  await expect.poll(starts).toBe(before + 1);
  let call = sent.filter((x) => x.m === 'task_start_vps_nodes').pop()!;
  expect(call.p).toMatchObject({ action: 'edit', options: { name: 'ex_vr_9443', port: '9444' } });
  expect(call.p.options).not.toHaveProperty('region');
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  await page.click('#btnDismissTask');

  // an untouched edit submits nothing at all
  before = starts();
  await page.click('.btn-mn-act[data-name="ex_vr_9443"][data-act="edit"]');
  await page.fill('#mnPat', NPAT);
  await page.click('#mnGo');
  await expect(page.locator('#mnErr')).toContainText('没有要修改的内容');
  expect(starts()).toBe(before);
  await page.click('.modal-card .modal-close');

  // an explicitly chosen region is sent
  before = starts();
  await page.click('.btn-mn-act[data-name="ex_vr_9443"][data-act="edit"]');
  await page.selectOption('#mnE_region', 'US');
  await page.fill('#mnPat', NPAT);
  await page.click('#mnGo');
  await expect.poll(starts).toBe(before + 1);
  call = sent.filter((x) => x.m === 'task_start_vps_nodes').pop()!;
  expect(call.p.options).toEqual({ name: 'ex_vr_9443', region: 'US' });
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  await page.click('#btnDismissTask');

  // ports: only 443 or 1024-65535 pass the dialog, and the value is kept for correction
  before = starts();
  await page.click('.btn-mn-act[data-name="ex_vr_9443"][data-act="edit"]');
  for (const bad of ['1000', '1023', '65536', '99999', '8443.5', '0443', '1e4', '0x1bb']) {
    await page.fill('#mnE_port', bad);
    await page.fill('#mnPat', NPAT);
    await page.click('#mnGo');
    await expect(page.locator('#mnErr')).toContainText('443 或 1024');
    await expect(page.locator('#mnE_port')).toHaveValue(bad);
  }
  expect(starts()).toBe(before);
  await page.fill('#mnE_port', '1024');
  await page.click('#mnGo');
  await expect.poll(starts).toBe(before + 1);
  call = sent.filter((x) => x.m === 'task_start_vps_nodes').pop()!;
  expect(call.p.options).toEqual({ name: 'ex_vr_9443', port: '1024' });
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  expect(starts()).toBe(3);
});

for(const lang of ['zh','en'])test('Task slot: a busy node edit keeps the new fields, clears the one-time token and requires a fresh submit · '+lang,async({page})=>{
  const en=lang==='en';
  await reset(page,{caps:true,taskPolls:1});
  const calls=await nodeCalls(page),gate=rpcGate();
  await login(page,{hash:'#/maintenance'});
  await preference(page,'#selLang',lang);
  await page.click('[data-section=maintNodes]');
  const edit=page.locator('.btn-mn-act[data-name="ex_vr_9443"][data-act="edit"]');
  const starts=()=>calls.filter(x=>x.m==='task_start_vps_nodes');
  await page.route('**/ubus',async route=>{
    if(route.request().postDataJSON().params?.[2] !== (en?'task_start_vps_nodes':'task_status'))return route.continue();
    const response=await route.fetch();
    await gate.pause();
    await route.fulfill({response});
  });
  try{
    await edit.click();await page.fill('#mnE_port','9444');
    await page.fill('#mnPat',NPAT);await page.click('#mnGo');
    await gate.entered;
    await edit.click();await page.selectOption('#mnE_region','US');
    await page.fill('#mnPat',NPAT);await page.click('#mnGo');
    await expect(page.locator('#mnErr')).toContainText(en?'When it finishes':'任务完成后');
    await expect(page.locator('#mnE_region')).toHaveValue('US');
    await expect(page.locator('#mnPat')).toHaveValue('');
    await expect(page.locator('#mnGo')).toBeDisabled();
    gate.release();
    await expect(page.locator('.task-banner.ok')).toBeVisible();
    expect(starts()).toHaveLength(1);
    await page.fill('#mnPat',NPAT);await page.click('#mnGo');
    await expect.poll(()=>starts().length).toBe(2);
    expect(starts()[1].p.options).toEqual({name:'ex_vr_9443',region:'US'});
  }finally{gate.release();}
});

test('VPS removal buttons name the three consequences', async ({ page }) => {
  await reset(page, { caps: true, disabledNode: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  const removeBtn = (name: string) => page.locator(`.mn-row[data-name="${name}"] .btn-mn-act[data-act="remove"]`);
  await expect(removeBtn('r1'), 'docker node').toHaveText('删除节点');
  await expect(removeBtn('ws1'), 'host node').toHaveText('删除节点');
  await expect(removeBtn('ex_vr_9443'), 'third-party node').toHaveText('停用服务／整组');
  await expect(removeBtn('k2'), 'disabled record').toHaveText('移除记录');
  await page.click('.mn-row[data-name="ex_vr_9443"] .rowMore > summary');
  await removeBtn('ex_vr_9443').click();
  await expect(page.locator('#modalTitle')).toContainText('停用服务／整组 ex_vr_9443');
  await page.click('.modal-card .modal-close');
  await page.click('.mn-row[data-name="k2"] .rowMore > summary');
  await removeBtn('k2').click();
  await expect(page.locator('#modalTitle')).toContainText('移除记录 k2');
  await page.click('.modal-card .modal-close');
  await page.click('.mn-row[data-name="ws1"] .rowMore > summary');
  await removeBtn('ws1').click();
  await expect(page.locator('.modal-card .notice')).toContainText('仍在落地池中的会保留并提示');
});

test('subscription status keeps the last numbers and says when they were read after two failures', async ({ page }) => {
  await page.clock.install();
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await page.clock.runFor(10);
  await expect(page.locator('#subSt_s1')).toContainText('节点 90（在线 80）');
  await page.request.post('/__ctl/substatus', { data: { mode: 'down' } });
  await pollSubscriptionOnce(page);
  await expect(page.locator('#subSt_s1')).toContainText('上次缓存');
  await openSection(page,'sourcePanel');
  await expect(page.locator('#subStale')).toBeHidden();
  await pollSubscriptionOnce(page);
  await expect(page.locator('#subSt_s1')).toContainText('节点 90（在线 80）');
  await expect(page.locator('#subStale')).toBeVisible();
  await expect(page.locator('#subStale')).toContainText('读取的状态');
  await page.evaluate(() => { location.hash = '#/overview'; });
  await expect(page.locator('#subStale')).toHaveCount(0);
  await page.evaluate(() => { location.hash = '#/routes'; });
  await expect(page.locator('#subStale'), 'stale hint survives a routes re-render').toBeVisible();
  await expect(page.locator('#subStale')).toContainText('读取的状态');
  // Task completion refreshes the entire console, including the unavailable subscription data.
  await page.evaluate(() => (window as any).HomeNetUI.refreshAfterTask());
  await expect(page.locator('#subSt_s1')).toContainText('节点 90（在线 80）');
  await expect(page.locator('#subStale')).toBeVisible();
  await page.request.post('/__ctl/substatus', { data: { mode: 'ok' } });
  await pollSubscriptionOnce(page);
  await expect(page.locator('#subStale')).toBeHidden();
  await expect(page.locator('#subSt_s1')).not.toContainText('上次缓存');
  await expect(page.locator('#subSt_s1')).toContainText('节点 92（在线 85）');
});

test('initial unavailable subscription status never shows a fake last-read timestamp', async ({ page }) => {
  await page.clock.install();
  await reset(page, { caps: true, subStatus: 'down' });
  await login(page, { hash: '#/routes' });
  await page.clock.runFor(10);
  await expect(page.locator('#subSt_s1')).toContainText('状态暂不可读');
  await pollSubscriptionOnce(page);
  await expect(page.locator('#subStale')).toBeHidden();
  await pollSubscriptionOnce(page);
  await expect(page.locator('#subSt_s1')).toContainText('状态暂不可读');
  await expect(page.locator('#subStale')).toBeHidden();
});

test('VPS status unknown is not offline; without a node list the known nodes are listed and importable', async ({ page }) => {
  await reset(page, { caps: true, vps9: true });
  const sent = await nodeCalls(page);
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  const row9 = page.locator('.vps-row', { has: page.locator('text=#9') });
  await expect(row9).toContainText('状态未知');
  await expect(row9).toContainText('面板或 agent 拒绝读取文件');
  await expect(page.locator('.vps-row', { has: page.locator('text=#8') })).toContainText('离线');
  await expect(row9.locator('.mn-row')).toHaveCount(2);
  await expect(row9.locator('.mn-row[data-name="hk1"]')).toContainText('已导入');
  await row9.locator('.btn-mn-imp[data-name="ex_vr_443"]').click();
  const imp = sent.filter((x) => x.m === 'nezha_import').pop()!;
  expect(imp.p).toEqual({ vps_id: 9, nodes: ['ex_vr_443'], source: 'discovered' });
});
test('the overview shows the detected proxy core (release / Smart alpha)', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page);
  await expect(page.locator('#viewHost')).toContainText('Mihomo v1.19.34（正式版）');
  await reset(page, { caps: true, core: 'alpha_smart' });
  await page.reload();
  await login(page);
  await expect(page.locator('#viewHost')).toContainText('Mihomo Smart 测试版（版本号未知）');
});

test('a VPS without a node list: new node reads the forms first (list with the one-time PAT), then opens the form', async ({ page }) => {
  await reset(page, { caps: true, vps9: true });
  const sent = await nodeCalls(page);
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await page.locator('.btn-mn-add[data-id="9"]').click();
  await expect(page.locator('.modal-card')).toContainText('还没有运行过节点管理');
  await page.fill('#mnPat', 'nzp_' + 'a'.repeat(24));
  await page.click('#mnGo');
  await expect.poll(() => sent.filter((x) => x.m === 'task_start_vps_nodes').length).toBe(1);
  const t = sent.find((x) => x.m === 'task_start_vps_nodes')!;
  expect([t.p.vps_id, t.p.action, JSON.stringify(t.p.options)]).toEqual([9, 'list', '{}']);
  await expect(page.locator('#mnMethod')).toBeVisible({ timeout: 15000 });
  await expect(page.locator('#mnMethod option')).toHaveCount(2);
});

test('Nezha pull warnings, sync failures and old results remain distinct',async({page})=>{
  await reset(page,{caps:true,checkUpgrade:true});
  const sent = await nodeCalls(page);
  await page.route('**/ubus',async route=>{
    const method=route.request().postDataJSON().params?.[2];
    if (!['nezha_status','task_status'].includes(method)) return route.continue();
    const response=await route.fetch(),json=await response.json(),data=json.result[1];
    if (method==='nezha_status') {
      data.warnings=['pat_file_write','pat_scope_extra_servers','pat_scope_excessive','pat_scope_unknown','DO_NOT_RENDER'].map(code=>({code}));
      Object.assign(data.vps[0], {reason:'node_status_missing_read',export_fresh:false});
    } else if (data.result?.action==='upgrade') {
      Object.assign(data.result,{router_synced:false,router_sync_stage:'export',router_sync_reason:'missing_write'});
    }
    await route.fulfill({response,json});
  });
  await login(page,{hash:'#/maintenance'});
  await page.click('[data-section=maintNodes]');
  const card=page.locator('#cardNodes');
  await expect(card.locator('.notice:not(.amber)')).toContainText('读文件所需的写权限已启用');
  for (const label of ['令牌权限过高','令牌权限未确认','令牌可访问白名单外的服务器','缺少 nezha:server:read']) await expect(card).toContainText(label);
  await expect(card).not.toContainText('DO_NOT_RENDER');
  const states=await page.evaluate(()=>{
    const ui=(window as any).HomeNetUI;
    return [ui.syncState({}),ui.syncState({router_synced:true}),ui.syncState({router_synced:false,router_sync_reason:'DO_NOT_RENDER'}),
      ui.panelReason('fs_read_missing_write'),ui.panelReason('fs_read_tool_error'),ui.panelReason('server_list_missing_inventory')];
  });
  expect(states).toEqual(['同步未确认','路由器已同步','未同步 · 原因未知','缺少 nezha:server:write','面板或 agent 拒绝读取文件','缺少 nezha:inventory:read']);
  await page.locator('.btn-mn-up').first().click();
  await page.fill('#mnPat',NPAT);
  await page.click('#mnGo');
  const note=page.locator('#taskNote');
  await expect(note).toContainText('未同步 · 导出文件 · 缺少 nezha:server:write',{timeout:15000});
  await expect(note).toContainText('请点「立即拉取状态」，不要重复部署');
  await expect(note).not.toContainText('路由器已同步');
  await preference(page,'#selLang','en');
  await expect(note).toContainText('Missing nezha:server:write');
  await expect(note).toContainText('do not redeploy');
  expect(sent.filter(x=>x.m==='task_start_vps_nodes')).toHaveLength(1);
});

test('upgrade checks distinguish process, certificate, incomplete results and router sync',async({page})=>{
  await reset(page,{caps:true,checkUpgrade:true});
  await login(page,{hash:'#/maintenance'});
  await page.click('[data-section=maintNodes]');
  await page.locator('.btn-mn-up').first().click();
  await page.fill('#mnPat','nzp_'+'a'.repeat(24));
  await page.click('#mnGo');
  const note=page.locator('#taskNote');
  await expect(note).toContainText('r1 · 已升级 · 节点进程运行中 · 证书未过期',{timeout:15000});
  await expect(note).toContainText('h1 · 已回滚 · 节点未正常运行 · 请核对证书有效期及续期结果');
  await expect(note).toContainText('s1 · 已升级 · 节点状态未确认');
  await expect(note).toContainText('路由器已同步 · 公网连通性待实测');
  await expect(note).toHaveClass(/amber/);
});

test('an upgrade whose rollback failed is a failure that names the node', async ({ page }) => {
  await reset(page, { caps: true, upgradeRollbackFailed: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  const up = page.locator('.btn-mn-up').first();
  await up.click();
  await page.fill('#mnPat', 'nzp_' + 'a'.repeat(24));
  await page.click('#mnGo');
  await expect(page.locator('#toastHost')).toContainText('h1 升级失败且没能回到原版本', { timeout: 15000 });
  await expect(page.locator('#toastHost')).not.toContainText('升级内核完成');
});

/* Route editor and task status */
test('task banner: indeterminate bar while running (no percent), elapsed and the end state after', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await page.click('#btnPull');
  const banner = page.locator('.task-banner');
  await expect(banner).toBeVisible();
  await expect(page.locator('.task-progress-fill')).toHaveCount(1);
  expect(await page.locator('.task-progress-fill').getAttribute('style')).toBeNull();   // no width = no fake percent
  await expect(banner).toHaveClass(/\bok\b/, { timeout: 15000 });
  await expect(banner).toHaveAttribute('data-wire', 'succeeded');
  await expect(page.locator('.task-progress-fill')).toHaveCount(0);
  await expect(page.locator('.task-phase')).toContainText('完成');
});

test('runNodes: the toast stays, the conclusions also stay in the banner until it is closed', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await page.click('.btn-mn-add[data-id="7"]');
  await page.fill('#mnF_name', 'n7');
  await page.fill('#mnF_sni', 'www.example.com');
  await page.fill('#mnPat', 'nzp_' + 'a'.repeat(24));
  await page.click('#mnGo');
  await expect(page.locator('#toastHost')).toContainText('请放行 443/tcp', { timeout: 15000 });
  await expect(page.locator('#taskNote')).toContainText('请放行 443/tcp');
  await expect(page.locator('#taskNote')).toHaveClass(/green/);
  await page.waitForTimeout(6000);                                    // toasts go, the note stays
  await expect(page.locator('#taskNote')).toBeVisible();
  await page.click('#btnDismissTask');
  await expect(page.locator('#taskNote')).toHaveCount(0);
});

test('runNodes: an upgrade whose rollback failed is a red note naming the node', async ({ page }) => {
  await reset(page, { caps: true, upgradeRollbackFailed: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await page.locator('.btn-mn-up').first().click();
  await page.fill('#mnPat', 'nzp_' + 'a'.repeat(24));
  await page.click('#mnGo');
  await expect(page.locator('#toastHost')).toContainText('h1 升级失败且没能回到原版本', { timeout: 15000 });
  await expect(page.locator('#taskNote')).toHaveClass(/red/);
  await expect(page.locator('#taskNote li.bad')).toContainText('h1 升级失败且没能回到原版本');
  await expect(page.locator('.task-banner')).toHaveClass(/\bfail\b/);
});

test('node rows: meta left, actions right; cleanup_failed is red; 390px wraps without overflow', async ({ page }) => {
  await reset(page, { caps: true, cleanupFailed: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  const k1 = page.locator('.mn-row[data-name="k1"]');
  await expect(k1.locator('.mn-meta .pill').first()).toHaveText('清理未完成');
  await expect(k1.locator('.mn-meta .pill').first()).toHaveClass(/red/);
  await expect(page.locator('.mn-row[data-name="r1"] .mn-meta .pill').first()).toHaveClass(/green/);
  const meta = await page.locator('.mn-row[data-name="r1"] .mn-meta').boundingBox();
  const btns = await page.locator('.mn-row[data-name="r1"] .mn-btns').boundingBox();
  expect(btns!.x).toBeGreaterThan(meta!.x + meta!.width - 1);
  await page.setViewportSize({ width: 390, height: 900 });
  await noHorizontalOverflow(page);
});

test('new node on a VPS without a list opens the form right after the refresh (no fixed delay)', async ({ page }) => {
  await reset(page, { caps: true, vps9: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await page.locator('.btn-mn-add[data-id="9"]').click();
  await page.fill('#mnPat', 'nzp_' + 'a'.repeat(24));
  await page.click('#mnGo');
  await expect(page.locator('#mnMethod')).toBeVisible({ timeout: 15000 });
  const src = await page.evaluate(() => fetch('/page-vps.js').then((r) => r.text()));
  expect(src).not.toContain('setTimeout');
});

test('maintenance times are formatted; overview memory, audit badge and flow chips', async ({ page }) => {
  await reset(page, { caps: true, memFreeKb: 40 * 1024, audit: 'failwarn' });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await expect(page.locator('#viewHost')).not.toContainText('T00:00');
  await expect(page.locator('#viewHost')).toContainText(/最近拉取 \d{4}-\d{2}-\d{2} \d{2}:\d{2}/);
  await page.goto('/#/overview');
  await expect(page.locator('#memBar')).toHaveClass(/amber/);
  await expect(page.locator('#memNote')).toContainText('48 MiB');
  await expect(page.locator('#auditBadge')).toHaveClass(/red/);
  await expect(page.locator('.flow-chip').first()).toBeVisible();
  for (const c of await page.locator('.flow-chip').all()) expect(await c.evaluate((e) => getComputedStyle(e).whiteSpace)).toBe('nowrap');
  await reset(page, { caps: true, memFreeKb: 20 * 1024 });
  await page.reload();
  await login(page);
  await expect(page.locator('#memBar')).toHaveClass(/red/);
  await page.setViewportSize({ width: 390, height: 900 });
  await noHorizontalOverflow(page);
});

test('routes: traffic bars (amber below 10 % left); the action bar lines up with the content', async ({ page }) => {
  await reset(page, { caps: true, subStatus: true });
  await login(page, { hash: '#/routes' });
  await expect(page.locator('.sub-bar')).toHaveCount(2);
  await expect(page.locator('.sub-bar .bar-fill.amber')).toHaveCount(1);
  await openRoutesMore(page);
  await page.locator('label.check-pill', { has: page.locator('input[value="weak"]') }).click();
  const bar = await page.locator('.dirty-bar').boundingBox();
  const box = await page.locator('.container').first().boundingBox();
  expect(Math.abs(bar!.x - box!.x)).toBeLessThan(30);
  expect(Math.abs(bar!.x + bar!.width - box!.x - box!.width)).toBeLessThan(30);
  /* the page leaves room below the last card for the bar */
  expect(await page.evaluate(() => parseFloat(getComputedStyle(document.querySelector('.container')!).paddingBottom))).toBeGreaterThanOrEqual(90);
});

/* Editor interactions */
test('maintenance focuses on one task, remembers disclosures in memory and keeps recovery accessible', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/maintenance' });
  await expect(page.locator('#cardRefresh')).toBeVisible();
  for (const id of ['#cardNodes','#cardNezha','#cardWeb','#recoveryCard']) await expect(page.locator(id)).toBeHidden();
  await page.click('[data-section=maintNodes]');
  for (const id of ['#cardNodes', '#btnNezhaTop', '#btnPull', '#cardAcme']) await expect(page.locator(id)).toBeVisible();
  for (const id of ['#cardNezha', '#cardCa', '#cardRefresh', '#cardWeb', '#cardSecrets']) await expect(page.locator(id)).toBeHidden();
  await page.click('#nodeMore > summary');
  for (const id of ['#cardNezha', '#cardCa']) await expect(page.locator(id)).toBeVisible();
  await page.click('[data-section=maintSystem]');
  await expect(page.locator('.card-title', { hasText: '快照与回滚' })).toBeVisible();
  await expect(page.locator('#cardWeb')).toBeVisible();
  await expect(page.locator('#cardSecrets')).toBeHidden();
  await page.click('#maintMore > summary');
  await expect(page.locator('#cardSecrets')).toBeVisible();
  await page.goto('/#/overview');
  await page.goto('/#/maintenance');
  await page.click('[data-section=maintSystem]');
  await expect(page.locator('#cardSecrets')).toBeVisible();
  await page.click('[data-section=maintNodes]');
  await expect(page.locator('#cardCa')).toBeVisible();
  const src = await page.evaluate(() => fetch('/page-maintenance.js').then((r) => r.text()));
  expect(src).not.toMatch(/Storage|cookie/);
});

test('"切换为纯自建" asks first: cancel keeps the draft, confirm clears the subscriptions', async ({ page }) => {
  await reset(page);
  await login(page, { hash: '#/routes' });
  const subs = await page.locator('.btn-del-ap').count();
  expect(subs).toBeGreaterThan(0);
  await openSection(page,'sourcePanel');
  await page.click('#btnPureSelf');
  await expect(page.locator('.modal-card')).toContainText('没有备用订阅。自建节点全部离线时，境外访问会中断。');
  await page.click('#psCancel');
  await expect(page.locator('.modal-card')).toHaveCount(0);
  await expect(page.locator('.btn-del-ap')).toHaveCount(subs);
  await expect(page.locator('#dirtyBarHost')).toBeEmpty();
  await openSection(page,'sourcePanel');
  await page.click('#btnPureSelf');
  await page.click('#psGo');
  await expect(page.locator('.btn-del-ap')).toHaveCount(0);
  await expect(page.locator('#toastHost')).toContainText('已切换为纯自建草稿');
  await expect(page.locator('.dirty-bar')).toBeVisible();
});

test('rule search: no re-render while an IME composes; the final word filters, focus and caret kept', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  for (let i = 0; i < 8; i++) {
    await openRules(page); await page.click('#btnAddRule');
    await page.fill('#ruleValue', 'r' + i + '.example.invalid');
    await page.click('#ruleSave');
  }
  await expect(page.locator('#cardRules .rule-row')).toHaveCount(8);
  const q = page.locator('#ruleQ');
  await expect(q).toBeVisible();
  const before = await page.locator('#ruleQ').elementHandle();
  await q.focus();
  await q.dispatchEvent('compositionstart');
  await page.evaluate(() => { const i = document.getElementById('ruleQ') as HTMLInputElement; i.value = 'ba'; i.dispatchEvent(new InputEvent('input', { isComposing: true, bubbles: true })); });
  expect(await page.evaluate((el) => document.contains(el), before)).toBe(true);   // the field was not re-rendered
  await page.evaluate(() => { const i = document.getElementById('ruleQ') as HTMLInputElement; i.value = 'r1.exam'; i.dispatchEvent(new CompositionEvent('compositionend', { bubbles: true })); });
  await expect(page.locator('#ruleQ')).toHaveValue('r1.exam');
  await expect(page.locator('#cardRules .rule-row')).toHaveCount(1);
  expect(await page.evaluate(() => document.activeElement && document.activeElement.id)).toBe('ruleQ');
  expect(await page.evaluate(() => (document.getElementById('ruleQ') as HTMLInputElement).selectionStart)).toBe(7);
  await page.locator('#ruleQ').fill('');                                    // plain typing still filters at once
  await expect(page.locator('#cardRules .rule-row')).toHaveCount(8);
});

test('client YAML: copy (execCommand, works on plain HTTP) and a local download', async ({ page }) => {
  await reset(page);
  await login(page, { hash: '#/inbound' });
  await page.locator('.btn-exp').first().click();
  await page.click('[data-t="yaml"]');
  await page.evaluate(() => { (window as any).__copied = ''; const o = document.execCommand.bind(document);
    document.execCommand = (c: string) => { if (c === 'copy') { (window as any).__copied = (document.activeElement as HTMLTextAreaElement).value; return true; } return o(c); }; });
  await page.click('#btnCopyYaml');
  await expect(page.locator('#toastHost')).toContainText('已复制 YAML');
  expect(await page.evaluate(() => (window as any).__copied)).toContain('proxies');
  const dl = page.waitForEvent('download');
  await page.click('#btnDlYaml');
  const f = await dl;
  expect(f.suggestedFilename()).toMatch(/^homenet-.+\.yaml$/);
  expect(f.url()).toMatch(/^blob:/);
});

test('dialogs: focus moves in, Tab / Shift+Tab stay inside, Esc closes, focus returns to the opener', async ({ page }) => {
  await reset(page);
  await login(page, { hash: '#/routes' });
  await openSection(page,'sourcePanel');
  await page.focus('#btnPureSelf');
  await page.keyboard.press('Enter');
  await expect(page.locator('.modal-card')).toBeVisible();
  const inside = () => page.evaluate(() => !!document.activeElement && !!document.activeElement.closest('.modal-card'));
  expect(await inside()).toBe(true);
  for (let i = 0; i < 6; i++) { await page.keyboard.press('Tab'); expect(await inside()).toBe(true); }
  for (let i = 0; i < 6; i++) { await page.keyboard.press('Shift+Tab'); expect(await inside()).toBe(true); }
  await page.keyboard.press('Escape');
  await expect(page.locator('.modal-card')).toHaveCount(0);
  expect(await page.evaluate(() => document.activeElement && document.activeElement.id)).toBe('btnPureSelf');
});

for (const lang of ['zh', 'en']) {
  test(`A service row keeps one edit action, pins in More and preserves disabled pins (${lang})`,async({page})=>{
    const en=lang==='en';
    await page.setViewportSize({width:320,height:740});
    await login(page,{theme:en?'dark':'light'});
    await preference(page,'#selLang',lang);
    const calls=homenetCalls(page);
    await page.click('[data-tab=biz]');
    const edit=page.locator('#bzServices [data-edit-svc="openai"]');
    const row=page.locator('.bzSvc').filter({has:page.locator('[data-edit-svc="openai"]')});
    const menu=row.locator('.rowMore > summary');
    const pin=row.locator('[data-pin-svc="openai"]');
    await expect(row.locator('button:visible')).toHaveCount(1);
    await expect(pin).toBeHidden();
    await menu.click();
    await expect(pin).toBeEnabled();
    expect(await row.evaluate(el=>el.scrollWidth<=el.clientWidth)).toBe(true);
    await page.keyboard.press('Escape');
    await expect(pin).toBeHidden();
    await expect(menu).toBeFocused();
    await edit.click();
    await page.check('#bzAssign [value=fixed]');
    await page.selectOption('#bzFixedExit','DIRECT');
    await page.click('#bzSave');
    await expect(edit).toContainText(en?'Manual exit':'手动指定出口');
    await edit.click();
    await page.check('#bzAssign [value=disabled]');
    await page.click('#bzSave');
    await expect(edit).toContainText(en?'Choice retained':'保留指定出口');
    await page.click('#previewChanges');
    await expect(page.locator('#modalBody')).toContainText(en?'No separate route · Choice retained':'不单独分流 · 保留指定出口');
    await page.click('#modalFoot [data-close]');
    await menu.click();
    await expect(pin).toHaveText(en?'Clear choice':'取消指定');
    await pin.click();
    await expect(edit).toContainText(en?'No separate route':'不单独分流');
    await expect(edit).not.toContainText(en?'Choice retained':'保留指定出口');
    await page.click('#btnDiscardDraft');
    await expect(edit).toContainText(en?'Use preset':'跟随预设');
    await page.evaluate(()=>(window as any).HomeNetUI.pendingBusinessPreview());
    expect(calls.filter(x=>x.m==='intent_set').every(x=>x.p.business_review?.mode==='preview')).toBe(true);
  });

  test(`Four basic fields, seven optional settings, visible DNS risk and error focus (${lang})`,async({page})=>{
    const en=lang==='en';
    await page.setViewportSize({width:en?320:390,height:740});
    await login(page,{theme:en?'dark':'light'});
    await preference(page,'#selLang',lang);
    await page.click('[data-tab=biz]');
    await page.click('[data-bzgo=mine]');
    await page.click('#btnNewBiz');
    const panel=page.locator('#bzAdvanced'), summary=panel.locator(':scope > summary');
    const visible=page.locator('#bzEditor input:visible,#bzEditor select:visible');
    await expect(visible).toHaveCount(4);
    await expect(panel).toHaveJSProperty('open',false);
    await page.fill('#bzName','Game QA');
    await page.fill('#bzDomain','game.audit.example');
    await summary.click();
    for(const id of ['Match','Exclude','Layer','Priority','Dns','Strict','DnsPanel']){
      await expect(panel.locator('#bz'+id)).toBeVisible();
    }
    await expect(panel.locator('#bzOptions .field-hint')).toHaveCount(6);
    await expect(panel.locator('#bzDnsPanel')).toContainText(en?'one exact domain':'一个完整域名');
    await page.selectOption('#bzDns','DIRECT');
    await page.fill('#bzPriority','-1');
    await summary.click();
    await expect(page.locator('#bzImpact')).toContainText(en?'Independent DNS queries may still go out':'独立 DNS 仍可能外发');
    await page.click('#bzSave');
    await expect(panel).toHaveJSProperty('open',true);
    await expect(page.locator('#bzPriority')).toBeFocused();
    await page.fill('#bzPriority','18');
    await summary.click();
    await page.click('#bzSave');
    await expect(page.locator('#btnValidateApply')).toBeVisible();
    await page.click('[data-edit-sg]');
    await expect(visible).toHaveCount(4);
    await expect(panel).toHaveJSProperty('open',false);
    await summary.click();
    await expect(page.locator('#bzPriority')).toHaveValue('18');
    await expect(page.locator('#bzDns')).toHaveValue('DIRECT');
    await page.selectOption('#bzDns','follow');
    await page.click('#bzCancel');
    await page.click('[data-edit-sg]');
    await expect(page.locator('#bzDns')).toHaveValue('DIRECT');
    await page.click('#bzCancel');
    await page.click('#btnDiscardDraft');
    await expect(page.locator('[data-edit-sg]')).toHaveCount(0);
  });

  test(`Pause a personal service without losing group settings or restoring grants (${lang})`,async({page})=>{
    const en=lang==='en';
    await page.setViewportSize({width:en?320:1440,height:830});
    await login(page);
    await preference(page,'#selLang',lang);
    await page.click('[data-tab=biz]');
    await page.click('[data-bzgo=mine]');
    const calls=homenetCalls(page);
    const draft=()=>page.evaluate(()=>(window as any).HomeNetUI.S.draft.business);
    // Two identically named services. One has independent and inherited
    // bindings plus a disabled child. Both have a specific exception.
    await page.evaluate(()=>{
      const h=(window as any).HomeNetUI;
      const rule=(id,owner,target,extra={})=>({id,owner,kind:'personal',enabled:true,
        domain:id+'.audit.example',match:'exact',dns:'follow',exit:target,...extra});
      h.S.draft.business={
        preset:'balanced',groups:['G','H'].map(id=>({id,name:'Game (QA)',exit:'PROXY',icon:'game'})),
        rules:[rule('voice','G','PROXY',{inherit:true,dns:'DIRECT'}),rule('pay','G','DIRECT'),
          rule('off','G','PROXY',{inherit:true,enabled:false}),rule('chat','H','PROXY'),
          {...rule('ads','public','REJECT'),kind:'ad',match:'suffix',domain:'audit.example'}],
        standalone:[{domain:'pay.audit.example',exit:'PROXY'}],
        exceptions:['pay','chat'].map(owner=>({kind:'ads',source:'ads',owner,domain:owner+'.audit.example'}))
      };
      h.render();
    });
    const before=await draft();
    const edit=page.locator('[data-edit-biz="G"]');
    const service=page.locator('[data-bzpack="G"]');
    const box=page.locator('#bzEnabled');
    await edit.click();
    await expect(box).toBeChecked();
    await box.uncheck();
    await expect(page.locator('#bzPaused')).toContainText(en?'All groups pause':'所有子组暂停');
    await expect(page.locator('#bzPaused')).not.toContainText('chat.audit');
    await page.click('#bzSave');
    await expect(page.locator('#bzRevoke')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(edit).toBeFocused();
    expect(await draft()).toEqual(before);
    await edit.click();
    await box.uncheck();
    await page.check('#bzRevoke');
    await page.click('#bzSave');
    await expect(service.locator('h2')).toContainText(en?'Service disabled':'整组停用');
    await expect(service.locator('[data-rule-review]')).toHaveCount(0);
    await expect(page.locator('[data-bzpack="H"] [data-rule-review]')).toHaveCount(1);
    const expected=structuredClone(before);
    expected.groups[0].disabled=true;
    expected.exceptions.shift();
    expect(await draft()).toEqual(expected);
    await page.click('[data-edit-sg="voice"]');
    await expect(box).toBeChecked();
    await expect(page.locator('#bzImpact')).toContainText(en?'service is disabled':'所属业务已停用');
    await page.click('#bzCancel');
    await edit.click();
    await expect(box).not.toBeChecked();
    await box.check();
    await page.click('#bzSave');
    await expect(service.locator('[data-rule-review]')).toHaveCount(2);
    delete expected.groups[0].disabled;
    expect(await draft()).toEqual(expected);
    expect(calls.some(x=>x.m==='intent_set'||x.m==='task_start_public')).toBe(false);
  });

  test(`Escape during IME composition keeps unsaved service and group names (${lang})`, async ({ page }) => {
    await page.setViewportSize({ width: lang === 'en' ? 320 : 1440, height: 830 });
    await login(page);
    await preference(page, '#selLang', lang);
    await page.click('[data-tab=biz]');
    await page.click('[data-bzgo=mine]');
    for (const opener of ['#btnNewBiz', '[data-add-sg]']) {
      const button = page.locator(opener);
      const name = page.locator('#bzName');
      await button.click();
      const value = opener === '#btnNewBiz' ? '游戏 (My game)' : '通话 (Calls)';
      await name.fill(value);
      for (const event of [{ isComposing: true }, { keyCode: 229 }]) {
        await name.dispatchEvent('keydown', { key: 'Escape', ...event });
        await expect(name).toBeFocused();
        await expect(name).toHaveValue(value);
      }
      if (opener === '#btnNewBiz') {
        await page.fill('#bzDomain', 'game.audit.example');
        await page.click('#bzSave');
        await expect(page.locator('[data-bzpack] h2')).toHaveText(value);
      } else {
        await page.keyboard.press('Escape');
        await expect(page.locator('#modalMask')).toHaveCount(0);
        await expect(button).toBeFocused();
        await expect(page.locator('[data-edit-sg]')).toHaveCount(1);
      }
    }
  });
}

test('task note levels: a reminder is amber, a node that is down is red', async ({ page }) => {
  await reset(page, { caps: true, nodesCdn: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await page.click('.btn-mn-add[data-id="7"]');
  await page.fill('#mnF_name', 'n8');
  await page.fill('#mnF_sni', 'www.example.com');
  await page.fill('#mnPat', 'nzp_' + 'a'.repeat(24));
  await page.click('#mnGo');
  await expect(page.locator('#taskNote')).toHaveClass(/amber/, { timeout: 15000 });
  await expect(page.locator('#taskNote li.warn')).toContainText('CDN');
  await page.click('#btnDismissTask');
  await reset(page, { caps: true, upgradeRollbackFailed: true });
  await page.reload();
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await page.locator('.btn-mn-up').first().click();
  await page.fill('#mnPat', 'nzp_' + 'a'.repeat(24));
  await page.click('#mnGo');
  await expect(page.locator('#taskNote')).toHaveClass(/red/, { timeout: 15000 });
});

/* Tasks and draft refresh */
test('after an apply the draft is rebuilt at once: 常规设置 → 编辑 opens without an error', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(String(e)));
  await reset(page);
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.locator('label.check-pill', { has: page.locator('input[value="weak"]') }).click();
  await page.click('#btnValidateApply');
  await page.check('#chkSpofAck');
  await page.click('#vaApplyNow');
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  await expect(page.locator('#toastHost')).toContainText('已应用');
  await page.click('#btnGeneral');                           // still on the routes page, no navigation
  await expect(page.locator('#genSave')).toBeVisible();
  await expect(page.locator('#dirtyBarHost')).toBeEmpty();
  expect(errors).toEqual([]);
});

test('a late refresh of task A never writes its note into the banner of task B', async ({ page }) => {
  await reset(page, { caps: true, nodesCdn: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  /* hold back the post-task status read of task A */
  let hold = true, release: () => void = () => {};
  const held = new Promise<void>((res) => { release = res; });
  await page.route('**/ubus', async (route) => {
    const b = route.request().postData() || '';
    if (hold && b.includes('"homenet","status"')) { hold = false; await held; }
    await route.continue();
  });
  await page.click('.btn-mn-add[data-id="7"]');
  await page.fill('#mnF_name', 'na');
  await page.fill('#mnF_sni', 'www.example.com');
  await page.fill('#mnPat', 'nzp_' + 'a'.repeat(24));
  await page.click('#mnGo');
  await expect(page.locator('.task-banner')).toHaveAttribute('data-wire', 'succeeded', { timeout: 15000 });
  await expect(page.locator('#taskNote')).toContainText('CDN');   // A's note shows in A's own banner at once (onDone)
  await page.click('#btnDismissTask');
  await page.click('#btnPull');                                 // task B
  await expect(page.locator('.task-title-row')).toContainText('拉取节点状态');
  release();
  await page.waitForTimeout(1500);
  await expect(page.locator('.task-title-row')).toContainText('拉取节点状态');
  await expect(page.locator('#taskNote')).toHaveCount(0);       // A's CDN note did not land in B's banner
});

test('rule search: a re-render during a composition leaves the new field working', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  for (let i = 0; i < 8; i++) {
    await openRules(page); await page.click('#btnAddRule');
    await page.fill('#ruleValue', 'r' + i + '.example.invalid');
    await page.click('#ruleSave');
  }
  await expect(page.locator('#cardRules .rule-row')).toHaveCount(8);
  await page.locator('#ruleQ').dispatchEvent('compositionstart');
  await page.goto('/#/overview');                                // a re-render replaces the field mid-composition
  await page.goto('/#/routes');
  await page.locator('#ruleQ').pressSequentially('r3');
  await expect(page.locator('#cardRules .rule-row')).toHaveCount(1);
});

test('YAML download keeps the object URL until the download has started', async ({ page }) => {
  await reset(page);
  await login(page, { hash: '#/inbound' });
  await page.locator('.btn-exp').first().click();
  await page.click('[data-t="yaml"]');
  await page.evaluate(() => { (window as any).__rev = []; const o = URL.revokeObjectURL; URL.revokeObjectURL = (u: string) => { (window as any).__rev.push(u); o(u); }; });
  const dl = page.waitForEvent('download');
  await page.click('#btnDlYaml');
  await dl;
  expect(await page.evaluate(() => (window as any).__rev.length)).toBe(0);
  await expect.poll(() => page.evaluate(() => (window as any).__rev.length), { timeout: 3000 }).toBe(1);
});

test('a draft edited while the apply refresh is slow is kept', async ({ page }) => {
  await reset(page);
  await login(page, { hash: '#/routes' });
  let hold = false, release: () => void = () => {};
  const held = new Promise<void>((res) => { release = res; });
  await page.route('**/ubus', async (route) => {
    const b = route.request().postData() || '';
    if (hold && b.includes('"homenet","status"')) { hold = false; await held; }
    await route.continue();
  });
  await openRoutesMore(page);
  await page.locator('label.check-pill', { has: page.locator('input[value="weak"]') }).click();
  await page.click('#btnValidateApply');
  await page.check('#chkSpofAck');
  hold = true;                                                    // hold the refresh after the apply
  await page.click('#vaApplyNow');
  await expect(page.locator('.task-banner')).toHaveAttribute('data-wire', 'succeeded', { timeout: 15000 });
  await page.locator('label.check-pill', { has: page.locator('input[value="standard"]') }).click();   // edit meanwhile
  const done = page.waitForResponse((r) => r.url().endsWith('/ubus') && (r.request().postData() || '').includes('"homenet","audit_v4"'));
  release();
  await done;                                                      // the held refresh has landed
  await page.waitForTimeout(800);
  await expect(page.locator('#toastHost')).toContainText('已应用');
  await expect(page.locator('input[value="standard"]')).toBeChecked();
  await expect(page.locator('.dirty-bar')).toBeVisible();          // the new edit is still a pending change
});

test('an old "read VPS nodes" task never pops its form once a newer task started', async ({ page }) => {
  await reset(page, { caps: true, vps9: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  let hold = true, release: () => void = () => {};
  const held = new Promise<void>((res) => { release = res; });
  await page.route('**/ubus', async (route) => {
    const b = route.request().postData() || '';
    if (hold && b.includes('"homenet","status"')) { hold = false; await held; }
    await route.continue();
  });
  await page.locator('.btn-mn-add[data-id="9"]').click();
  await page.fill('#mnPat', 'nzp_' + 'a'.repeat(24));
  await page.click('#mnGo');
  await expect(page.locator('.task-banner')).toHaveAttribute('data-wire', 'succeeded', { timeout: 15000 });
  await page.click('#btnDismissTask');
  await page.click('#btnPull');                                    // a newer task
  const done = page.waitForResponse((r) => r.url().endsWith('/ubus') && (r.request().postData() || '').includes('"homenet","nezha_status"'));
  release();
  await done;                                                      // the old refresh has landed
  await page.waitForTimeout(800);
  await expect(page.locator('#mnMethod')).toHaveCount(0);
});

/* Draft retention */
test('an import changes the router intent: the untouched draft follows it (no phantom changes)', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await expect(page.locator('#dirtyBarHost')).toBeEmpty();
  await page.click('.btn-mn-imp[data-name="ws1"]');
  await expect(page.locator('#toastHost')).toContainText('已导入');
  await expectSavedOnly(page);
  await page.goto('/#/routes');
  await expect(page.locator('#viewHost')).toContainText('ws1');   // the draft has the imported node
});

test('unsaved edits survive a refresh that brings a changed intent, with a notice', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.locator('label.check-pill', { has: page.locator('input[value="weak"]') }).click();   // an unsaved edit
  await page.goto('/#/maintenance');
  await page.click('[data-section=maintNodes]');
  await page.click('.btn-mn-imp[data-name="ws1"]');                 // the router intent changes meanwhile
  await expect(page.locator('#toastHost')).toContainText('已导入');
  await expect.poll(() => page.evaluate(() => (window as any).HomeNetUI.S.staleDraft)).toBe(true);
  await page.goto('/#/routes');
  await expect(page.locator('input[value="weak"]')).toBeChecked();
  await expect(page.locator('.dirty-bar')).toBeVisible();
});

test('onDone runs when the task ends, before the refresh; onRefreshed only for the current task', async ({ page }) => {
  await reset(page, { caps: true, nodesCdn: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  let hold = true, release: () => void = () => {};
  const held = new Promise<void>((res) => { release = res; });
  await page.route('**/ubus', async (route) => {
    const b = route.request().postData() || '';
    if (hold && b.includes('"homenet","status"')) { hold = false; await held; }
    await route.continue();
  });
  await page.click('.btn-mn-add[data-id="7"]');
  await page.fill('#mnF_name', 'nb');
  await page.fill('#mnF_sni', 'www.example.com');
  await page.fill('#mnPat', 'nzp_' + 'a'.repeat(24));
  await page.click('#mnGo');
  await expect(page.locator('#taskNote')).toContainText('CDN', { timeout: 15000 });   // before the held refresh returns
  await expect(page.locator('#toastHost')).toContainText('新建节点完成');
  release();
});

/* Concurrent intent changes */
test('edits kept over a changed router intent are not saved without a decision', async ({ page }) => {
  await reset(page, { caps: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.locator('label.check-pill', { has: page.locator('input[value="weak"]') }).click();   // an unsaved edit
  await page.goto('/#/maintenance');
  await page.click('[data-section=maintNodes]');
  await page.click('.btn-mn-imp[data-name="ws1"]');                 // the router intent changes (refresh follows)
  await expect(page.locator('#toastHost')).toContainText('已导入');
  await expect.poll(() => page.evaluate(() => (window as any).HomeNetUI.S.staleDraft)).toBe(true);
  await page.click('#btnValidateApply');
  await expect(page.locator('.modal-card')).toContainText('路由器上的配置已变化');
  expect(sent.some((x) => x.m === 'intent_set')).toBe(false);       // nothing saved
  await page.click('#stReview');
  await expect(page.locator('.modal-card')).toHaveCount(0);
  await page.click('#btnValidateApply');                            // still asks
  await page.click('#stDrop');
  await expectSavedOnly(page);         // the draft is the router intent now
  expect(sent.some((x) => x.m === 'intent_set')).toBe(false);
  await page.goto('/#/routes');
  await expect(page.locator('#viewHost')).toContainText('ws1');
});

test('an older refresh answering late never puts the newer state back', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  /* the first intent read from now on is answered with what the router said at that moment
     (fetched at once), but delivered only after a newer read */
  let n = 0, release: () => void = () => {};
  const held = new Promise<void>((res) => { release = res; });
  await page.route('**/ubus', async (route) => {
    const b = route.request().postData() || '';
    if (b.includes('"homenet","intent_get"') && ++n === 1) {
      const old = await route.fetch();                              // revision 1, the intent before the import
      await held;
      await route.fulfill({ response: old });
      return;
    }
    await route.continue();
  });
  await page.click('#btnPull');                                     // refresh 1 (its intent read is held)
  await expect(page.locator('.task-banner')).toHaveAttribute('data-wire', 'succeeded', { timeout: 15000 });
  await page.waitForTimeout(300);
  await page.click('.btn-mn-imp[data-name="ws1"]');                 // intent changes; refresh 2 reads revision 2
  await expect(page.locator('#toastHost')).toContainText('已导入');
  await expectSavedOnly(page);
  const done = page.waitForResponse((r) => r.url().endsWith('/ubus') && (r.request().postData() || '').includes('"homenet","intent_get"'));
  release();                                                        // refresh 1 answers last, with revision 1
  await (await done).finished();
  await expectSavedOnly(page);         // no phantom changes
  await page.goto('/#/routes');
  await expect(page.locator('#viewHost')).toContainText('ws1');    // still the newer intent
  /* the next save is based on the newer revision (an old one would be refused as a conflict) */
  await openRoutesMore(page);
  await page.locator('label.check-pill', { has: page.locator('input[value="weak"]') }).click();
  await page.click('#btnValidateApply');
  await expect(page.locator('#vaApplyNow, #chkSpofAck').first()).toBeVisible({ timeout: 15000 });
  await expect(page.locator('.modal-card')).not.toContainText('配置已被其他会话修改');
});

/* Console layout and text */
test('overview: runtime card splits uptime / core / version into 3 lines; memory card renders clean OOM status', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/overview' });
  await expect(page.locator('#hnUptime')).toContainText('已运行');
  await expect(page.locator('#hnCore')).toContainText('v1.19.34');
  await expect(page.locator('#hnVersion')).toHaveText('HomeNet ' + packageVersion);
  await expect(page.locator('#hnOom')).toHaveText('无内存溢出');
  await logout(page);
  await reset(page, { caps: true, oomCount: 2 });
  await login(page, { hash: '#/overview' });
  await expect(page.locator('#hnOom .pill.red')).toHaveText('2 次内存溢出');
  await logout(page);
  await reset(page, { caps: true, oomUnknown: true });
  await login(page, { hash: '#/overview' });
  await expect(page.locator('#hnOom')).toHaveText('内存溢出记录不可读');
  await expect(page.locator('#hnOom')).not.toContainText('无内存溢出');
});

test('routes: low-frequency cards collapse in #routesMore and self-nodes in #routesNodesMore; state is memory only', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await expect(page.locator('#strategy')).toBeVisible();
  await expect(page.locator('#sourcePanel')).toBeHidden();
  await expect(page.locator('#customPanel')).toBeHidden();
  await openSection(page,'customPanel');
  await expect(page.locator('#ruleDetails > summary')).toBeVisible();
  await expect(page.locator('#cardRules')).toBeHidden();
  await page.click('#ruleDetails > summary');
  await expect(page.locator('#cardRules')).toBeVisible();
  for (const id of ['#cardGeneral', '#cardPreset', '#cardRuleSets']) await expect(page.locator(id)).toBeHidden();
  await openSection(page,'sourcePanel');
  await expect(page.locator('.btn-edit-node').first()).toBeHidden();
  await page.click('#routesNodesMore > summary');
  await expect(page.locator('.btn-edit-node').first()).toBeVisible();
  await openSection(page,'customPanel');
  await page.click('#routesMore > summary');
  for (const id of ['#cardGeneral', '#cardPreset', '#cardRuleSets']) await expect(page.locator(id)).toBeVisible();
  await page.goto('/#/overview');
  await page.goto('/#/routes');
  await expect(page.locator('#cardGeneral')).toBeVisible();
  await openSection(page,'sourcePanel');
  await expect(page.locator('.btn-edit-node').first()).toBeVisible();
});

test('routes: #routesMore auto-opens on general validation error, shows dirty badge, respects manual close, and resets on discard', async ({ page }) => {
  await reset(page, { caps: true, valFailPath: 'general.health_interval_s' });
  await login(page, { hash: '#/routes' });
  await expect(page.locator('#cardGeneral')).toBeHidden();
  await openRules(page); await page.click('#btnAddRule');
  await page.fill('#ruleValue', 'err.example.invalid');
  await page.click('#ruleSave');
  await expect(page.locator('#cardGeneral')).toBeHidden();
  await page.click('#btnValidateApply');
  await expect(page.locator('#pcErr')).toContainText('general.health_interval_s');
  await page.click('#vaCancel');
  await expect(page.locator('#cardGeneral')).toBeVisible();
  await page.click('#routesMore > summary');
  await expect(page.locator('#cardGeneral')).toBeHidden();
  await page.goto('/#/overview');
  await page.goto('/#/routes');
  await expect(page.locator('#cardGeneral')).toBeHidden();
  await page.click('#btnDiscardDraft');
  await expect(page.locator('#cardGeneral')).toBeHidden();
  /* manual-close flag cleared after discard: a new dirty general edit opens + shows badge, and manual close keeps the badge visible */
  await openRoutesMore(page);
  await page.click('#btnGeneral');
  await page.locator('label.switch', { has: page.locator('#gen0') }).click();
  await page.click('#genSave');
  await expect(page.locator('#routesMoreDirty')).toHaveText('有未生效修改');
  await page.click('#routesMore > summary');
  await expect(page.locator('#cardGeneral')).toBeHidden();
  await expect(page.locator('#routesMoreDirty')).toBeVisible();
  await page.click('#btnDiscardDraft');
  await expect(page.locator('#routesMoreDirty')).toHaveCount(0);
  await expect(page.locator('#cardGeneral')).toBeHidden();
});

test('maintenance: nodes card on top without VPS wording, quick panel button works, empty ACME folds into #nodeMore, unconfigured panel promotes to top', async ({ page }) => {
  await reset(page, { caps: true, noAcmeHosts: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await expect(page.locator('#cardNodes .card-title')).toHaveText('节点管理与同步');
  await expect(page.locator('#viewHost')).not.toContainText('VPS');
  await expect(page.locator('#cardAcme')).toBeHidden();
  await expect(page.locator('#btnPull')).toBeEnabled();
  await page.click('#btnNezhaTop');
  await expect(page.locator('#modalTitle')).toHaveText('节点面板设置');
  await page.keyboard.press('Escape');
  await openMore(page, 'nodes');
  await expect(page.locator('#cardNezha')).toBeVisible();
  await expect(page.locator('#cardAcme')).toBeVisible();
  await expect(page.locator('#viewHost')).not.toContainText('VPS');
  await logout(page);
  await reset(page, { caps: true, nezhaOff: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await expect(page.locator('#cardNezha')).toBeVisible();
  await expect(page.locator('#btnNezhaTop')).toHaveCount(0);
  await expect(page.locator('#btnPull')).toBeDisabled();
  await expect(page.locator('#cardNodes')).toContainText('尚未配置节点面板');
});

test('inbound: empty listener list shows onboarding card with quick add button', async ({ page }) => {
  await reset(page, { caps: true });
  await login(page, { hash: '#/inbound' });
  for (let i = 0; i < 2; i++) {
    await page.locator('.listener-card .rowMore > summary').first().click();
    await page.locator('.btn-del-ln').first().click();
    await page.click('#lnDelGo');
  }
  await expect(page.locator('#inboundEmpty')).toBeVisible();
  await expect(page.locator('#inboundEmpty')).toContainText('尚无协议入口');
  await expect(page.locator('#inboundEmpty')).toContainText('导出配置或扫码');
  await page.click('#btnAddLnEmpty');
  await expect(page.locator('#modalHost .modal-card')).toBeVisible();
});

/* Node status and session handling */
test('a failed node-status read is not "panel not configured": the pull stays available', async ({ page }) => {
  await reset(page, { caps: true });
  await page.route('**/ubus', async (route) => {
    const b = route.request().postData() || '';
    if (b.includes('"homenet","nezha_status"')) { const j = JSON.parse(b); await route.fulfill({ contentType: 'application/json', body: JSON.stringify({ jsonrpc: '2.0', id: j.id, result: [7] }) }); return; }
    await route.continue();
  });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  await expect(page.locator('#nodesEmpty')).toContainText('读取节点状态失败');
  await expect(page.locator('#btnPull')).toBeEnabled();
  await expect(page.locator('#btnNezhaTop')).toBeVisible();          // the panel card stays in the collapsed group
  await expect(page.locator('#viewHost')).not.toContainText('尚未配置节点面板');
});

test('logging out ends the session flags: no auto-open from an old pre-check error, no stale-draft question', async ({ page }) => {
  await reset(page, { caps: true, valFailPath: 'general.health_interval_s' });
  await login(page, { hash: '#/routes' });
  await openRules(page); await page.click('#btnAddRule');
  await page.fill('#ruleValue', 'err.example.invalid');
  await page.click('#ruleSave');
  await page.click('#btnValidateApply');
  await expect(page.locator('#pcErr')).toContainText('general.health_interval_s');
  await page.click('#vaCancel');
  await expect(page.locator('#cardGeneral')).toBeVisible();          // opened by the error
  /* an unsaved edit kept over a router-side change sets the stale-draft gate */
  await page.goto('/#/maintenance');
  await page.click('[data-section=maintNodes]');
  await page.click('.btn-mn-imp[data-name="ws1"]');
  await expect(page.locator('#toastHost')).toContainText('已导入');
  await expect.poll(() => page.evaluate(() => (window as any).HomeNetUI.S.staleDraft)).toBe(true);
  await logout(page);
  await reset(page, { caps: true });
  await login(page, { hash: '#/routes' });
  await expect(page.locator('#cardGeneral')).toBeHidden();           // no carried-over error
  await openRoutesMore(page);
  await page.locator('label.check-pill', { has: page.locator('input[value="weak"]') }).click();
  await page.click('#btnValidateApply');
  await expect(page.locator('#modalTitle')).not.toHaveText('路由器上的配置已变化');
  await expect(page.locator('#vaApplyNow, #chkSpofAck').first()).toBeVisible({ timeout: 15000 });
});

test('a disabled third-party node says why, and can be restored or its record removed', async ({ page }) => {
  await reset(page, { caps: true, disabledNode: true });
  await login(page, { hash: '#/maintenance' });
  await page.click('[data-section=maintNodes]');
  const row = page.locator('.mn-row[data-name="k2"]');
  await expect(row.locator('.pill').first()).toHaveText('已停用');
  await expect(row.locator('.mn-why')).toContainText('原程序已停止');
  await expect(row.locator('.btn-mn-act[data-act="restore"]')).toBeEnabled();
  await expect(row.locator('.btn-mn-act[data-act="remove"]')).toBeEnabled();
  await expect(row.locator('button', { hasText: '编辑' })).toBeDisabled();
  await expect(row.locator('button', { hasText: '接管到 Docker' })).toBeDisabled();
  /* the confirmation must describe what removing a disabled record really does */
  await row.locator('.rowMore > summary').click();
  await row.locator('.btn-mn-act[data-act="remove"]').click();
  await expect(page.locator('#modalBody .notice')).toContainText('已经停用');
  await expect(page.locator('#modalBody .notice')).not.toContainText('会停用运行它的程序');
  await expect(page.locator('#modalBody .notice')).toContainText('若仍被落地池引用，会保留并提示');
});

test('service exits show provider updates, preserve sibling routes and use stable pool IDs', async ({ page }) => {
  await login(page, { hash: '#/routes' });
  const card = page.locator('#cardServices');
  await openServiceSources(page);
  const ids = await card.locator('select').evaluateAll(els=>els.map(el=>el.dataset.service));
  expect(ids.sort()).toEqual(['openai','anthropic','paypal','telegram','google','github','apple','discord','docker',
    'youtube','netflix','spotify','microsoft','bilibili','apple-cn','apple-update','win-update','google-play','onedrive'].sort());
  for (const id of ['youtube','netflix']) await expect(card.locator('#serviceTime_'+id)).toContainText('2026-12');
  await expect(card.locator('#serviceTime_spotify')).toContainText('未加载');
  await expect(card.locator('#serviceTime_telegram')).toContainText('2026-12');
  const tg = card.locator('[data-service="telegram"]');
  const pool = await tg.locator('option[value^="pool:"]').first().getAttribute('value');
  await tg.selectOption(pool!);
  await tg.selectOption('');
  await expect(page.locator('#dirtyBarHost')).toBeEmpty();
  await tg.selectOption(pool!);
  await expect(tg).toHaveValue(pool!);
  const doc = await saveAndCapture(page,true);
  expect(doc.service_routes).toEqual({ telegram: pool });
});

test('service takeover for a new manual pool uses final ID and only sends draft IDs', async ({ page }) => {
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await page.click('#btnAddPool');
  await page.fill('#poolId', 'manual');
  await page.fill('#poolLabel', 'QA 手动池');
  await page.check('#poolM_n1');
  await page.check('#poolM_n2');
  await page.selectOption('#poolStrategy', 'load-balance');
  await page.locator('.svc-section [data-service="google"]').check();
  await page.locator('.svc-exceptions button').click();
  await page.click('#poolSave');
  const doc = await saveAndCapture(page,true);
  expect(doc.self_pools.at(-1)).toMatchObject({ id: 'manual', members: ['n1','n2'], strategy: 'load-balance' });
  expect(doc.service_routes).toEqual({ google: 'pool:manual', youtube: 'pool:manual' });
  const checks = sent.filter(x => x.m === 'service_rules' && x.p.plan);
  expect(checks.length).toBeGreaterThanOrEqual(2);
  expect(checks[0].p.plan.routes.youtube).toBeUndefined();
  expect(checks.at(-1)!.p.plan.routes.youtube).toBe('pool:');
  for (const {p} of checks) {
    expect(Object.keys(p.plan).sort()).toEqual(['business','parent','pools','profile','routes','target']);
    expect(p.plan.business).toBe(true);
    expect(p.plan.routes.google).toBe('pool:');
  }
});

test('service takeover fails closed and allows retry without losing the selection', async ({ page }) => {
  let fail = true;
  await page.route('**/ubus', async route => {
    const req = route.request().postDataJSON();
    if (fail && req.params?.[2] === 'service_rules' && req.params[3]?.plan?.routes?.google === 'AI') {
      fail = false;
      await route.fulfill({ json: { jsonrpc: '2.0', id: req.id, result: [7] } });
    } else await route.continue();
  });
  await login(page, { hash: '#/routes' });
  await page.locator('#use_ai .btn-edit-use').click();
  await page.locator('.svc-section [data-service="google"]').check();
  await expect(page.locator('.svc-exceptions')).toContainText('重试');
  await expect(page.locator('.svc-section [data-service="google"]')).toBeChecked();
  await expect(page.locator('#useSave')).toBeDisabled();
  await page.locator('.svc-exceptions button').click();
  await expect(page.locator('.svc-exceptions')).toContainText('YouTube');
  await expect(page.locator('#useSave')).toBeEnabled();
  await page.locator('#useCancel').click();
  await expect(page.locator('#dirtyBarHost')).toBeEmpty();
});

test('service takeover keeps child exceptions unless explicitly accepted', async ({ page }) => {
  await login(page, { hash: '#/routes' });
  await openServiceSources(page);
  const drive = page.locator('#cardServices [data-service="onedrive"]');
  const ms = page.locator('#cardServices [data-service="microsoft"]');
  await drive.selectOption('AI');
  await expect(ms).toHaveValue('');
  await ms.selectOption('HQ_IP');
  await expect(page.locator('#modalBody')).toContainText('OneDrive');
  await page.locator('#svcKeep').click();
  await expect(drive).toHaveValue('AI');
  await ms.selectOption('PROXY');
  await page.locator('#svcTake').click();
  await expect(drive).toHaveValue('PROXY');
  const doc = await saveAndCapture(page,true);
  expect(doc.service_routes).toEqual({ microsoft: 'PROXY', onedrive: 'PROXY' });
});

test('service takeover from group supports undo and does not transfer its parent', async ({ page }) => {
  await login(page, { hash: '#/routes' });
  await page.locator('#use_ai .btn-edit-use').click();
  const picker = page.locator('.svc-section');
  await picker.locator('[data-service="google"]').check();
  await expect(page.locator('.svc-exceptions')).toContainText('YouTube');
  await page.locator('.svc-exceptions button').click();
  await expect(picker.locator('[data-service="youtube"]')).toBeChecked();
  await picker.getByText('撤销勾选').click();
  await expect(picker.locator('[data-service="youtube"]')).not.toBeChecked();
  await picker.locator('[data-service="youtube"]').check();
  await expect(picker.locator('[data-service="google"]')).not.toBeChecked();
  await page.locator('#useSave').click();
  const doc = await saveAndCapture(page,true);
  expect(doc.service_routes).toEqual({ youtube: 'AI' });
  expect(doc.sensitive.ai.fail_closed).toBe(false);
});

test('service search includes quick choices and keeps both checkboxes in sync', async ({ page }) => {
  await login(page, { hash: '#/routes' });
  await page.locator('#use_ai .btn-edit-use').click();
  const picker = page.locator('.svc-section');
  const search = picker.locator('input[type="search"]');
  await picker.locator('summary').filter({ hasText: '更多服务' }).click();
  await search.fill('Telegram');
  await picker.locator('details [data-service="telegram"]').check();
  await expect(picker.locator('.quick [data-service="telegram"]')).toBeChecked();
  await search.fill('');
  await picker.locator('.quick [data-service="telegram"]').uncheck();
  await expect(picker.locator('.quick [data-service="telegram"]')).not.toBeChecked();
});

test('service membership transfers between groups without changing failover', async ({ page }) => {
  await login(page, { hash: '#/routes' });
  const editAI = page.locator('#use_ai .btn-edit-use');
  await editAI.click();
  const picker = page.locator('.svc-section');
  await expect(picker.locator('img')).toHaveCount(24);
  await picker.locator('[data-group="AI"]').check();
  await picker.locator('[data-service="cursor"]').uncheck();
  await expect(picker.locator('[data-group="AI"]')).toHaveJSProperty('indeterminate', true);
  await page.locator('#useCancel').click();
  const editPool = page.locator('.btn-edit-pool').first();
  const id = await editPool.getAttribute('data-id');
  await editPool.click();
  await picker.locator('[data-service="openai"]').check();
  await page.locator('#poolSave').click();
  await editAI.click();
  await expect(picker.locator('[data-service="openai"]')).not.toBeChecked();
  await expect(page.locator('#useProxy')).toBeChecked();
  await page.locator('#useCancel').click();
  const doc = await saveAndCapture(page,true);
  expect(doc.service_routes).toEqual({openai: 'pool:' + id});
  expect(doc.sensitive.ai.fail_closed).toBe(false);
});

test('Layered routing offers conflict choices without a separate order switch',async ({page})=>{
  await reset(page,{caps:true});
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  await openRules(page);
  await expect(page.locator('#btnOrder')).toHaveCount(0);
  await page.click('#btnAddRule');
  await expect(page.locator('#rulePriority')).toHaveValue('normal');
  await page.fill('#ruleValue','api.example.invalid');
  await page.selectOption('#ruleTarget','DIRECT');
  await expect(page.locator('#ruleDNS')).toContainText('跟随出口');
  await page.click('#ruleSave');
  await page.getByRole('button',{name:'设为强制例外'}).click();
  await expect(page.locator('.rule-row').filter({hasText:'api.example.invalid'}).last()).toContainText('强制');
  await page.locator('.rule-row').filter({hasText:'api.example.invalid'}).last().locator('.btn-edit-rule').click();
  await page.selectOption('#rulePriority','normal');
  await page.click('#ruleSave');
  await page.getByRole('button',{name:/改用整个服务/}).click();
  await expect(page.locator('#modalBody')).toContainText('将移除当前域名规则');
  await page.locator('#modalBody').getByRole('button',{name:'加入草稿'}).click();
  await expect(page.locator('.rule-row').filter({hasText:'api.example.invalid'})).toHaveCount(0);
  const checks=calls.filter(x=>x.m==='service_rules'&&x.p.plan?.inspect);
  expect(checks.map(x=>x.p.plan.rules[0].priority)).toEqual(['normal','force','normal']);
  expect(calls.some(x=>x.m==='intent_set')).toBe(false);
  await openServiceSources(page);
  await expect(page.locator('#cardServices [data-service="google-gemini"]')).toHaveValue('DIRECT');
});

test('rule conflict choices use one assignable service, not its display title',async({page})=>{
  await page.setViewportSize({width:320,height:740});
  await reset(page,{caps:true});
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  await openRules(page);
  let services:string[]=[],same=false;
  await page.route('**/ubus',async route=>{
    const request=route.request().postDataJSON().params;
    if(request[2]!=='service_rules'||!request[3].plan?.inspect)return route.continue();
    const response=await route.fetch(), json=await response.json();
    for(const row of json.result[1].inspection){
      if(row.kind==='conflict')row.matches=services.map((service,n)=>({...row.matches[0],service,
        ...(n&&same?{target:'DIRECT',dns_conflict:false}:{})}));
    }
    await route.fulfill({response,json});
  });
  await page.click('#btnAddRule');
  await page.fill('#ruleValue','api.example.invalid');
  await page.selectOption('#ruleTarget','DIRECT');
  const edit=page.getByRole('button',{name:'返回编辑'});
  const whole=page.getByRole('button',{name:/改用整个服务/});
  for(const id of ['google-gemini','discord','docker','unlisted-example','ads','ads_domain','sk_download','sk_download_extra','google-gemini,discord','docker,discord']){
    services=id.split(',');
    same=id==='docker,discord';
    await page.click('#ruleSave');
    await expect(edit).toBeVisible();
    await expect(page.getByRole('button',{name:'保留顺序并加入草稿'})).toBeVisible();
    await expect(whole).toHaveCount(['google-gemini','discord','docker'].includes(id)?1:0);
    await edit.click();
    await expect(page.locator('#ruleValue')).toHaveValue('api.example.invalid');
  }
  services=['discord'];
  await page.selectOption('#ruleDNSExit','HQ_IP');
  await page.click('#ruleSave');
  await expect(edit).toBeVisible();
  await expect(whole).toHaveCount(0);
  await edit.click();
  await page.selectOption('#ruleDNSExit','');
  await page.click('#ruleSave');
  await whole.click();
  await expect(page.locator('#modalBody')).toContainText('不再添加域名规则');
  const plans=calls.filter(x=>x.m==='service_rules' && x.p.plan?.parent);
  expect(plans.map(x=>x.p.plan.parent)).toEqual(['discord']);
  expect(plans[0].p.plan.routes.discord).toBe('DIRECT');
  await page.getByRole('button',{name:'保留原设置'}).click();
  expect(calls.some(x=>x.m==='intent_set')).toBe(false);
});

test('Quick recheck changes only the selected group and keeps its fallback',async({page})=>{
  await login(page,{hash:'#/routes'});
  await page.locator('#use_ai .btn-edit-use').click();
  await expect(page.locator('#useProxy')).toBeChecked();
  await expect(page.getByLabel('快速复测')).toHaveId('useFast');
  await expect(page.getByText(/断联后仅加快复测。首选恢复后可能自动切回。固定线路失效时内核可能清除固定选择/)).toBeVisible();
  await page.check('#useFast');
  await page.click('#useSave');
  const doc=await saveAndCapture(page);
  expect(doc.sensitive.ai).toMatchObject({fast_recovery:true,fail_closed:false,fallback:'PROXY'});
  expect(doc.sensitive.hq_ip.fast_recovery).toBeUndefined();
});

test('Node batch edits are draft-only and protect assigned nodes',async({page})=>{
  await login(page,{hash:'#/routes'});
  await openNodesMore(page);
  await page.click('#batchNodes');
  await page.locator('#batchList input').first().check();
  await page.check('#batchDrop');
  await expect(page.locator('#batchApply')).toBeDisabled();
  await page.uncheck('#batchDrop');
  await page.locator('#batchList input').nth(1).check();
  await page.fill('#batchName','QA');
  await page.click('#batchApply');
  const doc=await saveAndCapture(page);
  expect(doc.self_nodes.map((v:any)=>v.label)).toEqual(['QA 01','QA 02']);
  expect(doc.self_pools.map((v:any)=>v.members)).toEqual([['n1'],['n2']]);
});

test('Duplicate hint and safe unassigned node removal leave other references untouched',async({page})=>{
  await reset(page,{caps:true,duplicateSource:true,unusedNode:true});
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  await expect(page.locator('.sources')).toContainText('疑似重复');
  await openNodesMore(page);
  await page.click('#batchNodes');
  await page.locator('#batchList input').last().check();
  await page.check('#batchDrop');
  await page.click('#batchApply');
  const doc=await saveAndCapture(page);
  expect(doc.self_nodes.map((n:any)=>n.id)).toEqual(['n1','n2']);
  expect(calls.some(c=>['secret_delete','task_start_vps_nodes'].includes(c.m))).toBe(false);
});

test('Business routing previews optional presets and preserves shared nodes and failover',async({page})=>{
  await reset(page,{caps:true,costFront:true});
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  await openServiceSources(page);
  await page.click('#bizOpen');
  await expect(page.locator('#bizOn')).toHaveCount(0);
  await page.check('#preset0');
  await page.check('#preset1');
  await page.check('#preset2');
  await page.locator('#bizParts > summary').click();
  await page.selectOption('#downloads','pool:p1');
  await page.click('#bizPreview');
  await expect(page.locator('#orderDiff')).toContainText('大文件下载');
  await expect(page.locator('#orderDiff')).toContainText('出口变化 · 2');
  const plans=calls.filter(x=>x.m==='service_rules'&&x.p.plan?.compare);
  expect(plans).toHaveLength(1);
  expect(plans[0].p.plan).toMatchObject({
    inspect:true,layered:true,business:true,parts:{downloads:'pool:p1'},
    routes:{google:'HQ_IP',abema:'MEDIA_JP','google-gemini':'AI'},
    previous:{layered:true,business:true,parts:{},routes:{}}
  });
  expect(plans[0].p.plan.previous.parts).toEqual({});
  expect(plans[0].p.plan.previous.routes).toEqual({});
  await page.click('#orderApply');
  await expect(page.locator('[data-service="google"]')).toHaveValue('HQ_IP');
  await expect(page.locator('[data-service="abema"]')).toHaveValue('MEDIA_JP');
  expect(calls.filter(x=>x.m==='intent_set').every(x=>x.p.business_review?.mode==='preview')).toBe(true);
  await page.click('[data-tab=routes]');
  await openSection(page,'strategy');
  await page.click('#btnAddPool');
  await page.fill('#poolId','cheap');
  await page.check('#poolM_n2');
  await expect(page.locator('#poolFallback')).toBeHidden();
  await page.selectOption('#poolFront','low_cost');
  await expect(page.locator('#poolFallback')).toBeVisible();
  await expect(page.locator('#poolFallback')).toBeChecked();
  await page.click('#poolSave');
  const d=await saveAndCapture(page,true);
  expect(d.self_pools[2].front).toBe('low_cost');
  expect(d.self_nodes[1].via).toEqual({airport:'s1'});
  expect(d.general.business_parts).toEqual({downloads:'pool:p1'});
  expect(d.general.business_rules).toBeUndefined();
  expect(d.general.layered_rules).toBeUndefined();
  expect(d.custom_rules).toEqual([]);
  expect(d.rule_sets||[]).toEqual([]);
  expect(d.service_routes['google-gemini']).toBe('AI');
  expect(d.sensitive.ai.fail_closed).toBe(false);
  expect(d.sensitive.hq_ip.fail_closed).toBe(true);
});

test('Business routing hides detail preview without rule inspection, leaving the catalog readable',async({page})=>{
  await reset(page,{noInspection:true});
  const calls=homenetCalls(page);
  await login(page,{hash:'#/routes'});
  await openServiceSources(page);
  await expect(page.locator('#cardServices [data-service="telegram"]')).toBeVisible();
  await expect(page.locator('#bizOpen,#bizPreview,#orderApply')).toHaveCount(0);
  await page.click('[data-tab=routes]');
  await openRules(page);
  await page.click('#btnAddRule');
  await page.fill('#ruleValue','manual.example.invalid');
  await page.click('#ruleSave');
  await expect(page.locator('#cardRules .rule-row')).toContainText('manual.example.invalid');
  await expect(page.locator('#btnOrder,#btnInspect')).toHaveCount(0);
  expect(calls.some(x=>x.m==='service_rules'&&x.p.plan?.inspect)).toBe(false);
  expect(calls.filter(x=>x.m==='intent_set').every(x=>x.p.business_review?.mode==='preview')).toBe(true);
});

test('Business routing preview keeps the original draft on cancel or incomplete DNS evidence',async({page})=>{
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  const snapshot=()=>page.evaluate(()=>JSON.stringify((window as any).HomeNetUI.S.draft));
  await openServiceSources(page);
  await page.selectOption('#cardServices [data-service="telegram"]','OFF');
  const before=await snapshot();
  const preview=async()=>{
    await page.click('#bizOpen');
    await expect(page.locator('#basicAds')).toBeChecked();
    await page.uncheck('#basicAds');
    await page.click('#bizParts > summary');
    await expect(page.locator('#downloads')).toHaveValue('');
    await page.selectOption('#downloads','pool:p2');
    await page.click('#bizPreview');
  };
  await preview();
  await expect(page.locator('#orderDiff')).toContainText('广告拦截');
  await expect(page.locator('#orderApply')).toBeEnabled();
  await page.click('#modalCloseBtn');
  expect(await snapshot()).toBe(before);
  await page.route('**/ubus',async route=>{
    const [, , method, args]=route.request().postDataJSON().params;
    if(method!=='service_rules'||!args?.plan?.compare)return route.continue();
    const response=await route.fetch(),json=await response.json();
    delete json.result[1].dns_changed;
    await route.fulfill({response,json});
  });
  await preview();
  await expect(page.locator('#orderDiff')).toContainText('无法核对');
  await expect(page.locator('#orderApply')).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(page.locator('#modalHost')).toBeEmpty();
  expect(await snapshot()).toBe(before);
  expect(calls.filter(x=>x.m==='service_rules'&&x.p.plan?.compare)).toHaveLength(2);
  expect(calls.some(x=>/^(secret_|task_start)/.test(x.m))).toBe(false);
  expect(calls.filter(x=>x.m==='intent_set').every(x=>x.p.business_review?.mode==='preview')).toBe(true);
});

test('Business routing retains inactive details across Blank without submitting a comparison',async({page})=>{
  await login(page,{hash:'#/routes'});
  await openServiceSources(page);
  await page.click('#bizOpen');
  await page.click('#bizParts > summary');
  await page.selectOption('#downloads','pool:p1');
  await page.click('#bizPreview');
  await page.click('#orderApply');
  const calls=homenetCalls(page);
  for(const preset of ['blank','dedicated']){
    await page.click('[data-tab=biz]');
    await page.click('[data-set-preset='+preset+']');
    await openServiceSources(page);
    await page.click('#bizOpen');
    await expect(page.locator('#bizOn')).toHaveCount(0);
    if(preset==='blank'){
      await expect(page.locator('#modalBody')).toContainText('空白');
      await expect(page.locator('#bizParts,#bizPreview,#orderApply')).toHaveCount(0);
    }else{
      await page.click('#bizParts > summary');
      await expect(page.locator('#downloads')).toHaveValue('pool:p1');
    }
    await page.click('#modalCloseBtn');
  }
  expect(calls.some(x=>x.m==='service_rules'&&x.p.plan?.compare)).toBe(false);
  expect(calls.filter(x=>x.m==='intent_set').every(x=>x.p.business_review.mode==='preview')).toBe(true);
});

for (const preset of ['balanced','dedicated','blank']) test('Custom domain can use independent DNS without changing traffic · '+preset,async({page})=>{
 await reset(page,{caps:true});
 await login(page,{hash:'#/biz'});
 const choice=page.locator('[data-set-preset="'+preset+'"]');
 if(preset!=='balanced')await choice.click();
 await expect(choice).toHaveAttribute('aria-pressed','true');
 await page.click('#biz05 [data-short=ruleDetails]');
 const calls=homenetCalls(page);
 await expect(page.locator('#btnOrder')).toHaveCount(0);
 await page.click('#btnAddRule');
 await expect(page.locator('#ruleLate')).toHaveCount(0);
 await expect(page.locator('#rulePriority')).toHaveValue('normal');
 const type=preset==='balanced'?'DOMAIN-SUFFIX':'DOMAIN';
 await page.selectOption('#ruleType',type);
 await page.fill('#ruleValue','dns-test.example.org');
 await page.selectOption('#rulePriority','force');
 await page.selectOption('#ruleTarget','DIRECT');
 await expect(page.locator('#ruleDNSExit')).toHaveValue('');
 await expect(page.locator('#ruleDNSExit option[value="REJECT"]')).toHaveCount(0);
 await page.selectOption('#ruleDNSExit','HQ_IP');
 await page.selectOption('#ruleTarget','REJECT');
 await expect(page.locator('#ruleDNSExit')).toBeDisabled();
 await page.selectOption('#ruleTarget','DIRECT');
 await expect(page.locator('#ruleDNSExit')).toHaveValue('HQ_IP');
 await page.click('#ruleSave');
 await expect(page.locator('.rule-row').filter({hasText:'dns-test.example.org'})).toContainText('DNS');
 const checks=calls.filter(x=>x.m==='service_rules'&&x.p.plan?.inspect);
 expect(checks).toHaveLength(1);
 const plan=checks[0].p.plan;
 expect(plan).toMatchObject({layered:true,business:preset!=='blank'});
 if(preset!=='balanced')expect(plan.draft.business.preset).toBe(preset);
 const d=await saveAndCapture(page,preset!=='balanced');
 expect(d.custom_rules).toEqual([{type,value:'dns-test.example.org',priority:'force',target:'DIRECT',dns_target:'HQ_IP'}]);
 expect(plan.rules).toEqual(d.custom_rules);
 expect(d.general.layered_rules).toBeUndefined();
 expect(d.general.business_rules).toBeUndefined();
 if(preset!=='balanced')expect(d.business.preset).toBe(preset);
});

test('Duplicate public list and memory advice stay separate from route conflicts',async({page})=>{
 for(const [kb,advice] of [[42000,'暂不开启'],[160000,'可按需开启']] as const){
  await reset(page,{caps:true,duplicateSukka:true,memFreeKb:kb});
  await login(page,{hash:'#/routes'});
  await openServiceSources(page);
  await page.click('#bizOpen');
  await page.locator('#bizParts > summary').click();
  await expect(page.locator('#skAdvice')).toContainText(advice);
  await expect(page.locator('#skReject')).not.toBeChecked();
  await page.click('#bizPreview');
  await expect(page.locator('#orderDiff')).toContainText('共用一份下载和缓存');
  await expect(page.locator('#orderDiff')).not.toContainText('ruleset.skk.moe');
  await page.click('#modalCloseBtn');
  await logout(page);
 }
});

test('Rule inspection keeps a DNS-only exception and labels it consistently',async({page})=>{
 await reset(page,{caps:true});
 await login(page,{hash:'#/routes'});
 await openRules(page);
 await page.click('#btnAddRule');
 await page.fill('#ruleValue','api.example.invalid');
 await page.selectOption('#ruleTarget','AI');
 await page.selectOption('#ruleDNSExit','HQ_IP');
 await page.click('#ruleSave');
 await page.getByRole('button',{name:'保留顺序并加入草稿'}).click();
 await openRules(page);
 await page.click('#btnInspect');
 const box=page.locator('#modalBody');
 await expect(box.locator('.inspect-pick')).not.toBeChecked();
 await expect(box.locator('label.check-pill')).toContainText('DNS 不同');
 await expect(box).not.toContainText('出口不同');
 await expect(page.locator('#inspectNext')).toBeDisabled();
});

test('Conflict explains which exit wins and distinguishes a pinned DNS choice',async({page})=>{
 await reset(page,{caps:true});
 await login(page,{hash:'#/routes'});
 await openRules(page);
 await page.click('#btnAddRule');
 await page.fill('#ruleValue','api.example.invalid');
 await page.selectOption('#ruleTarget','DIRECT');
 const select=page.locator('#ruleDNSExit');
 await expect(select).toHaveValue('');
 await expect(select.locator('option:checked')).toContainText('国内解析');
 await page.selectOption('#ruleTarget','AI');
 await expect(select.locator('option:checked')).toContainText('AI');
 await select.selectOption('HQ_IP');
 await page.selectOption('#ruleTarget','DIRECT');
 await expect(select).toHaveValue('HQ_IP');
 await page.click('#ruleSave');
 await expect(page.locator('#modalBody')).toContainText('先匹配 Gemini');
 await expect(page.locator('#modalBody')).toContainText('DNS 高质量');
 await expect(page.locator('#modalBody')).toContainText('出口不同 · DNS 不同');
 await page.getByRole('button',{name:'返回编辑'}).click();
 await page.selectOption('#ruleTarget','AI');
 await page.click('#ruleSave');
 await expect(page.locator('#modalBody')).toContainText('DNS 不同');
 await expect(page.locator('#modalBody')).not.toContainText('出口不同');
 await page.getByRole('button',{name:'返回编辑'}).click();
 await page.selectOption('#ruleTarget','DIRECT');
 await select.selectOption('');
 await expect(select.locator('option:checked')).toContainText('国内解析');
});

test('Switches remember previous exits, keep personal choices and restore on demand',async({page})=>{
 await reset(page,{caps:true});
 await login(page,{hash:'#/routes'});
 await openServiceSources(page);
 const tg=page.locator('[data-service="telegram"]');
 await tg.selectOption('pool:p1');
 await tg.selectOption('OFF');
 await expect(tg).toHaveValue('OFF');
 await expect(tg.locator('option[value="pool:p1"]')).toContainText('恢复');
 await tg.selectOption('pool:p1');
 await expect(tg).toHaveValue('pool:p1');
 await tg.selectOption('OFF');
 await page.click('#bizOpen');
 await page.uncheck('#basicAds');
 await page.locator('#bizParts > summary').click();
 await page.selectOption('#downloads','pool:p2');
 await page.selectOption('#downloads_extra','OFF');
 await page.click('#bizPreview');
 await page.click('#orderApply');
 await page.click('#bizOpen');
 await page.locator('#bizParts > summary').click();
 await expect(page.locator('#downloads_extra')).toHaveValue('OFF');
 await page.selectOption('#downloads','OFF');
 await page.click('#bizPreview');
 await page.click('#orderApply');
 const d=await saveAndCapture(page,true);
 expect(d.general.disabled_rules).toEqual({telegram:true,'@ads':true,'@downloads':true,'@downloads_extra':true});
 expect(d.general.business_parts.downloads).toBe('pool:p2');
 expect(d.service_routes.telegram).toBe('pool:p1');
 expect(d.sensitive.ai.fail_closed).toBe(false);
 expect(d.sensitive.hq_ip.fail_closed).toBe(true);
});

test('Pool fallback is scoped to a low-cost first hop',async({page})=>{
  await reset(page,{caps:true,costFront:true});
  await login(page,{hash:'#/routes'});
  await page.click('#btnAddPool');
  await page.fill('#poolId','strict');
  await page.check('#poolM_n2');
  await page.selectOption('#poolFront','low_cost');
  await page.uncheck('#poolFallback');
  await page.click('#poolSave');
  const edit=page.locator('.btn-front[data-id="strict"]');
  await expect(page.locator('.item-row').filter({has:edit})).toContainText('仅低成本');
  await edit.click();
  await expect(page.locator('#poolFront')).toHaveValue('low_cost');
  await expect(page.locator('#poolFallback')).not.toBeChecked();
  await page.selectOption('#poolFront','standard');
  await expect(page.locator('#poolFallback')).toBeHidden();
  await page.selectOption('#poolFront','low_cost');
  await page.click('#poolSave');
  const d=await saveAndCapture(page);
  expect(d.self_pools[2].front).toBe('low_cost_only');
  expect(d.self_nodes[1].via).toEqual({airport:'s1'});
  expect(d.sensitive.ai.fail_closed).toBe(false);
  expect(d.sensitive.hq_ip.fail_closed).toBe(true);
});

test('subscription edit: a referenced role blocks the entire edit, cancel and retry stay safe', async ({ page }) => {
  await reset(page, { caps: true, costFront: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await page.click('#btnAddPool');
  await page.fill('#poolId', 'qaonly');
  await page.check('#poolM_n2');
  await page.selectOption('#poolFront', 'low_cost');
  await page.click('#poolSave');
  const open = () => editSource(page,1);
  await open();
  const old = await page.inputValue('#apLabel');
  const url = 'https://sub.example.invalid/new';
  for (const link of ['', url]) {
    await page.fill('#apLabel', 'QA changed');
    await page.selectOption('#apRole', 'standard');
    await page.fill('#apUrl', link);
    await page.click('#apEditSave');
    await expect(page.locator('#toastHost')).toContainText('请先更换本池前置或地区流媒体出口');
    await expect(page.locator('#apEditSave')).toBeEnabled();
    await expect(page.locator('#apUrl')).toHaveValue(link);
    await page.click('#modalFoot [data-close]');
    await open();
    await expect(page.locator('#apLabel')).toHaveValue(old);
    await expect(page.locator('#apRole')).toHaveValue('low_cost');
    await expect(page.locator('#apUrl')).toHaveValue('');
  }
  await page.fill('#apLabel', 'QA approved');
  await page.fill('#apUrl', url);
  await page.selectOption('#apRole', 'standard');
  await page.click('#apEditSave');
  expect(sent.filter(x => ['secret_set', 'intent_set'].includes(x.m))).toHaveLength(0);
  await page.selectOption('#apRole', 'low_cost');
  await page.click('#apEditSave');
  await expect(page.locator('#modalHost')).toBeEmpty();
  expect(sent.filter(x => x.m === 'secret_set').map(x => x.p)).toEqual([{ref: 'sub_spare', type: 'url', value: url,fields:{base:'1',replace:'s2',match:'0f1e2d3c'}}]);
  await open();
  await expect(page.locator('#apLabel')).toHaveValue('QA approved');
  await expect(page.locator('#apRole')).toHaveValue('low_cost');
});

test('subscription edit: a failed vault write unlocks the dialog and permits one retry', async ({ page }) => {
  await reset(page, { caps: true, rejectSecretOnce: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await editSource(page,1);
  await page.fill('#apLabel', 'QA retry');
  await page.fill('#apUrl', 'https://sub.example.invalid/new');
  await page.click('#apEditSave');
  await expect(page.locator('#toastHost')).not.toBeEmpty();
  await expect(page.locator('#apEditSave')).toBeEnabled();
  await expect(page.locator('#apLabel')).toBeEditable();
  await expect(page.locator('#dirtyBarHost')).toBeEmpty();
  await page.click('#apEditSave');
  await expect(page.locator('#modalHost')).toBeEmpty();
  await expect(page.locator('#viewHost')).toContainText('QA retry');
  expect(sent.filter(x => x.m === 'secret_set')).toHaveLength(2);
});

test('rule set batch: validate all rows before writing and discard partial draft on failure', async ({ page }) => {
  await reset(page, { caps: true, rejectSecretOnce: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await openRoutesMore(page);
  await page.click('#btnRsBatch');
  const priv = 'https://rules.example.invalid/sub/abc,成本优化出口,dl_priv';
  await page.fill('#rsBatch', priv + '\nhttps://bad.example.invalid:99999/list,REJECT');
  await page.click('#rsBatchSave');
  await expect(page.locator('#rsBatchE')).toContainText('2:');
  expect(sent.filter(x => x.m === 'secret_set')).toHaveLength(0);
  await page.fill('#rsBatch', 'https://rules.example.invalid/List/domainset/reject.conf,REJECT\n' + priv);
  await page.click('#rsBatchSave');
  await expect(page.locator('#toastHost')).not.toBeEmpty();
  await expect(page.locator('#rsBatchSave')).toBeEnabled();
  await page.click('#rsBatchSave');
  await expect(page.locator('#cardRuleSets .item-row')).toHaveCount(2);
  expect(sent.filter(x => x.m === 'secret_set').map(x => x.p.ref)).toEqual(['rs_dl_priv', 'rs_dl_priv']);
});

test('subscription edit: a strict pool accepts another provider and a pending save is single-flight', async ({ page }) => {
  await reset(page, { caps: true, costFront: true });
  const sent = homenetCalls(page);
  await login(page, { hash: '#/routes' });
  await page.click('#btnAddPool');
  await page.fill('#poolId', 'strict');
  await page.check('#poolM_n2');
  await page.selectOption('#poolFront', 'low_cost');
  await page.uncheck('#poolFallback');
  await page.click('#poolSave');
  const edit = (i: number) => editSource(page,i);
  await edit(1);
  await page.selectOption('#apRole', 'standard');
  await page.click('#apEditSave');
  await expect(page.locator('#apEditSave')).toBeEnabled();
  await page.click('#modalFoot [data-close]');
  await edit(0);
  await page.selectOption('#apRole', 'low_cost');
  await page.click('#apEditSave');
  await edit(1);
  await page.selectOption('#apRole', 'standard');
  await page.fill('#apUrl', 'https://sub.example.invalid/new');
  let release!: () => void;
  const gate = new Promise<void>(resolve => { release = resolve; });
  await page.route('**/ubus', async route => {
    if (route.request().postDataJSON().params?.[2] === 'secret_set') await gate;
    await route.continue();
  });
  try {
    await page.click('#apEditSave');
    await expect(page.locator('#apEditSave')).toBeDisabled();
    await expect(page.locator('#apRole')).toBeDisabled();
    await page.keyboard.press('Escape');
    await expect(page.locator('#apEditSave')).toBeVisible();
    await page.dispatchEvent('#apEditSave', 'click');
  } finally { release(); }
  await expect(page.locator('#modalHost')).toBeEmpty();
  expect(sent.filter(x => x.m === 'secret_set')).toHaveLength(1);
  const doc = await saveAndCapture(page);
  expect(doc.airports.map((a: any) => a.role)).toEqual(['low_cost', 'standard']);
  expect(doc.self_pools[2].front).toBe('low_cost_only');
});

for (const area of ['panel', 'listener', 'rules', 'setup']) {
  test('atomic credentials: ' + area + ' failure keeps the draft and retry submits one batch', async ({ page }) => {
    await reset(page, { caps: true, rejectBatchOnce: true, unmanaged: area === 'setup' });
    const sent = homenetCalls(page);
    let save = '', done = '';
    const draft = () => page.evaluate(() => JSON.stringify((window as any).HomeNetUI.S.draft));
    if (area === 'panel') {
      await login(page, { hash: '#/maintenance' });
      await openMore(page, 'nodes');
      await page.click('#btnNezhaCfg');
      await page.fill('#nzUrl', 'https://panel.example.invalid');
      await page.fill('#nzTok', QA_PAT);
      await page.fill('#nz1', '7');
      save = '#nzSave';
    } else if (area === 'listener') {
      await login(page, { hash: '#/inbound' });
      await page.click('#btnAddLn');
      await page.fill('#ln0', 'tj');
      await page.selectOption('#ln1', 'public');
      await page.selectOption('#ln2', 'trojan');
      await page.fill('#ln3', '::');
      await page.fill('#ln4', '24445');
      await page.fill('#lnCert', QA_CERT);
      await page.fill('#lnKey', QA_KEY);
      await page.fill('#lnEpHost', 'home.example.invalid');
      save = '#lnSave'; done = '.listener-card';
    } else if (area === 'rules') {
      await login(page, { hash: '#/routes' });
      await editSource(page,1);
      await page.fill('#apLabel', 'QA unsaved edit');
      await page.click('#apEditSave');
      await openRoutesMore(page);
      await page.click('#btnRsBatch');
      await page.fill('#rsBatch', 'https://rules.example.invalid/sub/abc,成本优化出口,dl_one\nhttps://rules.example.invalid/sub/xyz,成本优化出口,dl_two');
      save = '#rsBatchSave'; done = '#cardRuleSets .item-row';
    } else {
      await login(page);
      await page.click('#btnOnbFresh');
      await page.fill('#inpFreshUrl', 'https://sub.example.invalid/new');
      await page.click('#freshSave');
      await expect(page.locator('#brConfirm')).toBeEnabled();
      save = '#brConfirm';
    }
    const before = await draft();
    await page.click(save);
    if (area==='setup') {
      await expect(page.locator('#brError')).not.toBeEmpty();
      await page.click('#brRetry');
    } else await expect(page.locator('#toastHost')).not.toBeEmpty();
    await expect(page.locator(save)).toBeEnabled();
    const submitted=()=>sent.filter(x=>x.m==='secret_batch'&&x.p.business_review?.mode!=='preview');
    expect(submitted()).toHaveLength(1);
    expect(sent.filter(x => ['intent_set','secret_set','inbound_rotate'].includes(x.m))).toHaveLength(0);
    expect(await draft() === before).toBe(true);
    if (area === 'rules') await expect(page.locator('#viewHost')).toContainText('QA unsaved edit');
    else if (area !== 'setup') await expect(page.locator('#dirtyBarHost')).toBeEmpty();
    if (done) await expect(page.locator(done)).toHaveCount(area === 'rules' ? 0 : 2);
    await page.click(save);
    await expect(page.locator(save)).toHaveCount(0);
    const calls = submitted();
    expect(calls).toHaveLength(2);
    if (area==='setup') expect(sent.filter(x=>x.m==='secret_batch').map(x=>x.p.business_review.mode))
      .toEqual(['preview','confirm','preview','confirm']);
    expect(calls[0].p).toEqual(calls[1].p);
    expect(calls[0].p.items).toHaveLength(area === 'setup' ? 1 : 2);
    expect(sent.filter(x => ['secret_set','inbound_rotate'].includes(x.m))).toHaveLength(0);
    if (done) await expect(page.locator(done)).toHaveCount(area === 'rules' ? 2 : 3);
    if (area === 'setup') await expect(page.locator('#onboarding')).toHaveCount(0);
  });
}

test('recovery shows a redacted outcome without changing the draft', async ({ page }) => {
  await reset(page, { caps: true, configRecovery: 'restored' });
  const sent = homenetCalls(page);
  await login(page);
  await expect(page.locator('#toastHost')).toContainText('上次保存中断，已恢复原配置和凭据');
  await expect(page.locator('#dirtyBarHost')).toBeEmpty();
  expect(sent.some(c => ['intent_set','secret_set','secret_batch'].includes(c.m))).toBe(false);
});

test('media exits: selective subscription, order, privacy, reject, reset and draft',async({page})=>{
  const captures=process.env.HN_MEDIA_SHOTS;
  await login(page,{hash:'#/routes'});
  const group=page.locator('#mediaGroup');
  await group.locator('summary').click();
  await expect(page.locator('#live_youtube')).toContainText('QA 节点 1');
  await expect(page.locator('#live_netflix')).toContainText('智能选择');
  const open=()=>page.click('[data-media=youtube]');
  await open();
  await page.selectOption('#exitAdd','pool:p2');
  await page.click('#exitPlus');
  await page.selectOption('#exitAdd','sub:s1');
  await page.selectOption('#exitRegion','JP');
  await page.click('#exitPlus');
  await page.click('[data-up="1"]');
  await expect(page.locator('#exitOrder strong').first()).toContainText('日本');
  await expect(page.locator('[name=exitFail][value=reject]')).toBeChecked();
  await page.check('[name=exitFail][value=proxy]');
  if(captures)await page.locator('.modal-card').screenshot({path:captures+'/edit.png'});
  await page.click('#exitSave');
  await expect(page.locator('[data-media=youtube]')).toContainText('回落日常默认');
  await expect(page.locator('#live_youtube')).toContainText('QA 节点 1');
  if(captures){
    await page.setViewportSize({width:1360,height:1260});
    await page.mouse.move(0,0);
    await page.locator('#strategy').screenshot({path:captures+'/desktop.png'});
  }
  await page.setViewportSize({width:390,height:844});
  await open();
  await expect(page.locator('[name=exitFail][value=proxy]')).toBeChecked();
  await page.selectOption('#exitAdd','sub:s1');
  await page.selectOption('#exitRegion','JP');
  await expect(page.locator('#exitPlus')).toBeDisabled();
  await expect(page.locator('#exitRegion option[value=DE]')).toBeDisabled();
  await expect(page.locator('#exitRegion option[value=JP]')).toContainText('9/10');
  await page.selectOption('#exitRegion','GB');
  await expect(page.locator('#exitCount')).toContainText('暂无在线节点');
  await expect(page.locator('#exitPlus')).toBeEnabled();
  await page.selectOption('#exitRegion','HK');
  await expect(page.locator('#exitPlus')).toBeEnabled();
  expect(await page.locator('.modal-card').evaluate(n=>n.scrollWidth-n.clientWidth)).toBeLessThanOrEqual(1);
  if(captures)await page.locator('.modal-card').screenshot({path:captures+'/mobile.png'});
  await page.click('#exitReset');
  await page.click('#modalCloseBtn');
  await expect(page.locator('[data-media=youtube]')).toContainText('回落日常默认');
  await open();
  await page.click('#exitReset');
  await page.click('#exitSave');
  await expect(page.locator('[data-media=youtube]')).toContainText('日常默认 / 成本优化');
});

test('media exits: save ordered exits without overriding service assignments',async({page})=>{
  await login(page,{hash:'#/routes'});
  await page.click('#mediaGroup summary');
  await page.click('[data-media=netflix]');
  for(const ref of ['pool:p2','sub:s1']){
    await page.selectOption('#exitAdd',ref);
    await page.click('#exitPlus');
  }
  await page.click('#exitSave');
  const d=await saveAndCapture(page);
  expect(d.general.media_exits).toEqual({netflix:{members:['pool:p2','sub:s1'],fail_closed:true}});
  expect(d.service_routes?.netflix).toBeUndefined();
});

test('media exits: stale DNS repair requires confirmation for the observed group',async({page})=>{
  await login(page);
  const calls=homenetCalls(page);
  await page.click('#routeLookup');
  await page.fill('#routeQuery','video.example.org');
  await page.click('#routeGo');
  await page.getByRole('button',{name:'实测 DNS'}).click();
  await expect(page.locator('#routeResult')).toContainText('切换前的出口');
  await page.getByRole('button',{name:'重建此组 DNS 连接'}).click();
  expect(calls.some(x=>x.m==='dns_reconnect')).toBe(false);
  await page.getByRole('button',{name:'确认重建'}).click();
  await expect(page.locator('#routeResult')).toContainText('已关闭旧解析连接');
  expect(calls.find(x=>x.m==='dns_reconnect')?.p).toEqual({group:'YOUTUBE',confirm:true});
});

test('media exits: pool and media share bounded busy retries, then allow a new read',async({page})=>{
  await reset(page,{streamSwitch:true});
  await login(page,{hash:'#/routes'});
  let reads=0;
  const errors:string[]=[];
  page.on('pageerror',e=>errors.push(e.message));
  await page.route('**/ubus',async route=>{
    const req=route.request().postDataJSON();
    if(req.params?.[2]!=='network_review')return route.continue();
    expect(req.params[3].query).toBe('');
    reads++;
    await route.fulfill({json:{jsonrpc:'2.0',id:req.id,result:[0,{ok:false,code:'E_BUSY',envelope:{v:1,ok:false,code:'E_BUSY'}}]}});
  });
  const finish = await controlTimers(page,[400,1200,2000,2300]);
  await page.click('#mediaGroup summary');
  await page.locator('#poolRefresh').evaluate((b:HTMLButtonElement)=>b.click());
  await finish();
  await expect(page.locator('#live_stream')).toHaveText('路由器忙');
  await expect(page.locator('#poolRefresh')).toBeEnabled();
  expect(reads).toBe(5);
  expect(errors).toEqual([]);
  await page.unroute('**/ubus');
  await page.click('#mediaGroup summary');
  await page.click('#mediaGroup summary');
  await expect(page.locator('#live_youtube')).toContainText('QA 中转池');
});

test('media exits: show active, backup and observed change only inside expanded rows',async({page})=>{
  await reset(page,{streamSwitch:true});
  await login(page,{hash:'#/routes'});
  await expect(page.locator('#live_youtube')).not.toBeVisible();
  await page.click('#mediaGroup summary');
  await expect(page.locator('#live_youtube')).toContainText('QA 中转池');
  await expect(page.locator('#live_youtube')).toContainText('备选 · QA 订阅 B · 香港');
  await expect(page.locator('#recent_youtube')).toContainText('优先出口不可用');
  await expect(page.locator('#live_youtube')).toContainText('通用检测通过，站点检测未通过');
  await expect(page.locator('#recent_netflix')).toBeEmpty();
  if(process.env.HN_MEDIA_SHOTS)await page.locator('#mediaGroup').screenshot({path:process.env.HN_MEDIA_SHOTS+'/switch.png'});
  await page.setViewportSize({width:390,height:844});
  expect(await page.locator('#mediaGroup').evaluate(n=>n.scrollWidth-n.clientWidth)).toBeLessThanOrEqual(1);
});

test('media exits: copy, on-demand checks and explicit pure-mode replacements',async({page})=>{
  await login(page,{hash:'#/routes'});
  await page.click('#poolRefresh');
  await expect(page.locator('[data-pool-health=p1]')).toContainText('62 ms');
  await page.click('#mediaGroup summary');
  await page.click('[data-media=youtube]');
  await page.click('#checkSite');
  await expect(page.locator('#siteResult')).toContainText('204');
  for(const ref of ['sub:s1','pool:p2']){
    await page.selectOption('#exitAdd',ref);await page.click('#exitPlus');
  }
  await page.check('[name=exitFail][value=proxy]');
  await page.click('#copyExits summary');
  await page.check('#copyExits input[value=netflix]');
  await page.click('#exitSave');
  await expect(page.locator('[data-media=netflix]')).toContainText('回落日常默认');
  await expect(page.locator('#routesMore')).toHaveJSProperty('open',false);
  await openSection(page,'sourcePanel');
  await page.click('#btnPureSelf');
  await page.click('#psGo');
  await expect(page.locator('#ps_youtube')).toBeFocused();
  await page.click('#psCancel');
  await expect(page.locator('.btn-del-ap').first()).toBeAttached();
  await openSection(page,'sourcePanel');
  await page.click('#btnPureSelf');
  await page.selectOption('#ps_youtube','keep');
  await page.selectOption('#ps_netflix','pool:p2');
  await page.click('#psGo');
  const doc=await saveAndCapture(page);
  expect(doc.airports||[]).toHaveLength(0);
  expect(doc.self_nodes.every(n=>n.mode==='direct'&&!n.via)).toBeTruthy();
  for(const k of ['youtube','netflix'])expect(doc.general.media_exits[k]).toEqual({members:['pool:p2'],fail_closed:false});
});
test('media exits: change AI priority without changing failure mode',async({page})=>{
  await login(page,{hash:'#/routes'});
  await page.click('.btn-edit-use[data-k=ai]');
  await page.check('#useP_p1');
  await expect(page.locator('#useOrder .item-row').first()).toContainText('QA 中转池');
  await page.click('[data-rank="1"]');
  await page.click('#useSave');
  await expect(page.locator('#use_ai')).toContainText('QA 直连池 → QA 中转池');
  await expect(page.locator('#use_ai')).toContainText('失效改走代理');
});
test('media exits: locate invalid member without opening more settings',async({page})=>{
  await reset(page,{caps:true,valFailPath:'general.media_exits.youtube.members[0]'});
  await login(page,{hash:'#/routes'});
  await openRules(page);await page.click('#btnAddRule');
  await page.fill('#ruleValue','err.example.invalid');await page.click('#ruleSave');
  await page.click('#btnValidateApply');
  await page.getByText('定位修改',{exact:true}).click();
  await expect(page.locator('#exitAdd')).toBeVisible();
  await expect(page.locator('#routesMore')).toHaveJSProperty('open',false);
});

test('media exits: per-service checking is opt-in and independent of copy',async({page})=>{
  await login(page,{hash:'#/routes'});
  await page.click('#mediaGroup summary');
  await page.click('[data-media=stream]');
  await expect(page.locator('#siteAuto')).toBeHidden();
  await page.selectOption('#exitAdd','pool:p1');
  await page.click('#exitPlus');
  await expect(page.locator('#siteAuto')).not.toBeChecked();
  await page.check('#siteAuto');
  await page.click('#copyExits summary');
  await page.check('#copyExits input[value=netflix]');
  await page.click('#exitSave');
  await expect(page.locator('[data-media=stream]')).toContainText('服务探活');
  await page.click('[data-media=netflix]');
  await expect(page.locator('#siteAuto')).not.toBeChecked();
  await page.check('[name=exitFail][value=proxy]');
  await page.click('#copyExits summary');
  await page.check('#copyExits input[value=stream]');
  await page.click('#exitSave');
  const d=await saveAndCapture(page);
  expect(d.general.media_exits.stream).toEqual({members:['pool:p1'],fail_closed:false,service_probe:true});
  expect(d.general.media_exits.netflix).toEqual({members:['pool:p1'],fail_closed:false});
});
test('media exits: explicit checks retry transient errors once and preserve first result',async({page})=>{
  await reset(page,{caps:true,siteReplies:[{http:0,phase:'tls',dns:'resolved'}, {http:200,ms:350},'busy',{http:0,phase:'dns'}]});
  const sent=homenetCalls(page);
  await login(page,{hash:'#/routes'});
  await page.click('#mediaGroup summary');
  await page.click('[data-media=stream]');
  const site=()=>sent.filter(x=>x.p?.query==='service:stream');
  expect(site()).toHaveLength(0);
  await page.click('#checkSite');
  await expect(page.locator('#siteResult')).toContainText('站点握手失败 · DNS 有应答');
  await expect(page.locator('#siteResult')).toContainText('复核 · HTTP 200');
  await page.click('#checkSite');
  await expect(page.locator('#siteResult')).toContainText('路由器忙');
  await expect(page.locator('#siteResult')).toContainText('复核 · DNS 解析失败');
  expect(site()).toHaveLength(4);
});
test('media exits: no retries for reject, initial waiting, certificate failure or closed dialog',async({page})=>{
  await reset(page,{caps:true,siteReplies:[{http:0,group_state:'waiting'}, {http:0,group_state:'reject'},{http:0,phase:'certificate'},{http:0,phase:'timeout'}]});
  const sent=homenetCalls(page);
  await login(page,{hash:'#/routes'});
  await page.click('#mediaGroup summary');await page.click('[data-media=stream]');
  for(const word of ['等待首次探活','策略已拒绝','证书校验失败','检测超时']){
    await page.click('#checkSite');
    await expect(page.locator('#siteResult')).toContainText(word);
  }
  await page.click('#modalCloseBtn');
  await page.waitForTimeout(2800);
  expect(sent.filter(x=>x.p?.query==='service:stream')).toHaveLength(4);
});

test('Dedicated exits show confirmed recovery reasons and discard stale hints',async({page})=>{
  await reset(page,{caps:true,lowReview:true});
  await login(page,{hash:'#/routes'});
  let recheck='front',selected='REJECT';
  await page.route('**/ubus',async route=>{
    if(route.request().postDataJSON().params?.[2]!=='network_review')return route.continue();
    const response=await route.fetch();
    const json=await response.json();
    json.result[1].health={media:{HQ_IP:[selected],AI:['PROXY']},switches:{
      HQ_IP:{to:'REJECT',recheck},AI:{to:'REJECT',recheck:'front'}
    }};
    return route.fulfill({response,json});
  });
  for(const [code,label] of [['front','前置仍在拒绝'],['front_ok','等待复核落地池'],['timeout','公网检测超时'],['timeout_retry','将补测一次'],['landing','落地池复测未通过']]){
    recheck=code;
    await page.click('#poolRefresh');
    await expect(page.locator('#use_hq_ip [data-recovery]')).toHaveText(new RegExp(label));
    await expect(page.locator('#use_ai [data-recovery]')).toHaveCount(0);
  }
  selected='pool:main';
  await page.click('#poolRefresh');
  await expect(page.locator('#use_hq_ip [data-recovery]')).toHaveCount(0);
});

test('Saved paths: pool overrides reach the overview and dependent draft edits suppress the live exit',async({page})=>{
  await reset(page,{routeExperience:true,unusedNode:true});
  await page.route('**/ubus',async route=>{
    const method=route.request().postDataJSON().params?.[2];
    if(!['intent_get','network_review'].includes(method))return route.continue();
    const response=await route.fetch(),json=await response.json(),data=json.result[1];
    if(method==='intent_get'){
      const d=data.intent;
      d.front_groups[0].fallback='reject';
      d.front_groups.push({id:'front2',label:'备用',members:['node:n3'],fallback:'reject'});
      d.exit_groups=[{id:'work',members:['pool:p2'],fail_closed:true}];
    }else data.health={recovery_state:'applied',paths:{'exit:work':'pool:p2'}};
    return route.fulfill({response,json});
  });
  await login(page);
  const chain=page.locator('.flow-chain').nth(1);
  await expect(chain.locator('.flow-chip')).toHaveText(['家庭设备','香港前置','QA 中转池','目标网站']);
  await page.click('[data-tab=routes]');
  const status=page.locator('[data-path-live="exit:work"]'), pool=page.locator('[data-pool-health=p2]');
  const refresh=async(text:string)=>{
    await page.click('#poolRefresh');
    await expect(status).toHaveText(text);
  };
  const active='当前选择 · QA 中转池';
  await refresh(active);
  for(const action of ['front','member','unrelated']){
    if(action==='member'){
      await page.click('[data-path=front_groups][data-id=front1]');
      await page.click('[data-pdel="0"]');
      await page.selectOption('#pathPick','node:n3');
      await page.click('#pathAdd');
      await page.click('#pathSave');
    }else{
      const id=action==='front'?'p2':'p1';
      await page.click('.btn-edit-pool[data-id='+id+']');
      await page.selectOption('#poolFront','front:front2');
      await page.click('#poolSave');
    }
    await expect(page.locator('#modalHost .modal-card')).toHaveCount(0);
    if(action!=='unrelated')await expect(status.locator('xpath=ancestor::div[@class="lnRow"]')).toContainText('QA unused');
    await refresh(action==='unrelated'?active:'尚未生效');
    if(action!=='unrelated')await expect(pool).toHaveText('尚未生效');
    await page.click('#btnDiscardDraft');
    await refresh(active);
  }
});

test('Single-hop paths: saved first-hop diagnostics survive contention and low memory',async({page})=>{
  await reset(page,{routeExperience:true,lowReview:true});
  await login(page,{hash:'#/routes'});
  await page.click('#poolRefresh');
  await expect(page.locator('[data-path-live="front:front1"]')).toContainText('内存不足，等待复核');
  let to='node:n1',recheck='pending',reads=0;
  await page.route('**/ubus',async route=>{
    if(route.request().postDataJSON().params?.[2]!=='network_review') return route.continue();
    const response=await route.fetch();
    const json=await response.json();
    if(++reads<=2){
      json.result[1]={ok:false,code:'E_BUSY',envelope:{v:1,ok:false,code:'E_BUSY'}};
      return route.fulfill({response,json});
    }
    json.result[1].health={paths:{'front:front1':'node:n1'},front_checks:{'front:front1':{to,recheck}}};
    await route.fulfill({response,json});
  });
  const pathStatus=page.locator('[data-path-live="front:front1"]');
  for(const [code,label] of [['pending','正在复核'],['target','检测地址可能异常'],['landing','请检查落地'],['unconfirmed','前置待确认']]){
    recheck=code;
    await page.click('#poolRefresh');
    await expect(pathStatus).toContainText(label);
    if(code==='pending')expect(reads).toBe(3);
  }
  to='node:n2';
  await page.click('#poolRefresh');
  await expect(pathStatus).not.toContainText('前置待确认');
  await page.unroute('**/ubus');
});

test('Single-hop paths: pure self, custom front and auto pool, no recursive member',async({page})=>{
  await reset(page,{caps:true,lowReview:true});
  await login(page,{hash:'#/routes'});
  await openSection(page,'sourcePanel');
  await page.click('#btnPureSelf');
  await page.click('#psGo');
  await openSection(page,'strategy');
  await expect(page.locator('#pathPanel')).toBeVisible();
  await page.click('[data-path=front_groups]:not([data-id])');
  await expect(page.locator('#pathFast')).not.toBeChecked();
  await page.check('#pathFast');
  await page.fill('#pathLabel','香港前置');
  await page.selectOption('#pathPick','node:n1');
  await page.click('#pathAdd');
  await page.click('#pathSave');
  await page.click('#poolRefresh');
  await expect(page.locator('[data-path-live="front:front_1"]')).toContainText('尚未生效');
  await openNodesMore(page);
  await page.click('.btn-edit-node[data-id=n1]');
  await page.selectOption('#nodeMode','relay');
  await page.click('#nodeSave');
  await expect(page.locator('#nodeSave')).toBeVisible();
  await page.click('#modalCloseBtn');
  await page.click('.btn-edit-node[data-id=n2]');
  await page.selectOption('#nodeMode','relay');
  await page.selectOption('#nodeVia','front:front_1');
  await page.click('#nodeSave');
  await openSection(page,'strategy');
  await page.click('#btnAddPool');
  await page.fill('#poolId','auto_jp');
  await page.check('#autoPool');
  await page.selectOption('#autoRegion','JP');
  await page.selectOption('#autoMode','relay');
  await expect(page.locator('#poolPreview')).toContainText('QA 节点 1');
  await page.click('#poolSave');
  const doc=await saveAndCapture(page);
  expect(doc.airports).toEqual([]);
  expect(doc.front_groups[0]).toMatchObject({members:['node:n1'],fallback:'reject',fast_recovery:true});
  expect(doc.self_nodes[1].via).toEqual({front_group:'front_1'});
  expect(doc.self_pools.at(-1)).toMatchObject({members:[],auto:{mode:'relay',region:'JP'}});
});
test('Single-hop paths: English counts and editor titles preserve user names and policies',async({page})=>{
  await reset(page,{caps:true});
  await page.setViewportSize({width:390,height:844});
  await login(page,{hash:'#/routes'});
  await preference(page,'#selLang','en');
  const panel=page.locator('#strategy');
  await expect(panel).toBeVisible();
  for(const [type,label,member] of [['front','front group','node:n1'],['exit','exit group','pool:p1']]){
    const add=panel.locator('[data-path='+type+'_groups]:not([data-id])');
    if(type==='exit')await routeMore(page,'[data-path=exit_groups]:not([data-id])');
    await expect(add).toHaveText('+ Add '+label);
    await add.click();
    await expect(page.locator('#modalHost')).toContainText('Add '+label);
    const custom='自定义 '+type;
    await page.fill('#pathLabel',custom);
    await page.selectOption('#pathPick',member);
    await page.click('#pathAdd');
    await page.click('#pathSave');
    await expect(panel).toContainText(custom);
    await panel.locator('[data-path='+type+'_groups][data-id]').click();
    await expect(page.locator('#modalHost')).toContainText('Edit '+label);
    await expect(page.locator('#pathLabel')).toHaveValue(custom);
    await expect(page.locator('#pathFail')).toHaveValue('reject');
    await noHorizontalOverflow(page);
    await page.click('#modalCloseBtn');
  }
  await expect(panel.locator('#frontCard .lnHeading')).toContainText('First-hop pools · 1');
  await expect(panel.locator('.card-title').first()).toContainText('· 5');
  await preference(page,'#selLang','zh');
  await expect(panel.locator('#frontCard .lnHeading')).toContainText('前置池 · 1');
  await expect(panel.locator('.card-title').first()).toContainText('· 5');
  await noHorizontalOverflow(page);
});
test('Single-hop paths: mixed members, exit group and ordered region',async({page})=>{
  await reset(page,{caps:true,costFront:true});
  await login(page,{hash:'#/routes'});
  await page.click('#btnAddPool');
  await page.fill('#poolId','mixed');
  await page.check('#poolM_n1');
  await page.check('#poolM_n2');
  await page.click('#poolSave');
  await expect(page.locator('#strategy')).toContainText('混合 · 直连 1 / 中转 1');
  await expect(page.locator('#pathPanel')).toBeVisible();
  await routeMore(page,'[data-path=exit_groups]:not([data-id])');
  await page.click('[data-path=exit_groups]:not([data-id])');
  await expect(page.locator('#pathFast')).toHaveCount(0);
  await page.fill('#pathLabel','音乐');
  await page.selectOption('#pathPick','pool:mixed');
  await page.click('#pathAdd');
  await page.selectOption('#pathPick','sub:s2');
  await page.selectOption('#pathRegion','HK');
  await page.click('#pathAdd');
  await page.selectOption('#pathFail','proxy');
  await page.click('#pathSave');
  await openServiceSources(page);
  await page.selectOption('#cardServices [data-service=spotify]','exit:exit_1');
  await expect(page.locator('#cardServices [data-service=spotify]')).toHaveValue('exit:exit_1');
  await page.click('[data-tab=routes]');
  await openNodesMore(page);
  await page.click('.btn-edit-node[data-id=n2]');
  await page.selectOption('#nodeVia','role:low_cost');
  await page.selectOption('#nodeViaRegion','JP');
  await page.click('#nodeSave');
  const doc=await saveAndCapture(page,true);
  expect(doc.exit_groups[0]).toMatchObject({members:['pool:mixed','sub:s2:HK'],fail_closed:false});
  expect(doc.service_routes.spotify).toBe('exit:exit_1');
  expect(doc.self_nodes[1].via).toEqual({role:'low_cost',region:'JP'});
  expect(doc.self_nodes[0].mode).toBe('direct');
});

test('Single-hop paths: guard against self-reference and route a service in the group',async({page})=>{
  await reset(page,{caps:true});
  await login(page,{hash:'#/routes'});
  await page.setViewportSize({width:390,height:840});
  await expect(page.locator('#pathPanel')).toBeVisible();
  await page.click('[data-path=front_groups]');
  await page.fill('#pathLabel','First');
  await page.check('#pathFast');
  await page.selectOption('#pathFail','direct');
  await expect(page.locator('#pathPick option[value="node:n2"]')).toHaveCount(0);
  await page.selectOption('#pathPick','node:n1');
  await page.click('#pathAdd');
  await page.check('#lnSkip');
  await page.click('#pathSave');
  await page.click('[data-path=front_groups][data-id=front_1]');
  await expect(page.locator('#pathFast')).toBeChecked();
  await expect(page.locator('#pathFail')).toHaveValue('direct');
  await page.uncheck('#pathFast');
  await page.click('#pathSave');
  await page.click('#btnAddPool');
  await page.fill('#poolId','loop');
  await page.check('#poolM_n1');
  await page.selectOption('#poolFront','front:front_1');
  await page.click('#poolSave');
  await expect(page.locator('#toastHost')).toContainText('前置节点不能');
  await page.click('#modalCloseBtn');
  await routeMore(page,'[data-path=exit_groups]');
  await page.click('[data-path=exit_groups]');
  await page.fill('#pathLabel','Music');
  await page.selectOption('#pathPick','pool:p1');
  await page.click('#pathAdd');
  await page.locator('#modalBody [data-service="spotify"]').check();
  await expect(page.locator('#pathSave')).toBeEnabled();
  await page.click('#pathSave');
  const doc=await saveAndCapture(page,true);
  expect(doc.self_pools).toHaveLength(2);
  expect(doc.front_groups[0].fallback).toBe('direct');
  expect(doc.front_groups[0]).not.toHaveProperty('fast_recovery');
  expect(doc.exit_groups[0].fail_closed).toBe(true);
  expect(doc.service_routes.spotify).toBe('exit:exit_1');
});

test('media exits: Smart pool selection and explicit stale pin release',async({page})=>{
  await reset(page,{smartPool:true,stalePin:true});
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  await page.click('#mediaGroup summary');
  await expect(page.locator('#live_netflix')).toContainText('QA 中转池 → 智能选择');
  await expect(page.locator('#live_netflix')).toContainText('固定选择已不在候选中');
  await expect(page.locator('#live_youtube')).toContainText('手动固定');
  await page.click('[data-media=netflix]');
  const records=page.locator('#modalHost details').filter({hasText:'池与节点记录'});
  await records.locator('summary').click();
  await expect(records).toContainText('QA 中转池 · 可用');
  await expect(records).toContainText('不可用');
  await expect(records).not.toContainText('检测时间未知');
  await page.click('#unpinMedia');
  expect(calls.some(c=>c.m==='media_unpin')).toBe(false);
  await page.click('#unpinMedia');
  await expect(page.locator('#pinNote')).toHaveText('已解除旧固定');
  expect(calls.filter(c=>c.m==='media_unpin').map(c=>c.p)).toEqual([{group:'NETFLIX',confirm:true}]);
  await expect(page.locator('#live_netflix')).not.toContainText('固定选择已不在候选中');
  await expect(page.locator('#live_youtube')).toContainText('手动固定');
  expect(calls.some(c=>['intent_set','dns_reconnect','task_start_apply'].includes(c.m))).toBe(false);
});

test('Route review shows changed paths and fail policy without saving or probing',async({page})=>{
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  await page.click('#mediaGroup summary');
  await page.click('[data-media=youtube]');
  await page.selectOption('#exitAdd','pool:p2');
  await page.click('#exitPlus');
  await page.click('#exitSave');
  await page.click('#previewChanges');
  const flow=page.locator('#modalBody details');
  await expect(flow).toHaveCount(1);
  for(const text of ['YouTube','日常默认 / 成本优化','QA 订阅 A → QA 节点 2','拒绝连接','DNS · 跟随 · YouTube'])await expect(flow).toContainText(text);
  await expect(flow).not.toContainText('Netflix');
  await page.click('#modalCloseBtn');
  await page.click('[data-media=youtube]');
  await page.check('[name=exitFail][value=proxy]');
  await page.click('#exitSave');
  await page.click('#previewChanges');
  await expect(flow).toContainText('回落日常默认');
  expect(calls.some(x=>/intent_set|secret_set|^task_start/.test(x.m)||x.m==='network_review'&&x.p.draft)).toBe(false);
});

test('Route review follows indirect references, keeps auto pools, DNS and manual fail policy',async({page})=>{
  await reset(page,{routeExperience:true,unusedNode:true});
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  await openNodesMore(page);
  const edit=async()=>{
    await page.click('.btn-edit-node[data-id=n1]');
    await page.click('#nodeLinks summary');
    await expect(page.locator('#nodeLinks')).toContainText('自动香港');
    await expect(page.locator('#nodeLinks input')).toHaveCount(2);
  };
  await edit();
  await page.selectOption('#nodeReplace','n2');
  await expect(page.locator('#linkHint')).toContainText('不能再中转');
  await page.click('#nodeSave');
  await expect(page.locator('#nodeSave')).toBeVisible();
  await page.selectOption('#nodeReplace','n3');
  await page.click('#modalCloseBtn');
  await expect(page.locator('#previewChanges')).toHaveCount(0);
  await edit();
  await page.selectOption('#nodeReplace','n3');
  await page.click('#nodeSave');
  await page.click('#previewChanges');
  const flow=page.locator('#modalBody details').filter({hasText:'YouTube'});
  for(const text of ['香港前置','QA 节点 1','QA unused','回落标准前置','拒绝连接','DNS'])await expect(flow).toContainText(text);
  await expect(page.locator('#modalBody details').filter({hasText:'自定义规则 #1'})).toContainText('指定 · 国内解析');
  await expect(page.locator('#modalBody')).not.toContainText('demo.example');
  await page.click('#modalCloseBtn');
  expect(calls.some(x=>/intent_set|secret_set|secret_delete/.test(x.m))).toBe(false);
  const doc=await saveAndCapture(page);
  expect(doc.self_pools[0].members).toEqual(['n3']);
  expect(doc.self_pools[2].auto).toEqual({region:'HK'});
  expect(doc.front_groups[0].members).toEqual(['node:n3']);
  expect(doc.front_groups[0].fallback).toBe('standard');
  expect(doc.general.media_exits.youtube.fail_closed).toBe(true);
  expect(doc.custom_rules[0].dns_target).toBe('DIRECT');
  expect(doc.self_nodes.map(n=>n.node_ref)).toEqual(['node_n1','node_n2','node_n3']);
});

for(const [scenario,message] of [['duplicateMember','节点已在组内'],['frontLoop','前置节点不能同时作为本池落地']]){
  test('Route review rejects invalid membership and permits selective replacement '+scenario,async({page})=>{
    await reset(page,{routeExperience:true,unusedNode:true,[scenario]:true});
    await login(page,{hash:'#/routes'});
    await openNodesMore(page);
    await page.click('.btn-edit-node[data-id=n1]');
    await page.click('#nodeLinks summary');
    await page.selectOption('#nodeReplace','n3');
    await expect(page.locator('#linkHint')).toContainText(message);
    await page.click('#nodeSave');
    const duplicate=scenario==='duplicateMember';
    await page.locator('#nodeLinks input').nth(duplicate?0:1).uncheck();
    await page.click('#nodeSave');
    const doc=await saveAndCapture(page);
    expect(doc.self_pools[0].members).toEqual(duplicate?['n1','n3']:['n3']);
    expect(doc.front_groups[0].members).toEqual([duplicate?'node:n3':'node:n1']);
  });
}

for(const [code,reason] of [['404','链接可能已过期'],['controller_404','控制器未找到订阅'],['403','核对订阅权限'],['empty','当前列表为空'],['format','订阅格式错误'],['timeout','更新超时']]){
  test('Subscription diagnosis distinguishes controller, provider and retained membership '+code,async({page})=>{
    await reset(page,{subDiagnostic:code,noCache:code==='empty',taskPolls:0});
    await login(page,{hash:'#/routes'});
    const calls=homenetCalls(page);
    await openSection(page,'sourcePanel');
    await page.click('.btn-sub-update[data-id=s1]');
    const note=page.locator('#subSt_s1 .sourceAlert');
    await expect(note).toBeVisible();
    await expect(note).toContainText(reason);
    if(code!=='404')await expect(note).not.toContainText('可能已过期');
    if(code!=='empty')await expect(note).toContainText('原节点仍在 90 个');
    await expect(page.locator('#subSt_s2 .sourceAlert')).toHaveCount(0);
    expect(calls.filter(x=>x.m==='task_start_sub_update')).toHaveLength(1);
    expect(calls.some(x=>x.m==='intent_set'||x.m==='secret_set')).toBe(false);
  });
}

test('Route review groups shared paths, previews manual DNS and escapes labels without mutating the draft',async({page})=>{
  await reset(page,{routeExperience:true,unusedNode:true});
  await login(page,{hash:'#/routes'});
  const checks=await page.evaluate(()=>{
    const h=(window as any).HomeNetUI;
    const a=structuredClone(h.S.saved);
    a.custom_rules[0].target='DIRECT';
    a.custom_rules[0].dns_target='pool:p2';
    const b=structuredClone(a);
    b.front_groups[0].members=['node:n3'];
    b.self_nodes[2].label='<img src=x onerror=alert(1)>';
    const prev=JSON.stringify([a,b]);
    const flows=h.routeChanges(a,b);
    return {untouched:prev===JSON.stringify([a,b]),flows:flows.map(x=>({names:x.names,dns:x.after[3]})),same:h.routeChanges(a,a).length};
  });
  expect(checks.untouched).toBe(true);
  expect(checks.same).toBe(0);
  expect(checks.flows.some(x=>x.names.includes('OpenAI')&&x.names.includes('Anthropic'))).toBe(true);
  expect(checks.flows.find(x=>x.names[0].includes('#1')).dns).toContain('指定 · 落地池');
  await openNodesMore(page);
  await page.click('.btn-edit-node[data-id=n1]');
  await page.fill('#nodeLabel','<img src=x onerror=alert(1)>');
  await page.click('#nodeSave');
  await page.click('#previewChanges');
  await expect(page.locator('#modalBody img')).toHaveCount(0);
  await expect(page.locator('#modalBody')).toContainText('<img src=x');
});

test('Local diagnostics: switch duration, route evidence, cached VPS and no automatic changes',async({page})=>{
  await reset(page,{streamSwitch:true,cacheMismatch:true});
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  await page.click('#mediaGroup summary');
  await expect(page.locator('#recent_youtube')).toContainText('QA 中转池');
  await page.click('[data-media=youtube]');
  await page.click('#switchDetails summary');
  await expect(page.locator('#switchDetails')).toContainText('保持 86 秒');
  await expect(page.locator('#switchDetails')).toContainText('不代表实际断网时长');
  await page.click('#modalCloseBtn');
  await page.click('[data-tab=maintenance]');
  await page.click('[data-section=maintNodes]');
  await page.click('#match_7 summary');
  await expect(page.locator('.vps-row').filter({has:page.locator('#match_7')}).locator('.item-main > .item-meta').first()).toContainText('上次缓存');
  await expect(page.locator('.vps-row').filter({has:page.locator('#match_7')}).locator('.mn-row .mn-meta .pill.amber').first()).toContainText('上次缓存');
  await expect(page.locator('#match_7')).toContainText('上次缓存');
  await expect(page.locator('#match_7')).toContainText('两份列表不同步');
  await expect(page.locator('#match_7')).toContainText('QA 节点 1');
  expect(calls.some(x=>/^task_start|intent_set|secret_set|dns_reconnect/.test(x.m)||x.p.dns_probe)).toBe(false);
});
test('Local diagnostics: preview services and coverage without transmitting the file or altering rules',async({page})=>{
  await login(page,{hash:'#/routes'});
  await page.setViewportSize({width:390,height:844});
  await openServiceSources(page);
  const calls=homenetCalls(page);
  await page.click('#sourceImpact');
  const read=async(report:any)=>page.setInputFiles('#sourceFile',{name:'delta.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify(report))});
  await read({version:1,added:['youtube'],removed:['old-test'],related:['!openai','@ads','@domestic']});
  await expect(page.locator('#sourceResult')).toContainText('基础广告拦截');
  await expect(page.locator('#sourceResult')).toContainText('国内常用应用直连');
  await expect(page.locator('#sourceResult')).toContainText('YouTube');
  await expect(page.locator('#sourceResult')).toContainText('AI 专用');
  await expect(page.locator('#sourceResult')).toContainText('old-test');
  await read({version:1,added:['<img src=x>'],removed:[],related:[]});
  await expect(page.locator('#sourceResult')).toContainText('清单无效');
  expect(calls.some(x=>JSON.stringify(x).includes('old-test')||x.m==='intent_set')).toBe(false);
  await page.click('#modalCloseBtn');
  await expect(page.locator('#previewChanges')).toHaveCount(0);
});

test('Domain delta shows local service and independent DNS on overlapping samples only',async({page})=>{
  await reset(page,{routeExperience:true});
  await login(page,{hash:'#/routes'});
  await page.setViewportSize({width:390,height:844});
  await openServiceSources(page);
  const calls=homenetCalls(page);
  await page.click('#sourceImpact');
  const box=page.locator('#sourceResult');
  const row={id:'openai',added:{count:13,examples:['.example.invalid']},removed:{count:1,examples:['=old.example.invalid']}};
  const other={...row,id:'youtube',added:{count:2,examples:['=example.invalid','.ample.invalid']}};
  const read=(changes:any[])=>page.setInputFiles('#sourceFile',{name:'delta.json',mimeType:'application/json',
    buffer:Buffer.from(JSON.stringify({version:2,before:'0'.repeat(64),after:'1'.repeat(64),changes}))});
  await read([row,other]);
  await expect(box.locator('summary').first()).toContainText('AI 专用 · DNS AI 专用 · +13 −1');
  await expect(box.locator('details[open]')).toContainText('#1 → 落地池 QA 中转池 · DNS 国内解析');
  await expect(box.locator('details').last()).not.toContainText('#1');
  await expect(box.locator('details[open]')).toContainText('=old.example.invalid');
  for(const bad of [[row,row],[{...row,added:{count:0,examples:['.x']}}],
    [{...row,added:{count:1,examples:['=<img src=x>']}}],[{...row,id:'constructor'}]]) {
    await read(bad);
    await expect(box).toContainText('清单无效');
  }
  await expect(box.locator('img')).toHaveCount(0);
  expect(calls.some(x=>JSON.stringify(x).includes('old.example.invalid')||x.m==='intent_set')).toBe(false);
  await page.click('#modalCloseBtn');
  await expect(page.locator('#previewChanges')).toHaveCount(0);
});

test('Rule impact links counts to configured exits without assuming domain hits',async({page})=>{
  await reset(page,{routeExperience:true});
  await login(page,{hash:'#/routes'});
  await page.setViewportSize({width:390,height:844});
  const before=await page.evaluate(()=>{
    const h=(window as any).HomeNetUI,d=h.S.draft;
    d.service_routes={openai:'pool:p2'};
    d.general.disabled_rules={netflix:true};
    d.custom_rules.push({type:'GEOSITE',value:'openai',target:'REJECT',priority:'extra'});
    h.render();
    return JSON.stringify(d);
  });
  await openServiceSources(page);
  await page.click('#sourceImpact');
  const calls=homenetCalls(page),box=page.locator('#sourceResult');
  const preview='上游预览，服务目录及包含关系未变，本次未更新锁定快照';
  const table=['## 重点服务域名变化','',preview,'','| 服务 | 新增 | 移除 |','|---|---:|---:|',
    '| openai | 1 | 2 |','| netflix | 0 | 1 |','| steam | 1 | 1 |','| apple | 1 | 0 |','',
    '仅统计完整域名和域名后缀。请单独核对个人例外、出口及 DNS。',''].join('\r\n');
  const read=(text:string)=>page.setInputFiles('#sourceFile',{name:'changes.md',mimeType:'text/markdown',buffer:Buffer.from(text)});
  await read(table);
  await expect(box).toContainText('上游预览 · 仅有数量');
  await expect(box.locator('summary').first()).toContainText('已指定 · 落地池 QA 中转池 · DNS 落地池 QA 中转池 · +1 −2');
  await expect(box.locator('details[open]')).toContainText('直接引用');
  await expect(box.locator('details[open]')).toContainText('#2 → 拒绝 · 补充');
  await expect(box).not.toContainText('#1 →');
  await expect(box).not.toContainText('疑似重叠');
  await expect(box).toContainText('Netflix → 不启用');
  await expect(box).toContainText('未单独分流');
  await expect(box).toContainText('默认规则 · 直连优先 · DNS 国内解析');
  expect(await page.locator('#modalBody').evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true);
  await read(table.replace(preview,'本次锁定的公开快照'));
  await expect(box).toContainText('锁定快照');
  for(const invalid of [table.replace('steam','<img>'),table.replace('steam','openai'),table.replace('1 | 2','-1 | 2'),
    table.replace(preview,'<a href="/">'),table.repeat(6),table+'x'.repeat(262144)]){
    await read('');
    await expect(box).toHaveText('暂无变化');
    await read(invalid);
    await expect(box).toContainText('清单无效');
    await expect(box.locator('img,a')).toHaveCount(0);
  }
  expect(calls.some(x=>/^(network_review|intent_set|secret_|task_start)/.test(x.m)||JSON.stringify(x).includes('重点服务'))).toBe(false);
  expect(await page.evaluate(()=>JSON.stringify((window as any).HomeNetUI.S.draft))).toBe(before);
});

test('Rule impact separates removed service references and both directions of domain overlap',async({page})=>{
  await reset(page,{routeExperience:true});
  await login(page,{hash:'#/routes'});
  const before=await page.evaluate(()=>{
    const h=(window as any).HomeNetUI,d=h.S.draft;
    d.service_routes={openai:'AI'};
    d.custom_rules[0].priority='force';
    d.custom_rules.push(
      {type:'DOMAIN-SUFFIX',value:'test.invalid',target:'DIRECT',priority:'extra'},
      {type:'DOMAIN',value:'demo.example.invalid',target:'REJECT',disabled:true});
    h.render();
    return JSON.stringify(d);
  });
  await openServiceSources(page);
  await page.click('#sourceImpact');
  const calls=homenetCalls(page),box=page.locator('#sourceResult');
  const read=(report:any)=>page.setInputFiles('#sourceFile',{name:'delta.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify(report))});
  await read({version:1,removed:['openai'],added:[],related:[]});
  await expect(box).toContainText('移除服务');
  await expect(box).toContainText('OpenAI · 已指定 · AI 专用 · DNS AI 专用');
  const unchanged={version:2,before:'a'.repeat(64),after:'a'.repeat(64),changes:[]};
  await read(unchanged);
  await expect(box).toHaveText('暂无变化');
  const changes=[{id:'openai',added:{count:10,examples:['.example.invalid','=othertest.invalid']},
    removed:{count:1,examples:['=api.test.invalid']}}];
  await read({...unchanged,changes});
  await expect(box).toContainText('清单无效');
  await read({...unchanged,after:'b'.repeat(64),changes});
  const detail=box.locator('details[open]');
  await expect(detail).toContainText('新增 · #1 → 落地池 QA 中转池 · DNS 国内解析 · 强制 · 独立 DNS');
  await expect(detail).toContainText('移除 · #2 → 直连 · DNS 国内解析 · 补充 · DNS 跟随出口');
  await expect(detail).not.toContainText('#3');
  await expect(detail).toContainText('未列出的域名无法核对个人例外');
  await read({...unchanged,after:'b'.repeat(64),changes:[{id:'netflix',added:{count:0,examples:[]},removed:{count:0,examples:[]}}]});
  await expect(box).toHaveText('暂无变化');
  expect(calls.some(x=>/^(network_review|intent_set|secret_|task_start)/.test(x.m)||JSON.stringify(x).includes('api.test.invalid'))).toBe(false);
  expect(await page.evaluate(()=>JSON.stringify((window as any).HomeNetUI.S.draft))).toBe(before);
});

test('Staged loading shows overview before optional reads and discards a delayed VPS result', async ({page})=>{
  await reset(page,{caps:true});
  const calls=homenetCalls(page);
  let release!:()=>void, seen!:()=>void, finished!:()=>void;
  const ready=new Promise<void>(r=>{seen=r}), gate=new Promise<void>(r=>{release=r});
  const done=new Promise<void>(r=>{finished=r});
  let held=false;
  await page.route('**/ubus',async route=>{
    if(route.request().postDataJSON().params?.[2]!=='nezha_status'||held)return route.continue();
    held=true;
    const response=await route.fetch(),json=await response.json();
    json.result[1].vps[0].status='offline';
    seen(); await gate;
    await route.fulfill({response,json});finished();
  });
  await login(page);
  expect(calls.some(x=>['sub_status','nezha_status','snapshots','web_config'].includes(x.m))).toBe(false);
  await page.click('[data-tab=maintenance]');
  await ready;
  await page.click('[data-tab=routes]');
  await expect(page.locator('#subSt_s1')).toContainText('在线 80');
  await editSource(page,0);
  await page.fill('#apLabel','QA local draft');
  await page.click('#apEditSave');
  await page.evaluate(()=>(window as any).HomeNetUI.refreshAfterTask());
  await page.click('[data-tab=maintenance]');
  await page.click('[data-section=maintNodes]');
  await expect(page.locator('.mn-row[data-name="r1"]')).toBeVisible();
  release();await done;
  await page.waitForLoadState('networkidle');
  expect(await page.evaluate(()=>{
    const {S}=(window as any).HomeNetUI;
    return [S.nezha.vps[0].status,S.draft.subs[0].label];
  })).toEqual(['online','QA local draft']);
  expect(calls.filter(x=>x.m==='nezha_status')).toHaveLength(2);
});

test('Subscription expiry differentiates unreported and unlimited and keeps old counts on malformed refresh',async({page})=>{
  await reset(page,{caps:true});
  await page.clock.setFixedTime(new Date('2026-12-06T14:05:00Z'));
  let step=0;
  await page.route('**/ubus',async route=>{
    if(route.request().postDataJSON().params?.[2]!=='sub_status')return route.continue();
    const response=await route.fetch(),json=await response.json(),data=json.result[1];
    if(!step){data.subs[0].expire=-1;data.subs[1].expire=0;}
    else if(step===1)delete data.subs;
    else {data.subs[0].expire=1;data.subs[1].expire=Math.floor(Date.now()/1000)+14*86400;}
    return route.fulfill({response,json});
  });
  await login(page,{hash:'#/routes'});
  await expect(page.locator('#subSt_s1 .sourceExpiry')).toHaveText('未提供');
  await expect(page.locator('#subSt_s2 .sourceExpiry')).toHaveText('无到期限制');
  step=1;
  await page.evaluate(()=>(window as any).HomeNetUI.refreshAfterTask());
  await expect(page.locator('#subSt_s1')).toContainText('在线 80');
  step=2;
  await page.evaluate(()=>(window as any).HomeNetUI.refreshAfterTask());
  await expect(page.locator('#subSt_s1 .sourceExpiry')).toContainText('已过期');
  await expect(page.locator('#subSt_s2 .sourceExpiry')).toContainText('剩余');
});

test('Subscription counters and clock must be usable before warnings',async({page})=>{
  await reset(page,{caps:true});
  const at='2026-12-06T14:05:00Z';
  await page.clock.setFixedTime(new Date(at));
  await login(page,{hash:'#/routes'});
  const row=page.locator('#subSt_s1');
  await expect(row).toContainText('在线 80');
  const update=(upload:number,download:number,total:number,days:number,clock=at)=>
    page.evaluate(({upload,download,total,days,clock,at})=>{
      const H=(window as any).HomeNetUI;
      H.subRecordRead({at:clock,available:true,subs:[{id:'s1',nodes:2,alive:1,upload,download,total,
        expire:Date.parse(at)/1000+days*86400}]});
    },{upload,download,total,days,clock,at});
  const max=Number.MAX_SAFE_INTEGER;
  for(const [up,down,total] of [[-1,-1,10],[10,-1,10],[-1,10,10],[max,1,10],[max+1,0,10],[0,0,max+1],[0,0,0]]){
    await update(up,down,total,8);
    await expect(row.locator('.sourceTraffic')).toHaveText('未知');
    await expect(row.locator('.sub-bar,.pill')).toHaveCount(0);
  }
  await update(0,8999,10000,8);
  await expect(row.locator('.high,.pill,.amber')).toHaveCount(0);
  await update(0,9,10,7);
  await expect(row).toContainText('7 天后到期');
  await expect(row).toContainText('流量即将用完');
  await expect(row.locator('.bar-fill.amber')).toHaveCount(1);
  await update(0,0,10,1,'1970-01-01T00:00:00Z');
  await expect(row.locator('.sourceExpiry .sourceMeta')).toHaveText('未知');
  await expect(row.locator('.high,.pill,.amber')).toHaveCount(0);
});

test('Replacing a subscription previews fixed, role and regional links without fetching or mutating anything',async({page})=>{
  await reset(page,{caps:true});
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  await page.evaluate(()=>{
    const d=(window as any).HomeNetUI.S.draft;
    d.front_groups.push({id:'qa',label:'QA front',members:['sub:s1:HK'],fallback:'reject'});
    d.exit_groups.push({id:'media',label:'QA exit',members:['sub:s1:JP'],fail_closed:true});
    d.self_nodes.push({id:'m',mode:'relay',via:{role:'standard',region:'KR'}});
    d.self_nodes.push({id:'q',mode:'relay',via:{role:'low_cost',region:'SG'}});
  });
  await editSource(page,0);
  await expect(page.locator('#replacementAreas')).toBeHidden();
  await page.fill('#apUrl','https://sub.example.invalid/new');
  const areas=page.locator('#replacementAreas');
  for(const label of ['HK','JP','KR','QA 节点 2'])await expect(areas).toContainText(label);
  await expect(areas).not.toContainText('SG');
  await expect(page.locator('#modalBody details')).toContainText('QA front');
  await expect(page.locator('#modalBody details')).toContainText('QA exit');
  await page.click('#modalCloseBtn');
  expect(calls.some(x=>x.m==='secret_set'||x.m==='intent_set'||x.m.startsWith('task_start'))).toBe(false);
});

test('VPS impact includes front-only and grouped nodes, separates auto exclusions and unsaved paths',async({page})=>{
  await reset(page,{caps:true,routeExperience:true,unusedNode:true,streamSwitch:true});
  await login(page,{hash:'#/maintenance'});
  await page.click('[data-section=maintNodes]');
  const calls=homenetCalls(page);
  await page.evaluate(()=>{
    const h=(window as any).HomeNetUI;
    for(const d of [h.S.saved,h.S.draft]){
      d.self_pools[0].nodes=['n3'];
      d.self_pools[2].auto.exclude=['n1'];
      d.front_groups[0].fallback='reject';
      d.custom_rules[0].dns_target='pool:p2';
      d.custom_rules[0].target='DIRECT';
    }
    h.S.draft.front_groups[0].members=['node:n3'];
    h.S.draft.self_pools[2].auto.exclude=[];
    h.S.draft.self_pools[2].label='<img src=x>';
    h.S.nezha.vps[0].nodes.nodes.find((x:any)=>x.name==='ex_vm_38080').node_id='n1';
    h.render();
  });
  for(const sel of ['.btn-mn-act[data-name="r1"][data-act="remove"]','.btn-mn-act[data-name="ex_vr_9443"][data-act="edit"]','.btn-mn-up']){
    if(sel.includes('remove'))await page.click('.mn-row[data-name="r1"] .rowMore > summary');
    await page.click(sel);
    const panel=page.locator('#nodeImpact');
    for(const label of ['已保存配置','当前草稿','前置组 · 香港前置','无备用前置','受影响的落地池 · QA 中转池','自动池排除 · 自动香港','OpenAI','YouTube','#1 · DNS','<img src=x>'])await expect(panel).toContainText(label);
    await expect(panel.locator('img')).toHaveCount(0);
    await expect(panel).not.toContainText('demo.example');
    await page.click('#modalCloseBtn');
  }
  expect(calls.some(x=>x.m==='intent_set'||x.m.startsWith('task_start'))).toBe(false);
});

test('Quick recheck explains automatic return and loss of a manual choice in English', async ({page})=>{
  await reset(page,{caps:true,exitRecovery:true});
  await page.setViewportSize({width:320,height:780});
  await login(page,{hash:'#/routes'});
  await preference(page,'#selLang','en');
  await page.click('[data-path=front_groups]:not([data-id])');
  await expect(page.getByLabel('Quick recheck')).toHaveId('pathFast');
  await expect(page.locator('#pathFast')).not.toBeChecked();
  const hint=page.getByText(/only recheck sooner after a failure/i);
  await expect(hint).toContainText('may switch back automatically');
  await expect(hint).toContainText('may clear a manual selection');
  await hint.scrollIntoViewIfNeeded();
  await expect(hint).toBeInViewport();
  expect(await hint.evaluate(e=>e.scrollWidth<=e.clientWidth)).toBe(true);
});

test('Optional exit recovery preserves explicit fallback and reject choices', async ({page})=>{
  await reset(page,{caps:true,exitRecovery:true});
  await login(page,{hash:'#/routes'});
  await expect(page.locator('#pathPanel')).toBeVisible();
  await routeMore(page,'[data-path=exit_groups]:not([data-id])');
  await page.click('[data-path=exit_groups]:not([data-id])');
  await expect(page.locator('#pathFast')).not.toBeChecked();
  await expect(page.getByLabel('快速复测')).toHaveId('pathFast');
  await expect(page.getByText(/固定线路失效时内核可能清除固定选择。切换时重连相关 DNS/)).toBeVisible();
  await page.fill('#pathLabel','Music');
  await page.selectOption('#pathPick','pool:p1');
  await page.click('#pathAdd');
  await page.check('#pathFast');
  await expect(page.locator('#pathFail')).toHaveValue('reject');
  await page.selectOption('#pathFail','proxy');
  await page.click('#pathSave');
  await page.click('[data-path=exit_groups][data-id=exit_1]');
  await expect(page.locator('#pathFast')).toBeChecked();
  await expect(page.locator('#pathFail')).toHaveValue('proxy');
  await page.click('#pathSave');
  const doc=await saveAndCapture(page);
  expect(doc.exit_groups[0]).toMatchObject({fast_recovery:true,fail_closed:false,members:['pool:p1']});
});
test('A delayed audit cannot save an old draft with the revision of a new intent', async ({page})=>{
  await reset(page,{pins:true});
  const sent=homenetCalls(page);
  await login(page,{hash:'#/routes'});
  await routeMore(page,'.sel-via');
  await page.locator('.sel-via').first().selectOption('s2');
  await page.click('#btnValidateApply');
  await expect(page.locator('#viaRisk')).toBeVisible();
  let unhold!:()=>void, seen!:()=>void;
  const gate=new Promise<void>(r=>{unhold=r}),audit=new Promise<void>(r=>{seen=r});
  await page.route('**/ubus',async route=>{
    const method=route.request().postDataJSON().params?.[2];
    if(method==='intent_get'){
      const response=await route.fetch(),json=await response.json();
      const data=json.result[1];
      data.intent.revision=++data.revision;
      data.intent.airports[0].label='QA external change';
      data.sha256_prefix=createHash('sha256').update(JSON.stringify(data.intent)).digest('hex').slice(0,12);
      return route.fulfill({response,json});
    }
    if(method==='audit_v4'){seen();await gate;}
    return route.continue();
  });
  const refreshing=page.evaluate(()=>(window as any).HomeNetUI.refreshAfterTask());
  await audit;
  try {
    await page.click('#vrGo');
    await expect(page.locator('#modalBody')).toBeHidden();
    await page.click('#btnValidateApply');
    await expect(page.locator('#toastHost')).toContainText('正在读取配置');
  } finally { unhold(); }
  await refreshing;
  await page.click('#btnValidateApply');
  await expect(page.locator('#stDrop')).toBeVisible();
  expect(sent.filter(x=>x.m==='intent_set')).toHaveLength(0);
});

test('Manual TLS review separates single failures, optional access and a Smart socket', async ({page})=>{
  await reset(page,{guard:true});
  await login(page);
  const calls=homenetCalls(page);
  await page.route('**/ubus',async route=>{
    const data=route.request().postDataJSON();
    if(data.params?.[2]!=='network_review')return route.continue();
    const q=data.params[3]?.query;
    const r=q==='recovery:'?{access_missing:true,health:{recovery_state:'applied',nodes:{n1:{alive:false,failures:1,front:true,at:1767225600},n2:{alive:true,delay:12}},smart_pools:{p1:true,p2:true},incident:{age:4,result:'stalled'}}}:
     q==='service:connectivity'?{http:0,phase:'tls',connect:200,ms:80,dns:'resolved',match:{exit:'policy',pool:'p1',node:'n1'}}:{http:302,connect:200,ms:123};
    await route.fulfill({json:{jsonrpc:'2.0',id:data.id,result:[0,{ok:true,method:'network_review',envelope:{v:1,ok:true,code:'ok'},...r}]}});
  });
  await page.click('#networkHealth');
  const box=page.locator('#networkReview');
  await expect(box).toContainText('单次失败，待复核');
  await expect(box).toContainText('未安装接入组件');
  await expect(box).toContainText('Smart');
  await expect(box).toContainText('最近断流记录');
  expect(calls.some(x=>x.p?.query?.startsWith('service:'))).toBe(false);
  await page.click('#checkTLS');
  await expect(box).toContainText('站点握手失败');
  await expect(page.locator('#traceTiming')).toBeHidden();
  await page.click('#traceResult + details > summary');
  await expect(page.locator('#traceTiming')).toContainText('CONNECT 200');
  await expect(box).not.toContainText('HTTP 302');
  expect(calls.filter(x=>x.p?.query?.startsWith('service:')).map(x=>x.p.query)).toEqual(['service:connectivity']);
  expect(calls.some(x=>x.m==='task_start_probe')).toBe(false);
});

test('URL-only edits persist separately from the draft and can be applied after reload',async({page})=>{
  await reset(page,{caps:true,trackURL:true});
  await login(page,{hash:'#/routes'});
  const sent=homenetCalls(page);
  const url='https://sub.example.invalid/replaced';
  await editSource(page,0);
  await page.fill('#apUrl',url);
  await page.click('#apEditSave');
  await expect(page.locator('#dirtyBarHost')).toContainText('订阅链接已保存，待生效');
  await expect(page.locator('#btnDiscardDraft')).toHaveCount(0);
  await expect(page.locator('.sources')).toContainText('仅刷新运行中的来源');
  await editSource(page,1);
  await page.fill('#apLabel','temporary');
  await page.click('#apEditSave');
  await page.click('#btnDiscardDraft');
  await expect(page.locator('#toastHost')).toContainText('已保存的订阅链接仍需生效');
  await expect(page.locator('.sources')).not.toContainText('temporary');
  await expect(page.locator('#btnValidateApply')).toBeVisible();
  expect(sent.filter(x=>x.m==='secret_set')).toHaveLength(1);
  expect(sent.filter(x=>x.m.startsWith('task_start_')||x.m==='intent_set')).toHaveLength(0);
  expect(await page.content()).not.toContain(url);
  await page.reload();
  await page.fill('#inpPass',PASS);
  await page.click('#btnLogin');
  await openSection(page,'sourcePanel');
  await expect(page.locator('#btnValidateApply')).toBeVisible();
  await page.click('#btnValidateApply');
  await page.check('#chkSpofAck');
  await page.click('#vaApplyNow');
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  await expect(page.locator('#btnValidateApply')).toHaveCount(0);
  await expect(page.locator('#dirtyBarHost')).toBeEmpty();
  expect(sent.filter(x=>x.m==='task_start_apply')).toHaveLength(1);
  expect(await page.content()).not.toContain(url);
});

test('no success claim for an accepted subscription update without a verified list',async({page})=>{
  await reset(page,{caps:true,subDiagnostic:'unverified',noCache:true});
  await login(page,{hash:'#/routes'});
  const sent=homenetCalls(page);
  await openSection(page,'sourcePanel');
  await page.click('.btn-sub-update[data-id="s1"]');
  await expect(page.locator('.task-banner.warn')).toContainText('节点列表待核实');
  await expect(page.locator('#subSt_s1 .sourceAlert')).toContainText('节点列表待核实');
  await expect(page.locator('#toastHost')).not.toContainText('订阅已更新');
  expect(sent.filter(x=>x.m==='task_start_sub_update')).toHaveLength(1);
});

for (const [persistenceIssue,warning] of [['write','写入失败，重启前请重新检查并生效'],['marker','生效记录写入失败'],['cleanup','临时文件清理未完成']]) {
  test('successful load with persistence warning '+persistenceIssue,async({page})=>{
    await reset(page,{caps:true,trackURL:true,persistenceIssue});
    await login(page,{hash:'#/routes'});
    await editSource(page,0);
    await page.fill('#apUrl','https://sub.example.invalid/only');
    await page.click('#apEditSave');
    await page.click('#btnValidateApply');
    await page.check('#chkSpofAck');
    await page.click('#vaApplyNow');
    await expect(page.locator('.task-banner.warn')).toContainText(warning);
    await expect(page.locator('.task-banner.ok')).toHaveCount(0);
    if(persistenceIssue==='cleanup')await expect(page.locator('#dirtyBarHost')).toBeEmpty();
    else await expect(page.locator('#btnValidateApply')).toBeVisible();
  });
}

for (const applyRestored of [false,true]) test('rollback warning after '+(applyRestored?'recovery':'load'),async({page})=>{
  await reset(page,{caps:true,trackURL:true,applyRestored,rollbackIssue:applyRestored?'cleanup':'snapshot',persistenceIssue:'marker'});
  await login(page,{hash:'#/routes'});
  await editSource(page,0);
  await page.fill('#apUrl','https://sub.example.invalid/only');
  await page.click('#apEditSave');
  await page.click('#btnValidateApply');
  await page.check('#chkSpofAck');
  await page.click('#vaApplyNow');
  if(applyRestored) {
    await expect(page.locator('#modalBody')).toContainText('事务记录未清理');
    await expect(page.locator('#modalBody')).toContainText('回退不撤销已保存的修改。放弃修改只会清除本地草稿');
  } else {
    await expect(page.locator('.task-banner.warn')).toContainText('生效记录写入失败');
    await expect(page.locator('.task-banner.warn')).toContainText('回滚点登记失败');
  }
  await expect(page.locator('.task-banner.ok')).toHaveCount(0);
});

test('rollback warning survives first adoption',async({page})=>{
  await reset(page,{caps:true,unmanaged:true,rollbackIssue:'snapshot'});
  await login(page);
  await page.click('#btnOnbAdopt');
  // The preview arrives asynchronously. Wait for every fixture sign-off
  // before enumerating the inputs, even when the response is slow.
  const signs=page.locator('.adopt-sign input');
  await expect(signs).toHaveCount(5);
  for(const input of await signs.all())await input.check();
  await page.check('#adoptWin');
  await expect(page.locator('#adoptGo')).toBeEnabled();
  await page.click('#adoptGo');
  await expect(page.locator('.task-banner.warn')).toContainText('回滚点登记失败');
});

test('rollback cleanup warning survives refresh',async({page})=>{
  await reset(page,{caps:true,rollbackIssue:'cleanup'});
  await login(page,{hash:'#/maintenance'});
  await page.click('[data-section=maintSystem]');
  await page.click('#snapshotList > summary');
  await page.click('.btn-rb');
  await page.click('#rbGo');
  await expect(page.locator('.task-banner.warn')).toContainText('已回滚 · 事务记录未清理');
});

test('duplicate and reordered rules retain both positions, priorities and manual DNS',async({page})=>{
  await reset(page,{routeExperience:true});
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  await page.evaluate(()=>{
    const h=(window as any).HomeNetUI;
    const a=h.S.saved,b=h.S.draft;
    const r={type:'DOMAIN',value:'a.example.invalid',target:'DIRECT',priority:'normal'};
    a.custom_rules=[r,{...r,target:'PROXY',dns_target:'DIRECT'},{...r,type:'DOMAIN-SUFFIX',value:'example.invalid'}];
    b.custom_rules=[a.custom_rules[2],{...r,target:'AI',priority:'force'},{...a.custom_rules[1],dns_target:'AI'}];
    h.render();
  });
  await page.click('#previewChanges');
  const details=page.locator('#modalBody details');
  await expect(details).toHaveCount(3);
  await expect(details.nth(0)).toContainText('普通 · #1');
  await expect(details.nth(0)).toContainText('强制 · #2');
  await expect(details.nth(1)).toContainText('指定 · 国内解析');
  await expect(details.nth(2)).toContainText('普通 · #3');
  expect(calls.filter(x=>x.m==='network_review'&&x.p.draft)).toHaveLength(0);
  await details.nth(0).locator('[data-hit]').click();
  await expect(details.nth(0)).toContainText('结果仅供参考');
  expect(calls.filter(x=>x.m==='network_review'&&x.p.draft)).toHaveLength(2);
  await expect(page.locator('#modalBody')).not.toContainText('example.invalid');
  expect(calls.some(x=>/intent_set|secret_set|task_start_/.test(x.m))).toBe(false);
});

test('inbound scripts deferred on standalone, recover a failed load and remain usable offline',async({page})=>{
  await reset(page,{caps:true});
  const scripts:string[]=[];
  page.on('request',r=>{const u = new URL(r.url()); if(u.pathname.endsWith('.js'))scripts.push(u.pathname);});
  await login(page);
  expect(scripts).not.toContain('/qr.js');
  expect(scripts).not.toContain('/page-inbound.js');
  await page.route(/\/qr\.js\?v=[a-f0-9]{16}$/,r=>r.abort(),{times:1});
  await page.click('[data-tab="inbound"]');
  await page.click('#retryInbound');
  await expect(page.locator('#btnAddLn')).toBeVisible();
  await page.click('[data-tab="overview"]');
  await preference(page,'#selLang','en');
  await page.context().setOffline(true);
  await page.click('[data-tab="inbound"]');
  await expect(page.locator('#btnAddLn')).toBeVisible();
  expect(scripts.filter(p=>p==='/qr.js')).toHaveLength(2);
  expect(scripts.filter(p=>p==='/page-inbound.js')).toHaveLength(1);
});

test('routes load on demand, reject a mixed package and retry without losing the draft',async({page})=>{
  await reset(page,{caps:true});
  const requests:string[]=[];
  await page.route(/\/page-routes\.js\?v=[a-f0-9]{16}$/,async route=>{
    requests.push(route.request().url());
    if(requests.length===1) return route.fulfill({contentType:'text/javascript',body:'window.wrongEditor=true;'});
    return route.continue();
  });
  await login(page);
  expect(requests).toHaveLength(0);
  await page.evaluate(()=>{
    const {S}=(window as any).HomeNetUI;
    S.draft.subs[0].label='Draft before editor';
  });
  await page.click('[data-tab=routes]');
  await expect(page.locator('#retryInbound')).toBeVisible();
  expect(await page.evaluate(()=>(window as any).wrongEditor)).toBeUndefined();
  await page.click('#retryInbound');
  await expect(page.locator('#strategy')).toBeVisible();
  await expect(page.locator('#sourcePanel')).toContainText('Draft before editor');
  await page.click('[data-tab=overview]');
  await page.click('[data-tab=routes]');
  await expect(page.locator('#strategy')).toBeVisible();
  expect(requests).toHaveLength(2);
});

test('a late editor cannot replace the overview after navigation',async({page})=>{
  await reset(page,{caps:true});
  let release!:()=>void;
  const gate=new Promise<void>(done=>{release=done;});
  await page.route('**/page-routes.js?*',async route=>{await gate;await route.continue();});
  await login(page);
  await page.click('[data-tab=routes]');
  await expect(page.locator('#viewHost [role=status]')).toBeVisible();
  await page.click('[data-tab=overview]');
  release();
  await page.waitForFunction(()=>!!(window as any).HomeNetUI.renderRoutes);
  await expect(page.locator('#btnProbeNow')).toBeVisible();
  await expect(page.locator('#strategy')).toHaveCount(0);
});

test('lazy inbound resolves both scripts against LuCI srcdoc asset paths',async({page})=>{
  await reset(page,{hostSession:HOST_SID,caps:true});
  const loaded:string[]=[];
  // Exercise a host-selected nested prefix without depending on its layout.
  await page.route('**/host-assets/resources/homenet-web/*',async route=>{
    const url=new URL(route.request().url()),asset=url.pathname.split('/').pop()!;
    loaded.push(asset);
    url.pathname='/'+asset;
    await route.continue({url:url.href});
  });
  await page.goto('/__luci2-host.html');
  await page.evaluate(async()=>{
    const html=await (await fetch('/index.html')).text();
    const frame=document.querySelector('#hn') as HTMLIFrameElement;
    frame.srcdoc=html.replace(/(\s(?:href|src)=")([a-z][a-z0-9-]*\.(?:css|js)\?v=[a-f0-9]{16})"/g,'$1/host-assets/resources/homenet-web/$2"');
  });
  const f=page.frameLocator('#hn');
  await expect(f.locator('[src^="/host-assets/resources/homenet-web/app.js?v="]')).toHaveCount(1);
  await expect(f.locator('#viewHost .stack')).toBeVisible();
  await f.locator('[data-tab="inbound"]').click();
  await expect(f.locator('#btnAddLn')).toBeVisible();
  expect(loaded).toContain('qr.js');
  expect(loaded).toContain('page-inbound.js');
  expect((await state(page)).counts.login||0).toBe(0);
});

test('VPS capacity previews the real takeover order and separates import from process state',async({page})=>{
  await reset(page,{caps:true});
  const sent=await nodeCalls(page);
  await page.route('**/ubus',async route=>{
    const method=route.request().postDataJSON().params?.[2];
    if(!['nezha_status','task_status'].includes(method))return route.continue();
    const response=await route.fetch(),json=await response.json(),data=json.result[1];
    if(method==='nezha_status'){
      const s=data.vps[0].nodes, [base,host,first,last]=s.nodes;
      s.export_limit=16;
      host.verify_pending=true;
      host.renew_result='renewed';
      // Group names are displayed alphabetically, but the owner appends Reality first.
      last.export_limited=true;
      if(first.source==='docker'){
        first.import_from='export';
        last.import_from='';
      }
      for(let i=0;i<13;i++)s.nodes.push({...base,name:'slot'+i,node_id:'nz7_slot'+i,imported:false});
      s.nodes.push({...base,name:'only',node_id:'nz7_only',protocol:'ss2022',import_from:'',imported:false});
      s.forms.methods[0].protocols.push({id:'ss2022',label:{zh:'SS',en:'SS'},fields:[]});
    }else if(data.result?.action==='takeover'){
      Object.assign(data.result,{router_synced:true,node_check:'running',node_import:'limited'});
    }
    await route.fulfill({response,json});
  });
  await login(page,{hash:'#/maintenance'});
  await page.click('[data-section=maintNodes]');
  const view=page.locator('#viewHost'),modal=page.locator('.modal-card');
  await expect(view).toContainText('节点导出 · 15 / 16 · 剩余 1');
  const ws=page.locator('.mn-row[data-name="ws1"]');
  await expect(ws).toContainText('证书待核验');
  await expect(ws).not.toContainText('续期成功');
  await expect(page.locator('.mn-row[data-name="only"]')).toContainText('仅展示，无法导入');
  await page.click('.btn-mn-act[data-name="ex_vr_9443"][data-act="edit"]');
  await expect(modal).toContainText('可能无法导入 · ex_vm_38080');
  await modal.locator('[data-close]').last().click();
  expect(sent.some(x=>x.m==='task_start_vps_nodes')).toBe(false);
  await page.click('.mn-row[data-name="ex_vm_38080"] .rowMore > summary');
  await page.click('.btn-mn-act[data-name="ex_vm_38080"][data-act="takeover"]');
  await expect(modal).toContainText('可能无法导入 · ex_vm_38080');
  await page.fill('#mnPat',NPAT);
  await page.click('#mnGo');
  const note=page.locator('#taskNote');
  await expect(note).toContainText('节点进程运行中',{timeout:15000});
  await expect(note).toContainText('超出导出上限');
  await expect(note).toHaveClass(/amber/);
  await expect(view).toContainText('节点导出 · 16 / 16 · 剩余 0');
  const missed=page.locator('.mn-row[data-name="ex_vm_38080"]');
  await expect(missed).toContainText('超出导出上限');
  await expect(missed.locator('.btn-mn-imp')).toHaveCount(0);
  await page.click('.btn-mn-add[data-id="7"]');
  await expect(modal).toContainText('新节点可能无法导入');
  await page.selectOption('#mnProto',{label:'SS'});
  await expect(modal).toContainText('仅展示，无法导入');
  await expect(modal).not.toContainText('新节点可能无法导入');
  expect(sent.filter(x=>x.m==='task_start_vps_nodes')).toHaveLength(1);
});

test('VPS upgrade lists skipped nodes separately from upgraded and rolled back nodes',async({page})=>{
  await reset(page,{caps:true,checkUpgrade:true});
  await page.route('**/ubus',async route=>{
    if(route.request().postDataJSON().params?.[2]!=='task_status')return route.continue();
    const response=await route.fetch(),json=await response.json(),result=json.result[1].result;
    if(result?.action==='upgrade'){
      result.events.push('node stop1 skipped_stopped','node wait1 skipped_unknown','node clean1 skipped_cleanup_failed');
      result.upgrade_checks[0].cert='pending';
    }
    await route.fulfill({response,json});
  });
  await login(page,{hash:'#/maintenance'});
  await page.click('[data-section=maintNodes]');
  await page.locator('.btn-mn-up').first().click();
  await expect(page.locator('.modal-card')).toContainText('仅升级运行中的节点');
  await page.fill('#mnPat',NPAT);
  await page.click('#mnGo');
  const note=page.locator('#taskNote');
  await expect(note).toContainText('r1 · 已升级 · 节点进程运行中 · 证书待核验',{timeout:15000});
  await expect(note).toContainText('stop1 · 已跳过 · 已停机');
  await expect(note).toContainText('wait1 · 已跳过 · 状态未确认');
  await expect(note).toContainText('clean1 · 已跳过 · 待清理');
  await expect(note).not.toContainText('缺少同批记录');
  await expect(note).toHaveClass(/amber/);
});

test('cancel precheck and edit: replaced subscription cannot accept a stale name or link',async({page})=>{
  await reset(page);
  const calls=homenetCalls(page);
  await login(page,{hash:'#/routes'});
  await editSource(page,1);
  await page.fill('#apLabel','stale edit');
  await page.route('**/ubus',async route=>{
    if(route.request().postDataJSON().params?.[2]!=='intent_get')return route.continue();
    const response=await route.fetch(),json=await response.json();
    json.result[1].revision++;
    json.result[1].intent.revision=json.result[1].revision;
    json.result[1].intent.airports[1].label='new saved name';
    return route.fulfill({response,json});
  });
  await page.evaluate(()=>(window as any).HomeNetUI.refreshAfterTask());
  await expect(page.locator('.sources')).toContainText('new saved name');
  for(const url of ['', 'https://feed.invalid/replacement']){
    await page.fill('#apUrl',url);
    await page.click('#apEditSave');
    await expect(page.locator('#apUrlE')).toContainText('配置已变化');
    await expect(page.locator('#apLabel')).toHaveValue('stale edit');
  }
  await page.keyboard.press('Escape');
  await expect(page.locator('.sources')).toContainText('new saved name');
  expect(calls.some(x=>['secret_set','secret_batch','intent_set'].includes(x.m))).toBe(false);
});

for (const hold of ['intent_set','render_report']) {
  test('cancel precheck ignores a late '+hold+' and keeps the next edit', async({page})=>{
    await reset(page,{taskPolls:1});
    const calls=homenetCalls(page);
    await login(page,{hash:'#/routes'});
    const edit=async(label:string)=>{
      await editSource(page,1);
      await page.fill('#apLabel',label);
      await page.click('#apEditSave');
    };
    await edit('saved copy');
    let release!:()=>void, reached!:()=>void;
    const gate=new Promise<void>(r=>release=r), ready=new Promise<void>(r=>reached=r);
    await page.route('**/ubus',async route=>{
      if(route.request().postDataJSON().params?.[2]!==hold||route.request().postDataJSON().params?.[3]?.business_review?.mode==='preview')return route.continue();
      const response=await route.fetch();
      reached(); await gate;
      await route.fulfill({response});
    });
    await page.click('#btnValidateApply');
    await ready;
    // Force the post-cancel audit to finish while the next editor is open.
    if(hold==='render_report'){
      let resume!:()=>void;
      const audit=new Promise<void>(r=>resume=r);
      await page.route('**/ubus',async route=>{
        if(route.request().postDataJSON().params?.[2]==='audit_v4')await audit;
        await route.fallback();
      });
      const prev=await page.evaluateHandle(()=>(window as any).HomeNetUI.S.audit);
      await page.click('#vaCancel');
      await editSource(page,1);
      await page.fill('#apLabel','kept copy');
      resume();
      await page.waitForFunction(a=>(window as any).HomeNetUI.S.audit!==a,prev);
      await prev.dispose();
      await page.click('#apEditSave');
    }else{
      await page.click('#vaCancel');
      await edit('kept copy');
    }
    await openSection(page,'sourcePanel');
    await page.click('#btnAddSub');
    const response=page.waitForResponse(r=>r.url().endsWith('/ubus')&&r.request().postDataJSON().params?.[2]===hold);
    release();await (await response).finished();
    await expect(page.locator('#inpApLabel')).toBeVisible();
    await expect(page.locator('#vaApplyNow')).toHaveCount(0);
    await page.click('#apCancel');
    await expect(page.locator('.sources')).toContainText('kept copy');
    await expect(page.locator('#btnValidateApply')).toBeEnabled();
    expect(calls.filter(x=>x.m==='task_start_sync')).toHaveLength(hold==='intent_set'?0:1);
    expect(calls.filter(x=>x.m==='intent_set').map(x=>x.p.business_review.mode)).toEqual(['preview','confirm']);
    expect(calls.some(x=>x.m==='task_start_apply')).toBe(false);
  });
}
test('saved first setup can continue without another write after cancellation',async({page})=>{
  await reset(page,{applied:false,taskPolls:1});
  const calls=homenetCalls(page);
  await login(page);
  await expect(page.locator('#btnValidateApply')).toHaveText('继续检查并生效');
  await page.click('#btnValidateApply');
  await page.click('#vaCancel2');
  await expect(page.locator('#btnValidateApply')).toBeEnabled();
  await page.reload();
  await page.fill('#inpPass',PASS);await page.click('#btnLogin');
  await page.click('#btnValidateApply');
  await expect(page.locator('#vaApplyNow')).toBeVisible();
  if(await page.locator('#chkSpofAck').count())await page.check('#chkSpofAck');
  await expect(page.locator('#vaApplyNow')).toBeEnabled();
  await page.click('#vaApplyNow');
  await expect(page.locator('.task-banner.ok')).toBeVisible();
  expect(calls.filter(x=>x.m==='task_start_apply')).toHaveLength(1);
  expect(calls.some(x=>x.m==='intent_set')).toBe(false);
});
for(const embedded of [false,true]) {
  test('resume an accepted task once on reload, embedded='+embedded,async({page})=>{
    await reset(page,{hostSession:HOST_SID,taskPolls:2});
    if(embedded)await page.goto('/__luci2-host.html');else await login(page);
    const ui=embedded?page.frameLocator('#hn'):page;
    await ui.locator('#btnProbeNow').click();
    await expect(ui.locator('.task-banner.run')).toBeVisible();
    await page.reload();
    if(!embedded){await page.fill('#inpPass',PASS);await page.click('#btnLogin');}
    await expect(ui.locator('.task-banner.ok')).toBeVisible();
    expect((await state(page)).counts.task_start_probe).toBe(1);
    expect(await page.evaluate(()=>history.state?.homenetTask)).toBeUndefined();
  });
}
test('stale task unlocks controls without replaying the request',async({page})=>{
  await reset(page,{staleAction:'probe'});
  const calls=homenetCalls(page);
  await login(page);await page.click('#btnProbeNow');
  await expect(page.locator('.task-banner.fail')).toContainText('执行进程已退出，结果待核对');
  await expect(page.locator('#btnProbeNow')).toBeEnabled();
  expect(calls.filter(x=>x.m==='task_status')).toHaveLength(1);
});
for(const [state,code,why] of [['failed','ERROR','未切换运行配置'],['recovered','APPLY_FAILED_RESTORED','已恢复原配置'],['recovery_failed','RESTORE_FAILED','恢复状态待核对']]){
  test('adoption outcome reflects '+state,async({page})=>{
    await reset(page,{unmanaged:true,adoptFailed:{state,result_code:code}});
    await login(page);
    await page.click('#btnOnbAdopt');
    const signs=page.locator('.adopt-sign input');
    await expect(signs).toHaveCount(5);
    for(const input of await signs.all())await input.check();
    await page.check('#adoptWin');await page.click('#adoptGo');
    await expect(page.locator('.task-banner')).toContainText(why);
    if(state!=='recovered')await expect(page.locator('.task-banner')).not.toContainText('已恢复原配置');
  });
}
test('new subscription cannot reuse a saved or draft-only reference',async({page})=>{
  await login(page,{hash:'#/routes'});
  const calls=homenetCalls(page);
  for(let i=0;i<2;i++){
    await openSection(page,'sourcePanel');
    await page.click('#btnAddSub');
    await page.fill('#inpApLabel','extra');
    await page.fill('#inpApUrl','https://example.invalid/test');
    await page.click('#apSave');
    await page.locator('.rowMore').filter({has:page.locator('.btn-del-ap[data-idx="2"]')}).locator('summary').click();
    await page.click('.btn-del-ap[data-idx="2"]');
  }
  const added=calls.filter(x=>x.m==='secret_set').map(x=>x.p);
  expect(added.map(x=>x.fields)).toEqual([{add:'sub_c',base:'1'},{add:'sub_d',base:'1'}]);
  expect(added[0].ref).not.toEqual(added[1].ref);
  expect(calls.some(x=>x.m==='intent_set')).toBe(false);
});

async function expectSavedOnly(page:Page){
  await expect(page.locator('#dirtyBarHost')).toContainText('已保存，尚未生效');
  await expect(page.locator('#btnValidateApply')).toHaveText('继续检查并生效');
  await expect(page.locator('#btnDiscardDraft, #previewChanges')).toHaveCount(0);
  expect(await page.evaluate(()=>{const ui=(window as any).HomeNetUI;return ui.diffCount(ui.S.saved,ui.S.draft);})).toBe(0);
}

test('manual check keeps the HTTP outcome and explains missing socket evidence',async({page})=>{
  await reset(page,{siteReplies:['memory','table','generation','no_match'].map(observation=>({http:204,observation}))});
  const calls=homenetCalls(page);
  await login(page,{hash:'#/routes'});
  await page.click('#mediaGroup summary');
  await page.click('[data-media=stream]');
  for(const label of ['内存保护','连接表超过观察上限','生效版本未确认','未捕获本次连接']){
    await page.click('#checkSite');
    await expect(page.locator('#siteResult')).toContainText(label);
    await expect(page.locator('#siteResult')).toContainText('HTTP 204');
  }
  expect(calls.filter(x=>x.p.query==='service:stream')).toHaveLength(4);
});

test('Sukka extra download summary follows the parent, overrides it or switches off',async({page})=>{
  let stamp=1;
  await page.route('**/ubus',async route=>{
    const params=route.request().postDataJSON().params;
    if(params?.[2]!=='service_rules'||params[3]?.plan)return route.continue();
    const res=await route.fetch(),r=await res.json();
    r.result[1].providers.sk_download_extra=String(stamp++);
    return route.fulfill({response:res,json:r});
  });
  await login(page,{hash:'#/routes'});
  await openServiceSources(page);
  await expect.poll(()=>stamp).toBeGreaterThan(1);
  const fresh=page.waitForResponse(r=>r.url().endsWith('/ubus')&&r.request().postDataJSON().params?.[2]==='service_rules');
  await page.click('#serviceRefresh');await (await fresh).finished();
  for(const [mode,label] of [['follow','直连'],['override','拒绝'],['off','不启用']]){
    await page.click('#bizOpen');
    await page.click('#bizParts > summary');
    if(mode==='follow')await page.selectOption('#downloads','DIRECT');
    else await page.selectOption('#downloads_extra',mode==='override'?'REJECT':'OFF');
    await page.click('#bizPreview');
    await page.click('#orderApply');
    await page.click('#sourceImpact');
    await expect(page.locator('#modalBody')).toContainText('Sukka 补充下载'+(mode==='off'?' · ':' → ')+label);
    await page.click('#modalCloseBtn');
  }
});

test('pure self mode retains a single continue action after cancelling a saved draft',async({page})=>{
  const calls=homenetCalls(page);
  await login(page,{hash:'#/routes'});
  await openSection(page,'sourcePanel');
  await page.click('#btnPureSelf');await page.click('#psGo');
  await page.click('#btnValidateApply');await page.click('#vaCancel2');
  await expectSavedOnly(page);
  await expect(page.locator('#btnValidateApply')).toHaveCount(1);
  await page.click('#btnValidateApply');
  await expect(page.locator('#vaApplyNow')).toBeVisible();
  expect(calls.filter(x=>x.m==='intent_set').map(x=>x.p.business_review.mode)).toEqual(['preview','confirm']);
});

test('standalone REST recovers an already accepted apply from its ID, without repeating it',async({page})=>{
  await reset(page,{routeB:true,taskPolls:1});
  const starts:string[]=[];
  page.on('request',r=>{if(r.url().includes('/call/task_start_'))starts.push(r.url().split('/').pop()!);});
  await page.goto('/#/routes');
  await page.fill('#inpPass',ROUTE_B_TOKEN);await page.click('#btnLogin');
  await openSection(page,'sourcePanel');
  await page.click('#btnPureSelf');await page.click('#psGo');
  await page.click('#btnValidateApply');
  await expect(page.locator('#vaApplyNow')).toBeEnabled();
  let arrived!:()=>void,release!:()=>void;
  const ready=new Promise<void>(r=>arrived=r),gate=new Promise<void>(r=>release=r);
  await page.route('**/tasks/*/events',async route=>{
    // The operation finishes on the router but its final response never
    // reaches the page. The next login must only read its recorded result.
    await route.fetch();arrived();await gate;
    await route.abort().catch(()=>{});
  },{times:1});
  await page.click('#vaApplyNow');
  await ready;
  const id=await page.evaluate(()=>history.state.homenetTask[0]);
  await page.reload();release();
  await page.fill('#inpPass',ROUTE_B_TOKEN);await page.click('#btnLogin');
  await expect(page.locator('.task-banner.ok')).toContainText('应用配置');
  expect(await page.evaluate(()=>(window as any).HomeNetUI.S.activeTask.id)).toEqual(id);
  expect(starts).toEqual(['task_start_sync','task_start_apply']);
});

for (const action of ['rollback','sub_update','vps_nodes']) {
  test('only read the recorded '+action+' after a page reload',async({page})=>{
    await reset(page,{taskPolls:2});
    const calls=homenetCalls(page);
    await login(page);
    // Use the same in-page task adapter as the three dialogs. Do not put
    // action, node, parameters or session details into browser storage.
    await page.evaluate(async action=>{
      const ui=(window as any).HomeNetUI;
      const params=action==='vps_nodes'?{action:'list',vps_id:1,pat:'nzp_'+'b'.repeat(24)}:
        action==='sub_update'?{sub:'s1'}:{};
      await ui.runTask('fixture','task_start_'+action,params);
    },action);
    const kept=await page.evaluate(()=>history.state?.homenetTask);
    expect(kept[0]).toMatch(/^t-\d{8}T\d{6}Z-[0-9a-f]{8}$/);
    expect(JSON.stringify(kept)).not.toMatch(/nzp_|fixture|s1|rollback|sub_update|vps_nodes/);
    await page.reload();await page.fill('#inpPass',PASS);await page.click('#btnLogin');
    await expect(page.locator('.task-banner.ok')).toBeVisible();
    expect(calls.filter(x=>x.m.startsWith('task_start_'))).toHaveLength(1);
    expect(calls.filter(x=>x.m==='task_status').every(x=>x.p.task_id===kept[0])).toBeTruthy();
  });
}

test('cache history is local, optional and distinguishes partial totals on mobile', async({page})=>{
  await page.setViewportSize({width:390,height:844});
  const cache={total_bytes:524288,verified_bytes:262144,parked_bytes:131072,legacy_bytes:131072,other_bytes:0};
  for (const partial of [false,true]) {
    await reset(page,{historyCache:{...cache,partial}});
    if(partial)await page.reload();
    await login(page);
    const calls=homenetCalls(page);
    await page.click('#networkHealth');
    const summary=page.locator('#networkReview summary').filter({hasText:'订阅历史缓存'});
    await expect(summary).toContainText(partial?'统计未完成':'512 KB');
    await summary.click();
    await expect(page.locator('#networkReview')).toContainText('不含运行中的配置');
    await expect(page.locator('#networkReview')).toContainText('256 KB');
    await noHorizontalOverflow(page);
    expect(calls.filter(x=>x.m==='network_review').map(x=>x.p.query)).toEqual(['recovery:']);
    expect(calls.some(x=>x.m.startsWith('task_start_')||x.p.dns_probe)).toBe(false);
  }
});

for (const [result, verification, label] of [
  ['renewed', 'inactive', '服务未运行'], ['renewed', 'site_pending', '站点待核验'],
  ['renewed', 'echo_pending', '回显待核验'], ['renewed', 'tls_pending', 'TLS 握手待核验'],
  ['renewed', 'config_pending', '配置待核验'], ['renewed', 'future_code', '证书待核验'],
  ['not_due', '', '暂未到续期时间'], ['unchanged', 'pending', '证书待核验'],
  ['unchanged', 'verified', '证书握手已通过'], ['renewed', '', '已换证，握手未确认'],
  ['unchanged', 'rolled_back', '已恢复原证书'], ['unchanged', '', '证书未更换']
]) test('ACME distinguishes ' + label + ' ' + verification, async ({page}) => {
  await reset(page,{renewResult:{last_result:result,verification},taskPolls:1});
  await login(page,{hash:'#/maintenance'});
  await page.click('[data-section=maintNodes]');
  await page.locator('.btn-renew').first().click();
  await page.fill('#rnPat',['nzp','qa'.repeat(13)].join('_'));
  await page.click('#rnGo');
  await expect(page.locator('#acmeState')).toContainText(label);
  if (verification && verification!=='verified') {
    await expect(page.locator('#acmeState')).toHaveClass(/amber/);
    await preference(page,'#selLang','en');
    await expect(page.locator('#acmeState')).not.toHaveText(/[\u3400-\u9fff]|handshake verified|future_code/);
  }
});


/* 10d1a2. Hold the actual response, not a timer. Only synthetic loopback RPCs. */
function rpcGate() {
  let release!:()=>void, reached!:()=>void;
  const waiting=new Promise<void>(r=>release=r);
  const entered=new Promise<void>(r=>reached=r);
  return {release,entered,async pause(){reached();await waiting;}};
}

test('Task slot: cancelling or a rejected start allows retry, then blocks duplicate rollback through polling',async({page})=>{
  await reset(page,{caps:true,taskPolls:1});
  await login(page,{hash:'#/maintenance'});
  const calls=homenetCalls(page),receipt=rpcGate(),status=rpcGate();
  const starts=()=>calls.filter(x=>x.m==='task_start_rollback');
  let busy=true;
  await page.route('**/ubus',async route=>{
    const {params,id}=route.request().postDataJSON();
    if(!['task_start_rollback','task_status'].includes(params[2]))return route.continue();
    if(busy){
      busy=false;
      return route.fulfill({json:{jsonrpc:'2.0',id,result:[0,{ok:false,code:'E_BUSY'}]}});
    }
    const r=await route.fetch();
    await (params[2]==='task_status'?status:receipt).pause();
    await route.fulfill({response:r});
  });
  const entry=page.locator('.btn-rb');
  try{
    await page.click('[data-section=maintSystem]');
    await page.click('#snapshotList > summary');
    await entry.click();await page.click('#rbC');
    expect(starts()).toHaveLength(0);
    await entry.click();await page.click('#rbGo');
    await expect.poll(()=>starts().length).toBe(1);
    await expect(entry).toBeEnabled();
    await entry.click();await page.click('#rbGo');
    await receipt.entered;
    await expect(entry).toBeDisabled();
    await entry.dispatchEvent('click');
    await expect(page.locator('#rbGo')).toHaveCount(0);
    await page.click('[data-tab=overview]');
    await page.click('[data-tab=maintenance]');
    await expect(entry).toBeDisabled();
    receipt.release();await status.entered;
    await expect(entry).toBeDisabled();
    await entry.dispatchEvent('click');
    await expect(page.locator('#rbGo')).toHaveCount(0);
    status.release();
    await expect(page.locator('.task-banner.ok')).toBeVisible();
    expect(starts()).toHaveLength(2);
  }finally{receipt.release();status.release();}
});

test('Task slot: reading a new adoption preview cannot start another adoption',async({page})=>{
  await reset(page,{caps:true,unmanaged:true,expectWindow:true,taskPolls:1});
  await login(page);
  const calls=homenetCalls(page),gate=rpcGate();
  await page.route('**/ubus',async route=>{
    if(route.request().postDataJSON().params?.[2]!=='task_start_adopt')return route.continue();
    const response=await route.fetch();
    await gate.pause();
    await route.fulfill({response});
  });
  const review=async()=>{
    await page.click('#btnOnbAdopt');
    const signs=page.locator('.adopt-sign input');
    await expect(signs).toHaveCount(5);
    for(const box of await signs.all())await box.check();
    await page.check('#adoptWin');
  };
  try{
    await review();await page.click('#adoptGo');
    await gate.entered;
    await review();
    await expect(page.locator('#adoptGo')).toBeDisabled();
    await page.locator('#adoptGo').dispatchEvent('click');
    await page.keyboard.press('Escape');
    gate.release();
    await expect(page.locator('.task-banner.ok')).toBeVisible();
    expect(calls.filter(x=>x.m==='adopt_preview')).toHaveLength(2);
    expect(calls.filter(x=>x.m==='task_start_adopt')).toHaveLength(1);
  }finally{gate.release();}
});

test('maintenance disclosure waits for snapshots and never toggles a second time',async({page})=>{
  await page.setViewportSize({width:390,height:900});
  await login(page);
  const gate=rpcGate();
  await page.route('**/ubus',async route=>{
    if(route.request().postDataJSON().params?.[2]!=='snapshots')return route.continue();
    const response=await route.fetch();
    await gate.pause();
    await route.fulfill({response});
  });
  try{
    await page.goto('/#/maintenance');
    await gate.entered;
    const opening=openMore(page, 'nodes');
    await expect(page.locator('#nodeMore')).toHaveCount(0);
    gate.release();
    await opening;
    await openMore(page, 'nodes');
    await expect(page.locator('#btnCaReplace')).toBeVisible();
  }finally{gate.release()}
});

test('probe receipt arriving after logout and another login of the same name is ignored',async({page})=>{
  await login(page);
  const sent=homenetCalls(page), gate=rpcGate();
  await page.route('**/ubus',async route=>{
    if(route.request().postDataJSON().params?.[2]!=='task_start_probe')return route.continue();
    const response=await route.fetch();
    await gate.pause();
    await route.fulfill({response});
  });
  try{
    const pending=page.evaluate(()=>(window as any).HomeNetUI.runTask('Probe','task_start_probe',{}));
    await gate.entered;
    await page.click('#btnProbeNow');
    await logout(page);
    await page.fill('#inpPass',PASS);await page.click('#btnLogin');
    await expect(page.locator('#viewHost .stack')).toBeVisible();
    gate.release();await pending;
    expect((await state(page)).counts.task_start_probe).toBe(1);
    expect(sent.filter(x=>x.m==='task_start_probe')).toHaveLength(1);
    expect(sent.some(x=>x.m==='task_status')).toBeFalsy();
    await expect(page.locator('.task-banner')).toHaveCount(0);
    expect(await page.evaluate(()=>history.state?.homenetTask)).toBeUndefined();
  }finally{gate.release()}
});

test('probe guard refuses replay when another account signs in',async({page})=>{
  await login(page);
  const calls=homenetCalls(page);
  await page.request.post('/__ctl/expire');
  await page.click('#btnProbeNow');
  await expect(page.locator('#authHost .modal-title')).toContainText('会话已过期');
  // Give the second synthetic username a successful login in the one-account stub.
  await page.route('**/ubus',async route=>{
    const rpc=route.request().postDataJSON();
    if(rpc.params?.[2]!=='login')return route.continue();
    expect(rpc.params[3].username).toBe('other');
    rpc.params[3].username='root';
    await route.continue({postData:JSON.stringify(rpc)});
  });
  await page.fill('#inpUser','other');await page.fill('#inpPass',PASS);await page.click('#btnLogin');
  await expect(page.locator('#toastHost')).toContainText('未重新提交探活');
  expect(calls.filter(x=>x.m==='task_start_probe')).toHaveLength(1);
  expect((await state(page)).counts.task_start_probe||0).toBe(0);
  await expect(page.locator('.task-banner')).toHaveCount(0);
});

for(const variant of ['lost','invalid','action','time','id','terminal','stale']) {
  test('probe guard: '+variant,async({page})=>{
    await reset(page,{taskPolls:1});
    await login(page);
    const sent=homenetCalls(page);
    await page.route('**/ubus',async route=>{
      const m=route.request().postDataJSON().params?.[2];
      if(!['task_start_probe','task_status'].includes(m))return route.continue();
      const response=await route.fetch(),json=await response.json(),item=json.result[1];
      if(m==='task_start_probe'){
        if(variant==='lost')return route.abort('failed');
        if(variant==='invalid')item.action='apply';
      }else{
        if(variant==='action')item.action='apply';
        if(variant==='time')item.accepted_at='2026-01-01T00:00:01Z';
        if(variant==='id')item.task_id='t-20260101T000000Z-ffffffff';
        if(variant==='stale')item.stale=true;
      }
      await route.fulfill({response,json});
    });
    await page.click('#btnProbeNow');
    const noReceipt=['lost','invalid'].includes(variant);
    if(noReceipt)await expect(page.locator('#toastHost')).toContainText('勿重复提交');
    else if(variant==='terminal')await expect(page.locator('.task-banner.ok')).toBeVisible();
    else await expect(page.locator('.task-banner.fail')).toContainText('待核对');
    expect(sent.filter(x=>x.m==='task_status')).toHaveLength(noReceipt?0:1);
    expect(sent.filter(x=>x.m==='task_start_probe')).toHaveLength(1);
    expect((await state(page)).counts.task_start_probe).toBe(1);
    if(variant!=='terminal')await expect(page.locator('.task-banner.ok')).toHaveCount(0);
  });
}

test('Mismatched revisions during a delayed audit cannot save an old draft with the revision of a new intent', async ({page})=>{
  await reset(page,{pins:true});
  const sent=homenetCalls(page);
  await login(page,{hash:'#/routes'});
  await routeMore(page,'.sel-via');
  await page.locator('.sel-via').first().selectOption('s2');
  await page.click('#btnValidateApply');
  await expect(page.locator('#viaRisk')).toBeVisible();
  let audit=0;
  await page.route('**/ubus',async route=>{
    const method=route.request().postDataJSON().params?.[2];
    if(method==='intent_get'){
      const response=await route.fetch(),json=await response.json();
      json.result[1].intent.revision=json.result[1].revision++;
      json.result[1].intent.airports[0].label='QA external change';
      return route.fulfill({response,json});
    }
    if(method==='audit_v4')audit++;
    return route.continue();
  });
  await page.evaluate(()=>(window as any).HomeNetUI.refreshAfterTask());
  expect(await page.evaluate(()=>(window as any).HomeNetUI.S.readError)).toBe('读取失败');
  await expect(page.locator('#toastHost')).toContainText('E_SCHEMA_UNSUPPORTED');
  expect(audit).toBe(0);
  expect(sent.filter(x=>x.m==='intent_set')).toHaveLength(0);
  await expect(page.locator('body')).not.toContainText('QA external change');
});

for (const action of ['keep','take','disabled']) {
  test('Google takeover respects YouTube ownership: '+action,async({page})=>{
    await login(page,{hash:'#/routes'});
    await openServiceSources(page);
    const yt=page.locator('#cardServices [data-service=youtube]');
    const google=page.locator('#cardServices [data-service=google]');
    if(action==='disabled')await yt.selectOption('OFF');
    await google.selectOption('AI');
    if(action!=='disabled'){
      await expect(page.locator('#modalBody')).toContainText('YouTube');
      await page.click(action==='take'?'#svcTake':'#svcKeep');
    }
    await expect(google).toHaveValue('AI');
    await expect(yt).toHaveValue(action==='disabled'?'OFF':action==='take'?'AI':'');
    const doc=await saveAndCapture(page,true);
    expect(doc.service_routes).toEqual(action==='take'?{google:'AI',youtube:'AI'}:{google:'AI'});
    expect(doc.general.disabled_rules?.youtube===true).toBe(action==='disabled');
  });
}

test('Minimal omits media and preserves explicit choices when switching profiles',async({page})=>{
  await reset(page,{explicitMedia:true});
  await login(page,{hash:'#/routes'});
  const sent=homenetCalls(page);
  const card=page.locator('#cardServices');
  const yt=card.locator('[data-service=youtube]');
  const google=card.locator('[data-service=google]');
  const profile=async(value:string)=>{
    if (!await page.locator('#strategy').count()) await page.click('[data-tab=routes]');
    await openRoutesMore(page);
    await page.click('#btnGeneral');
    await page.selectOption('#gen4',value);
    await page.click('#genSave');
    await openSection(page,'strategy');
    if(value==='minimal') await expect(page.locator('#mediaGroup')).toHaveCount(0);
    else await expect(page.locator('#mediaGroup')).toBeVisible();
    await openServiceSources(page);
  };
  await profile('minimal');
  await expect(yt).toHaveValue('DIRECT');
  await expect(card.locator('.pill').filter({hasText:'精简模式下暂不使用'})).toHaveCount(3);
  await google.selectOption('AI');
  await expect(google).toHaveValue('AI');
  await expect(yt).toHaveValue('DIRECT');
  await page.click('#previewChanges');
  const change=page.locator('#modalBody details').filter({hasText:'YouTube'});
  await expect(change).toContainText('未启用');
  await expect(change).toContainText('国内解析');
  await page.click('#modalCloseBtn');
  await profile('standard');
  await expect(yt).toHaveValue('DIRECT');
  await expect(card).not.toContainText('精简模式下暂不使用');
  await google.selectOption('HQ_IP');
  await expect(page.locator('#modalBody')).toContainText('YouTube');
  await page.click('#svcKeep');
  expect(sent.some(x=>x.m==='intent_set'&&x.p.business_review?.mode!=='preview'||x.m.startsWith('task_start'))).toBe(false);
  const doc=await saveAndCapture(page,true);
  expect(doc.service_routes).toEqual({google:'HQ_IP',youtube:'DIRECT',spotify:'PROXY'});
});

test('A2 drift: only the last applied revision accompanies pending changes', async ({ page }) => {
  await reset(page, { linkPending:true });
  await login(page);
  await expect(page.locator('#brandPill')).toHaveClass(/amber/);
  await expect(page.locator('.metric-card:nth-child(3)')).toContainText('待生效');
  await page.click('#runtimeDetails > summary');
  await page.click('.generation > summary');
  await expect(page.locator('.generation div')).toHaveText(/^上次生效 .*0000000a$/);
  await preference(page, '#selLang', 'en');
  await expect(page.locator('.generation div')).toHaveText(/^Last applied .*0000000a$/);
});

test('B5 switching on updates and access keeps all localized labels, filters and draft', async ({ page }) => {
  await login(page);
  for (const tab of ['maintenance','inbound','overview']) {
    await page.click('.nav-tab[data-tab='+tab+']');
    if (tab==='maintenance') {
      await openMore(page, 'nodes');
      await page.click('#match_7 > summary');
    }
    if (tab==='inbound') await page.locator('#chkInbound').evaluate(el => (el as HTMLInputElement).click());
    if (tab==='overview') await page.fill('#homeQuery','pay.audit.example');
    const draft = () => page.evaluate(() => JSON.stringify((window as any).HomeNetUI.S.draft));
    const before = await draft();
    const requests = homenetCalls(page);
    for (const lang of ['en','zh']) {
      await preference(page, '#selLang', lang);
      const en = lang==='en';
      await expect(page.locator('.nav-tab[data-tab="biz"] .tabLong')).toHaveText(en?'Services':'业务分流');
      await expect(page.locator('#fastLookup')).toHaveAttribute('aria-label', en?'Search':'分流查询');
      await expect(page.locator('#fastHealth')).toHaveText(en?'Diagnostics':'网络诊断');
      if (tab==='maintenance') {
        await expect(page.locator('#nodeMore')).toHaveJSProperty('open',true);
        await expect(page.locator('#match_7')).toHaveJSProperty('open',true);
        await expect(page.locator('#ruleReview')).toHaveText(en?'Check rules':'检查规则');
      }
      if (tab==='overview') await expect(page.locator('#homeQuery')).toHaveValue('pay.audit.example');
      expect(await draft()).toBe(before);
    }
    expect(requests).toHaveLength(0);
  }
});

test('onboarding: read-only accounts can preview but cannot enable adoption', async ({ page }) => {
  await reset(page, { caps:true, unmanaged:true });
  await page.route('**/ubus', route=>{
    const req=route.request().postDataJSON();
    const [,obj,method,args]=req.params;
    if(obj==='session' && method==='access' && ['secret_batch','task_start_adopt'].includes(args.function))
      return route.fulfill({json:{jsonrpc:'2.0',id:req.id,result:[0,{access:false}]}});
    return route.continue();
  });
  await login(page);
  await expect(page.locator('#optAdopt')).toContainText('命令行');
  await expect(page.locator('#btnOnbFresh')).toBeDisabled();
  const requests=homenetCalls(page);
  await page.click('#btnOnbAdopt');
  await expect(page.locator('.adopt-sign input')).toHaveCount(5);
  for(const el of await page.locator('.adopt-sign input').all()) await el.check();
  await page.check('#adoptWin');
  await expect(page.locator('#adoptGo')).toBeDisabled();
  expect(requests.map(x=>x.m)).toEqual(['adopt_preview']);
});

test('login: failed first render allows a fresh read without another login', async ({ page }) => {
  const errors:string[]=[];
  page.on('pageerror',e=>errors.push(e.name));
  await page.goto('/#/overview');
  await page.locator('#inpPass').fill(PASS);
  await page.evaluate(()=>{
    const h=(window as any).HomeNetUI, render=h.renderOverview;
    h.renderOverview=()=>{h.renderOverview=render;throw Error('synthetic first render failure');};
  });
  await page.click('#btnLogin');
  await expect(page.locator('#authHost')).toBeEmpty();
  await expect(page.locator('#viewHost')).toContainText('读取失败');
  await page.click('#retryRead');
  await expect(page.locator('#viewHost .stack')).toBeVisible();
  expect(errors).toEqual([]);
});

for (const lang of ['zh','en']) {
  const en=lang==='en';
  test('Service choice clarifies exits and leaves a cancelled selection untouched · '+lang, async({page})=>{
    await page.setViewportSize({width:320,height:568});
    await reset(page,{caps:true});
    await page.route('**/ubus',async route=>{
      const [, ,method,p]=route.request().postDataJSON().params;
      if(method!=='intent_set'||p.business_review?.mode!=='preview')return route.continue();
      const json=await (await route.fetch()).json();
      json.result[1].defaults_after={telegram:'PROXY'};
      await route.fulfill({json});
    });
    await login(page,{theme:en?'dark':'light'});
    await preference(page,'#selLang',lang);
    const calls=homenetCalls(page);
    await page.click('[data-tab=biz]');
    const svc=page.locator('#bzServices [data-edit-svc=telegram]');
    await expect(svc).toContainText(en?'Daily proxy':'日常代理');
    await svc.click();
    const radios=page.locator('#bzAssign input[type=radio]'), result=page.locator('#bzResult');
    await expect(radios).toHaveCount(3);
    await expect(page.locator('#bzAssign b')).toHaveText(en ?
      ['Use preset','Choose an exit','Use default rules (no separate route)'] :
      ['跟随预设','手动指定出口','不单独分流（按默认规则走）']);
    await expect(page.locator('#bzAssign')).toContainText(en?'Switching presets keeps this exit':'切换预设时不会覆盖此选择');
    await expect(page.locator('#bzAssign')).toContainText(en?'Automatic groups can still switch nodes':'自动组内的节点仍可按策略切换');
    await expect(radios.first()).toBeChecked();
    await expect(result).toContainText(en?'Daily proxy':'日常代理');
    await radios.nth(1).check();
    await expect(page.locator('#bzFixedExit')).toHaveValue('PROXY');
    await expect(result).toContainText(en?'switch nodes automatically':'自动换节点');
    await expect(result).toContainText(en?'IP may change':'出口 IP 可能变化');
    await expect(page.locator('#bzSave')).toBeInViewport({ratio:1});
    expect(await page.locator('#modalBody').evaluate(el=>el.scrollWidth<=el.clientWidth)).toBe(true);
    await page.selectOption('#bzFixedExit','DIRECT');
    await expect(result).toContainText(en?'without a proxy':'不经代理');
    await page.selectOption('#bzFixedExit','REJECT');
    await expect(result).toContainText(en?'Block matching traffic':'阻止连接');
    await radios.last().check();
    await expect(page.locator('#bzFixedExit')).toBeHidden();
    await expect(page.locator('#bzAssign')).toContainText(en?'Later rules decide':'后续规则');
    await expect(page.locator('#bzAssign')).toContainText(en?'does not block the service':'不屏蔽服务');
    await page.click('#modalFoot [data-close]');
    await expect(svc).toContainText(en?'Use preset':'跟随预设');
    expect(calls.filter(c=>c.m==='intent_set').every(c=>c.p.business_review?.mode==='preview')).toBe(true);
  });

  test('Short form: failed add reveals the first invalid field without clearing user input · '+lang,async({page})=>{
    await page.setViewportSize({width:320,height:568});
    await reset(page,{caps:true});
    await login(page,{theme:en?'dark':'light'});
    await preference(page,'#selLang',lang);
    const sent=homenetCalls(page);
    const invalid=async(button:string,field:string,value:string)=>{
      await page.locator(button).scrollIntoViewIfNeeded();
      await page.click(button);
      await expect(page.locator(field+'E')).toBeInViewport({ratio:1});
      await expect(page.locator(field)).toBeInViewport({ratio:1});
      await expect(page.locator(field)).toBeFocused();
      await expect(page.locator(field)).toHaveValue(value);
      await page.keyboard.press('Escape');
    };
    await page.click('[data-tab=inbound]');
    await page.click('#btnAddLn');
    await page.fill('#ln0','l1');
    await page.fill('#ln4','1135');
    await invalid('#lnSave','#ln0','l1');
    await page.click('[data-tab=routes]');
    await openSection(page,'strategy');
    await page.click('#btnAddPool');
    await page.fill('#poolId','p1');
    await page.check('#poolM_n1');
    const paths=page.locator('#poolPreview');
    await expect(paths).toContainText(en?'Direct →':'直连 →');
    for(const [value,label] of [['standard',en?'Standard relay':'标准前置'],['direct',en?'Direct':'直连']]){
      await page.selectOption('#poolFront',value);
      await expect(paths).toContainText(label+' →');
    }
    await invalid('#poolSave','#poolId','p1');
    await openRoutesMore(page);
    await page.click('#btnRsAdd');
    await page.fill('#rsUrl','bad://source');
    await page.fill('#rsId','trial');
    await invalid('#rsSave','#rsUrl','bad://source');
    expect(sent.some(c=>['intent_set','secret_set','secret_batch'].includes(c.m))).toBe(false);
    await expect(page.locator('#btnDiscardDraft')).toHaveCount(0);
  });

  test('Website check only tests the active exit once per click · '+lang,async({page})=>{
    await page.setViewportSize({width:320,height:568});
    await reset(page,{guard:true});
    await login(page,{theme:en?'light':'dark'});
    await preference(page,'#selLang',lang);
    const hits:string[]=[];
    await page.route('**/ubus',async route=>{
      const req=route.request().postDataJSON(),q=req.params[3]?.query;
      if(req.params[2]!=='network_review'||!q?.startsWith('service:'))return route.continue();
      hits.push(q);
      const response={ok:true,method:'network_review',envelope:{v:1,ok:true,code:'ok'},
        http:hits.length===1?204:302,connect:200,ms:80,tls_ms:50};
      await route.fulfill({json:{jsonrpc:'2.0',id:req.id,result:[0,response]}});
    });
    await page.click('#networkHealth');
    await expect(page.locator('#checkTLS')).toHaveText(en?'Check current internet access':'检测当前出网');
    const scope=page.locator('#traceScope');
    for(const label of ['Google',en?'active configuration only, excluding your draft':'仅检测当前已生效配置，不验证草稿'])await expect(scope).toContainText(label);
    await expect(scope).not.toContainText('Telegram');
    const more=page.locator('#traceResult + details');
    await expect(more).toHaveJSProperty('open',false);
    await more.locator('summary').click();
    await expect(more).toContainText(en?'by default. Apps':'UDP/443。支持回退');
    await more.locator('summary').click();
    expect(hits).toEqual([]);
    await page.click('#checkTLS');
    const result=page.locator('#traceResult');
    for (const label of ['Google 204','HTTP 204',en?'Connection OK':'连接正常',en?'Actual path':'实际路径未确认'])await expect(result).toContainText(label);
    await expect(result).not.toContainText(/Telegram|TLS 50 ms|HTTP 302/);
    const timings=page.locator('#traceTiming');
    await expect(timings).toBeHidden();
    await more.locator('summary').click();
    await expect(timings).toBeVisible();
    await expect(timings).toContainText('TLS 50 ms');
    expect(hits).toEqual(['service:connectivity']);
    await page.click('#checkTLS');
    await expect(result).toContainText('HTTP 302');
    await expect(result).toContainText(en?'did not pass the check':'未通过预期检查');
    await expect(result).not.toContainText(en?'Connection OK':'连接正常');
    expect(hits).toEqual(['service:connectivity','service:connectivity']);
  });
}

for(const lang of ['zh','en'])test('Duplicate choices show stable IDs without changing user labels · '+lang,async({page})=>{
  await reset(page,{caps:true});
  await page.setViewportSize({width:320,height:670});
  await page.route('**/ubus',async route=>{
    if(route.request().postDataJSON().params[2]!=='intent_get')return route.continue();
    const response=await route.fetch(),json=await response.json(),d=json.result[1].intent;
    for(const pool of d.self_pools)pool.label='备用';
    for(const sub of d.airports)sub.label='Link (QA)';
    await route.fulfill({response,json});
  });
  await login(page,{hash:'#/routes'});
  await preference(page,'#selLang',lang);
  await page.click('#use_def .btn-edit-use');
  await expect(page.locator('#useSel option')).toHaveText(['备用 (p1)','备用 (p2)']);
  await page.selectOption('#useSel','p2');
  await expect(page.locator('#useSel')).toHaveValue('p2');
  await page.click('#useCancel');
  await page.click('[data-path=front_groups]:not([data-id])');
  await expect(page.locator('#pathPick option[value^="sub:"]')).toHaveText(['Link (QA) (s1)','Link (QA) (s2)']);
  await expect(page.locator('#pathPick option[value="node:n1"]')).toHaveText('QA 节点 1');
  await page.selectOption('#pathPick','sub:s2');
  await page.click('#pathAdd');
  await expect(page.locator('#pathList')).toContainText('Link (QA) (s2)');
  await page.keyboard.press('Escape');
  await page.click('[data-tab=biz]');
  await page.click('#bzServices [data-edit-svc=telegram]');
  await page.check('#bzAssign [value=fixed]');
  const prefix=lang==='en'?'Pool':'落地池';
  await expect(page.locator('#bzFixedExit option[value^="pool:"]')).toHaveText(['p1','p2'].map(id=>prefix+' · 备用 ('+id+')'));
  await page.selectOption('#bzFixedExit','pool:p2');
  await expect(page.locator('#bzResult')).toContainText('备用 (p2)');
  await page.click('#bzSave');
  await expect(page.locator('#bzServices [data-edit-svc=telegram]')).toContainText('备用 (p2)');
});

for(const [from,to] of [['preset','fixed'],['fixed','preset'],['preset','disabled'],['fixed','disabled'],['disabled','preset']]){
  test('Service mode still needs review with unchanged bindings · '+from+' to '+to,async({page})=>{
    await reset(page,{caps:true});
    await page.route('**/ubus',async route=>{
      const [, ,method,p]=route.request().postDataJSON().params;
      if(method==='intent_get'){
        const json=await (await route.fetch()).json(), d=json.result[1].intent;
        if(from==='fixed')d.service_routes={telegram:'PROXY'};
        if(from==='disabled')d.general.disabled_rules={telegram:true};
        return route.fulfill({json});
      }
      if(method!=='intent_set'||p.business_review?.mode!=='preview')return route.continue();
      const json=await (await route.fetch()).json(), review=json.result[1];
      expect([review.change_count,review.issue_count]).toEqual([0,0]);
      review.defaults_before=review.defaults_after={telegram:'PROXY'};
      await route.fulfill({json});
    });
    await login(page);
    const calls=homenetCalls(page);
    await page.click('[data-tab=biz]');
    await page.click('#bzServices [data-edit-svc=telegram]');
    await expect(page.locator('#bzAssign :checked')).toHaveValue(from);
    await page.check('#bzAssign [value='+to+']');
    if(to==='fixed')await page.selectOption('#bzFixedExit','PROXY');
    await page.click('#bzSave');
    await page.click('#btnValidateApply');
    const row=page.locator('[data-biz-delta] .brRow').filter({hasText:'Telegram'});
    const mode:Record<string,string>={preset:'跟随预设',fixed:'手动指定出口 · 日常代理',disabled:'不单独分流'};
    await expect(row).toContainText(mode[from]+' → '+mode[to]);
    await expect(page.locator('#brConfirm')).toBeEnabled();
    expect(calls.filter(c=>c.m==='intent_set').every(c=>c.p.business_review?.mode==='preview')).toBe(true);
    await page.click('#brBack');
    await expect(page.locator('#modalHost')).toBeEmpty();
    expect(calls.some(c=>c.m==='intent_set'&&c.p.business_review?.mode==='confirm')).toBe(false);
  });
}

test('Service settings localize preset exits and route details while keeping the file input inside a narrow dialog',async({page})=>{
  await reset(page,{caps:true});
  await page.setViewportSize({width:320,height:568});
  await login(page,{theme:'dark'});
  await preference(page,'#selLang','en');
  await openServiceSources(page);
  await page.click('#sourceImpact');
  const body=page.locator('#modalBody');
  expect(await body.evaluate(el=>el.scrollWidth<=el.clientWidth)).toBe(true);
  await page.keyboard.press('Escape');
  await page.click('#bizOpen');
  await page.click('#bizParts > summary');
  await expect(body).toContainText('Google, Telegram → High-quality IP');
  await expect(body).toContainText('Apple, Microsoft → Low-cost egress');
  await expect(body).not.toContainText(/→ (AI 专用|香港流媒体|台湾流媒体|日本流媒体)/);
  await page.keyboard.press('Escape');
  const svc=page.locator('#bzServices [data-edit-svc=github]');
  await svc.click();
  await page.check('#bzAssign [value=fixed]');
  await page.selectOption('#bzFixedExit','PROXY');
  await page.click('#bzSave');
  await svc.click();
  await page.check('#bzAssign [value=disabled]');
  await page.click('#bzSave');
  await page.click('#previewChanges');
  await expect(body).toContainText('No separate route · Choice retained');
  await expect(body).not.toContainText('直连 →');
  await expect(body).toContainText('QA 直连池（Direct → QA 节点 1）');
});

test('Service settings translate failed previews and pool controls without rewriting user labels',async({page})=>{
  await page.setViewportSize({width:320,height:568});
  await reset(page,{caps:true});
  await login(page,{theme:'dark'});
  await preference(page,'#selLang','en');
  await page.route('**/ubus',async route=>{
    const req=route.request().postDataJSON();
    if(req.params[2]!=='intent_set'||req.params[3].business_review?.mode!=='preview')return route.continue();
    await route.fulfill({json:{jsonrpc:'2.0',id:req.id,result:[3]}});
  });
  await page.click('[data-tab=biz]');
  await expect(page.locator('#bzServices .bzInfo')).toContainText('Object or method not found (intent_set) · E_NOT_FOUND');
  await page.click('#bzRefresh');
  await expect(page.locator('#bzServices .bzInfo')).toContainText('Object or method not found (intent_set) · E_NOT_FOUND');
  await page.click('[data-tab=routes]:visible');
  await page.click('#btnAddPool');
  const picker=page.locator('.svc-section'), headline=picker.locator('.svc-tools strong');
  await expect(headline).toHaveText('Services selected: 0');
  expect(await picker.locator('input[data-group]').evaluateAll(rows=>rows.map(el=>el.getAttribute('aria-label')))).toEqual(
    ['Select all AI','Select all Media','Select all Messaging','Select all Platforms and payments','Select all Games']);
  const service=picker.locator('[data-service="openai"]');
  await service.check();
  await expect(headline).toHaveText('Services selected: 1');
  await expect(page.locator('.change-note')).toContainText('OpenAI: AI only → New exit pool');
  await service.uncheck();
  await page.fill('#poolLabel','自建 (QA)');
  await service.check();
  await expect(page.locator('.change-note')).toContainText('OpenAI: AI only → 自建 (QA)');
  await page.keyboard.press('Escape');
  await page.click('#use_hq_ip .btn-edit-use');
  await page.check('#useProxy');
  await expect(page.locator('#modalBody > details > summary')).toContainText('When all exit pools are down → Fall back to the proxy exit');
});

for(const variant of ['zh','en','daily','daily-en','daily-incomplete','no-boundary','recovery-only','provider','missing','timeout','dns','resolver','cold','duplicate','unknown']) {
  test('Recovered apply keeps the subscription warning separate · '+variant,async({page})=>{
    const en=variant==='en'||variant==='daily-en';
    await page.setViewportSize({width:320,height:568});
    await reset(page,{caps:true,trackURL:true,applyRestored:true,rollbackIssue:'cleanup'});
    const dns='[homenet] PASS DNS',tls='[homenet][WARN] FAIL mixed-port/egress: HTTP=000 stage=tls';
    const warn='[homenet][WARN] [network] 未确认出口和 DNS 可用';
    const ok='[homenet] PASS mixed-port/egress';
    const boundary='[homenet][WARN] 热重载后检查失败，正在经控制器恢复上一份配置';
    const source='订阅 1 更新失败（HTTP 404）';
    const logs=['[homenet] progress','[homenet] step',dns,tls,'[homenet] retry','[homenet] step',dns,tls,warn,boundary,
      'test-only-marker.example','[homenet] restoring','[homenet] step',dns,ok,'[homenet] step',dns,ok,'[homenet] done',source];
    if(variant==='no-boundary')logs[9]='truncated';
    const daily='[homenet][WARN] [network] 日常出口未能单独核实';
    if(variant==='recovery-only') {logs[3]=logs[7]=ok;logs[14]=daily;}
    if(variant.startsWith('daily')){
      logs[7]=variant==='daily-incomplete'?tls:ok;
      logs.splice(8,0,daily);logs.shift();
    }
    if(variant==='duplicate')logs[0]=boundary;
    if(variant==='unknown')logs[7]=tls+' test-only-marker';
    if(variant==='timeout')logs[7]=tls.replace('stage=tls','stage=timeout');
    if(variant==='resolver'||variant==='dns'){
      logs[6]='[homenet][WARN] FAIL DNS: 无法解析 test-only-marker.example';
      if(variant==='resolver')logs[7]=ok;
    }
    if(variant==='cold')logs[9]='[homenet][WARN] 启动 OpenClash 失败，触发回滚';
    await page.route('**/ubus',async route=>{
      if(route.request().postDataJSON().params[2]!=='task_status')return route.continue();
      const json=await (await route.fetch()).json(), r=json.result[1];
      if(r.action==='apply'&&r.state==='recovered'){
        r.result={network_state:variant==='no-boundary'?'restricted':variant==='missing'?'unverified':'verified',
          network_issue:variant==='provider'?'rule_provider':variant==='cold'?undefined:'egress_dns',source_issue:source,
          attribution:{egress_chain:['test-only-marker.example']}};
        r.reason=variant==='cold'?'apply_phase_failed':'hot_reload_reverted';
        r.log_tail=variant==='missing'?[]:logs;
      }
      await route.fulfill({json});
    });
    await login(page,{hash:'#/routes',theme:en?'dark':'light'});
    await preference(page,'#selLang',en?'en':'zh');
    await editSource(page,0);
    await page.fill('#apUrl','https://sub.example.invalid/only');
    await page.click('#apEditSave');
    await page.click('#btnValidateApply');
    await page.check('#chkSpofAck');
    await expect(page.locator('#modalBody')).toContainText(en?'Version to apply':'待应用版本');
    await expect(page.locator('#modalBody')).toContainText(en?'and want to proceed':'并确认继续应用');
    await expect(page.locator('#modalBody')).toContainText(en?'may briefly interrupt internet access':'可能短暂断网');
    await expect(page.locator('#modalBody')).not.toContainText(/不中断网络|全屋网络会中断/);
    await page.click('#vaApplyNow');
    const body=page.locator('#modalBody'), main=body.locator('.notice.red');
    await expect(page.locator('#atEdit')).toBeVisible();
    await expect(main).toContainText(en?'New configuration':'新配置');
    await expect(main).not.toContainText('404');
    await expect(body.locator('.notice.amber').last()).toContainText('HTTP 404');
    await expect(body.locator('.notice.amber').last()).toContainText(en?'do not establish':'无法据此判定');
    await expect(body).toContainText(en?'Restored configuration':'回退后的原配置');
    await expect(body).not.toContainText('test-only-marker');
    expect((await body.innerText()).match(/404/g)).toHaveLength(1);
    if(variant==='daily'||variant==='daily-en'){
      await expect(main).toContainText(en?'DNS and the proxy port passed':'同轮 DNS 和代理端口检查通过');
      await expect(main).toContainText(en?'could not be verified separately':'日常出口未能单独核实');
      await expect(main).not.toContainText('TLS');
      if(en)expect(await body.innerText()).not.toMatch(/[㐀-鿿]/);
    }else if(variant==='recovery-only'){
      await expect(main).toContainText('整体出网仍未确认');
      await expect(main).not.toContainText('日常出口未能单独核实');
    }else if(variant==='zh'||en){
      await expect(main).toContainText('TLS');
      await expect(main).toContainText(en?'DNS passed':'DNS 检查通过');
      await expect(main).toContainText(en?'The exact route is unknown':'未确认具体线路');
      await expect(main).toContainText(en?'Network diagnostics':'网络诊断');
      await expect(body.locator('.notice.green')).toContainText('DNS');
      if(en)expect(await body.innerText()).not.toMatch(/[\u3400-\u9fff]/);
      await page.click('#atClose');
      await page.click('[data-tab=overview]:visible');
      await expect(page.locator('section').filter({has:page.locator('#btnShowAttr')})).not.toContainText(/草稿保留未丢失|。 ，|draft kept/);
      await page.click('#btnShowAttr');
      await expect(main).toContainText('TLS');
    }else if(variant==='dns'){
      await expect(main).toContainText('TLS');
      await expect(main).toContainText('同轮 DNS 检查也失败');
    }else if(variant==='resolver'){
      await expect(main).toContainText('路由器 DNS 检查失败。同轮出口检查通过');
    }else if(variant==='timeout'){
      await expect(main).toContainText('出口探测超时');
      await expect(main).not.toContainText('TLS');
    }else if(variant==='cold'){
      await expect(main).toContainText('服务启动失败。请查看启动日志');
    }else{
      await expect(main).not.toContainText('TLS');
      await expect(main).toContainText(variant==='provider'?'规则集加载不完整':'出口或 DNS 检查未通过');
      if(variant==='missing')await expect(body).toContainText('尚未确认网络恢复');
      if(variant==='no-boundary')await expect(body).toContainText('专用组仍拒绝');
    }
  });
}
