// SPDX-License-Identifier: GPL-3.0-or-later
// Playwright routing disables the browser cache. Use a real loopback origin
// and count response bytes at the server instead of mocking page requests.
import { test, expect } from '@playwright/test';
import { createServer } from 'node:http';
import { readFileSync, readdirSync } from 'node:fs';
import { once } from 'node:events';
import { join } from 'node:path';

const root = require('../paths.js').WWW;
const files = new Map(readdirSync(root).map(name => [name, readFileSync(join(root, name))]));
const id = files.get('asset.txt')?.toString();
const other = id && (id[0] === '1' ? '2' : '1') + id.slice(1);
const mime: Record<string,string> = { html:'text/html', css:'text/css', js:'application/javascript', txt:'text/plain' };

for (const embedded of [false, true]) test('static cache with fixed mtime ' + (embedded ? 'srcdoc' : 'standalone'), async ({ page }) => {
  let active = id;
  const log: { name:string, version:string, status:number, bytes:number }[] = [];
  const server = createServer((req, res) => {
    const url = new URL(req.url!, 'http://localhost');
    if (url.pathname === '/host') {
      res.writeHead(200, { 'Content-Type': 'text/html', 'Cache-Control':'no-store' });
      res.end(`<iframe></iframe><script>
        fetch('/console/index.html',{cache:'no-store'}).then(r=>r.text()).then(html=>{
          document.querySelector('iframe').srcdoc=html.replace(/(src|href)="([a-z])/g,'$1="/console/$2');
        });
      </script>`);
      return;
    }
    const name = url.pathname.replace(/^\/(?:console\/)?/, '') || 'index.html';
    let body = files.get(name);
    if (!body) { res.writeHead(404); res.end(); return; }
    if (active !== id && ['asset.txt','index.html','lang-en.js'].includes(name))
      body = Buffer.from(body.toString().replaceAll(id!, active!));
    // Same inode, length and mtime during upgrade and rollback. Like
    // uhttpd, accept If-Modified-Since even when the ETag is outdated.
    const mtime = 'Thu, 01 Jan 2026 00:00:00 GMT';
    const tag = '"1-' + body.length.toString(16) + '-42"';
    const hit = req.headers['if-modified-since'] === mtime || req.headers['if-none-match'] === tag;
    log.push({name, version:url.search, status:hit ? 304 : 200, bytes:hit ? 0 : body.length});
    res.setHeader('ETag',tag);
    res.setHeader('Last-Modified',mtime);
    if (hit) { res.writeHead(304); res.end(); return; }
    res.setHeader('Content-Type',mime[name.split('.').pop()!] || 'application/octet-stream');
    res.end(body);
  });
  server.listen(0,'127.0.0.1');
  try {
    await once(server,'listening');
    const addr=server.address();
    if (!addr || typeof addr === 'string') throw Error();
    const target = 'http://127.0.0.1:' + addr.port + (embedded ? '/host' : '/');
    const frame = embedded ? page.frameLocator('iframe') : page;
    async function visit() {
      await page.goto('about:blank');
      const from = log.length;
      await page.goto(target);
      await expect(frame.locator('#inpPass')).toBeVisible();
      const reads = log.slice(from);
      return { total:reads.reduce((n,r) => n+r.bytes,0), data:reads.filter(r=>r.name==='static.bin') };
    }
    const first = await visit();
    const repeats = [];
    for (let i=0;i<20;i++) repeats.push(await visit());
    console.log(JSON.stringify({embedded,first,repeats}));
    expect(first.data).toHaveLength(1);
    expect(first.data[0].bytes).toBe(files.get('static.bin')!.length);
    for (const visit of repeats) {
      expect(visit.data).toHaveLength(1);
      expect(visit.data[0]).toMatchObject({status:304,bytes:0,version:'?v='+id});
    }
    for (active of [other, id]) {
      await visit();
      await expect(frame.locator('script[src*="lang-en.js"]')).toHaveAttribute('src', new RegExp('v='+active+'$'));
      expect(await frame.locator('body').evaluate(el => (el.ownerDocument.defaultView as any).HomeNetAssetURL))
        .toContain('static.bin?v='+active);
    }
  } finally {
    server.close();
    server.closeAllConnections();
  }
});
