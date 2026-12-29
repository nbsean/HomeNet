// SPDX-License-Identifier: GPL-3.0-or-later
// Bundled by release-version.py. All three streams only contain static data.
const [size, offset, assetsLen, labelLen, end, length, split, enSize, enLength, repeats, checksum] = DATA_PARAMS;

function load(data) {
  // Detect truncated or stale streams before parsing any data or modifying the sheet.
  if (data.length !== size + enSize) throw Error('Resource length');
  let a = 1, b = 0;
  for (const byte of data) {
    a = (a + byte) % 65521;
    b = (b + a) % 65521;
  }
  if (a + 65536 * b !== checksum) throw Error('Resource mismatch');
  const binary = data.subarray(0, size), english = data.slice(size);
  const scratch = new Uint8Array(Math.max(assetsLen, length + labelLen - end));
  const assets = tinf_uncompress(binary.subarray(0,offset), scratch.subarray(0,assetsLen));
  const [groups, brands, rules] = JSON.parse(new TextDecoder().decode(assets));
  // Expand labels in place. Each one- or two-byte input produces two bytes,
  // so the output never catches unread input. The lookup table starts at length.
  const start = length - end;
  tinf_uncompress(binary.subarray(offset), scratch.subarray(start,start + labelLen));
  const view = new DataView(scratch.buffer);
  // Undo the lookup table's 16-bit deltas in the same scratch buffer.
  for (let i = length + 2; i < start + labelLen; i += 2) {
    view.setUint16(i, view.getUint16(i - 2, true) + view.getUint16(i, true), true);
  }
  for (let i = start, j = 0; i < length; j += 2) {
    let v = scratch[i++];
    if (v >= 128) {
      const k = v < split ? v - 128 : (v - split) * 256 + scratch[i++];
      v = view.getUint16(length + k * 2, true);
    }
    view.setUint16(j, v, true);
  }
  // Keep only the dictionary text for later English lookup. Slices and the
  // regexp's last input must not hold the entire page or scratch buffer alive.
  const at = new Uint16Array(scratch.buffer, 0, length / 2).indexOf(0) * 2;
  const decoder = new TextDecoder('utf-16le', {ignoreBOM:true});
  const keyText = decoder.decode(scratch.subarray(at + 2,length));
  function expand(decoder, scratch) {
    const keys = keyText.split('\0');
    let next = repeats, raw = '';
    // Single-use phrases occur in reading order after the numbered entries.
    function tokenText(token) {
      const code = token.charCodeAt(0);
      if (code === 1) return '","';
      if (code === 2) return '\\"';
      const index = code === 0xe000 ? next++ : code - 0xe001;
      if (index >= keys.length) throw Error('Invalid phrase');
      return keys[index];
    }
    // Streaming preserves surrogate pairs across chunk boundaries.
    for (let i = 0; i < at; i += 8192) {
      const end = Math.min(at, i + 8192);
      const text = decoder.decode(scratch.subarray(i,end), {stream:end < at});
      raw += text.replace(/[\x01\x02\ue000-\uf8ff]/g, tokenText);
    }
    return JSON.parse(raw);
  }
  const [messages, fragments] = expand(decoder, scratch);
  // Append static rules to the local, parser-blocking sheet before the first render.
  if (g.document) {
    const sheet = g.document.querySelector('link[rel="stylesheet"]').sheet;
    for (const rule of rules) {
      try { sheet.insertRule(rule, sheet.cssRules.length); }
      catch (e) { if (e.name !== 'SyntaxError') throw e; } // unsupported selector
    }
  }
  g.HomeNetFragments = fragments;
  g.HomeNetLabels = (list,n) => {
    const alphabet='abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ$_';
    const table=Object.create(null), start=list.length-n;
    for(let i=0;i<n;i++)table[(i<54?'':alphabet[Math.floor(i/54)-1])+alphabet[i%54]]=list[start+i];
    return [table,...list.slice(0,start)];
  };
  g.HomeNetMessages = messages;
  // Hold only the compressed translations until the first English lookup.
  function dictionary() {
    const keys = keyText.split('\0');
    const bytes = tinf_uncompress(english, new Uint8Array(enLength));
    const values = new TextDecoder().decode(bytes).split('\0');
    if (values.length !== keys.length) throw Error('Translation count');
    const dict = Object.create(null);
    for (let i = 0; i < keys.length; i++) dict[keys[i]] = values[i];
    return dict;
  }
  if (g.HomeNetI18n.deferDict) g.HomeNetI18n.deferDict(dictionary);
  else g.HomeNetI18n.setDict(dictionary());
  g.HomeNetServiceData = { serviceCatalog: groups.map(([name, entries]) => [name, entries.split(' ')]), brands };
}

if (!g.document?.currentScript) {
  g.HomeNetLoad = load; // Synchronous verification in the build VM.
} else {
  // Capture the trusted script URL now. Deferred page initializers have no currentScript.
  const script = new URL(document.currentScript.src);
  const version = '?v=' + ASSET_ID;
  const url = new URL('static.bin' + version, script);
  g.HomeNetAssetURL = url.href;
  g.HomeNetIntegrity = DEFERRED_HASHES;
  g.HomeNetReady = new Promise(resolve => {
    async function start() {
      const host = document.getElementById('viewHost');
      const controller = new AbortController();
      const timer = setTimeout(() => controller.abort(), 15000);
      try {
        const get = (target,cache) => fetch(target, {mode:'same-origin', redirect:'error', cache, signal:controller.signal});
        // uhttpd can validate an old index by mtime alone. Check a tiny
        // uncached ID in parallel before accepting even a matching old pair.
        // LuCI fetches the index no-store; Route B marks its dynamic entry.
        async function entry() {
          if (location.protocol === 'about:' || document.documentElement.dataset.homenetRoute === 'b') return true;
          const response = await get(new URL('asset.txt', script),'no-store');
          const id = response.ok ? await response.text() : '';
          if (!/^[a-f0-9]{16}$/.test(id) && response.status !== 404) throw Error();
          const current = '?v=' + (id || 'legacy');
          if (current === version && script.search === version) return true;
          // A downgrade to an older package may remove the ID file entirely.
          if (current === location.search) throw Error();
          location.replace(current + location.hash);
          return false;
        }
        async function read(cache) {
          const res = await get(url,cache);
          if (!res.ok) throw Error();
          return new Uint8Array(await res.arrayBuffer());
        }
        const checked = entry();
        try {
          const [valid, bytes] = await Promise.all([checked, read('no-cache')]);
          if (!valid) return;
          if (script.search !== version) throw Error();
          load(bytes);
        } catch {
          // No validator or cached body on recovery. Keep the same deadline.
          if (!await checked || script.search !== version || controller.signal.aborted) throw Error();
          load(await read('no-store'));
        }
      } catch {
        // No login or RPCs while dependencies are incomplete. Retry just the local asset.
        const retry = document.createElement('button');
        retry.type = 'button';
        retry.className = 'btn';
        retry.textContent = /^zh/i.test(navigator.language)
          ? '界面资源加载失败，点击重试' : 'Console resources unavailable. Retry';
        retry.onclick = () => { retry.disabled = true; start(); };
        host.replaceChildren(retry);
        return;
      } finally {
        controller.abort();
        clearTimeout(timer);
      }
      host.replaceChildren();
      resolve();
    }
    start();
  });
}
