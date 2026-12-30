/* SPDX-License-Identifier: GPL-3.0-or-later */
/* ==========================================================================
   HomeNet web console · api.js (homenet-web, Route A)

   The ONLY file that knows about the wire. Views (app.js) talk to the
   apiClient below and never see JSON-RPC, ubus objects or session ids.

   Layers
     transport  -> { kind, login(user, pass), logout(), isAuthed(),
                     invoke(method, params), [subscribe(taskId, onEvent)] }
                   Route A: createRpcTransport() -> same-origin POST /ubus
                   JSON-RPC 2.0, object "homenet". session.login returns the
                   ubus_rpc_session, kept ONLY in the closure variable `sid`
                   (never storage, never a URL). -32002 with a dead session
                   => E_AUTH => apiClient asks the view to log in again and
                   retries reads once. Never resubmit a save or accepted task.
                   -32002 with a live
                   session (ACL refusal) => E_DENIED, no login prompt.
                   logout => session.destroy.
                   Route B (future): an in-memory bearer token and a fetch()
                   SSE stream implement the same interface; views do not
                   change.
     adapter    -> converts backend replies into the view model and view
                   requests into backend parameters (status, intent, tasks,
                   snapshots, secrets, node status, deploy / cleanup / renew).
     apiClient  -> login, logout, isAuthed, getStatus, getIntent, setIntent,
                   startTask, subscribeTask, query, mutate.

   Errors are ApiError with a code: business codes from the backend
   (E_VALIDATION, E_CONFLICT, E_BUSY, E_PENDING_TX, E_RATE_LIMIT, ...) or
   E_AUTH, E_DENIED, E_NOT_FOUND, E_TRANSPORT.
   ========================================================================== */
(function (g) {
  'use strict';

  function ApiError(code, message, extra) {
    this.name = 'ApiError';
    this.code = code;
    this.message = message || code;
    if (extra) Object.keys(extra).forEach(k => { this[k] = extra[k]; });
  }
  ApiError.prototype = Object.create(Error.prototype);

  function clone(o) { return o == null ? o : JSON.parse(JSON.stringify(o)); }
  function uniq(a) { return a.filter((x, i) => a.indexOf(x) === i); }
  // Only an opaque generation crosses the transport boundary. It also
  // changes when an embedded host replaces its session between calls.
  const sessionVersion = Symbol(), checkAccess = Symbol();

  /* ------------------------------------------------------------------
     Route A transport: same-origin /ubus JSON-RPC
     ------------------------------------------------------------------ */
  function createRpcTransport(opts) {
    opts = opts || {};
    const endpoint = opts.endpoint || '/ubus';
    const doFetch = opts.fetch || ((u, i) => g.fetch(u, i));
    const NULL_SID = '00000000000000000000000000000000';
    let sid = null;          // ubus_rpc_session: closure memory only
    /* v1.5.0 embedded (LuCI 2): the host page's session is read on every call
       from opts.session() (memory only, never stored, never in a URL) */
    const hostSid = typeof opts.session === 'function' ? opts.session : null;
    let generation = 0;
    function bind(next) { if (sid !== next) { sid = next; generation++; } }
    function account() { if (hostSid) bind(hostSid() || null); return generation; }
    account();
    let seq = 0;

    async function raw(session, object, method, params, signal) {
      const body = { jsonrpc: '2.0', id: ++seq, method: 'call', params: [session, object, method, params || {}] };
      let res, j;
      try {
        res = await doFetch(endpoint, {
          method: 'POST', credentials: 'same-origin', cache: 'no-store', signal,
          headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body)
        });
        j = await res.json();
      } catch (e) { throw new ApiError('E_TRANSPORT', 'network error'); }
      return j || {};
    }

    /* true when session s is still alive (the -32002 was an ACL refusal) */
    async function sessionAlive(s,signal) {
      if (!s || s === NULL_SID) return false;
      try {
        const j = await raw(s, 'session', 'access', { scope: 'ubus', object: 'homenet', 'function': 'status' },signal);
        if (j.error?.code === -32002) return false;
        if (!j.error && Array.isArray(j.result) && j.result[0] === 0) return true;
        return null;
      } catch (_) { return null; }
    }

    async function rpc(object, method, params, silent, signal) {
      const version = account();
      const s = sid || NULL_SID;
      const j = await raw(s, object, method, params, signal);
      if (j.error) {
        if (j.error.code === -32002) {
          const alive = await sessionAlive(s,signal);
          if (method === 'task_start_probe' && version !== account()) throw new ApiError('E_CONFLICT');
          if (alive) throw new ApiError('E_DENIED', 'access denied by ACL', { ref: method });
          if (!silent && sid === s) bind(null);
          const error = new ApiError('E_AUTH', 'session expired');
          // Only an explicit RPC refusal and a confirmed expired login
          // qualify. Neither transport errors nor backend codes are proof.
          if (method === 'task_start_probe' && alive === false && !hostSid && s !== NULL_SID && !j.result)
            error[sessionVersion] = version;
          throw error;
        }
        throw new ApiError('E_TRANSPORT', j.error.message || 'rpc error', { rpc_code: j.error.code });
      }
      const r = Array.isArray(j.result) ? j.result : [];
      if (r[0] === 3) throw new ApiError('E_NOT_FOUND', 'method not found', { ref: method });
      if (r[0] === 6) throw new ApiError('E_DENIED', 'permission denied', { ref: method });
      if (r[0] !== 0) throw new ApiError('E_TRANSPORT', 'ubus status ' + r[0], { ubus_status: r[0] });
      const data = r[1] || {};
      return checkReply(data);
    }

    return {
      kind: 'rpc',
      [sessionVersion]: account,
      async [checkAccess](method,signal) {
        const user = account();
        if (!sid || sid === NULL_SID) return null;
        try {
          const j = await raw(sid, 'session', 'access', { scope: 'ubus', object: 'homenet', 'function': method },signal);
          const result = j.result;
          if (account() === user && !j.error && Array.isArray(result) && result[0] === 0 &&
              typeof result[1]?.access === 'boolean') return result[1].access;
        } catch (_) { /* Unknown capability. Enforce the ACL at the actual RPC. */ }
        return null;
      },
      embedded: !!hostSid,
      async login(username, password) {
        const j = await raw(NULL_SID, 'session', 'login', { username: username || 'root', password: password || '' });
        const r = Array.isArray(j.result) ? j.result : [];
        if (j.error || r[0] !== 0 || !r[1] || !r[1].ubus_rpc_session) throw new ApiError('E_AUTH', 'login failed');
        bind(r[1].ubus_rpc_session);
        return { expires: r[1].expires };
      },
      async logout() {
        if (!sid || hostSid) return; /* the host page owns an embedded session */
        try { await raw(sid, 'session', 'destroy', {}); } finally { bind(null); }
      },
      isAuthed() { return !!sid; },
      invoke(method, params, opts) { return rpc('homenet', method, params, !!(opts && opts.silent),opts?.signal); }
    };
  }

  /* ------------------------------------------------------------------
     Route B transport: homenet-serve REST + SSE, one Bearer token kept in
     closure memory only (never storage, never the URL)
     ------------------------------------------------------------------ */
  function createRestTransport(opts) {
    opts = opts || {};
    const base = opts.base || 'api/v1/';
    const doFetch = opts.fetch || ((u, i) => g.fetch(u, i));
    let token = null, generation = 0;

    async function call(method, params, silent, signal) {
      const t = token;
      if (!t) throw new ApiError('E_AUTH', 'not logged in');
      let res, data;
      try {
        res = await doFetch(base + 'call/' + encodeURIComponent(method), {
          method: 'POST', credentials: 'omit', cache: 'no-store', signal,
          headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + t }, body: JSON.stringify(params || {})
        });
        data = await res.json();
      } catch (e) { throw new ApiError('E_TRANSPORT', 'network error'); }
      if (res.status === 401) { if (!silent && token === t) token = null; throw new ApiError('E_AUTH', 'token rejected'); }
      if (!data || typeof data !== 'object') throw new ApiError('E_MALFORMED');
      return checkReply(data);
    }

    /* SSE read over fetch: the browser's built-in SSE client cannot send an Authorization header */
    function subscribe(taskId, onUpdate) {
      let stopped = false;
      const session = generation;
      const ctl = typeof AbortController === 'function' ? new AbortController() : null;
      const t0 = Date.now();
      (async () => {
        try {
          const res = await doFetch(base + 'tasks/' + encodeURIComponent(taskId) + '/events', {
            method: 'GET', credentials: 'omit', cache: 'no-store', headers: { Authorization: 'Bearer ' + token }, signal: ctl ? ctl.signal : undefined
          });
          if (stopped) return;
          if (res.status === 401) { if (generation === session) token = null; throw new ApiError('E_AUTH', 'token rejected'); }
          if (!res.ok || !res.body) throw new ApiError('E_TRANSPORT', 'stream ' + res.status);
          const rd = res.body.getReader(), dec = new TextDecoder();
          let buf = '';
          for (;;) {
            const { value, done } = await rd.read();
            if (stopped) break;
            if (done) throw new ApiError('E_TRANSPORT', 'stream ended early');
            buf += dec.decode(value, { stream: true });
            let i;
            while ((i = buf.indexOf('\n\n')) >= 0) {
              const ev = buf.slice(0, i); buf = buf.slice(i + 2);
              const line = ev.split('\n').find(l => l.indexOf('data: ') === 0);
              if (!line || stopped) continue;
              const r = JSON.parse(line.slice(6));
              if (r.ok === false) throw new ApiError(r.code || 'E_UNKNOWN', 'task_status failed');
              const s = viewTask(r, t0);
              if (s.state !== 'running') stopped = true;
              onUpdate(s, null);
            }
          }
        } catch (e) {
          if (!stopped && !(e && e.name === 'AbortError')) onUpdate(null, e instanceof ApiError ? e : new ApiError('E_TRANSPORT', 'stream error'));
        }
      })();
      return function unsubscribe() { stopped = true; if (ctl) ctl.abort(); };
    }

    return {
      kind: 'rest',
      [sessionVersion]() { return generation; },
      async login(_username, password) {
        const t = String(password || '').trim();
        if (t.length < 32) throw new ApiError('E_AUTH', 'login failed');
        generation++;
        token = t;
        try { await call('status', {}); } catch (e) { token = null; throw e.code === 'E_AUTH' ? e : new ApiError('E_AUTH', 'login failed'); }
        return {};
      },
      async logout() { generation++; token = null; },
      isAuthed() { return !!token; },
      invoke(method, params, opts) { return call(method, params, !!(opts && opts.silent),opts?.signal); },
      subscribe: subscribe
    };
  }

  // Only homenet-serve marks its HTML response. Keep the endpoint fixed.
  function detectRoute() {
    return g.document?.documentElement?.getAttribute('data-homenet-route') === 'b' ? 'b' : 'a';
  }

  /* ------------------------------------------------------------------
     adapter: backend <-> view model
     ------------------------------------------------------------------ */
  var SUB_KEY = 'airports'; // intent.json data-layer key (v2.1 schema), never rendered
  var VIA_SUB_KEY = 'airport'; // intent.json data-layer key (v2.1 schema), never rendered

  function viewCaps(c) {
    if (!c || typeof c !== 'object') return null;
    const v = clone(c);
    if (v.probe_scope === true) v.probe_scope = ['active', 'all'];
    if (v.network_preset === true) v.network_preset = ['standard', 'weak'];
    return v;
  }

  function num(x) { const n = parseInt(x, 10); return isFinite(n) ? n : null; }

  /* contract 3 envelope (contracts/envelope.schema.json): mandatory on every
     reply; a reply without a well-formed envelope that agrees with `ok` is
     malformed. */
  function envelopeOf(r) {
    const e = r && r.envelope;
    if (!e || typeof e !== 'object' || e.v !== 1 || typeof e.ok !== 'boolean' || typeof e.code !== 'string') return null;
    return e.ok === r.ok && (e.ok ? e.code === 'ok' && (r.code === undefined || r.code === e.code) : e.code === r.code && /^E_[A-Z_]+$/.test(e.code)) ? e : null;
  }
  /* one reply -> data, or an ApiError from code / detail_code / errors */
  function checkReply(data) {
    const env = envelopeOf(data);
    if (!env) throw new ApiError('E_MALFORMED');
    if (data.ok !== false) return data;
    const code = env.code;
    const errs = Array.isArray(data.errors) ? data.errors.filter(e => e && typeof e.path === 'string') : [];
    throw new ApiError(code, typeof env.detail_code === 'string' ? env.detail_code : code, {
      detail_code: typeof env.detail_code === 'string' ? env.detail_code : undefined,
      path: errs.length ? errs[0].path.replace(SUB_KEY, 'subs') : undefined, errors: errs,
      retry_after_s: typeof data.retry_after_s === 'number' ? Math.ceil(data.retry_after_s) : undefined,
      in_use_by: Array.isArray(data.in_use_by) ? data.in_use_by : undefined
    });
  }

  /* v2.0.0: status.data_refresh -> { scheduled, last: { at, geo, lgbm, reason } | null } */
  function viewRefresh(d) {
    if (!d || typeof d !== 'object') return null;
    const l = d.last && typeof d.last === 'object' ? d.last : null;
    return { scheduled: d.scheduled === true, last: l ? { at: String(l.at || ''), geo: l.geo || 'skipped', lgbm: l.lgbm || 'skipped', reason: l.reason || '' } : null };
  }

  function coreVersion(c) {
    return typeof c?.version === 'string' && /^v\d+\.\d+\.\d+$/.test(c.version) ? c.version : '';
  }
  function coreLabel(c) {
    if (!c) return '';
    const v = coreVersion(c);
    const f = { meta: '正式版', alpha: '测试版', alpha_smart: 'Smart 测试版' }[c.flavor] || '';
    return v ? 'Mihomo ' + v + (f && c.flavor !== 'meta' ? '（' + f + '）' : '（正式版）') : (f ? 'Mihomo ' + f + '（版本号未知）' : '');
  }
  function counter(x) {
    if (typeof x === 'string' && /^\d+$/.test(x)) x = Number(x);
    return Number.isSafeInteger(x) && x >= 0 ? x : null;
  }

  // Pure projection of the existing status view and an optional access_status
  // response. No ACL check, fetch, inspection or health probe here.
  function wholeUTC(at) {
    return typeof at==='string' && /^[1-9]\d{3}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/.test(at) &&
      Number.isFinite(Date.parse(at)) && new Date(at).toISOString()===at.slice(0,-1)+'.000Z';
  }
  function probeReceipt(r) {
    if (r?.ok!==true || r.envelope?.code!=='ok' || (r.method!==undefined && r.method!=='task_start_probe') ||
        r.action!=='probe' || r.state!=='queued' || !wholeUTC(r.accepted_at) ||
        typeof r.task_id!=='string' || !/^t-\d{8}T\d{6}Z-[0-9a-f]{8}$/.test(r.task_id) ||
        r.accepted_at.replace(/[-:]/g,'')!==r.task_id.slice(2,18))
      throw new ApiError('E_PROBE_UNKNOWN');
    return r;
  }
  function accessSnapshot(r) {
    if (r == null || r.ok === false) return r;
    const unknown = {state:'unknown'}, at = r.observed_at, env = envelopeOf(r);
    // Date.parse normalizes impossible dates and 24:00. The local producer
    // always returns UTC to whole seconds. Compare its exact round trip.
    if (r.ok !== true || r.method !== 'access_status' || r.source !== 'tailscale_local' ||
        !env?.ok || env.code !== 'ok' || Object.keys(env).length !== 3 ||
        !wholeUTC(at) ||
        Object.keys(r).some(k=>!['ok','method','source','state','observed_at','advertised','approved','envelope'].includes(k)) ||
        !['running','offline','login','stopped','missing','unknown'].includes(r.state)) return unknown;
    const advertised = 'advertised' in r, approved = 'approved' in r;
    if (advertised && (r.state !== 'running' || typeof r.advertised !== 'boolean') ||
        approved && (r.advertised !== true || typeof r.approved !== 'boolean')) return unknown;
    return {state:r.state, advertised:r.advertised, approved:r.approved,
      observedAt:at, source:r.source};
  }

  function overviewData(st, a) {
    st = st || {};
    const state = ['running','stopped','failed'].includes(st.runtime_state) ? st.runtime_state :
      st.runtime_state == null && st.running === true ? 'running' : 'unknown';
    const uptime = state === 'running' && st.uptime_known !== false ? counter(st.uptime_s) : null;
    const version = coreVersion({version:st.core_version});
    // Use the original kernel counters for both thresholds and the bar.
    // Previously normalized views may contain only MiB, without the counters.
    const raw = st.mem_total_kb !== undefined || st.mem_available_kb !== undefined;
    const scale = raw ? 1024 : 1;
    const totalCount = counter(raw ? st.mem_total_kb : st.mem_total_mib);
    const n = raw ? counter(st.mem_available_kb) :
      Number.isFinite(st.mem_free_mib) && st.mem_free_mib >= 0 ? st.mem_free_mib : counter(st.mem_free_mib);
    const available = totalCount != null && n > totalCount ? null : n;
    const total = totalCount ? Math.round(totalCount / scale) : null;
    const free = available == null ? null : Math.floor(available / scale);
    const freePct = available == null || !totalCount ? null : Math.round(available * 100 / totalCount);
    const level = available == null ? 'unknown' : available < 24*scale ? 'critical' : available < 48*scale ? 'low' : 'normal';
    const bool = x => typeof x === 'boolean' ? x : null;
    const id = typeof st.generation_id === 'string' && /^(gen-|g4-)[\w.-]{1,128}$/.test(st.generation_id) ? st.generation_id : '';
    const pending = st.pending_known === false ? null : bool(st.pending_tx);
    const code = a?.code;
    const status = a == null ? 'unchecked' :
      code === 'E_DENIED' || code === 'E_AUTH' ? 'denied' :
      code === 'E_BUSY' || a.busy === true ? 'busy' :
      a.ok === false || a.error || /^E_/.test(code) ? 'unavailable' :
      ['running','offline','login','stopped','waiting','missing','installing'].includes(a.state) ? a.state : 'unknown';
    const online = status === 'running';
    const advertised = online ? bool(a.advertised) : null;
    const approved = advertised === true ? bool(a.approved) : null;
    const attention = online && !!(a.reason || a.pending || a.protection || a.external ||
      a.result === 'check' || Object.values(a.checks || {}).includes('check'));
    return {runtime:{state, uptime, version}, memory:{free, total, freePct, level},
      generation:{id, pending}, access:{state:status, advertised, approved, attention}};
  }

  function viewStatus(r) {
    const rt = r.runtime || {}, mem = r.memory || {}, oom = r.oom || {}, tx = r.tx || {}, uci = r.uci || {};
    const tot = num(mem.total_kb), av = num(mem.available_kb), oomNum = num(oom.count), oomKnown = oom.state === 'loaded' && oomNum !== null;
    // Either marker blocks normal operation. Only the server can identify the
    // interrupted restore; never infer it from a previous task or a file name.
    const pending = tx.pending_present, state = tx.state_present;
    const known = typeof pending === 'boolean' && typeof state === 'boolean';
    const retry = known && (pending || state) && typeof tx.retry === 'string' &&
      /^(adopt_restore|rollback):[a-f0-9]{64}$/.test(tx.retry) &&
      (!state || tx.retry.startsWith('rollback:')) ? tx.retry : '';
    return {
      contract: r.contract, contract_max: r.contract_max,
      capabilities: viewCaps(r.capabilities), wire_capabilities: clone(r.capabilities) || null,
      running: rt.state === 'running',
      runtime_state: typeof rt.state === 'string' ? rt.state : 'unknown',
      uptime_s: num(rt.uptime_seconds) || 0,
      // Keep the old fallback values for callers, but distinguish an unread
      // counter from a measured zero and an absent flag from an explicit false.
      uptime_known: counter(rt.uptime_seconds) !== null,
      pending_known: pending === true || state === true || known || (pending === false && state === undefined),
      mem_total_kb: mem.state && mem.state !== 'loaded' ? null : counter(mem.total_kb),
      mem_available_kb: mem.state && mem.state !== 'loaded' ? null : counter(mem.available_kb),
      core_version: coreVersion(r.env?.core),
      naive: r.env?.stale ? {} : Object.fromEntries(['out','https','quic','uot'].map(k => {
        const v=r.env?.capabilities?.['naive_'+k];
        return [k,v==='yes'||v==='no'?v:'unknown'];
      })),
      mem_total_mib: tot == null ? null : Math.round(tot / 1024),
      mem_free_mib: av == null ? null : Math.round(av / 1024),
      oom_known: oomKnown,
      oom_count: oomKnown ? oomNum : null,
      pending_tx: !!(pending || state || tx.retry), retry,
      pending_present: pending, state_present: state, generation_id: tx.generation_id || '',
      data_refresh: viewRefresh(r.data_refresh),
      version: typeof r.homenet_version === 'string' ? r.homenet_version : '',
      device: uci.core_type ? '内核 ' + uci.core_type : '',
      /* v2.4.0: the detected proxy core (status env.core: vX.Y.Z or null, flavor meta / alpha / alpha_smart / unknown) */
      core: coreLabel(r.env && r.env.core),
      last_probe: null
    };
  }

  /* one listener: display fields plus `raw`, the exact wire object (kept
     byte-for-byte unless the listener is edited) */
  function listenerView(l, hostOf) {
    return {
      id: l.id, label: l.id, mode: l.mode, has_cred: !!l.cred_ref, protocol: l.protocol, bind: l.listen, port: l.port,
      routing: l.route_mode || 'split_isolated', endpoint_masked: l.endpoint_ref ? hostOf(l.endpoint_ref) : '', wan_port: 'unknown',
      raw: clone(l)
    };
  }

  function hostOfURL(u) { const m = /^https:\/\/([^\/?#:]+)/.exec(u || ''); return m ? m[1] : ''; }

  /* the intent view: pools carry mode / via derived from their member nodes */
  function autoIDs(nodes,a){
    return nodes.filter(n=>(!a.mode||n.mode===a.mode)&&(!a.region||n.region===a.region)&&!a.exclude?.includes(n.id)).map(n=>n.id);
  }
  function viewIntent(doc, secrets) {
    const d = doc || {};
    const hostOf = (ref) => { const s = (secrets || []).find(x => x.ref === ref); return s ? (s.host_masked || '') : ''; };
    const subs = (d[SUB_KEY] || []).slice().sort((a, b) => (a.priority || 0) - (b.priority || 0));
    const nodes = d.self_nodes || [];
    const byId = {};
    nodes.forEach(n => { byId[n.id] = n; });
    const pools = (d.self_pools || []).map(p => {
      const ids=p.auto?autoIDs(nodes,p.auto):(p.members||[]);
      const ms = ids.map(id => byId[id]).filter(Boolean);
      const relays = ms.filter(n => n.mode === 'relay');
      const vias = uniq(relays.map(n => (n.via && n.via[VIA_SUB_KEY]) || '').filter(Boolean));
      const roles = uniq(relays.map(n => (n.via && n.via.role) || ''));
      const mode = relays.length ? (ms.length===relays.length?'relay':'mixed') : 'direct';
      const v = { id: p.id, label: p.label || p.id, mode: mode, nodes: ids.slice(), strategy: p.strategy };
      if (p.front) v.front = p.front;
      if(p.auto)v.auto=clone(p.auto);
      if(p.front_group)v.front_group=p.front_group;
      if (mode === 'relay') v.via = vias[0] || '';
      /* v1.6.0: all members relay by one front role (adopted pools) -> show the role, not an empty upstream */
      if (mode === 'relay' && !vias.length && roles.length === 1 && roles[0]) { v.viaRole = roles[0]; v.via = 'role:' + roles[0]; }
      return v;
    });
    const ib = d.inbound || { enabled: false, lan_allow: [], listeners: [] };
    const out = {
      general: clone(d.general) || {},
      self_nodes: nodes.map(n => ({ id: n.id, region: n.region, mode: n.mode, label: n.label || n.id, via: viewVia(n.via) })),
      self_pools: pools, front_groups:clone(d.front_groups||[]), exit_groups:clone(d.exit_groups||[]),
      service_routes: clone(d.service_routes || {}),
      business: d.business === undefined ? { preset: 'balanced', rules: [] } : clone(d.business),
      custom_rules: clone(d.custom_rules || []),
      tunnelIDs: (d.tunnels || []).map(t => t.id),
      /* v2.1.1: AI / high-quality IP split: bound pools and what happens when they all fail */
      sensitive: ['ai', 'hq_ip'].reduce((o, k) => { const s = (d.sensitive && d.sensitive[k]) || {};
        o[k] = { pools: (s.pools || []).slice(), fail_closed: s.fail_closed !== false || s.fallback !== "PROXY", ...(s.fast_recovery?{fast_recovery:true}:{}) }; return o; }, {}),
      /* v2.1.0: custom rule sets (public url inline, or a vault ref for private links) */
      rule_sets: (d.rule_sets || []).map(s => ({ id: s.id, label: s.label || '', behavior: s.behavior, format: s.format, url: s.url || '', url_ref: s.url_ref || '',
        interval_s: s.interval_s || 0, host: s.url ? hostOfURL(s.url) : hostOf(s.url_ref) })),
      inbound: {
        enabled: !!ib.enabled, lan_allow: (ib.lan_allow || []).slice(),
        listeners: (ib.listeners || []).map(l => listenerView(l, hostOf))
      },
      /* v1.4 B3: the intent nezha section (non-secret refs; the URL and token live in the vault) */
      nezha: (() => {
        const n = d.nezha || {};
        return { enabled: !!n.enabled, panel_ref: n.panel_ref || '', pat_ref: n.pat_ref || '',
          vps_whitelist: Array.isArray(n.vps_whitelist) ? n.vps_whitelist.slice() : [], tools: Array.isArray(n.tools) ? n.tools.slice() : null };
      })()
    };
    out.subs = subs.map(a => ({ id: a.id, label: a.label || a.id, priority: a.priority, role: a.role, regions: [], subscription_ref: a.subscription_ref }));
    out.sub_primary = subs.length ? subs[0].id : '';
    return out;
  }

  /* v1.5.0 E: node relay target in neutral view words (upstream id / region / role); wire key mapping stays here */
  function viewVia(v) {
    if (!v || typeof v !== 'object') return null;
    const o = {};
    if(v.front_group)return {front_group:v.front_group};
    if (v[VIA_SUB_KEY]) o.upstream = v[VIA_SUB_KEY];
    if (v.region) o.region = v.region;
    if (v.role) o.role = v.role;
    return o;
  }
  function wireVia(o) {
    if (!o) return null;
    const v = {};
    if(o.front_group)return {front_group:o.front_group};
    if (o.role) { v.role = o.role; if(o.region)v.region=o.region; return v; }
    if (o.region && !o.upstream) { v.region = o.region; return v; } /* v2.1.0: cross-subscription region failover */
    if (o.upstream) v[VIA_SUB_KEY] = o.upstream;
    if (o.region) v.region = o.region;
    return v;
  }

  // A retained draft can predate the tunnel recorded by its last save.
  // Rule sets have a separate namespace in the backend.
  function intentIDs(d, saved = []) {
    const groups = ['subs','self_nodes','self_pools','front_groups','exit_groups'];
    return new Set([...saved, ...(d.tunnelIDs || []), ...groups.flatMap(k => (d[k] || []).map(x => x.id)),
      ...(d.inbound?.listeners || []).map(l => l.id)]);
  }
  function freeID(ids, prefix) {
    let n = 1;
    while (ids.has(prefix + n)) n++;
    return prefix + n;
  }

  const changed = (a, b) => JSON.stringify(a) !== JSON.stringify(b);

  // The displayed rows are sorted by priority. Preserve the native array
  // and its (possibly sparse) priorities until the order actually changes.
  function wireSubscriptions(d, view, orig) {
    if (!view.subs || orig && view.sub_primary === orig.sub_primary && !changed(view.subs, orig.subs)) return;
    const raw = new Map((d[SUB_KEY] || []).map(x => [x.id, x]));
    const rows = new Map(view.subs.map(x => [x.id, x]));
    const old = new Map((orig?.subs || []).map(x => [x.id, x]));
    const order = view.subs.slice().sort((a,b) => Number(b.id === view.sub_primary) - Number(a.id === view.sub_primary));
    const prior = (orig?.subs || []).filter(x => rows.has(x.id));
    const reorder = changed(order.map(x => x.id), prior.map(x => x.id));
    const list = reorder ? order : (d[SUB_KEY] || []).filter(x => rows.has(x.id));
    d[SUB_KEY] = list.map(({id}, i) => {
      const a = rows.get(id), prev = old.get(id);
      const x = raw.get(id) || { id, role: a.role || 'standard', subscription_ref: a.subscription_ref };
      // Display priorities can predate a successful reorder in a retained
      // draft. Only the ordered IDs and primary selection change priority.
      if (reorder) x.priority = i + 1;
      if (a.label !== prev?.label) {
        if (a.label && a.label !== id) x.label = a.label;
        else delete x.label;
      }
      if (a.role && a.role !== prev?.role) x.role = a.role;
      return x;
    });
  }

  /* view -> backend document; only what the views can edit is written back */
  function wireIntent(view, rawDoc, origView) {
    const d = clone(rawDoc) || {};
    // Keep the complete declaration, including disabled templates, alternate
    // targets, exact exceptions and independent DNS. Approval is RPC-only.
    if (view.business !== undefined && changed(view.business, origView?.business)) d.business = clone(view.business);
    if (view.general) {
      const prev = origView?.general || {};
      for (const key of new Set([...Object.keys(prev), ...Object.keys(view.general)])) {
        const next = view.general[key];
        if (!changed(next, prev[key])) continue;
        const empty = ['media_exits','disabled_rules','business_parts'].includes(key) && !Object.keys(next || {}).length;
        if (next === undefined || empty) {
          if (d.general) delete d.general[key];
        } else (d.general ||= {})[key] = clone(next);
      }
    }
    wireSubscriptions(d, view, origView);
    const nodes = new Map((d.self_nodes || []).map(n => [n.id, n]));
    if (origView && Array.isArray(view.self_nodes)) {
      // New nodes need a reference from the import flow. A draft can edit
      // or remove existing nodes, never invent a reference or rename an ID.
      const ids = new Set(view.self_nodes.map(n => n.id));
      if (ids.size !== view.self_nodes.length || view.self_nodes.some(n => !nodes.has(n.id)))
        throw new ApiError('E_INVALID_PARAM');
      if (ids.size < nodes.size) d.self_nodes = d.self_nodes.filter(n => ids.has(n.id));
    }
    changedPools(view, origView).forEach(p => {
      (p.nodes || []).forEach(id => {
        const n = nodes.get(id); if (!n) return;
        if (p.mode === 'relay' && p.via) { n.via = nextVia(n, p.via); n.mode = 'relay'; } else { n.mode = 'direct'; n.via = null; }
      });
    });
    /* v2.1.0: rule sets are written only when edited (the view keeps url or url_ref) */
    if (view.rule_sets && origView && JSON.stringify(view.rule_sets) !== JSON.stringify(origView.rule_sets)) {
      d.rule_sets = view.rule_sets.map(s => { const x = { id: s.id, behavior: s.behavior, format: s.format };
        if (s.url_ref) x.url_ref = s.url_ref; else x.url = s.url;
        if (s.interval_s) x.interval_s = s.interval_s; if (s.label) x.label = s.label; return x; });
      if (!d.rule_sets.length) delete d.rule_sets;
    }
    /* v2.1.1: the AI / high-quality IP split is written only when edited */
    if (view.sensitive && origView && JSON.stringify(view.sensitive) !== JSON.stringify(origView.sensitive)) {
      d.sensitive ||= {};
      ['ai', 'hq_ip'].forEach(k => { const v = view.sensitive[k], o = origView.sensitive[k];
        if (JSON.stringify(v) === JSON.stringify(o)) return;
        const x = d.sensitive[k] || {};
        if (changed(v.pools, o.pools)) x.pools = v.pools.slice();
        if (v.fast_recovery !== o.fast_recovery) {
          if (v.fast_recovery) x.fast_recovery=true; else delete x.fast_recovery;
        }
        if(v.fail_closed!==o.fail_closed){
          if (v.fail_closed) { x.fail_closed = true; x.fallback = 'REJECT'; } else { x.fail_closed = false; x.fallback = 'PROXY'; }
        }
        d.sensitive[k] = x; });
    }
    /* v1.5.0 F: custom rules (ordered) are written only when edited */
    if (view.service_routes && origView && JSON.stringify(view.service_routes) !== JSON.stringify(origView.service_routes)) {
      if (Object.keys(view.service_routes).length) d.service_routes = clone(view.service_routes); else delete d.service_routes;
    }
    if (view.custom_rules && origView && JSON.stringify(view.custom_rules) !== JSON.stringify(origView.custom_rules)) d.custom_rules = clone(view.custom_rules);
    /* v1.5.0 E: node edits (mode / via / region / label) override the pool-level change of the same node */
    const ovn = new Map((origView?.self_nodes || []).map(n => [n.id, n]));
    (view.self_nodes || []).forEach(v => {
      const o = ovn.get(v.id), n = nodes.get(v.id);
      if (!o || !n || JSON.stringify([v.mode, v.region, v.label, v.via]) === JSON.stringify([o.mode, o.region, o.label, o.via])) return;
      if (o.region !== v.region) n.region = v.region;
      if (o.mode !== v.mode || changed(o.via, v.via)) {
        n.mode = v.mode;
        n.via = v.mode === 'relay' ? wireVia(v.via) : null;
      }
      if (o.label !== v.label) {
        if (v.label && v.label !== v.id) n.label = v.label; else delete n.label;
      }
    });
    for (const key of ['front_groups', 'exit_groups']) {
      if (!origView || !Array.isArray(view[key]) || !changed(view[key], origView[key])) continue;
      if (view[key].length) d[key] = clone(view[key]); else delete d[key];
    }
    // A pool's display label, fallback strategy and automatic members can
    // be derived. Write only fields the operator changed, even on this row.
    if (origView && Array.isArray(view.self_pools) && changed(view.self_pools, origView.self_pools)) {
      const raw = new Map((d.self_pools || []).map(p => [p.id, p]));
      const old = new Map((origView.self_pools || []).map(p => [p.id, p]));
      d.self_pools = view.self_pools.map(p => {
        const prev = old.get(p.id), x = raw.get(p.id) || { id: p.id };
        if (!prev || !!p.auto !== !!prev.auto || !p.auto && changed(p.nodes, prev.nodes))
          x.members = p.auto ? [] : p.nodes.slice();
        for (const key of ['auto', 'front', 'front_group']) {
          if (!changed(p[key], prev?.[key])) continue;
          if (p[key]) x[key] = clone(p[key]); else delete x[key];
        }
        if ((p.strategy || 'fallback') !== (prev?.strategy || 'fallback')) {
          if (p.strategy && p.strategy !== 'fallback') x.strategy = p.strategy; else delete x.strategy;
        }
        if (p.label !== prev?.label) {
          if (p.label && p.label !== p.id) x.label = p.label; else delete x.label;
        }
        return x;
      });
    }
    if (d.inbound && view.inbound) {
      /* lan_allow / listeners are written only when edited, so an untouched document round-trips byte-for-byte */
      const oi = (origView && origView.inbound) || {};
      if (oi.enabled !== view.inbound.enabled) d.inbound.enabled = !!view.inbound.enabled;
      if (JSON.stringify(view.inbound.lan_allow) !== JSON.stringify(oi.lan_allow)) d.inbound.lan_allow = view.inbound.lan_allow.slice();
      // Register only a consented VPN host, never the surrounding LAN.
      let used;
      for (const l of view.inbound.listeners) {
        if (!l.quickCIDR || l.raw.mode !== 'local' || l.quickCIDR.split('/')[0] !== l.raw.listen) continue;
        const tunnels = d.tunnels || (d.tunnels = []);
        if (tunnels.some(t => t.cidrs.includes(l.quickCIDR))) continue;
        if (!used) used = intentIDs(view, tunnels.map(t => t.id));
        const id = freeID(used, 'vpn');
        used.add(id);
        tunnels.push({ id, cidrs: [l.quickCIDR], fake_ip_filter: [] });
      }
      const raws = view.inbound.listeners.map(l => l.raw);
      if (JSON.stringify(raws) !== JSON.stringify((oi.listeners || []).map(l => l.raw))) d.inbound.listeners = clone(raws);
    }
    /* nezha: only the edited keys are written (tools is read-only in the console) */
    if (view.nezha && origView && origView.nezha) {
      const on = origView.nezha, vn = view.nezha;
      const keys = ['enabled', 'panel_ref', 'pat_ref', 'vps_whitelist'].filter(k => JSON.stringify(vn[k]) !== JSON.stringify(on[k]));
      if (keys.length) {
        d.nezha = Object.assign({}, rawDoc.nezha || {});
        keys.forEach(k => { d.nezha[k] = (k === 'panel_ref' || k === 'pat_ref') ? (vn[k] || null) : clone(vn[k]); });
      }
    }
    return d;
  }

  /* pools whose mode / upstream differ from the loaded (saved) view */
  function changedPools(view, origView) {
    const orig = new Map((origView?.self_pools || []).map(p => [p.id, p]));
    const pools = view.self_pools || [];
    const edits = pools.filter(p => {
      const o = orig.get(p.id);
      return o && !p.front && !p.front_group && !p.auto &&
        (p.mode === 'direct' || p.mode === 'relay' && p.via) &&
        (o.mode !== p.mode || (o.via || '') !== (p.via || ''));
    });
    if (!edits.length) return [];
    // A pending mode toggle only covers retained, unshared members. New
    // members keep their own paths. Self-hosted fronts require node edits.
    const nodes = view.self_nodes || origView.self_nodes || [];
    const locked = new Set(nodes.filter(n => n.via?.front_group).map(n => n.id));
    for (const g of view.front_groups || []) {
      for (const m of g.members) if (m.startsWith('node:')) locked.add(m.slice(5));
    }
    const used = new Set();
    for (const p of pools) {
      if (p.front || p.front_group) continue;
      for (const id of p.auto ? autoIDs(nodes, p.auto) : p.nodes) {
        if (used.has(id)) locked.add(id);
        used.add(id);
      }
    }
    return edits.map(p => ({ ...p, nodes: p.nodes.filter(id =>
      orig.get(p.id).nodes.includes(id) && (!p.bulkScope||p.bulkScope.includes(id)) && !locked.has(id)) })).filter(p => p.nodes.length);
  }
  /* A3: an upstream change copies the node's existing via and changes only
     the upstream id, so a pinned relay region survives. role selects an
     upstream by role and is mutually exclusive with an explicit upstream
     (intent schema), so an explicit pick replaces it (reported by viaRisks). */
  function nextVia(n, upstream) {
    const v = (n.mode === 'relay' && n.via && typeof n.via === 'object') ? clone(n.via) : {};
    delete v.front_group;
    if (upstream.startsWith('role:')) {
      delete v[VIA_SUB_KEY];
      v.role = upstream.slice(5);
    } else {
      delete v.role;
      v[VIA_SUB_KEY] = upstream;
    }
    return v;
  }
  /* relay nodes whose pinned region (or role) is affected by an upstream
     change. Neither intent_get nor any read method exposes which regions an
     upstream serves, so every kept region pin is reported; the backend
     intent_set / sync stays authoritative. */
  function viaRisks(view, rawDoc, origView) {
    const nodes = {};
    ((rawDoc && rawDoc.self_nodes) || []).forEach(n => { nodes[n.id] = n; });
    const out = [];
    changedPools(view, origView).forEach(p => {
      if (!(p.mode === 'relay' && p.via)) return;
      (p.nodes || []).forEach(id => {
        const n = nodes[id];
        if (!n || n.mode !== 'relay' || !n.via || typeof n.via !== 'object') return;
        const region = n.via.region || '', role = n.via.role || '';
        if (region || role) out.push({ node: id, label: n.label || id, region: region, role: role, to: p.via });
      });
    });
    return out;
  }

  const TASK_STATE = { __proto__:null, queued: 'running', running: 'running', succeeded: 'ok' };
  const STATE_ZH = { queued: '排队中', running: '执行中', succeeded: '完成', failed: '失败', recovered: '失败 · 已退回上次配置',
    recovery_failed: '失败 · 自动恢复未成功', timed_out: '超时' };

  function viewTask(t, startedAt) {
    const running = t.state === 'queued' || t.state === 'running';
    const logs = Array.isArray(t.log_tail) ? t.log_tail : [];
    const deadline = t.deadline_seconds || 0;
    const elapsed = Math.max(0, Math.round((Date.now() - startedAt) / 1000));
    const s = {
      task_id: t.task_id, action: t.action, accepted_at: t.accepted_at, wire_state: t.state,
      state: TASK_STATE[t.state] || 'failed',
      phase: running ? (logs.length ? String(logs[logs.length - 1]).replace(/^\[[^\]]*\]\s*/, '') : STATE_ZH[t.state]) : Object.hasOwn(STATE_ZH,t.state) ? STATE_ZH[t.state] : STATE_ZH.failed,
      list_stage_ms: t.list_stage_ms || [], elapsed_s: elapsed, timeout_s: deadline, log_tail: logs,
      result_code: t.result_code || null, reason: t.reason || null, generation_id: t.generation_id || null,
      wire_result: t.result || null
    };
    if (t.stale === true && (running || t.action==='probe')) {
      s.state = 'failed'; s.wire_state = 'failed'; s.stale = true;
      s.phase = running ? '执行进程已退出，结果待核对' : '无法读取任务状态，结果待核对';
    } else if (!running) {
      if (t.action === 'apply' && t.state === 'recovered') {
        const at = (t.result && t.result.attribution) || t.attribution || {};
        const info = t.result || {};
        const why = ({reload_request:'内核未接受重载请求',controller:'控制器未就绪',rule_provider:'规则集加载不完整',core_changed:'内核进程发生变化',policy_drift:'加载后的策略与预期不符',egress_dns:'日常出口或 DNS 检查失败'})[info.network_issue];
        s.result = {
          code: 'APPLY_FAILED_RESTORED', candidate: t.generation_id || '', restored_generation: at.restored_snapshot || '', network_state: info.network_state || 'unverified',
          rollback_issue: info.rollback_issue,
          attribution: {
            stage: '应用配置', check: why || '生效检查',
            detail: info.source_issue || (at.egress_chain || []).join(' → ') || why || '未记录具体检查项',
            likely_cause: (info.network_issue === 'rule_provider' ? '请检查规则来源和本地缓存' : '') || (at.providers || []).filter(p => p.status !== 'ok').map(p => p.name + '：' + p.status).join('；') || why || '请查看任务日志',
            changed_keys: [], downtime_s: null, restore_s: null
          }
        };
      } else {
        s.result = Object.assign({ candidate: t.generation_id || '', generation_id: t.generation_id || '' }, t.result || {});
      }
    }
    return s;
  }

  function viewNezha(n) {
    return {
      configured: n.configured !== false, lkg_at: n.pulled_at || '', warnings: n.warnings || [],
      vps: (n.vps || []).map(v => ({
        /* v2.3.2: unknown (the pull could not read the VPS) is not offline */
        id: v.vps_id, name: '', status: v.status === 'online' || v.status === 'offline' ? v.status : 'unknown', reason: v.reason || '',
        load: v.last_ok_at || '', fresh:v.export_fresh, ip_masked: '',
        managed: uniq(((v.export && v.export.nodes) || []).map(x => x.protocol).filter(Boolean)),
        hosts: uniq(((v.export && v.export.nodes) || []).filter(x => x.protocol === 'vless-ws-tls' && x.host).map(x => x.host)),
        /* v2.3.2: exported nodes (name, protocol, port, imported) for the list shown before the VPS reports its node list */
        export: v.export ? { nodes: (v.export.nodes || []).map(x => ({ name: x.name, protocol: x.protocol, port: x.port, imported: !!x.imported })) } : null,
        /* v2.2.0: nodes found by 识别已有节点 (names, protocols, ports, imported flag only) */
        discovered: v.discovered ? { at: v.discovered.generated_at || '', nodes: (v.discovered.nodes || []).map(x => ({
          name: x.name, region: x.region, protocol: x.protocol, port: x.port, imported: !!x.imported })) } : null,
        /* v2.3.0: every node of the VPS (status.v1.json v2 merged with the router's import state; no credential) */
        nodes: v.nodes && v.nodes.version === 2 ? v.nodes : null
      }))
    };
  }

  /* backend mtime is `date` style (`2026-12-04 11:25:27.197742078 +0000`): show seconds precision in UTC */
  function shortTime(t) {
    const m = String(t || '').match(/^(\d{4}-\d{2}-\d{2})[ T](\d{2}:\d{2}:\d{2})(?:\.\d+)?\s*(?:\+0000|Z|UTC)?$/);
    return m ? m[1] + ' ' + m[2] + ' UTC' : String(t || '');
  }
  function viewSnapshots(r) {
    return { items: (r.snapshots || []).map(s => ({ id: s.name, at: shortTime(s.mtime), size: s.size })) };
  }
  function viewSecrets(r) {
    return { items: (r.secrets || []).map(s => ({ ref: s.ref, type: s.type, configured: !!s.configured,
      fp: s.fingerprint ? String(s.fingerprint).slice(0, 8) : '', host_masked: s.host_masked || '', in_use_by: s.in_use_by || [] })) };
  }
  /* A1/A2: fail closed. An unknown severity counts as a failure, a
     malformed body is reported as unavailable, and mode / intent_drift /
     not_applied are kept for the saved-vs-running line. */
  function findingStatus(level) {
    if (level === 'info') return 'pass';
    if (level === 'warn' || level === 'fail') return level;
  }
  function viewAudit(r) {
    if (!r || !Array.isArray(r.findings)) return { error: 'E_MALFORMED' };
    const findings = r.findings.map(f => ({ id: f.code, status: findingStatus(f.severity) || 'fail', detail: f.path || '' }));
    const n = (k) => findings.filter(f => f.status === k).length;
    const sm = r.summary || {};
    const fail = Math.max(n('fail'), sm.fail || 0);
    return {
      plan_mode:r.plan_mode, mode: r.mode || '', generation_id: r.generation_id || '', pass: r.pass === true && fail === 0, intent_drift: r.intent_drift === true,
      not_applied: r.findings.some(f => f.code === 'not_applied'),
      projectionPending: r.mode === 'v4' && r.plan_mode === 'controlled' && !!r.generation_id && r.pass === false &&
        r.findings.some(f => f.code === 'projection_unverified' && f.severity === 'fail'),
      summary: { fail, warn: Math.max(n('warn'), sm.warn || 0), pass: n('pass') },
      findings: findings
    };
  }

  /* ------------------------------------------------------------------
     apiClient: the only surface views use
     ------------------------------------------------------------------ */
  const record = x => !!x && typeof x === 'object' && !Array.isArray(x);
  const count = n => Number.isSafeInteger(n) && n >= 0;
  const text = s => typeof s === 'string' && s.length > 0;
  const fingerprint = s => typeof s === 'string' && /^[a-f0-9]{64}$/.test(s);

  function validBusiness(b) {
    if (!record(b) || !['balanced', 'dedicated', 'blank'].includes(b.preset) ||
        !Array.isArray(b.rules) || !b.rules.every(record) ||
        !['groups', 'standalone', 'exceptions'].every(k => b[k] === undefined || Array.isArray(b[k]) && b[k].every(record))) return false;
    const groups = new Map(), used = new Set();
    for (const g of b.groups || []) {
      if (groups.has(g.id) || ![g.id, g.name, g.icon, g.exit].every(text) ||
          g.disabled !== undefined && typeof g.disabled !== 'boolean') return false;
      groups.set(g.id, g.exit);
    }
    for (const r of b.rules) {
      if (r.inherit !== undefined && (r.kind !== 'personal' || typeof r.inherit !== 'boolean')) return false;
      if (r.inherit && (!groups.has(r.owner) || r.exit !== groups.get(r.owner))) return false;
      if (r.kind === 'personal' && groups.has(r.owner)) used.add(r.owner);
    }
    return used.size === groups.size;
  }

  function validDecision(x, resourceOnly=false) {
    const path = p => p === null || record(p) && text(p.landing) && (p.front === undefined || text(p.front));
    return record(x) && (resourceOnly ? x.domain==='' : text(x.domain)) && text(x.reason) && ['unmatched','reject','direct','proxy'].includes(x.action) &&
      ['first','owner','kind','exit','dns','dns_source'].every(k => typeof x[k] === 'string') &&
      typeof x.dns_allowed === 'boolean' && path(x.path) && path(x.dns_path) &&
      ['path_selection','dns_selection'].every(k => x[k] === undefined || text(x[k])) &&
      (x.action !== 'reject' && x.action !== 'unmatched' || !x.dns_allowed);
  }

  // Check the reply against the exact declaration sent for this preview.
  // The compiler owns rule order and selection. Do not pick a route here.
  function validSimulation(x,request,cfg) {
    const name=request.path_domain||'';
    if (!validDecision(x,!name) || x.exit!==request.path_target || x.domain!==name || x.action==='unmatched') return false;
    const selection=(usable,path,mode)=>usable ?
      mode===undefined ? !!path : !path && ['select','url-test','load-balance','service_probe'].includes(mode) :
      !path && mode===undefined;
    const denied=x.action==='reject';
    if (!selection(x.action==='proxy',x.path,x.path_selection) ||
        !selection(x.dns_allowed&&x.dns!=='DIRECT',x.dns_path,x.dns_selection)) return false;
    if (denied ? !['denied','empty_sensitive','paths_unavailable'].includes(x.reason) :
        !['configured','fallback','dns_unavailable'].includes(x.reason)) return false;
    if (!name) return !(x.dns_allowed||x.dns||x.dns_source||x.first||x.owner||x.kind||x.reason==='dns_unavailable');
    const rule=cfg?.rules?.find(r=>r.id===x.first);
    if (!rule?.enabled || !x.first || !x.owner || rule.owner!==x.owner || rule.exit!==x.exit ||
        cfg.groups?.some(g=>g.id===rule.owner&&g.disabled) ||
        x.kind!=='personal' || rule.kind!==x.kind || !x.dns || x.dns_allowed!==(!denied&&x.reason!=='dns_unavailable')) return false;
    const exact=cfg.standalone?.find(r=>r.domain.toLowerCase().replace(/\.$/,'')===name);
    const source=exact?'standalone':rule.dns&&rule.dns!=='follow'?'independent':'follow';
    if (x.dns_source!==source || x.dns!==(exact?.exit||(source==='follow'?x.exit:rule.dns))) return false;
    return x.dns!==x.exit || (x.path_selection===x.dns_selection &&
      x.path?.front===x.dns_path?.front && x.path?.landing===x.dns_path?.landing && x.reason!=='dns_unavailable');
  }

  // The two lists share an offset but have independent totals. A missing
  // page or an ordinary save reply cannot be treated as a clean preview.
  function checkBusinessPage(r, offset, base) {
    const b = r?.business_review;
    const defaults = v => record(v) && Object.values(v).every(text);
    const page = (list, total) => Array.isArray(list) && count(total) &&
      list.length === Math.max(0, Math.min(total - offset, r.page_size));
    if (!record(r) || r.revision !== undefined || !record(b) || !count(r.saved_revision) ||
        r.public_switch !== false || r.provider_coverage !== 'unverified' ||
        !defaults(r.defaults_before) || !defaults(r.defaults_after) ||
        (r.defaults_assigned !== undefined && !defaults(r.defaults_assigned)) || !fingerprint(b.fingerprint) ||
        typeof b.requires_permission !== 'boolean' || typeof b.blocked !== 'boolean' ||
        r.page_size !== 16 || r.offset !== offset || !count(b.checked) || b.checked < r.change_count ||
        !page(b.changes, r.change_count) || !page(b.issues, r.issue_count) ||
        (offset > 0 && offset >= Math.max(r.change_count, r.issue_count)) ||
        (b.blocked || b.requires_permission) && !r.issue_count ||
        !b.changes.every(d => d?.changed === true && validDecision(d.before) && validDecision(d.after) &&
          d.before.domain === d.after.domain) ||
        !b.issues.every(i => record(i) && text(i.code) && typeof i.target === 'string' &&
          ['block','review'].includes(i.severity) && ['probe','by'].every(k => i[k] === undefined || text(i[k])) &&
          (i.severity !== 'block' || b.blocked) && (i.code !== 'PERMISSION_EXPANDED' || b.requires_permission)))
      throw new ApiError('E_MALFORMED');
    if (r.saved_revision !== base) throw new ApiError('E_CONFLICT', 'review base changed');
  }

  function initialRequest(sub) {
    if (sub.type === 'node') {
      const node = { id: 'n1', label: sub.label, region: sub.region, node_ref: sub.ref, mode: 'direct', via: null };
      const pool = { id: 'fixed', members: [node.id] };
      return {
        items: [{ type: 'node', ref: sub.ref, fields: clone(sub.fields) }],
        initial: { schema_version: 5, [SUB_KEY]: [], self_nodes: [node], self_pools: [pool],
          general: { default_landing_pool: pool.id }, business: clone(sub.business) }
      };
    }
    const ap = { id: sub.id, role: 'standard', priority: 1, subscription_ref: sub.ref };
    if (sub.label && sub.label !== sub.id) ap.label = sub.label.slice(0, 32);
    const initial = { schema_version: 5, [SUB_KEY]: [ap] };
    if (sub.business !== undefined) initial.business = clone(sub.business);
    return { items: [{ ref: sub.ref, type: 'url', value: sub.url }], initial };
  }

  function compatible(r) {
    return Number.isInteger(r.contract) && r.contract >= 4 && r.contract <= 4 &&
      Number.isInteger(r.contract_max) && r.contract_max >= r.contract;
  }

  function createApiClient(transport, hooks) {
    hooks = hooks || {};
    // Both independent reads must agree before any other method can run.
    const verified = new Set();
    let incompatible = false;
    async function dispatch(method, ...args) {
      const handshake = method === 'status' || method === 'intent_get';
      if (incompatible || (!handshake && hooks.verifyContract && verified.size < 2)) throw new ApiError('E_CONTRACT');
      const reply = await transport.invoke(method, ...args);
      if (handshake && hooks.verifyContract) {
        if (!compatible(reply)) {
          incompatible = true;
          throw new ApiError('E_CONTRACT');
        }
        verified.add(method);
      }
      return reply;
    }
    let reloginInFlight = null;
    let rawDoc = null, revision = 0, origView = null, secretsCache = [];
    let lastDraftCounts = null;

    async function withAuth(fn, retry = true) {
      try {
        return await fn();
      } catch (e) {
        if (!(e instanceof ApiError) || e.code !== 'E_AUTH' || typeof hooks.onAuthRequired !== 'function') throw e;
        if (!reloginInFlight) {
          reloginInFlight = Promise.resolve(hooks.onAuthRequired()).finally(() => { reloginInFlight = null; });
        }
        const login = await reloginInFlight;
        if (!retry) throw e;
        if (typeof retry === 'function' && (e[sessionVersion] == null || !retry(login,e[sessionVersion])))
          throw new ApiError('E_PROBE_STOPPED');
        return fn();                   // one read or an explicitly gated probe
      }
    }
    const invoke = (m, p) => withAuth(() => dispatch(m, p || {}),
      !/^(task_start_|intent_set$|secret_(set|batch|delete)$|inbound_rotate$|nezha_import$|web_config_set$)/.test(m));

    const account = () => transport[sessionVersion]?.();
    // Deadline covers both response headers and JSON (and any session check).
    async function limited(request){
      const ctl=typeof AbortController==='function'?new AbortController():null;
      let timer;
      try {
        return await Promise.race([request(ctl?.signal),new Promise((_,reject)=>{
          timer=setTimeout(()=>{reject(new ApiError('E_TIMEOUT'));ctl?.abort();},12000);
        })]);
      } finally {clearTimeout(timer);}
    }
    let readSeq = 0, listSeq = 0, canCreate = false, prefix = null, baseAccount;
    // Background comparisons and the confirmation dialog may be reviewing
    // different drafts. Keep a small, per-base set of opaque results.
    const reviews = new Map();
    function clearReview() { reviews.clear(); }
    const reviewKey = params => JSON.stringify(params.initial || params.intent);
    function invalidateBase(seq) {
      if (seq !== readSeq) return;
      clearReview();
      rawDoc = origView = prefix = lastDraftCounts = null;
      revision = 0; canCreate = false; secretsCache = [];
      baseAccount = undefined;
    }
    function requireBase(initial) {
      if (account() !== baseAccount) invalidateBase(++readSeq);
      if (initial ? !canCreate : !rawDoc) throw new ApiError('E_CONFLICT', 'configuration base unavailable');
    }
    function validRead(ig) {
      if (ig.valid !== true || !Number.isSafeInteger(ig.revision) || ig.revision < 0) return false;
      if (ig.present === false) return ig.intent === null && ig.revision === 0 && ig.sha256_prefix == null;
      return ig.present === true && ig.intent?.schema_version === 5 &&
        (ig.intent.business === undefined || validBusiness(ig.intent.business)) &&
        (ig.intent.revision === undefined || ig.intent.revision === ig.revision) &&
        (ig.sha256_prefix == null || typeof ig.sha256_prefix === 'string' && /^[a-f0-9]{12}$/.test(ig.sha256_prefix));
    }
    async function getIntent() {
      const seq = ++readSeq, user = account();
      clearReview();
      try {
        const ig = await invoke('intent_get');
        if (user !== account()) throw new ApiError('E_CONFLICT', 'account changed');
        if (!validRead(ig)) throw new ApiError('E_SCHEMA_UNSUPPORTED');
        const secrets = Array.isArray(ig.secrets_meta) ? ig.secrets_meta : (await invoke('secret_list')).secrets || [];
        if (user !== account()) throw new ApiError('E_CONFLICT', 'account changed');
        const view = viewIntent(ig.intent || {}, secrets);
        if (seq === readSeq) {
          clearReview();
          baseAccount = user;
          secretsCache = secrets; rawDoc = ig.intent; revision = ig.revision;
          prefix = ig.sha256_prefix || null; origView = view; canCreate = !ig.present;
        }
        return { recovery: ig.config_recovery, present:ig.present, revision: ig.revision, intent: clone(view), secrets: viewSecrets({ secrets }), enums: ig.enums || {}, contract_max: ig.contract_max };
      } catch (err) {
        invalidateBase(seq);
        throw err;
      }
    }

    function editRequest(view) {
      const params = { base_revision: revision, intent: wireIntent(view, rawDoc, origView) };
      if (prefix) params.base_sha256_prefix = prefix;
      return params;
    }

    // Inspect a single path projection without consuming or creating a save ticket.
    async function inspectPaths(input, target, previous, outage) {
      requireBase(false);
      const seq = readSeq, base = revision, hash = prefix, snapshot = JSON.stringify(input);
      const params = editRequest(input);
      params.business_review = {mode:'preview'};
      if (target) params.business_review.path_target = target;
      if (previous) params.business_review.path_previous = previous;
      if (outage) {
        const {failures,domain} = outage;
        if (!target || !Array.isArray(failures) || failures.length>16 || !failures.every(text) ||
            new Set(failures).size!==failures.length) throw new ApiError('E_INVALID_PARAM');
        params.business_review.path_failures = failures.slice();
        if (domain) params.business_review.path_domain = domain;
      }
      const r = await invoke('intent_set', params);
      if (seq !== readSeq || base !== revision || hash !== prefix || snapshot !== JSON.stringify(input)) throw new ApiError('E_CONFLICT','stale paths');
      requireBase(false);
      checkBusinessPage(r,0,base);
      // A line editor only needs validation. Never create a save ticket.
      if (!target) return {blocked:r.business_review.blocked};
      const x = r.path_review;
      const valid = v => v && count(v.count) && (v.state==='paths' ?
        v.count>0 && Array.isArray(v.paths) && v.paths.length===Math.min(v.count,16) &&
        v.paths.every(p=>text(p?.landing) && (p.front===undefined || text(p.front))) :
        ['unknown','direct','reject'].includes(v.state) && v.count===0 && v.paths===null);
      if(!x || x.target!==target || x.previous!==(previous||target) || typeof x.expanded!=='boolean' ||
        !valid(x.saved) || !valid(x.draft)) throw new ApiError('E_MALFORMED');
      if (outage) {
        const sim=x.simulation, req=params.business_review;
        if (!validSimulation(sim,req,params.intent.business) ||
            !Array.isArray(x.faults) || x.faults.length>64 || !x.faults.every(text) ||
            new Set(x.faults).size!==x.faults.length || !req.path_failures.every(k=>x.faults.includes(k)))
          throw new ApiError('E_MALFORMED');
      }
      return {paths:x,defaults:r.defaults_assigned,blocked:r.business_review.blocked,permission:r.business_review.requires_permission};
    }

    async function preview(input, initial, offset) {
      requireBase(initial);
      if (!count(offset) || offset % 16) throw new ApiError('E_INVALID_PARAM');
      if (initial && secretsCache.some(s => s.ref === input.ref)) throw new ApiError('E_CONFLICT');
      const params = initial ? initialRequest(input) : editRequest(input);
      const key = reviewKey(params), prior = reviews.get(key);
      if (offset && (!prior || prior.initial !== initial || offset >= prior.total))
        throw new ApiError('E_CONFLICT', 'review page unavailable');
      const ticket = {}, seq = readSeq, base = revision;
      reviews.delete(key);
      if (reviews.size >= 4) reviews.delete(reviews.keys().next().value);
      reviews.set(key, ticket);
      // Only compare subscription values during this request. Do not store
      // them in the view, review state, diagnostics or saved document.
      const before = JSON.stringify(input);
      params.business_review = { mode: 'preview', offset };
      try {
        const r = await invoke(initial ? 'secret_batch' : 'intent_set', params);
        if (ticket !== reviews.get(key) || seq !== readSeq || before !== JSON.stringify(input))
          throw new ApiError('E_CONFLICT', 'review superseded');
        requireBase(initial);
        checkBusinessPage(r, offset, base);
        const b = r.business_review;
        const stamp = JSON.stringify([b.fingerprint, b.blocked, b.requires_permission, b.checked,
          r.change_count, r.issue_count, r.defaults_before, r.defaults_after, r.defaults_assigned]);
        if (offset && stamp !== prior.stamp) throw new ApiError('E_CONFLICT', 'review changed between pages');
        reviews.set(key, { initial, stamp, total: Math.max(r.change_count, r.issue_count), fingerprint: b.fingerprint,
          blocked: b.blocked, permission: b.requires_permission });
        return r;
      } catch (err) {
        if (ticket === reviews.get(key)) {
          reviews.delete(key);
          if (err.code === 'E_SCHEMA_UNSUPPORTED' || err.code === 'E_AUTH' ||
              err.code === 'E_CONFLICT' && before === JSON.stringify(input)) invalidateBase(seq);
        }
        throw err;
      }
    }

    function attachApproval(params, approval) {
      if (approval !== undefined) {
        if (!record(approval) || approval.mode !== 'confirm' || !fingerprint(approval.fingerprint) ||
            approval.changes !== true || typeof approval.permission !== 'boolean' ||
            Object.keys(approval).some(k => !['mode','fingerprint','changes','permission'].includes(k)))
          throw new ApiError('E_INVALID_PARAM');
        const reviewed = reviews.get(reviewKey(params));
        if (!reviewed || reviewed.initial !== !!params.initial || reviewed.fingerprint !== approval.fingerprint)
          throw new ApiError('E_CONFLICT', 'new preview required');
        if (reviewed.blocked || reviewed.permission && !approval.permission)
          throw new ApiError('E_VALIDATION', 'review not approved');
        params.business_review = { mode: 'confirm', fingerprint: approval.fingerprint, changes: true, permission: approval.permission };
      }
      clearReview();
    }

    const READ = {
      audit_v4: (r) => viewAudit(r),
      snapshots: (r) => viewSnapshots(r),
      secret_list: (r) => {
        if (!Array.isArray(r.secrets) || !r.secrets.every(s => text(s?.ref))) throw new ApiError('E_MALFORMED');
        secretsCache = r.secrets;
        return viewSecrets(r);
      },
      nezha_status: (r) => viewNezha(r),
      render_report: (r) => {
        if (!r.generation_id || typeof r.generation_id !== 'string' || typeof r.can_apply !== 'boolean' ||
            !Array.isArray(r.findings) || r.findings.some(f =>
              !f || typeof f !== 'object' || Array.isArray(f) || typeof f.code !== 'string' ||
              typeof f.path !== 'string' || !findingStatus(f.severity) || (r.can_apply && f.severity === 'fail')))
          throw new ApiError('E_MALFORMED');
        const c = lastDraftCounts || {};
        return Object.assign({}, c, {
          generation_id: r.generation_id, can_apply: r.can_apply, diff: r.diff || null,
          findings: r.findings, warnings: r.findings.filter(f => f.severity === 'warn').map(f => f.code)
        });
      }
    };

    function wireMutation(method, p) {
      switch (method) {
        case 'inbound_export':
          return { listener_id: p.listener };
        case 'inbound_rotate': {
          if (p.ref) return p.ss_cipher ? { ref: p.ref, protocol: p.protocol, ss_cipher: p.ss_cipher } : { ref: p.ref, protocol: p.protocol }; // new / re-typed listener
          const l = ((rawDoc && rawDoc.inbound && rawDoc.inbound.listeners) || []).find(x => x.id === p.listener);
          if (!l || !l.cred_ref) throw new ApiError('E_NOT_FOUND', 'listener has no credential', { ref: p.listener });
          return { ref: l.cred_ref, protocol: l.protocol };
        }
        default:
          return p;
      }
    }
    function viewMutation(method, r) {
      if (method === 'inbound_export') {
        const b = r.export_bundle || {};
        return { uri: b.uri || '', node: b.clash_node_yaml, name: b.client_json?.name, probe: b.probe_url, client_yaml: b.clash_portable_yaml || b.clash_node_yaml || '', notice: b.notice || '' };
      }
      return r;
    }
    function wireTask(method, p) {
      p = p || {};
      switch (method) {
        case 'task_start_apply': {
          const o = p.generation_id ? { generation_id: p.generation_id } : {};
          if (p.confirm_window === '1') o.confirm_window = '1'; // v1.6.0 PR H
          return o;
        }
        case 'task_start_vps_discover': return { vps_id: p.vps_id, region: p.region, deploy_pat: p.pat }; // v2.2.0
        case 'task_start_vps_nodes': return { vps_id: p.vps_id, action: p.action, options: p.options || {}, deploy_pat: p.pat }; // v2.3.0
        case 'task_start_acme_renew': {
          const o = { vps_id: p.vps_id, deploy_pat: p.pat };
          if (p.host) o.host = p.host;
          return o;
        }
        default: return p;
      }
    }

    let statusRead=null;
    // Share only the current HTTP read, within this client and login.
    // A task can outlive its owner. Never replay a read after re-login.
    const taskReads = new Map();
    function taskRead(id, user) {
      const old = taskReads.get(id);
      if (old && old.user === user) return old;
      const entry = {user, readers:0, ctl:typeof AbortController==='function'?new AbortController():null};
      taskReads.set(id, entry);
      const request = withAuth(async()=>{
        try { return await dispatch('task_status',{task_id:id},{signal:entry.ctl?.signal}); }
        catch (e) {
          if (taskReads.get(id)!==entry || e.code==='E_AUTH' && transport.isAuthed?.() && user!==account())
            throw new ApiError('E_CONFLICT');
          throw e;
        }
      },false);
      entry.promise = Promise.race([request,new Promise((_, reject)=>{
        entry.timer=setTimeout(()=>{reject(new ApiError('E_TIMEOUT'));entry.ctl?.abort();},12000);
      })]).finally(()=>{
        clearTimeout(entry.timer);
        if (taskReads.get(id)===entry) taskReads.delete(id);
      });
      return entry;
    }
    const getStatus=(fresh=false)=>{
      if(fresh||!statusRead){
        const pending=invoke('status').then(viewStatus).finally(()=>{if(statusRead===pending)statusRead=null;});
        statusRead=pending;
      }
      return statusRead;
    };
    function resetSession() {
      verified.clear();
      incompatible = false;
      invalidateBase(++readSeq);
      statusRead = null;
    }
    return {
      transportKind: transport.kind,
      login: (username, password) => { resetSession(); return transport.login(username || 'root', password); },
      logout: () => { resetSession(); return transport.logout(); },
      isAuthed: () => transport.isAuthed(),
      getStatus,
      getIntent: getIntent,
      async canSaveBusiness(initial = false) {
        if (transport[checkAccess]) return limited(signal=>transport[checkAccess](initial ? 'secret_batch' : 'intent_set',signal)).catch(()=>null);
        if (transport.kind === 'rest' && transport.isAuthed) return transport.isAuthed();
        return null;
      },
      // Private plan receipts never pass through draft conversion, SSE or auth replay.
      planSession: account,
      forgetView:()=>invalidateBase(++readSeq),
      savedStamp: () => account()===baseAccount && prefix ? revision+'-'+prefix : '',
      async planAccess() {
        if(!transport.isAuthed()) return false;
        if(!transport[checkAccess]) return transport.kind==='rest';
        const checks=await limited(signal=>Promise.all(['task_start_public','task_status','public_result'].map(k=>transport[checkAccess](k,signal)))).catch(()=>[]);
        return checks.includes(false)?false:checks.length===3&&checks.every(x=>x===true)?true:null;
      },
      async planCall(session,method,value) {
        const start=method==='task_start_public';
        const valid=id=>/^t-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$/.test(id);
        if(start ? !['read','review_saved','apply_saved','preview','save','review','approve','review_grant','activate','cancel','revoke','review_withdraw','withdraw','history','preview_history','restore_history','preview_predecessor','rollback_predecessor'].includes(value?.action) :
          !['task_status','public_result'].includes(method)||!valid(value)) throw new ApiError('E_INVALID_PARAM');
        if(start&&['restore_history','rollback_predecessor'].includes(value.action)&&
           (!value.generation_id||!value.head||!value.fingerprint||!value.challenge||value.confirm!==true||value.window_confirmed!==true))
          throw new ApiError('E_INVALID_PARAM');
        const guard=()=>{if(session!==account()||!transport.isAuthed())throw new ApiError('E_AUTH');};
        guard();
        const r=await limited(signal=>dispatch(method,start?{request:value}:{task_id:value},{signal}));
        guard();
        if(r?.ok!==true||r.method!==method||!valid(r.task_id)||(!start&&r.task_id!==value)||
           (method!=='public_result'&&r.action!=='public')) throw new ApiError('E_MALFORMED');
        // Translate only section IDs in the view. Keep the receipt and its approval intact.
        const p=r.outcome?.personal;
        if(method==='public_result'&&p?.changed_sections!=null){
          if(!Array.isArray(p.changed_sections)||p.changed_sections.some(k=>typeof k!=='string'))
            throw new ApiError('E_MALFORMED');
          const changed_sections=p.changed_sections.map(k=>k===SUB_KEY?'subs':k);
          return {...r,outcome:{...r.outcome,personal:{...p,changed_sections}}};
        }
        return r;
      },
      inspectPaths,
      // Send only edited routing sections. Credentials, provider URLs and
      // local file references never belong to a read-only rule inspection.
      ruleDraft(view, base) {
        requireBase(false);
        if (!base || base !== this.savedStamp()) throw new ApiError('E_CONFLICT');
        const doc = wireIntent(view, rawDoc, origView), draft = {base};
        for (const k of ['business','general','sensitive','self_pools','front_groups','exit_groups','self_nodes',SUB_KEY]) {
          if (!changed(doc[k],rawDoc[k])) continue;
          draft[k] = doc[k] ?? [];
          if (k === SUB_KEY || k === 'self_nodes') {
            for (const row of draft[k]) delete row[k === SUB_KEY ? 'subscription_ref' : 'node_ref'];
          }
        }
        return draft;
      },
      previewBusiness: (view, offset = 0) => preview(view, false, offset),
      previewInitial: (input, offset = 0) => preview(input, true, offset),
      review: async (query, draft) => {
        const seq = readSeq;
        if (draft) requireBase(false);
        const args=draft?{query,draft:wireIntent(draft,rawDoc,origView)}:{query};
        const r=await withAuth(()=>limited(signal=>dispatch('network_review',args,{signal})),!query);
        if (seq !== readSeq || draft && account() !== baseAccount) throw new ApiError('E_CONFLICT', 'stale network review');
        if (query==='recovery:' ? !r?.health : query && !query.startsWith('snapshot:') && !r?.preview) throw new Error('Invalid review');
        return r;
      },
      // Use the save adapter for pending pool-mode edits. Never expose raw
      // connection records or change the document while previewing.
      routeView(view, base) {
        if(!rawDoc)return view;
        // A previous save may already have changed node modes on the wire
        // while the retained editor still has the old node summaries.
        const doc=wireIntent(view,rawDoc,base || origView);
        return {...view,self_nodes:viewIntent(doc,[]).self_nodes};
      },
      // A pool can mix several upstreams and self-hosted fronts. Inspect
      // the exact pending paths, including unapplied pool and node edits.
      nodeUsingSubscription(view, id) {
        requireBase(false);
        const doc = wireIntent(view, rawDoc, origView);
        const last = view.subs.length === 1;
        const node = (doc.self_nodes || []).find(n => n.mode === 'relay' && !n.via?.front_group &&
          (last || n.via?.[VIA_SUB_KEY] === id));
        return node?.label || node?.id || '';
      },
      sameNode(a,b) {
        const ref=id=>rawDoc?.self_nodes?.find(n=>n.id===id)?.node_ref;
        return a===b || !!ref(a)&&ref(a)===ref(b);
      },
      viaRisks: (view) => (rawDoc ? viaRisks(view, rawDoc, origView) : []),
      /* v2.0.0 fresh setup: the first intent of an unmanaged router (base
         revision 0, including the subscription in the same commit). */
      createIntent: async (sub, approval) => {
        requireBase(true);
        const seq = readSeq;
        if ((sub.type === 'node' && !approval) || secretsCache.some(s => s.ref === sub.ref))
          throw new ApiError('E_CONFLICT', 'fresh review required');
        const params = initialRequest(sub);
        attachApproval(params, approval);
        canCreate = false;
        statusRead = null;
        let r;
        try {
          r = await invoke('secret_batch', params);
          if (seq !== readSeq || account() !== baseAccount) throw new ApiError('E_CONFLICT','stale initialization');
          if (r?.revision !== 1 || r.business_review !== undefined) throw new ApiError('E_MALFORMED');
        } catch (err) {
          // A retry must still be a create-only transaction. Confirm that
          // the target is empty after an interrupted or rejected attempt.
          if (seq === readSeq) {
            invalidateBase(seq);
            try { await getIntent(); } catch (_) { /* retain original error */ }
          }
          throw err;
        }
        clearReview();
        revision = r.revision;
        rawDoc = clone(params.initial);
        origView = viewIntent(rawDoc, secretsCache);
        return r;
      },
      setIntent: async (view, checkOnly = false, approval, project = false) => {
        requireBase(false);
        if (checkOnly && approval !== undefined) throw new ApiError('E_INVALID_PARAM');
        const params = checkOnly ? null : editRequest(view);
        const doc = checkOnly ? rawDoc : params.intent;
        lastDraftCounts = {
          subs: (doc[SUB_KEY] || []).length, self_nodes: (doc.self_nodes || []).length,
          self_pools: (doc.self_pools || []).length, listeners: ((doc.inbound && doc.inbound.listeners) || []).length
        };
        if (checkOnly) {
          clearReview();
          const base = revision, seq = ++readSeq;
          try {
            const fresh = await invoke('intent_get');
            if (seq !== readSeq || account() !== baseAccount || !validRead(fresh) || !fresh.present || fresh.revision !== base ||
                (prefix ? fresh.sha256_prefix !== prefix : JSON.stringify(fresh.intent) !== JSON.stringify(doc)))
              throw new ApiError('E_CONFLICT','saved intent changed');
          } catch (err) {
            invalidateBase(seq);
            throw err;
          }
          return;
        }
        attachApproval(params, approval);
        // A caller retaining the old view must not replay its pool summaries
        // as fresh path edits. The UI instead adopts the normalized wire view.
        const savedPaths = !project && clone({ self_nodes: view.self_nodes, self_pools: view.self_pools });
        const seq = readSeq;
        statusRead=null;
        let r;
        try {
          r = await invoke('intent_set', params);
          if (seq !== readSeq || account() !== baseAccount) throw new ApiError('E_CONFLICT','stale save');
          if (!count(r?.revision) || r.revision < params.base_revision || r.revision > params.base_revision + 1 ||
              r.business_review !== undefined || (r.sha256_prefix != null || approval !== undefined) &&
              (typeof r.sha256_prefix !== 'string' || !/^[a-f0-9]{12}$/.test(r.sha256_prefix)))
            throw new ApiError('E_MALFORMED');
        }
        catch(err) {
          if (['E_CONFLICT','E_SCHEMA_UNSUPPORTED','E_MALFORMED','E_AUTH'].includes(err.code)) invalidateBase(seq);
          throw err;
        }
        clearReview();
        revision = r.revision;
        prefix = r.sha256_prefix || null;
        rawDoc = doc;
        origView = { ...viewIntent(rawDoc, secretsCache), ...savedPaths };
        return project ? {...r, intent:clone(origView)} : r;
      },
      startTask: (method, params, retryProbe) => {
        statusRead=null;
        if (!/^task_start_/.test(method)) return Promise.reject(new ApiError('E_INVALID_PARAM', 'not a task method', { param: 'method' }));
        let wire;
        try { wire = wireTask(method, params); } catch (e) { return Promise.reject(e); }
        if (method === 'task_start_probe' && typeof retryProbe === 'function')
          return withAuth(() => limited(signal=>dispatch(method,wire,{signal})), retryProbe).then(probeReceipt);
        return invoke(method, wire);
      },
      /* read-only methods: audit_v4, snapshots, secret_list, render_report, nezha_status, sub_status */
      query: (method, params, opts) => {
        const ticket=method==='secret_list' && ++listSeq, seq=readSeq, user=account();
        return (method==='network_review'&&opts?.silent?
          limited(signal=>dispatch(method,params||{},{...opts,signal})):
          opts && opts.silent ? dispatch(method, params || {}, opts) : invoke(method, params)).then(r=>{
            // A superseded read must not replace the current credential metadata.
            if(ticket && (seq!==readSeq || ticket!==listSeq || user!==account()))throw new ApiError('E_CONFLICT');
            return READ[method]?READ[method](r):r;
          });
      },
      // Never downgrade a multi-write to sequential calls, even on an older backend.
      saveSecrets: async (items, rotate) => {
        clearReview();
        statusRead = null;
        if (!items.length) {
          if (rotate) await invoke('inbound_rotate', rotate);
        } else if (items.length === 1 && !rotate) await invoke('secret_set', items[0]);
        else await invoke('secret_batch', { items, rotate });
      },
      /* non-task admin methods: secret_set / secret_delete, inbound_rotate / inbound_export, nezha_import */
      mutate: (method, params) => {
        clearReview();
        statusRead=null;
        let wire;
        try { wire = wireMutation(method, params || {}); } catch (e) { return Promise.reject(e); }
        if (method === 'secret_set' && wire.type === 'url' && (wire.fields?.add || wire.fields?.replace))
          wire = {...wire, fields:{...wire.fields,base:String(revision)}};
        return invoke(method, wire).then(r => viewMutation(method, r));
      },
      subscribeTask(taskId, onUpdate, opts) {
        const every = opts?.interval_ms, user = account();
        const t0 = Date.now();
        let stopped = false;
        let timer = null;
        const page = typeof document === 'undefined' ? null : document;
        let pending, stream, failures = 0, last, idle = 0;
        function release() {
          if (!pending) return;
          if (!--pending.readers) {
            if (taskReads.get(taskId)===pending) taskReads.delete(taskId);
            clearTimeout(pending.timer);
            pending.ctl?.abort();
          }
          pending = null;
        }
        function stop() {
          stopped = true;
          release();
          if (stream) stream();
          clearTimeout(timer);
          if (page) page.removeEventListener('visibilitychange', visibilityChanged);
        }
        function schedule() {
          // Keep the old explicit interval override. Leave 500 ms headroom
          // for the final response at the longest foreground interval.
          const delay = page?.hidden ? (idle ? 5000 : 2000) : idle < 3 ? 1000 : idle < 5 ? 2000 : 2500;
          if (!stopped) timer = setTimeout(tick, every ? Math.max(every,page?.hidden?2000:0) : delay);
        }
        function visibilityChanged() {
          clearTimeout(timer);
          // A server stream cannot see visibility. Release it when hidden
          // and use the same bounded polling fallback as a disconnect.
          if (stream) { stream(); stream=null; }
          if (!page.hidden) idle=0;
          if (pending || stopped) return;
          if (page.hidden) schedule();
          else tick();
        }
        function receive(s, e) {
          if (stopped) return;
          if (user!==account() && e?.code!=='E_AUTH') e=new ApiError('E_CONFLICT');
          if (!e && s.task_id !== taskId) e = new ApiError('E_MALFORMED');
          if (e) {
            if (e.code !== 'E_TRANSPORT') stop();
            else if (++failures >= 12) {
              stop(); e = new ApiError('E_UNAVAILABLE', 'task status unavailable');
            }
          } else {
            failures = 0;
            if (s.state !== 'running') stop();
            else {
              const progress=JSON.stringify([s.wire_state,s.log_tail,s.list_stage_ms]);
              idle=progress===last?idle+1:0;
              last=progress;
            }
          }
          onUpdate(e ? null : s, e);
        }
        async function tick() {
          if (stopped || pending) return;
          if (user!==account()) return receive(null,new ApiError('E_CONFLICT'));
          try {
            pending=taskRead(taskId,user);
            pending.readers++;
            const s = viewTask(await pending.promise, t0);
            receive(s, null);
          } catch (e) {
            receive(null, e);
          } finally {
            release();
            schedule();
          }
        }
        if (page) page.addEventListener('visibilitychange', visibilityChanged);
        if (!opts?.poll && !page?.hidden && typeof transport.subscribe === 'function') {
          stream = transport.subscribe(taskId, (s,e) => {
            receive(s,e);
            if (!stopped && e) tick();
          });
        } else tick();
        return stop;
      }
    };
  }

  g.HomeNetApi = { accessSnapshot, overviewData, intentIDs, freeID, autoIDs, ApiError, createApiClient, createRpcTransport, createRestTransport, detectRoute, listenerView,
    compatible,
    _adapter: { changedPools, viewCaps, viewStatus, viewIntent, wireIntent, viaRisks, viewAudit, viewTask, viewNezha, envelopeOf, checkReply } };
})(typeof window !== 'undefined' ? window : globalThis);
