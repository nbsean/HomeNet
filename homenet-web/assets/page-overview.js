/* SPDX-License-Identifier: GPL-3.0-or-later */
/* HomeNet web console · page-overview.js: the overview page (v2.1.2 split of app.js).
   Shared helpers and state come from window.HomeNetUI (app.js, loaded first); this file
   registers its own entry points there. Behaviour is unchanged from the single file. */
(function () {
  'use strict';
  const H = window.HomeNetUI;
  const { $, S, auditState, capList, driftLines, esc, findingText, hasCap, openAttribution, render, runTask, showError, taskRunning, techDetails, toast } = H;

  /* ---------------------------------------------------------------- 9. PAGE overview */
  let cooldownTimer = null;
  function cooldownLeft() { return Math.max(0, Math.ceil((S.probeCooldownUntil - Date.now()) / 1000)); }
  function syncProbeBtn() {
    const b = $('btnProbeNow');
    const left = cooldownLeft();
    if (b) {
      b.disabled = left > 0 || taskRunning();
      b.textContent = left > 0 ? ('冷却中 · ' + left + 's') : '测试连通性';
    }
    const n = $('probeCdNote');
    if (n) n.style.display = left > 0 ? '' : 'none';
    if (left <= 0 && cooldownTimer) { clearInterval(cooldownTimer); cooldownTimer = null; }
  }
  function startCooldown(sec) {
    S.probeCooldownUntil = Date.now() + sec * 1000;
    if (!cooldownTimer) cooldownTimer = setInterval(syncProbeBtn, 1000);
    syncProbeBtn();
  }

  function chainHtml(pool, it) {
    if (!pool) return '<span class="flow-chip"><span>未指定落地池</span></span>';
    if (!pool.nodes.length) return '<span class="flow-chip"><span translate="no">' + esc(pool.label) + '</span><span>无匹配节点</span></span>';
    const via = H.savedFront(it,pool);
    return '<span class="flow-chip">' + H.mark('device') + '<span>家庭设备</span></span><span aria-hidden="true" class="flow-arrow">→</span>' +
      (via ? '<span class="flow-chip">' + H.mark('cloud') + '<span translate="no">' + esc(via) + '</span></span><span aria-hidden="true" class="flow-arrow">→</span>' : '') +
      '<span class="flow-chip primary">' + H.mark('server') + '<span translate="no">' + esc(pool.label) + '</span></span><span aria-hidden="true" class="flow-arrow">→</span><span class="flow-chip">' + H.mark('world') + '<span>目标网站</span></span>';
  }

  function attributionCard() {
    const f = S.lastFailure;
    if (!f) return '';
    return '<section class="card" style="border-color:var(--red-border);">' +
      '<div class="card-head"><div><div class="card-title-row"><h2 class="card-title">上次应用失败 · 已退回上次配置</h2><span class="pill red">已自动回滚</span></div>' +
      '<div class="card-sub">'+(f.network_state==='verified'?'日常出口和 DNS 已验证。':f.network_state==='restricted'?'专用组仍拒绝或未确认，已保留断联策略。':'尚未确认网络恢复，请检查出口和 DNS。')+
        (f.restored_generation?' <span class="mono">' + esc(f.restored_generation) + '</span>':'')+'</div></div>' +
      '<div class="item-actions"><button type="button" class="btn sm" id="btnShowAttr">查看失败详情</button><button type="button" class="btn ghost sm" id="btnDismissAttr">忽略</button></div></div>' +
      '</section>';
  }

  // A status read is explicit. Do not start a probe, inspect, install or
  // sample in the background. Discard late responses on navigation or login.
  function exitLabel(v) {
    if (v.state!=='running') return ({
      unchecked:'未检测',denied:'无权限',busy:'稍后重试',unavailable:'读取失败',
      missing:'接口不可用',installing:'安装中',waiting:'等待连接',login:'请登录 Tailscale',
      stopped:'未运行',offline:'已离线'
    })[v.state] || '未知';
    return v.attention?'需要留意':v.advertised===false?'未发布':
      v.approved===true?'已批准':v.approved===false?'待批准':'未知';
  }
  function bindExitStatus() {
    const btn=$('exitRead');
    if(!btn)return;
    btn.onclick=async()=>{
      btn.disabled=true;
      const status=S.status;
      $('exitState').classList.remove('approved');
      $('exitState').textContent='读取中';
      $('exitState').removeAttribute('title');
      delete $('exitState').dataset.observed;
      let result;
      try {
        result=await H.api.query('access_status',{},{silent:true});
      } catch(e) { result={ok:false,code:e?.code}; }
      if (!btn.isConnected||S.status!==status||!H.api.isAuthed()) return;
      const sample=H.Api.accessSnapshot(result);
      const v=H.Api.overviewData(status,sample).access;
      const state=$('exitState');
      state.textContent=exitLabel(v);
      state.title=sample?.observedAt?'Tailscale · '+new Date(sample.observedAt).toLocaleString():'';
      if (sample?.observedAt) state.dataset.observed=sample.observedAt;
      else delete state.dataset.observed;
      state.classList.toggle('approved',v.approved===true&&!v.attention);
      btn.disabled=false;
      btn.textContent='刷新状态';
    };
  }

  function summary(st, lines) {
    const {runtime:r,memory:m,generation:g}=H.Api.overviewData(st);
    const clock=r.uptime===null?'时长未知':Math.floor(r.uptime/86400)+' 天 '+Math.floor(r.uptime%86400/3600)+' 小时';
    const state={running:'运行中',failed:'启动失败',stopped:'未运行',unknown:'未知'}[r.state];
    const core=r.version?'Mihomo '+r.version:st.core||'内核版本未知';
    const memCls={low:' amber',critical:' red'}[m.level]||'';
    const run=lines[1],dirty=lines[0].cls==='amber';
    const gen=S.generation;
    const synced=run.cls==='green'&&g.pending===false&&gen;
    const cfg=S.audit?.error?'未知':run.cls==='red'?'需要修正':st.pending_tx?'待核验':
      run.cls==='amber'?'待生效':synced?'已同步':'未知';
    const canRead=hasCap('access_status');
    const ts=H.mark('tailscale');
    const t=H.biz05.t, subs=S.saved.subs;
    const latest=S.subStatus?.available && Date.now()-S.subReadAt < 60000;
    const known=latest&&subs.map(x=>S.subStatus.subs?.find(s=>s.id===x.id));
    const sources=!subs.length?t('纯自建','Self-hosted'):!known||known.some(s=>!s||s.stale||s.nodes==null)?
      t('订阅待检查','Subscriptions unchecked'):known.some(s=>!s.nodes||H.subOnline(s)===0)?
      t('有订阅无可用节点','Check unavailable subscriptions'):known.every(s=>s.alive>0)?
      t('订阅有在线节点','Subscriptions have live nodes'):t('订阅在线状态未知','Subscription health unknown');
    return '<div class="healthLine" translate="no">'+
      esc([r.state==='running'?t('内核运行中','Core running'):t('请检查内核','Check core'),
        synced?t('分流已同步','Routing synced'):t('分流待核对','Check routing'),sources,
        st.pending_tx?t('有待恢复的事务','Recovery pending'):dirty?t('有未保存修改','Unsaved changes'):''].filter(Boolean).join(' · '))+'</div>'+
      '<section class="metrics-grid">'+
      '<div class="metric-card systemStatus"><span class="metric-label">'+H.mark('status')+'运行状态</span>'+
        '<strong class="metric-val" id="hnUptime">'+(r.uptime===null?'':'<span class="prefix">已运行 </span>')+esc(r.state==='running'?clock:state)+'</strong>'+
        '<span class="metric-meta" id="hnCore">'+esc(core)+'</span></div>'+
      '<div class="metric-card"><span class="metric-label">'+H.mark('memory')+'可用内存</span>'+
        '<div class="metric-val" id="hnMemory">'+(m.freePct===null?'未知':'<strong>'+m.free+'</strong> / '+m.total+' MiB')+'</div>'+
        (m.freePct===null?'':'<div class="bar-track" role="meter" aria-label="可用内存" aria-valuemin="0" aria-valuemax="100" aria-valuenow="'+m.freePct+'"><div class="bar-fill'+memCls+'" id="memBar" style="width:'+m.freePct+'%"></div></div>')+'</div>'+
      '<div class="metric-card"><span class="metric-label">'+H.mark('check')+'配置状态</span>'+
        '<strong class="metric-val '+(synced?'approved':'')+'">'+cfg+'</strong>'+
        '<span class="metric-meta">'+(dirty?esc(lines[0].text):synced?'与运行中一致':'请查看运行详情')+'</span></div>'+
      '<div class="metric-card"><a class="metric-label tsTitle" href="#/inbound">'+ts+'Tailscale 出口</a>'+
        '<strong id="exitState" class="metric-val" aria-live="polite">'+(canRead?'未检测':'接口不可用')+'</strong>'+
        (canRead?'<button type="button" id="exitRead">读取状态</button>':'<a class="metric-meta" href="#/inbound">外部回连</a>')+'</div></section>'+
      (memCls?'<div class="notice amber" id="memNote">可用内存低于 48 MiB：测试版 / Smart 内核可能跳过能力预检</div>':'')+
      (run.cls!=='green'?'<div class="notice '+(run.cls==='red'?'red':'amber')+'">'+esc(run.text)+'</div>':'');
  }

  function renderOverview(changes = H.dirtyCount()) {
    const lines=driftLines(changes);
    const st = S.status, it = S.saved;
    const pools = it.self_pools;
    const def = pools.find(p => p.id === it.general.default_landing_pool);
    const eco = pools.find(p => p.id === it.general.low_cost_pool);
    const au = auditState();
    const projection = S.auditOpen && au.pending;
    const findings = projection ? S.findings.filter(f=>f.id!=='projection_unverified') : S.findings;
    const scopes = capList('probe_scope');
    const preset = hasCap('network_preset') ? (it.general.network_preset || 'standard') : '';
    const pureSelf = it.subs.length === 0;
    const oomHtml = st.oom_known
      ? (st.oom_count > 0 ? '<span class="pill red">' + st.oom_count + ' 次内存溢出</span>' : '无内存溢出')
      : '内存溢出记录不可读';
    $('viewHost').innerHTML =
      '<div class="stack overviewGrid">' +
        attributionCard() +
        summary(st,lines) +
        '<div class="summaryLayout"><div class="summaryMain">' +
        H.homeLookup()+
        H.savedServices(5,changes)+
        '</div><div class="summarySide">'+H.attention(au,H.homeDoc(changes))+
        '<section class="card"><details id="resources"><summary class="card-title">资源与工具</summary><div id="summaryTools"></div></details>'+
        '<div class="btn-row">'+H.versions.link(true)+
        (hasCap('network_review')?'<button class="btn" id="networkHealth">网络诊断</button>':'')+
            '<button type="button" class="btn" id="btnToggleAudit">' + (S.auditOpen ? '收起安全审计明细' : '展开安全审计明细') +
              (au.pending ? (au.warn ? '（' + au.warn + ' 项告警）' : '') : au.error ? '（不可用）' : ((au.fail || au.warn) ? '（' + [au.fail ? au.fail + ' 项失败' : '', au.warn ? au.warn + ' 项告警' : ''].filter(Boolean).join(' · ') + '）' : '')) +
              /* v2.4.x: the audit result as a badge on the button */
              ' <span class="pill ' + (au.error ? '' : au.cls) + '" id="auditBadge">' + (au.pending || au.recovery ? '待核验' : au.error ? '未知' : (au.fail ? '失败' : (au.warn ? '告警' : '通过'))) + '</span></button>' +
          '</div>' +

        '</section><details id="runtimeDetails" class="card"'+(st.pending_tx?' open':'')+'><summary class="card-title">运行详情</summary><div class="metaReport">'+
         '<span class="metric-meta" id="hnOom">'+oomHtml+'</span>'+
         (preset?'<span class="metric-meta">网络预设：'+(preset==='weak'?'弱网':'标准')+'</span>':'')+
         (st.version?'<span class="metric-meta" id="hnVersion">HomeNet '+esc(st.version)+'</span>':'')+
         lines.map(l=>'<span class="metric-meta drift-line" id="'+l.id+'"><span class="dot '+l.cls+'"></span>'+esc(l.text)+'</span>').join('')+
         '<details class="generation"><summary>查看配置编号</summary><div'+(S.generation?' class="mono"':'')+'>'+
         (S.generation&&(S.audit?.intent_drift||S.changedLinks.size)?H.biz05.t('上次生效','Last applied')+' ':'')+esc(H.appliedLabel())+'</div></details></div></details></div></div>'+
        '<section class="card">' +
          '<div class="card-head"><div><div class="card-title-row"><h2 class="card-title">已保存的线路</h2>' +
            (pureSelf ? '<span class="pill accent">纯自建模式 · 无上游订阅</span>' : '') + '</div>' +
            '<div class="card-sub">仅展示配置关系，实际出口以运行状态为准</div></div><a class="btn sm" href="#/routes">管理出口策略</a></div>' +
          '<div class="row-list">' +
            '<div class="flow-row"><div><div class="flow-title">' + H.mark('world') + '日常海外访问</div><div class="flow-sub">默认落地池</div></div>' +
              '<div class="flow-chain">' + chainHtml(def, it) + '</div></div>' +
            '<div class="flow-row"><div><div class="flow-title">' + H.mark('down') + '下载与省流通道</div><div class="flow-sub">低成本落地池</div></div>' +
              '<div class="flow-chain">' + chainHtml(eco, it) + '</div></div>' +
          '</div>' +
          '<div class="btn-row" style="margin-top:16px;padding-top:14px;border-top:1px solid var(--border);">' +
            (scopes.length
              ? '<select class="select" id="selProbeScope" aria-label="探活范围" style="width:auto;">' + scopes.map(s => '<option value="' + esc(s) + '"' + (S.probeScope === s ? ' selected' : '') + '>' +
                  ({ all: '全部线路', active: '常用出口组' }[s] || s) + '</option>').join('') + '</select>'
              : '') +
            '<button type="button" class="btn primary" id="btnProbeNow">测试连通性</button>' +
          '</div>' +
          '<div class="notice amber" id="probeCdNote" style="margin-top:12px;display:none;"><span>路由器限制探活频率：60 秒内仅允许一次，冷却倒计时以路由器返回时间为准。</span></div>' +
        '</section>' +

        (S.auditOpen
          ? '<section class="card"><div class="card-head"><div><h3 class="card-title">策略安全审计明细</h3><div class="card-sub">只读核验报告 · 按严重度排序</div></div>' +
              '<span class="pill ' + au.cls + '" id="auditPill">' + esc(au.text) + '</span></div>' +
              (projection ? '<p class="field-hint">'+esc(findingText('projection_unverified'))+'</p>'+
                (H.savedPlan.unavailable() ? '' : '<button class="btn sm" id="verifyProjection">检查固定版本的规则</button>') : '') +
              (au.error ? '<div class="notice red" id="auditErr"><span>无法读取审计报告，合规状态未知（不视为通过）。请稍后刷新重试。</span></div>' : projection && !findings.length ? '' : '<div class="table-wrap"><table class="clean-table"><thead><tr><th style="width:170px;">检查项</th><th style="width:80px;">状态</th><th>说明</th></tr></thead><tbody>' +
                findings.map(f => '<tr><td class="mono">' + esc(f.id) + '</td><td><span class="pill ' + (f.status === 'pass' ? 'green' : (f.status === 'warn' ? 'amber' : 'red')) + '">' +
                  (f.status === 'pass' ? '通过' : (f.status === 'warn' ? '告警' : '失败')) + '</span></td><td>' + (findingText(f.id) ? esc(findingText(f.id)) + (f.detail ? ' <span class="mono" style="color:var(--text-3);">' + esc(f.detail) + '</span>' : '') : esc(f.detail)) + '</td></tr>').join('') +
              '</tbody></table></div>') + '</section>'
          : '') +
        techDetails() +
      '</div>';

    bindExitStatus();
    const sel = $('selProbeScope');
    if (sel) sel.addEventListener('change', () => { S.probeScope = sel.value; });
    H.onClick('btnProbeNow', () => {
      const p = scopes.length ? { scope: S.probeScope } : {};
      runTask('测试连通性', 'task_start_probe', p).catch((e) => {
        if (e.code === 'E_RATE_LIMIT' && e.retry_after_s) { startCooldown(e.retry_after_s); toast('探活冷却中，' + e.retry_after_s + ' 秒后可再次探活'); }
        else showError(e);
      });
    });
    if ($('networkHealth')) H.onClick('networkHealth',H.diagnose);
    if ($('verifyProjection')) H.onClick('verifyProjection',H.savedPlan.verify);
    H.onClick('btnToggleAudit', () => { S.auditOpen = !S.auditOpen; render(); });
    const sa = $('btnShowAttr'); if (sa) sa.addEventListener('click', () => openAttribution(S.lastFailure));
    const da = $('btnDismissAttr'); if (da) da.addEventListener('click', () => { S.lastFailure = null; render(); });
    syncProbeBtn();
    if (cooldownLeft() > 0 && !cooldownTimer) cooldownTimer = setInterval(syncProbeBtn, 1000);
  }


  Object.assign(H, { renderOverview });
})();
