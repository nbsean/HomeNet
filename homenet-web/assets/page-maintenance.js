/* SPDX-License-Identifier: GPL-3.0-or-later */
/* HomeNet web console · page-maintenance.js: the maintenance and onboarding page (v2.1.2 split of app.js;
   v2.3.0: the VPS nodes live in page-vps.js, loaded before this file).
   Shared helpers and state come from window.HomeNetUI (app.js, loaded first); this file
   registers its own entry points there. Behaviour is unchanged from the single file. */
(function () {
  'use strict';
  const H = window.HomeNetUI;
  const { $, PROTO_ZH, ROLE_ZH, S, capList, caps, closeModal, errNotice, errText, esc, fieldHtml, fieldRead, fmtAt, formRead, freeRef, hasCap, openApplyModal, openModal, reasonText, refreshAfterTask, render, runTask, secretOf, showError, techDetails, toast } = H;

  /* ---------------------------------------------------------------- 16. CA fingerprint (write-only, per node) */
  /* Per-node credential form (secret_set type node replaces the whole
     credential). The optional ca_sha256 pin is offered only for protocols
     listed in capabilities.ca_fingerprint_protocols (anytls / vless-ws-tls;
     never hysteria2, whose fingerprint already is the pin, nor reality).
     Every value is write-only: inputs are password fields cleared on close. */
  const NODE_FORM = {
    'vless-reality': [['uuid', 'UUID', 1, 1], ['public_key', 'Reality 公钥', 1, 1], ['short_id', 'Short ID（可选）', 0, 1], ['sni', 'SNI', 0, 0]],
    naive: [['username', '用户名', 1, 1], ['password', '密码', 1, 1], ['sni', 'SNI（可选）', 0, 0]],
    anytls: [['password', '密码', 1, 1], ['sni', 'SNI（可选）', 0, 0]],
    hysteria2: [['password', '密码', 1, 1], ['fingerprint', '证书指纹（必填，64 位十六进制）', 1, 1], ['sni', 'SNI（可选）', 0, 0]],
    'vless-ws-tls': [['uuid', 'UUID', 1, 1], ['host', 'Host 域名', 1, 0], ['path', '路径', 1, 0], ['sni', 'SNI（可选）', 0, 0]]
  };
  /* NODE_PROTO_ZH (page-vps.js) names self-node protocols everywhere on this page */
  function nodeCredentials() {
    const pinProtos = capList('ca_fingerprint_protocols');
    let proto = 'anytls';
    const val = (id) => { const el = $(id); return el ? el.value.trim() : ''; };
    function naiveFields(){
      const select=(key,label,opts)=>H.fieldLabel('nf_'+key,label)+'<select class="select" id="nf_'+key+'">'+opts.map(v=>'<option value="'+v+'">'+(v==='https'?'HTTPS · HTTP/2':v==='quic'?'QUIC · HTTP/3':v)+'</option>').join('')+'</select></div>';
      return select('backend','服务端',['sing-box','caddy','custom'])+select('transport','传输',['https','quic'])+select('uot_version','UoT',['off','1','2'])+
        H.fieldLabel('nf_ca_pem','CA PEM（可选）')+'<textarea class="input mono" id="nf_ca_pem" autocomplete="off" spellcheck="false" maxlength="8192"></textarea></div>'+
        '<div class="field-hint">自定义根证书会替换默认信任库。最多四张，共 8 KiB。HTTPS 优先使用 HTTP/2。QUIC 需要服务端 UDP 端口可达。仅在服务端确认支持时启用 UoT。</div>'+
        '<div class="field-hint">需要 Mihomo 1.19.36 或兼容的 Smart 内核，保存后请运行预检。降级前请恢复兼容备份。</div>';
    }
    function fieldsHtml() {
      return [['server', '服务器地址', 1, 0], ['port', '端口', 1, 0]].concat(NODE_FORM[proto]).map(f =>
        '<div class="field"><label class="field-label" for="nf_' + f[0] + '">' + esc(f[1]) + '</label>' +
          '<input class="input' + (f[3] ? ' mono' : '') + '" id="nf_' + f[0] + '" type="' + (f[3] ? 'password' : 'text') + '" autocomplete="off"></div>').join('') +
        (proto === 'vless-reality' ? H.fieldLabel('nf_mlkem', '后量子密钥交换（ML-KEM）') + '<select class="select" id="nf_mlkem"><option value="on">开启（Xray 25 及以上服务端，推荐）</option><option value="off">关闭（仅很老的 Xray 1.8 服务端）</option></select>' +
          '<div class="field-hint">加密连接时额外保护密钥。建议保持开启。Xray 26.9.8 起服务端要求开启；开启需要代理内核 1.19.9 及以上。</div></div>' : '') +
        (proto === 'vless-ws-tls' ? H.fieldLabel('nf_transport', '传输') + '<select class="select" id="nf_transport"><option value="ws">WebSocket</option><option value="xhttp">XHTTP</option></select></div>' : '') +
        (proto==='naive' ? naiveFields() : pinProtos.indexOf(proto) >= 0
          ? '<div class="field" id="caField"><label class="field-label" for="caInp">CA 指纹 ca_sha256（可选）</label>' +
              '<input class="input mono" id="caInp" type="password" autocomplete="off" placeholder="64 位十六进制，可含冒号">' +
              '<div class="field-hint">用于核对自签或私有证书。一般留空。保存后不显示原值。</div>' + H.errorSlot('caErr') + '</div>'
          : '<div class="field-hint" id="caNa">' + esc(H.NODE_PROTO_ZH[proto]) + ' 不使用 CA 指纹（' + (proto === 'hysteria2' ? '证书指纹即固定项' : '无证书链') + '）。</div>');
    }
    function caOk() {
      const raw = val('caInp').replace(/:/g, '').toLowerCase();
      return { raw: raw, ok: !raw || /^[0-9a-f]{64}$/.test(raw) };
    }
    function draw() {
      $('nfFields').innerHTML = fieldsHtml();
      $('nfFields').oninput = () => { $('nfErr').textContent = ''; };
      if(proto==='naive') H.naiveOptions('nf_');
      const inp = $('caInp');
      if (inp) inp.addEventListener('input', () => {
        const c = caOk(), e = $('caErr');
        e.style.display = c.ok ? 'none' : 'block';
        e.textContent = '格式应为 64 位十六进制（当前 ' + c.raw.length + ' 位）';
        inp.classList.toggle('is-err', !c.ok);
      });
    }
    function read() {
      const c = caOk();
      const f = { protocol: proto };
      ['server', 'port'].concat(NODE_FORM[proto].map(x => x[0]), proto === 'vless-ws-tls' ? ['transport'] : []).forEach(k => { const v = val('nf_' + k); if (v) f[k] = v; });
      if(proto==='naive'){
        if(!hasCap('naive_outbound'))return;
        for(const k of ['backend','transport','uot_version','ca_pem','username','password']){
          const raw=$('nf_'+k).value;
          if(raw) f[k]=raw;
        }
      }
      if (proto === 'vless-reality' && val('nf_mlkem') === 'off') f.mlkem = 'off'; /* v2.2.0: absent = on */
      const miss = [['server', 1], ['port', 1]].concat(NODE_FORM[proto].map(x => [x[0], x[2]])).filter(x => x[1] && !f[x[0]]);
      if (miss.length || !c.ok) { $('nfErr').innerHTML = '<div class="field-err">' + (miss.length ? '请填写必填字段' : 'CA 指纹格式不正确') + '</div>'; return; }
      if (c.raw && pinProtos.indexOf(proto) >= 0) f.ca_sha256 = c.raw;
      return f;
    }
    function mount() {
      proto = $('nfProto').value;
      draw();
      $('nfProto').onchange = e => {
        proto = e.target.value;
        $('nfErr').textContent = '';
        draw();
      };
    }
    const html =
      H.fieldLabel('nfProto', '协议') + '<select class="select" id="nfProto">' +
        Object.keys(NODE_FORM).map(k => '<option value="' + k + '"'+(k==='naive'&&!hasCap('naive_outbound')?' disabled':'') + (k === proto ? ' selected' : '') + '>' + esc(H.NODE_PROTO_ZH[k])+(k==='naive'&&!hasCap('naive_outbound')?' · 需要升级后端':'') + '</option>').join('') + '</select></div>' +
      '<div id="nfFields"></div><div id="nfErr"></div>';
    return { html, mount, read };
  }

  function openCaReplace() {
    const nodes = S.secrets.filter(s => s.type === 'node');
    const credentials = nodeCredentials();
    openModal('录入节点凭据',
      '<div class="notice" style="margin-bottom:12px;"><span>请填全节点信息。保存会立即覆盖原凭据，之后不显示原值。</span></div>' +
      H.fieldLabel('caRef', '节点凭据') + '<select class="select" id="caRef">' +
        nodes.map(s => '<option value="' + esc(s.ref) + '">' + esc(s.ref) + '</option>').join('') + '</select></div>' +
      credentials.html,
      '<button type="button" class="btn" id="caCancel">取消</button><button type="button" class="btn primary" id="nfSave">保存凭据</button>',
      () => {
        credentials.mount();
        H.onClick('caCancel', closeModal);
        H.onClick('nfSave', async () => {
          const f = credentials.read();
          if (!f) return;
          await H.withSave('nfSave', async current => {
            await H.api.mutate('secret_set', { ref: $('caRef').value, type: 'node', fields: f });
            if (!current()) return;
            closeModal();
            toast('节点凭据已保存');
            try { S.secrets = (await H.api.query('secret_list')).items || S.secrets; } catch (_) { /* keep */ }
            render();
          }, e => { $('nfErr').innerHTML = errNotice(e); });
        });
      }, () => { H.all('#modalBody input, #modalBody textarea').forEach(i => { i.value = ''; }); });
  }

  /* ---------------------------------------------------------------- 17. PAGE maintenance */
  /* ACME status: derived from capabilities.acme, the intent's own-domain
     configuration (CDN host names of the node export) and the latest
     task_start_acme_renew result read through task_status. There is no
     status.acme call. */
  function acmeView() {
    if (!hasCap('acme')) return null;
    const hosts = [];
    ((S.nezha && S.nezha.vps) || []).forEach(v => (v.hosts || []).forEach(h => hosts.push({ vps_id: v.id, host: h })));
    const r = S.lastRenew;
    let state = '未检查', cls = '';
    if (r) {
      if (r.state === 'ok') {
        if(r.verification==='verified'){state='证书握手已通过';cls='green';}
        else if(r.verification){
          const label=window.HomeNetMessages.ACME_ZH[r.verification];
          state=typeof label==='string'?label:'证书待核验';
          cls='amber';
        }
        else state=r.result==='not_due'?'暂未到续期时间':r.result==='unchanged'?'证书未更换':r.result==='renewed'?'已换证，握手未确认':'检查已结束';
      }
      else { state = '上次续期失败' + (r.reason ? ' · ' + reasonText(r.reason) : ''); cls = 'amber'; }
    }
    return { hosts: hosts, state: state, cls: cls, last: r };
  }

  /* v1.5.0: console entry (dedicated web instance on its own port; the LuCI
     web server is never touched). Shown with capability web_config. */
  function webUrl(port) {
    const h = location.hostname;
    const host = /:/.test(h) && !/^\[/.test(h) ? '[' + h + ']' : h;
    return 'http://' + host + ':' + port + '/';
  }
  /* v2.0.0: weekly GeoIP / GeoSite (+ LightGBM) refresh through the core controller */
  const REFRESH_ZH = { ok: '已更新', failed: '失败', skipped: '跳过' };
  const REFRESH_REASON_ZH = window.HomeNetMessages.REFRESH_REASON_ZH;
  function refreshCard() {
    const d = S.status && S.status.data_refresh;
    if (!hasCap('data_refresh') || !d) return '';
    const l = d.last, bad = l && l.reason && l.reason !== 'unmanaged';
    return '<section class="card" id="cardRefresh"><div class="card-head"><div><div class="card-title-row"><h2 class="card-title">地理数据与模型更新</h2>' +
        '<span class="pill ' + (bad ? 'amber' : l ? 'green' : '') + '" id="refreshState">' + (bad ? '上次失败' : l ? '正常' : '尚未运行') + '</span></div>' +
        '<div class="card-sub">更新地区和网站分类。启用智能模型时一并更新。无需重启，失败保留原文件。</div>' +
        '<div class="card-sub" id="refreshLast">' + (l ? '上次 ' + esc(fmtAt(l.at)) + ' · GeoIP/GeoSite ' + esc(REFRESH_ZH[l.geo] || l.geo) + ' · LightGBM ' + esc(REFRESH_ZH[l.lgbm] || l.lgbm) +
          (bad ? ' · ' + esc(REFRESH_REASON_ZH[l.reason] || l.reason) : '') : '尚无记录') + ' · 每周自动更新：' + (d.scheduled ? '已开启' : '未开启') + '</div></div>' +
        '<div class="item-actions"><button type="button" class="btn sm" id="btnRefreshNow">立即更新</button></div></div></section>';
  }

  function webCard() {
    const w = S.web;
    if (!w) return '';
    const on = w.present && w.enabled;
    return '<section class="card" id="cardWeb"><div class="card-head"><div><div class="card-title-row"><h2 class="card-title">控制台入口</h2>' +
        '<span class="pill ' + (on ? (w.running ? 'green' : 'amber') : '') + '" id="webState">' + (!w.present ? '未安装或组件不完整' : on ? (w.running ? '已启用' : '已启用 · 未运行') : '已关闭') + '</span></div>' +
        '<div class="card-sub">独立控制台使用单独的局域网端口。关闭后可在路由器管理界面重新启用（需安装 HomeNet 的 LuCI 插件）' +
          (on ? ' · 地址 <span class="mono">' + esc(webUrl(w.port)) + '</span>' : '') + '</div></div>' +
        (w.present ? '<div class="item-actions"><button type="button" class="btn sm" id="btnWebCfg">设置</button></div>' : '') + '</div></section>';
  }
  function openWebCfg() {
    const w = S.web;
    const used = (w.reserved_ports || []).filter(p => p !== w.port);
    openModal('控制台入口',
      '<div class="notice" style="margin-bottom:14px;"><span>只修改独立控制台自己的服务，不影响路由器管理界面、网络与代理。保存后该服务会重启；若你正通过它访问本页，连接会中断。更改端口后请使用新地址。</span></div>' +
      fieldHtml('webEn', { label: '启用独立控制台', t: 'bool' }, w.enabled) +
      fieldHtml('webPort', { label: '端口', t: 'int', min: 1024, max: 65535, hint: '1024–65535；不能与 80、443、代理内核控制器或已用端口相同' }, w.port),
      H.saveButtons('webSave', '保存'),
      () => {
        H.onClick('webSave', async () => {
          const en = fieldRead('webEn', { t: 'bool' }).v, pr = fieldRead('webPort', { t: 'int', min: 1024, max: 65535 });
          const errEl = $('webPortE');
          const bad = pr.err || (used.indexOf(pr.v) >= 0 ? '该端口已被占用或保留' : '');
          errEl.style.display = bad ? '' : 'none'; errEl.textContent = bad;
          if (bad) return;
          await H.withSave('webSave', async current => {
            await H.api.mutate('web_config_set', { enabled: en, port: pr.v });
            if (!current()) return;
            S.web = Object.assign({}, w, { enabled: en, port: pr.v, running: en });
            closeModal(); render();
            toast(en ? '已保存，控制台地址：' + webUrl(pr.v) : '已关闭独立控制台');
          }, e => {
            if (e.code === 'E_NOT_FOUND') {
              S.web = { present: false };
              closeModal(); render();
              return toast('独立控制台未安装或组件不完整，请核对软件包后刷新');
            }
            if (e.code !== 'E_VALIDATION') return showError(e);
            errEl.style.display = '';
            errEl.textContent = '该端口不可用（超出范围或与已用端口冲突）';
          });
        });
      });
  }

  /* v1.6.0 PR G: adoption of the router's own proxy plugin configuration
     (adopt_preview -> per-item sign-off -> task_start_adopt). The preview
     carries no URL / domain / IP: sources are hash prefixes. */
  const ADOPT_ST = { discarded: ['red', '已舍弃'], duplicate: ['', '已去重'], carry: ['green', '迁移'], approx: ['amber', '近似迁移'], builtin: ['', '已内置'], unused: ['', '未使用'], injected: ['', '插件注入'], drop: ['red', '不迁移'], ok: ['green', '满足'], bad: ['red', '不满足'] };
  const ADOPT_CODE_ZH = window.HomeNetMessages.ADOPT_CODE_ZH;
  function adoptCode(c) { return ADOPT_CODE_ZH[c] || c; }
  function adoptPill(st) { const p = ADOPT_ST[st] || ['', st]; return '<span class="pill' + (p[0] ? ' ' + p[0] : '') + '">' + esc(p[1]) + '</span>'; }

  function adoptTable(head, rows) {
    return '<div class="table-wrap" style="margin-bottom:12px;"><table class="clean-table"><thead><tr>' + head.map(h => '<th>' + esc(h) + '</th>').join('') +
      '</tr></thead><tbody>' + rows.join('') + '</tbody></table></div>';
  }

  let previewNumber = 0;
  async function openAdopt(clean = false) {
    clean = clean === true;
    const ticket = ++previewNumber;
    const client=H.api, session=client.planSession(), status=S.status;
    const current=()=>ticket===previewNumber && client===H.api && client.isAuthed() && client.planSession()===session &&
      S.status===status && !status.pending_tx && unmanaged() && !S.readError;
    let rep;
    try { rep = (await client.query('adopt_preview', clean ? {clean:true} : {})).report; } catch (e) { if(current()) showError(e); return; }
    if(!current() || $('modalHost').firstChild) return;
    const b=rep.rebuild||{}, t=H.biz05.t;
    if(clean!==!!b.clean || (clean && (!(b.discarded>256) || !rep.signoff?.includes('discard_expanded')))) {
      toast(t('接管条件已变化，请重新预览','Import conditions changed. Review again.'));
      return;
    }
    const signs = (rep.signoff || []).map(c => ({ key: 's:' + c, text: adoptCode(c), count: c === 'inline_relay_matched' ? rep.counts.relays : 0 }))
      .concat((rep.drops || []).filter(d => d.severity === 'signoff').map(d => ({ key: 'd:' + d.id, text: d.id + ' · ' + adoptCode(d.code) + (d.count > 1 ? '（' + d.count + '）' : '') })));
    const blockers = (rep.drops || []).filter(d => d.severity === 'blocker');
    const checked = {};
    const inv = rep.invariants || {};
    const title=(n,zh,en)=>'<h3>'+n+'　'+esc(t(zh,en))+'</h3>';
    const stats=(zh,en,value)=>'<div class="item-row"><span>'+esc(t(zh,en))+'</span><strong>'+esc(value)+'</strong></div>';
    const body =
      title(1,'业务分流与命名','Routing and names')+
      (rep.rebuild?stats('推荐预设','Recommended preset',t('均衡','Balanced'))+
        stats('原规则 / 已吸收 / 重复 / 省去的规则集','Source / absorbed / duplicates / sets saved',[b.source,b.absorbed,b.duplicates,b.removed_sets].join(' / '))+
        Object.entries(b.service_routes||{}).map(([id,exit])=>stats(id,id,exit)).join(''):'')+
      (rep.subscriptions||[]).filter(s=>s.id).map(s=>stats('订阅 '+s.name,'Subscription '+s.name,'✈️ '+(s.id==='main'?t('主力订阅','Primary subscription'):s.id==='backup'?t('备用订阅','Backup subscription'):s.id))).join('')+
      title(2,'专属规则与顺序','Custom rules and precedence')+
      stats('保留 / 未迁移 / 纯净接管舍弃','Kept / unsupported / discarded',[rep.counts?.custom_rules||0,b.dropped||0,b.discarded||0].join(' / '))+
      (b.clean_available?'<label class="check-pill block danger-sel"><input id="adoptClean" type="checkbox"'+(clean?' checked':'')+'><span>'+
        esc(t('按 HomeNet 默认业务分流纯净接管。仅提取订阅、节点与出口意图，舍弃全部剩余展开规则','Use HomeNet defaults. Keep subscriptions, nodes and exit choices. Discard all remaining expanded rules'))+
        ' × '+esc(b.expanded)+'</span></label>':'')+
      (b.partial?'<p class="field-hint">'+esc(t('本地缓存不足，未核对的规则仍保留','Incomplete local data. Unchecked rules are kept.'))+'</p>':'')+
      (b.shadowed?.length?'<div class="notice amber">'+esc(t('可能被抢先命中，请在规则页核对优先级','Earlier matches possible. Check rule priority.'))+'</div>'+
        b.shadowed.map(x=>stats('专属规则 #'+x.index,'Custom rule #'+x.index,'#'+x.pos+' → '+(x.layer?'L'+x.layer+' / ':'')+(x.peer?'#'+x.peer:x.service||t('内置规则','Built-in'))+(x.dns?' / DNS':''))).join(''):'')+
      (b.discarded?'<p class="notice amber">'+esc(t('纯净接管会一并舍弃专属例外','Custom exceptions will also be discarded.'))+'</p>':'')+
      (b.shadowed?.length?'<p class="field-hint">'+esc(t('按原序保留。若需改动，取消接管并调整来源，或在接管后逐条选强制、普通、补充','Source order retained. Cancel to edit the source or set each rule to Force, Normal or Extra after import.'))+'</p>':'')+
      (b.source>(rep.rules||[]).length?stats('明细仅显示前几条','First rows shown',(rep.rules||[]).length):'')+
      (blockers.length
        ? '<div class="notice red" id="adoptBlockers" style="margin-bottom:12px;"><span><strong>阻断项：</strong>' + blockers.map(b => esc(b.id) + (b.count > 0 ? ' × ' + esc(b.count) : '') + ' · ' + esc(adoptCode(b.code))).join('；') + '。解决后重新预览。</span></div>'
        : '<div class="notice green" style="margin-bottom:12px;"><span>没有阻断项 · 确认码 <span class="mono">' + esc(rep.confirm) + '</span></span></div>') +
      title(3,'手动补配与切换确认','Manual setup and cutover')+
      '<p class="field-hint">'+esc(t('入站监听、Shell 覆写和 Tailscale 出口需手动核对并补配','Configure listeners, Shell overrides and Tailscale exits manually.'))+'</p>'+
      '<div class="card-sub" style="margin-bottom:6px;">关键开关</div>' +
      adoptTable(['开关', '当前值', '要求'], [
        '<tr><td class="mono">router_self_proxy</td><td class="mono">' + esc(inv.router_self_proxy || '—') + '</td><td>保持不变</td></tr>',
        '<tr><td class="mono">enable_redirect_dns</td><td class="mono">' + esc(inv.enable_redirect_dns || '—') + '</td><td class="nowrap">' + (inv.enable_redirect_dns_ok ? adoptPill('ok') : '接管后设为') + ' 2</td></tr>',
        '<tr><td>IPv6</td><td>' + (inv.ipv6 ? '开启' : '关闭') + '</td><td>保持不变</td></tr>']) +
      '<div class="card-sub" style="margin-bottom:6px;">上游订阅（' + (rep.subscriptions || []).length + '）</div>' +
      (rep.subscriptions?.length?'<div class="field-hint">动态订阅中的 Naive 支持情况无法预先确认。</div>':'') +
      adoptTable(['名称', '来源', '处理'], (rep.subscriptions || []).map(s => '<tr><td class="nowrap">' + esc(s.name) + (s.id?' → '+esc(s.id):'') + '</td><td class="mono">' + esc(s.src) + '</td><td>' + adoptPill(s.status) +
        (s.role ? ' ' + esc(ROLE_ZH[s.role] || s.role) : '') + (s.reason ? ' · ' + esc(adoptCode(s.reason)) : '') + '</td></tr>')) +
      '<div class="card-sub" style="margin-bottom:6px;">规则集（' + (rep.rule_sets || []).length + '）</div>' +
      adoptTable(['名称', '类型', '来源', '处理'], (rep.rule_sets || []).map(s => '<tr><td>' + esc(s.name) + (s.id?' → '+esc(s.id):'') + '</td><td>' + esc(s.behavior || '—') + '</td><td class="mono">' + esc(s.src || '—') +
        '</td><td>' + adoptPill(s.status) + '</td></tr>')) +
      '<details class="adopt-more" style="margin-bottom:12px;"><summary><span>规则（' + (rep.rules || []).length + '）</span> · <span>策略组（' + (rep.groups || []).length + '）</span></summary>' +
        adoptTable(['#', '类型', '匹配', '去向', '处理'], (rep.rules || []).map(r => '<tr><td>' + esc(r.pos) + '</td><td>' + esc(r.type) + '</td><td class="mono">' + esc(r.match || '') +
          '</td><td>' + esc(r.target||'') + (r.v4 ? (r.target?' → ':'') + esc(r.v4) : '') + '</td><td>' + adoptPill(r.status) + (r.reason ? ' · ' + esc(adoptCode(r.reason)) : '') + '</td></tr>')) +
        adoptTable(['策略组', '类型', '对应', '处理'], (rep.groups || []).map(g => '<tr><td>' + esc(g.name) + '</td><td>' + esc(g.type) + '</td><td>' + esc(g.v4 === 'region' ? '地区组' : (g.v4 || '—')) +
          '</td><td>' + adoptPill(g.status) + '</td></tr>')) +
        adoptTable(['受管开关', '当前', '接管后'], (rep.uci_diff || []).map(u => '<tr><td class="mono">' + esc(u.key) + '</td><td class="mono">' + esc(u.from || '—') + '</td><td class="mono">' + esc(u.to) + '</td></tr>')) +
      '</details>' +
      (signs.length ? '<div class="card-sub" style="margin-bottom:6px;">逐项确认（' + signs.length + '）</div>' + signs.map((s, i) =>
        '<label class="check-pill block adopt-sign" style="margin-bottom:6px;"><input type="checkbox" data-k="' + esc(s.key) + '" id="adoptSign' + i + '"><span>' + esc(s.text) + '</span>' + (s.count ? '<span class="nowrap"> × ' + esc(s.count) + '</span>' : '') + '</label>').join('') : '') +
      '<label class="check-pill block danger-sel" id="adoptWinWrap" style="margin:10px 0 0;"><input type="checkbox" id="adoptWin"><span>我确认现在是维护窗口：接管会重启代理插件，全屋 DNS 与网络会中断约 10–40 秒；切换失败时将尝试恢复原配置</span></label>';
    openModal('接管现有配置 · 预览', body,
      '<button type="button" class="btn ghost" data-close>取消</button><button type="button" class="btn primary" id="adoptGo" disabled>确认接管</button>',
      () => {
        const go = $('adoptGo'), choice=$('adoptClean');
        choice?.addEventListener('change',()=>{
          if(!current()||go!==$('adoptGo'))return;
          go.disabled=true;
          closeModal();
          openAdopt(choice.checked);
        });
        const upd = () => {
          const all = signs.every(s => checked[s.key]);
          go.disabled = !current() || S.businessWrite!==true || H.taskRunning() || !!blockers.length || !!rep.blockers || !rep.confirm || !!choice?.checked!==clean || !all || !$('adoptWin').checked;
        };
        if(S.businessWrite!==true)go.textContent=H.biz05.t('需要管理员权限','Administrator access required');
        H.all('.adopt-sign input').forEach(el => el.addEventListener('change', () => {
          checked[el.dataset.k] = el.checked; el.closest('label').classList.toggle('sel', el.checked); upd();
        }));
        $('adoptWin').addEventListener('change', (ev) => { $('adoptWinWrap').classList.toggle('sel', ev.target.checked); upd(); });
        go.addEventListener('click', () => {
          if(go!==$('adoptGo'))return;
          upd();
          if(go.disabled)return;
          go.disabled = true;
          closeModal();
          runTask('接管现有配置', 'task_start_adopt', { confirm: rep.confirm, confirm_window: '1', ...(clean?{clean:'1'}:{}) }, {
            onDone: (snap) => { if (snap.state === 'ok') toast(S.activeTask?.caution ? S.activeTask.phase : '已接管：现在由本工具管理'); else toast(S.activeTask.phase); }
          }).catch(showError);
        });
      });
  }

  // The pending transaction and a named snapshot have different targets.
  // Only the dialog that owns this check can be invalidated by its result.
  function confirmCurrent(id, button, current) {
    if($(id)!==button)return false;
    if(current())return true;
    button.disabled=true;
    closeModal();
    toast(H.biz05.t('恢复确认已失效，请重新核对。','Restore confirmation expired. Review again.'));
    return false;
  }

  function recoveryButton() {
    const t=H.biz05.t, retry=S.status.retry;
    const label=!retry?t('恢复未完成事务','Resume interrupted recovery'):
      retry.startsWith('adopt_restore:')?t('继续撤销接管','Resume undoing adoption'):t('继续快照回滚','Resume snapshot rollback');
    const why=!retry?t('无法核实原恢复目标。请管理员核对事务标记和备份后刷新。','Restore target unverified. Ask an administrator to check the transaction and backup, then refresh.'):
      !S.planAdmin||S.businessWrite!==true?t('需要管理员权限','Administrator access required'):S.readError;
    return (why?'<div class="card-sub">'+esc(why)+'</div>':'')+
      '<button class="btn sm" id="resumeRollback" '+(why||H.taskRunning()?'disabled':'')+'>'+label+'</button>';
  }

  function bindRecovery(button) {
    const client=H.api, session=client.planSession(), status=S.status, retry=status.retry;
    const current=()=>S.status===status && S.status.pending_tx && retry && retry===status.retry &&
      S.planAdmin && S.businessWrite===true && !S.readError && !H.taskRunning() && client===H.api && client.isAuthed() && client.planSession()===session;
    button.canResume=current;
    button.onclick=()=>{
      if(!current())return;
      const title=button.textContent;
      openModal(title,H.biz05.t('仅重试原事务，代理重启会短暂断网。','Retry the interrupted restore only. Restarting briefly interrupts service.'),
        '<button id="retryRestore" class="btn danger">'+esc(title)+'</button>',()=>{
          const confirm=$('retryRestore');
          const valid=()=>confirmCurrent('retryRestore',confirm,current);
          confirm.onclick=async()=>{
            if(confirm.disabled||!valid())return;
            confirm.disabled=true;
            let now;
            try {
              now=await client.getStatus(true);
            }catch(e){
              if(valid()){confirm.disabled=false;showError(e);}
              return;
            }
            if(!valid())return;
            closeModal();
            if(now.retry!==retry || now.pending_present!==status.pending_present || now.state_present!==status.state_present){
              toast(H.biz05.t('事务标记已变化，请重新核对。','Transaction changed. Review again.'));
              return refreshAfterTask();
            }
            const method=retry.startsWith('adopt_restore:')?'task_start_adopt_restore':'task_start_rollback';
            button.disabled=true;
            await runTask(title,method,{retry}).catch(e=>{
              if(current()&&!$('retryRestore')){button.disabled=false;showError(e);}
            });
          };
        });
    };
  }

  function renderMaintenance() {
    const nz = S.nezha || { vps: [], lkg_at: '', configured: false };
    const c = caps();
    const ac = acmeView();
    const pinCount = S.secrets.filter(s => s.type === 'node').length;

    const acmeCard = ac
      ? '<section class="card" id="cardAcme"><div class="card-head"><div><div class="card-title-row"><h2 class="card-title">' + H.mark('check') + '自有域名证书（ACME）</h2>' +
            '<span class="pill' + (ac.cls ? ' ' + ac.cls : '') + '" id="acmeState">' + esc(ac.state) + '</span></div>' +
            '<div class="card-sub">仅自有域名的 CDN 节点需要。服务器会自动续期，必要时可手动续期。</div>' +
            '<div class="card-sub" id="acmeScope">仅展示本次打开页面后的续期记录，刷新后清空</div></div></div>' +
          (ac.hosts.length
            ? '<div class="row-list">' + ac.hosts.map((h, i) =>
                '<div class="item-row"><div class="item-main"><div class="item-title"><span class="mono">' + esc(h.host) + '</span></div>' +
                  '<div class="item-meta">服务器 ' + '#' + esc(h.vps_id) + (ac.last && ac.last.at ? ' · 本次会话内最近一次续期结果：' + esc(ac.last.result_code || ac.last.state) + '（' + esc(ac.last.at) + '）' : '') + '</div></div>' +
                  '<div class="item-actions"><button type="button" class="btn sm btn-renew" data-idx="' + i + '">立即续期</button></div></div>').join('') + '</div>'
            : '<div class="card-sub">尚无使用自有域名的 CDN 节点；部署 VLESS + TLS 自有域名节点后会出现在这里。</div>') +
        '</section>'
      : '';
    const acmeTop = !!(ac && ac.hosts.length);
    /* v2.4.x: "set up" is the saved configuration (the router's own test: enabled with both
       references), so a failed status read does not look like a missing panel */
    const sn = (S.saved && S.saved.nezha) || {};
    const nezhaTop = !(sn.enabled && sn.panel_ref && sn.pat_ref);
    const pending = S.status?.pending_tx;
    const recovery =
        '<section class="card" id="recoveryCard"><div class="card-head"><div><h2 class="card-title">' + H.mark('restore') + '快照与回滚</h2><div class="card-sub">回滚会重启代理内核，断网约 13–19 秒</div></div><button class="btn sm" id="recentChanges">保存记录</button></div>' +
          (pending ? recoveryButton() :
            S.audit?.plan_mode!=='ordinary'?'<div class="card-sub">请在版本历史中查看可用版本。</div>':
          (!S.snapshots.length ? '<div class="card-sub">暂无快照。</div>' :
          '<details id="snapshotList"><summary>选择快照（' + S.snapshots.length + '）</summary><div class="row-list">' + S.snapshots.map(s =>
            '<div class="item-row"><div class="item-main"><div class="item-title"><span class="mono">' + esc(s.id) + '</span></div>' +
              '<div class="item-meta">' + esc(s.at) + '</div></div>' +
              '<div class="item-actions"><button type="button" class="btn sm btn-rb" data-id="' + esc(s.id) + '"'+(canRollback()?'':' disabled')+'>回滚到此</button></div></div>').join('') + '</div></details>')) +
        '</section>';
    const rules = H.savedPlan.card() + H.previous.card() + H.savedPlan.updates() + refreshCard();
    const more = [].concat(nezhaTop ? [] : ['节点面板设置'], ac && !acmeTop ? ['自有域名证书'] : [], hasCap('ca_fingerprint') ? ['CA 指纹'] : []);

    $('viewHost').innerHTML =
      '<div class="stack">' +
        (!c
          ? '<div class="notice" id="noCapsNotice"><span>路由器上的 homenet 软件包版本过旧（需要接口版本 3）：请先升级 homenet，部署、清理、证书续期、CA 指纹与网络预设入口已隐藏。</span></div>'
          : '') +

        (pending ? recovery : '') +
        '<div class="maint-more-body" id="maintRules">' + (rules || '<section class="card">当前没有可用的更新项。</section>') + '</div>' +
        '<div class="maint-more-body" id="maintNodes">' +
        (nezhaTop ? nezhaCard() : '') +
        '<section class="card" id="cardNodes"><div class="card-head"><div><h2 class="card-title">' + H.mark('server') + '节点管理与同步</h2>' +
            '<div class="card-sub">通过哪吒同步自建服务器。只用订阅可跳过。最近拉取 ' + esc(nz.lkg_at ? fmtAt(nz.lkg_at) : '—') + '</div></div>' +
            '<div class="item-actions">' + (nezhaTop ? '' : '<button type="button" class="btn ghost sm" id="btnNezhaTop">面板设置</button>') +
              '<button type="button" class="btn sm" id="btnPull"' + (nezhaTop ? ' disabled title="尚未配置节点面板"' : '') + '>立即拉取状态</button>' +
            '</div></div>' +
          (nz.warnings || []).map(({code}) => {
            const message=window.HomeNetMessages.PAT_ZH[code];
            return typeof message==='string' ? '<div class="notice '+(code==='pat_file_write'?'':'amber')+'">'+esc(message)+'</div>' : '';
          }).join('') +
          (nz.vps.length ? '' : '<div class="card-sub" id="nodesEmpty">' + (nezhaTop ? '尚未配置节点面板。' : nz.read_failed ? '读取节点状态失败，可点「立即拉取状态」重试。' : '白名单内暂无服务器。') + '</div>') +
          '<div class="row-list">' + nz.vps.map(v =>
            '<div class="item-row vps-row"><div class="item-main"><div class="item-title"><span class="dot ' + ({ online: 'green', offline: 'red' }[v.status] || 'amber') + '"></span>' +
              '<span>#' + esc(v.id) + (v.name ? ' ' + esc(v.name) : '') + '</span><span class="pill ' + ({ online: 'green', offline: 'red' }[v.status] || 'amber') + '">' + ({ online: '在线', offline: '离线' }[v.status] || '状态未知') + '</span>' +
                (v.status !== 'offline' && v.reason ? '<span class="item-meta">' + esc(H.panelReason(v.reason)) + '</span>' : '') +
                  /* v2.4.x: the discover action at the end of the title line, so the node rows take the full width */
                  (hasCap('vps_discover') ? '<button type="button" class="btn ghost sm btn-disc vps-disc" data-id="' + esc(v.id) + '">识别已有节点</button>' : '') + '</div>' +
              '<div class="item-meta">' + esc(v.load ? (v.fresh===false?'上次缓存 ':'最近成功 ') + fmtAt(v.load) : '—') + ' · 受管服务：' + esc(v.managed.length ? v.managed.map(p => PROTO_ZH[p] || p).join('、') : '无') + '</div>' +
              H.nodesBlock(v) + '</div>' +
              '</div>').join('') + '</div>' +
        '</section>' +

        (acmeTop ? acmeCard : '') +
        (more.length ?
        '<details class="maint-more" id="nodeMore"' + (S.nodeMore ? ' open' : '') + '><summary>' + more.join(' · ') + '</summary><div class="maint-more-body">' +
        (nezhaTop ? '' : nezhaCard()) +
        (!acmeTop ? acmeCard : '') +
        (hasCap('ca_fingerprint')
          ? '<section class="card" id="cardCa"><div class="card-head"><div><h2 class="card-title">节点 CA 指纹（可选）</h2>' +
                '<div class="card-sub">用于核对自签或私有证书。一般无需设置。</div></div>' +
                '<div class="item-actions"><button type="button" class="btn sm" id="btnCaReplace"' + (pinCount ? '' : ' disabled') + '>录入节点凭据</button></div></div>' +
              '<div class="card-sub">支持的协议：' + esc(capList('ca_fingerprint_protocols').map(p => H.NODE_PROTO_ZH[p] || p).join('、') || '—') + '</div>' +
            '</section>'
          : '') +

        '</div></details>' : '') +
        '</div>' +
        '<div class="maint-more-body" id="maintSystem">' +
        (pending ? '' : recovery) +
        webCard() +
        '<details class="maint-more" id="maintMore"' + (S.maintMore ? ' open' : '') + '><summary class="maint-more-sum">管理凭据</summary>' +
          secretsCard() +
        '</details>' +
        techDetails() +
        '</div>' +
      '</div>';

    H.onClick('btnPull', () => runTask('拉取节点状态', 'task_start_nezha_pull', {}).catch(showError));
    /* v2.4.0: new nodes are created per VPS (its "+ 新建节点"); the top button that always opened the first VPS is gone */
    H.all('.btn-disc').forEach(b => b.addEventListener('click', () => H.openDiscover(Number(b.dataset.id))));
    H.bindNodes(); /* v2.3.0: page-vps.js */
    H.all('.btn-renew').forEach(b => b.addEventListener('click', () => openRenew(ac.hosts[Number(b.dataset.idx)])));
    const cr = $('btnCaReplace'); if (cr) cr.addEventListener('click', openCaReplace);
    $('ruleReview')?.addEventListener('click',()=>H.savedPlan.open(true));
    H.previous.bind();
    if($('resumeRollback'))bindRecovery($('resumeRollback'));
    $('savedReview')?.addEventListener('click',()=>H.savedPlan.open());
    H.onClick('recentChanges',H.recentChanges);
    H.all('.btn-rb').forEach(b => b.addEventListener('click', () => openRollback(b.dataset.id)));
    const nt = $('btnNezhaTop'); if (nt) nt.addEventListener('click', openNezhaCfg);
    H.onClick('btnNezhaCfg', openNezhaCfg);
    $('nodeMore')?.addEventListener('toggle', e => { S.nodeMore = e.target.open; });
    $('maintMore').addEventListener('toggle', (e) => { S.maintMore = e.target.open; });
    const wc = $('btnWebCfg'); if (wc) wc.addEventListener('click', openWebCfg);
    const rn = $('btnRefreshNow'); if (rn) rn.addEventListener('click', () => runTask('更新地理数据与模型', 'task_start_data_refresh', {}, {
      onDone: (snap) => toast(snap.state === 'succeeded' || snap.result_code === 'DATA_REFRESH_OK' ? '地理数据已更新' : '更新未完成，现有文件保持不变' + (snap.reason ? '：' + (REFRESH_REASON_ZH[snap.reason] || snap.reason) : ''))
    }).catch(showError));
    H.all('.btn-sdel').forEach(b => b.addEventListener('click', () => openSecretDelete(b.dataset.ref)));
    H.sections('maintenance', [['规则与数据', '#maintRules'], ['节点与证书', '#maintNodes'], ['快照与系统维护', '#maintSystem']]);
  }

  /* v1.4 B3: Nezha panel settings (0 B Go). Source of truth = intent_get
     (nezha section) + secret_list metadata. The panel URL and the daily pull
     token are write-only: an empty field keeps the stored value and sends
     nothing. tools is shown, never edited. */
  function nezhaCard() {
    const n = S.draft.nezha || { enabled: false, vps_whitelist: [] };
    const url = n.panel_ref ? secretOf(n.panel_ref) : null, tok = n.pat_ref ? secretOf(n.pat_ref) : null;
    const st = (s) => !s ? '未设置' : (s.configured ? '已保存' + (s.host_masked ? ' · ' + esc(s.host_masked) : '') + (s.fp ? ' · #' + esc(s.fp) : '') : '<span style="color:var(--red);">引用的凭据不存在</span>');
    return '<section class="card" id="cardNezha"><div class="card-head" style="margin-bottom:0;"><div><div class="card-title-row"><h2 class="card-title">节点面板设置</h2>' +
        '<span class="pill ' + (n.enabled ? 'green' : '') + '">' + (n.enabled ? '已启用' : '未启用') + '</span></div>' +
        '<div class="card-sub">面板地址：' + st(url) + ' · 日常拉取令牌：' + st(tok) + ' · 服务器白名单：' + esc(n.vps_whitelist.length ? n.vps_whitelist.join('、') : '—') + '</div></div>' +
        '<div class="item-actions"><button type="button" class="btn sm" id="btnNezhaCfg">编辑</button></div></div></section>';
  }

  function openNezhaCfg() {
    const n = S.draft.nezha;
    const tools = (n.tools || (S.enums && S.enums.nezha_tools) || []);
    const spec = [
      { k: 'enabled', label: '启用节点面板同步', t: 'bool', hint: '启用前需要面板地址与日常拉取令牌' },
      { k: 'vps_whitelist', label: '服务器 ID 白名单（每行一个正整数，最多 16 个）', t: 'lines' }
    ];
    const has = (ref) => !!ref && secretOf(ref).configured;
    openModal('节点面板设置',
      '<div class="notice" style="margin-bottom:14px;"><span>仅用哪吒管理服务器时需要。加入草稿时立即保存新地址和令牌，留空沿用原值。其他设置需应用后生效。</span></div>' +
      fieldHtml('nz0', spec[0], n.enabled) +
      '<div class="field"><label class="field-label" for="nzUrl">面板地址（https://…）' + (has(n.panel_ref) ? '；已保存，留空沿用' : '') + '</label>' +
        '<input class="input mono" id="nzUrl" spellcheck="false" autocomplete="off" placeholder="' + (has(n.panel_ref) ? '已保存（不显示）' : '以 https:// 开头的面板地址') + '">' +
        H.errorSlot('nzUrlE') + '</div>' +
      '<div class="field"><label class="field-label" for="nzTok">日常拉取令牌（PAT）' + (has(n.pat_ref) ? '；已保存，留空沿用' : '') + '</label>' +
        '<div class="field-hint">HomeNet 只调用读取工具。新版哪吒读文件需要实际写权限。请用独立非管理员账号，仅授权所需服务器。</div>' +
        '<input class="input mono" id="nzTok" type="password" spellcheck="false" autocomplete="off" placeholder="' + (has(n.pat_ref) ? '已保存（不显示）' : '') + '">' +
        H.errorSlot('nzTokE') + '</div>' +
      fieldHtml('nz1', spec[1], n.vps_whitelist.map(String)) +
      '<details class="field"><summary>允许调用的只读工具</summary><div>' + (tools.length ? tools.map(x => '<span class="pill mono">' + esc(x) + '</span>').join(' ') : '—') + '</div></details>',
      '<button type="button" class="btn" data-close>取消</button><button type="button" class="btn primary" id="nzSave">加入草稿</button>',
      () => {
        $('nzSave').closest('.modal-card').classList.add('bze-dialog');
        H.onClick('nzSave', () => saveNezhaCfg(spec));
      },
      () => { ['nzUrl', 'nzTok'].forEach(id => { const el = $(id); if (el) el.value = ''; }); });
  }

  async function saveNezhaCfg(spec) {
    const n = S.draft.nezha;
    const v = formRead('nz', spec);
    if (!v) return;
    const errAt = (id, msg) => { const el = $(id); el.style.display = msg ? '' : 'none'; el.textContent = msg || ''; return !msg; };
    const wl = v.vps_whitelist;
    const ids = wl.map(s => /^[1-9][0-9]{0,9}$/.test(s) ? Number(s) : NaN);
    if (!errAt('nz1E', ids.some(x => !(x >= 1 && x <= 2147483647)) ? '每行一个正整数' : (new Set(ids).size !== ids.length ? '有重复的 ID' : (ids.length > 16 ? '最多 16 个' : '')))) return;
    const url = $('nzUrl').value.trim(), tok = $('nzTok').value.trim();
    if (!errAt('nzUrlE', url && !H.validSecretURL(url) ? '请输入以 https 开头的链接' : '')) return;
    if (!errAt('nzTokE', tok && !H.patOk(tok) ? '日常拉取令牌格式不正确' : '')) return;
    const hasUrl = !!url || (!!n.panel_ref && secretOf(n.panel_ref).configured), hasTok = !!tok || (!!n.pat_ref && secretOf(n.pat_ref).configured);
    if (!errAt('nzTokE', v.enabled && (!hasUrl || !hasTok) ? '启用前需要面板地址与日常拉取令牌' : '')) return;
    const urlRef = n.panel_ref || freeRef('nz_panel'), tokRef = n.pat_ref || freeRef('nz_pat');
    await H.withSave('nzSave', async current => {
      const items = [];
      if (url) items.push({ ref: urlRef, type: 'url', value: url });
      if (tok) items.push({ ref: tokRef, type: 'token', value: tok });
      await H.api.saveSecrets(items);
      if (!current()) return;
      $('nzUrl').value = ''; $('nzTok').value = '';
      try { S.secrets = (await H.api.query('secret_list')).items || S.secrets; } catch (_) { /* metadata refreshes on next load */ }
      if (!current()) return;
      if (url) n.panel_ref = urlRef;
      if (tok) n.pat_ref = tokRef;
      n.enabled = v.enabled;
      n.vps_whitelist = ids;
      closeModal(); render();
      toast('已更新节点面板设置（草稿）');
    });
  }

  /* v1.4 B3: credential store overview; only references the saved intent
     does not use can be deleted (the backend refuses E_IN_USE otherwise). */
  const SECRET_TYPE_ZH = { url: '链接', token: '令牌', node: '节点', domain_list: '域名列表', pem_pair: '证书与私钥', endpoint: '公网端点', inbound_cred: '入站凭据' };
  let deleting;
  const pendingDelete=()=>deleting && deleting.client===H.api && deleting.session===H.api.planSession();
  function secretsCard() {
    const rows = S.secrets.slice().sort((a, b) => a.ref < b.ref ? -1 : 1);
    return '<section class="card" id="cardSecrets"><div class="card-head"><div><h2 class="card-title">凭据（' + rows.length + '）</h2>' +
        '<div class="card-sub">这里保存订阅链接和节点密钥等信息。仅需清理闲置凭据时操作。</div><div class="card-sub" id="sdelHint">标为「使用中」的凭据仍被已保存的配置引用，需先在配置中移除才能删除</div></div></div>' +
      (rows.length ? '<div class="row-list">' + rows.map((s) => {
        const used = (s.in_use_by || []).length > 0;
        return '<div class="item-row"><div class="item-main"><div class="item-title"><span class="mono">' + esc(s.ref) + '</span>' +
          '<span class="pill">' + esc(SECRET_TYPE_ZH[s.type] || s.type) + '</span>' + (used ? '<span class="pill green">使用中</span>' : '<span class="pill amber">未使用</span>') + '</div>' +
          '<div class="item-meta">' + (s.host_masked ? esc(s.host_masked) + ' · ' : '') + (s.fp ? '#' + esc(s.fp) : '—') + '</div></div>' +
          '<div class="item-actions">' + (used
            ? '<span class="field-hint sdel-locked" aria-describedby="sdelHint">使用中，不可删除</span>'
            : '<button type="button" class="btn ghost danger-text sm btn-sdel"' + (pendingDelete()?' disabled':'') + ' data-ref="' + esc(s.ref) + '">删除</button>') + '</div></div>';
      }).join('') + '</div>' : '<div class="card-sub">暂无凭据。</div>') +
    '</section>';
  }
  function openSecretDelete(ref) {
    if(pendingDelete())return;
    const op={client:H.api,session:H.api.planSession()}, original=S.secrets;
    const valid=()=>op.client===H.api && op.session===H.api.planSession() && H.api.isAuthed();
    openModal('删除凭据：' + ref,
      '<div class="notice red" style="margin-bottom:12px;"><span>删除后不可恢复；该凭据当前未被已保存的配置引用。</span></div>' +
      '<div class="field"><label class="field-label" for="sdIn">输入引用名 <span class="mono">' + esc(ref) + '</span> 以确认</label><input class="input mono" id="sdIn" autocomplete="off"></div>',
      '<button type="button" class="btn" data-close>取消</button><button type="button" class="btn danger" id="sdGo" disabled>删除</button>',
      () => {
        const input=$('sdIn'), go=$('sdGo');
        input.oninput=()=>{ go.disabled=input.disabled || input.value!==ref; };
        H.onClick('sdGo', () => {
          if(input.disabled || input.value!==ref || pendingDelete() || !valid() || S.secrets!==original)return;
          H.withSave('sdGo',async current=>{
            deleting=op;
            try {
              await op.client.mutate('secret_delete',{ref});
              if(!valid())return;
              // History can dismiss the dialog. Only its login may refresh
              // metadata. Never remove a later entry that reused this name.
              const before=S.secrets;
              let list;
              try { list=(await op.client.query('secret_list')).items; }
              catch(e) { if(e.code!=='E_CONFLICT' && before===original)list=original.filter(s=>s.ref!==ref); }
              if(!valid())return;
              if(list && S.secrets===before)S.secrets=list;
              if(current()){closeModal();toast('已删除凭据 ' + ref);}
            } finally {
              if(deleting===op)deleting=null;
              if(valid() && $('cardSecrets'))render();
            }
          },e=>{if(valid()){closeModal();showError(e);}});
        });
      });
  }

  function openRenew(h) {
    H.patModal('续期证书：' + h.host, '续期在服务器上执行；新证书完整后才替换旧证书，失败时服务器保留原证书。', '', null,
      (o, pat) => runTask('证书续期 · ' + h.host, 'task_start_acme_renew', { vps_id: h.vps_id, host: h.host, pat: pat }).catch(showError),
      { id: 'rn', label: '立即续期' });
  }
  function canRollback() {
    // intent_set and task_start_rollback belong exclusively to the admin ACL.
    return S.businessWrite===true && !S.readError && S.audit?.plan_mode==='ordinary' && S.status?.pending_tx===false && !H.taskRunning();
  }
  function lockRecovery(){
    H.all('.btn-rb').forEach(b=>{b.disabled=!canRollback();});
    const retry=$('resumeRollback');
    if(retry)retry.disabled=!retry.canResume?.();
  }
  function openRollback(id) {
    if(!canRollback())return;
    const status=S.status, client=H.api, session=client.planSession();
    const current=()=>canRollback() && S.status===status && client===H.api && client.isAuthed() && client.planSession()===session;
    openModal('回滚到 ' + id,
      (H.hasCap('network_review')?'<div id="rbDiff" class="field-hint">正在检查环境…</div>':'') + '<div class="notice red"><span><strong>断网提醒：</strong>回滚将重启代理内核，全屋网络中断约 <strong>13–19 秒</strong>。未生效的草稿会保留。</span></div>',
      '<button type="button" class="btn" id="rbC">取消</button><button type="button" class="btn danger" id="rbGo">确认回滚</button>',
      () => {
        H.onClick('rbC', closeModal);
        const box=$('rbDiff');
        if(box)H.api.review('snapshot:'+id).then(r=>{
          if(!box.isConnected)return;
          const show=k=>({same:'一致',replace:'替换',remove:'移除',create:'新增'})[k]||'未知';
          box.textContent='系统设置 · '+show(r.comparison.settings)+' / 分流配置 · '+show(r.comparison.policy);
        }).catch(()=>{box.textContent='无法预览快照差异';});
        const confirm=$('rbGo');
        H.onClick('rbGo', () => {
          if(!confirmCurrent('rbGo',confirm,current))return;
          closeModal();
          runTask('回滚到 ' + id, 'task_start_rollback', { snapshot: id }).catch(showError);
        });
      });
  }

  /* ---------------------------------------------------------------- 17b. onboarding (v2.0.0)
     A router without an intent (audit mode "unmanaged") shows two ways in:
     adopt the proxy plugin configuration it already runs (adopt_preview ->
     task_start_adopt), or create a fresh configuration from a subscription
     link (secret_batch at rev 0 -> the normal check-and-apply flow).
     Never a dead end: both stay available until one of them succeeds. */
  function unmanaged() { return !!(S.audit && S.audit.mode === 'unmanaged'); }

  function renderOnboarding() {
    const adoptOn = hasCap('adopt');
    $('viewHost').innerHTML =
      '<div class="stack" id="onboarding">' +
        '<section class="card"><div class="card-head"><div><h2 class="card-title">欢迎使用 HomeNet</h2>' +
          '<div class="card-sub">本路由器尚未由 HomeNet 管理。选择一种方式开始；在你确认生效之前，路由器上的代理设置不会被修改。</div></div></div>' +
          '<div class="grid-2">' +
            '<div class="onboard-opt" id="optAdopt"><h3 class="card-title">接管现有配置</h3>' +
              '<div class="card-sub">接管前可只读预览并确认。切换失败会尝试恢复原配置。主动撤销接管请使用命令行。网页仅能继续未完成的撤销。</div>' +
              '<div class="btn-row"><button type="button" class="btn primary" id="btnOnbAdopt"' + (adoptOn ? '' : ' disabled') + '>预览接管</button></div></div>' +
            '<div class="onboard-opt" id="optFresh"><h3 class="card-title">新建配置</h3>' +
              '<div class="card-sub">选择订阅或仅自建节点，再单独选择业务预设。</div>' +
              '<div class="btn-row"><button type="button" class="btn" id="btnOnbFresh">新建配置</button></div></div>' +
          '</div>' +
        '</section>' +
        webCard() +
        techDetails() +
      '</div>';
    const a = $('btnOnbAdopt'); if (a) a.addEventListener('click', openAdopt);
    $('btnOnbFresh').disabled=S.businessWrite===false;
    H.onClick('btnOnbFresh', openFreshSetup);
    const wc = $('btnWebCfg'); if (wc) wc.addEventListener('click', openWebCfg);
  }

  function openFreshSetup() {
    const credentials = nodeCredentials();
    const regions = S.enums.regions || Object.keys(H.REGION_ZH);
    let source;
    // The review temporarily detaches the form. Clear the original controls
    // even when the user closes the review without returning to the editor.
    const clear = () => source?.querySelectorAll('input').forEach(i => { i.value = ''; });
    function choose() {
      clear();
      $('freshErr').style.display = 'none';
      if ($('freshSource').value === 'node') {
        source.innerHTML =
          H.fieldLabel('freshNodeLabel', '节点名称') + '<input id="freshNodeLabel" class="input" maxlength="32" autocomplete="off"></div>' +
          H.fieldLabel('freshRegion', '节点地区') + '<select class="select" id="freshRegion">' +
            regions.map(r => '<option>' + esc(r) + '</option>').join('') + '</select></div>' +
          '<div class="field-hint">此节点将成为默认落地池的唯一成员。无前置，不回落到本地直连。</div>' + credentials.html;
        credentials.mount();
      } else {
        source.innerHTML =
          H.fieldLabel('inpFreshLabel', '订阅显示名称') + '<input class="input" id="inpFreshLabel" placeholder="例如：家用订阅" maxlength="32"></div>' +
          H.fieldLabel('inpFreshUrl', '订阅链接（保存后不显示原值）') + '<input class="input" id="inpFreshUrl" type="password" placeholder="https://…" autocomplete="off">' +
          '<div class="field-hint">链接只保存在路由器的凭据库中；界面只显示主机名掩码与指纹前缀。</div></div>';
      }
    }
    function review() {
      const fail = msg => {
        $('freshErr').textContent = msg;
        $('freshErr').style.display = 'block';
      };
      $('freshErr').style.display = 'none';
      const business = { preset: $('brPreset').value, rules: [] };
      let input;
      if ($('freshSource').value === 'node') {
        const label = $('freshNodeLabel').value.trim();
        if (!label) return fail('请填写必填字段');
        if (new TextEncoder().encode(label).length > 32) return fail('最多 32 字节');
        const fields = credentials.read();
        if (!fields) return;
        input = { type: 'node', ref: freeRef('node_a'), fields, region: $('freshRegion').value, label, business };
      } else {
        const url = $('inpFreshUrl').value.trim();
        if (!H.validSecretURL(url)) return fail('请输入以 https 开头的订阅链接');
        input = { id: 'sub_a', ref: freeRef('sub_a_url'), label: $('inpFreshLabel').value.trim() || 'Home', url, business };
      }
      H.biz05.initialReview(input, async () => {
        closeModal();
        S.draft = null;
        await refreshAfterTask();
        S.route = 'overview';
        toast('已保存新配置，请查看改动并应用');
        if (!unmanaged()) openApplyModal();
      });
    }
    openModal('新建配置',
      H.fieldLabel('freshSource', '来源') + '<select class="select" id="freshSource"><option value="sub">订阅</option><option value="node">仅自建</option></select></div>' +
      H.biz05.setup() + '<div id="freshFields"></div>' + H.errorSlot('freshErr') +
      '<div class="field-hint">保存后先检查配置。确认应用后会重启代理插件，全屋网络中断约 10–40 秒。</div>',
      H.saveButtons('freshSave', '查看改动并应用'),
      () => {
        source = $('freshFields');
        $('freshSource').onchange = choose;
        source.oninput = () => { $('freshErr').style.display = 'none'; };
        choose();
        H.onClick('freshSave', review);
      }, clear);
  }

  Object.assign(H, { renderMaintenance, unmanaged, renderOnboarding, lockRecovery });
})();
