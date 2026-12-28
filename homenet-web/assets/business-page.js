/* SPDX-License-Identifier: GPL-3.0-or-later */
(function (H) {
  'use strict';
  const { $, S, esc, symbol } = H;
  const t = (zh, en) => H.biz05.t(zh, en);
  const arrow = symbol('M9 5L16 12L9 19');
  const plus = symbol('M5 12H19M12 5V19');
  const off = (d, id) => d.general.disabled_rules?.[id] === true;
  const own = (map, key) => map && Object.hasOwn(map, key);
  const locked = yes => yes ? ' disabled' : '';
  const badge = name => '<span class="bzBadge">' + esc(name) + '</span>';
  // These catalog labels describe how to prepare a package, never its contents.
  const onDemand = {whatsapp:'WhatsApp', signal:'Signal', slack:'Slack', notion:'Notion', line:'LINE', gitlab:'GitLab'};
  const titles = { ...window.HomeNetMessages.serviceTitles, ...onDemand, docker:'Docker Hub', discord:'Discord' };
  const serviceName = id => id === 'bilibili' ? t('哔哩哔哩','Bilibili') : id === 'twitter' ? 'X (Twitter)' :
    own(titles,id) ? titles[id] : id;
  H.biz05.serviceName=serviceName;
  H.biz05.onDemand=id=>own(onDemand,id);
  const { serviceCatalog } = window.HomeNetServiceData;
  const catalog = [...new Set(serviceCatalog.flatMap(([, ids]) => ids))];
  // Presentation order only. Never infer an exit from a catalog ID.
  const common = ['openai','anthropic','paypal','telegram','google','github','apple','discord','docker'];
  const mark = H.biz05.icon;
  function exits(d) {
    const list = H.biz05.exits(d,false,H.choiceName).filter(x => x.id !== 'follow');
    if (!list.some(x => x.id === 'DIRECT_FIRST')) list.push({id:'DIRECT_FIRST', name:t('直连优先','Direct first')});
    return list;
  }
  function exitName(list, id) {
    return list.find(x => x.id === id)?.name || id || t('待复核','Pending review');
  }

  let tab = 'preset', focus = '', target = '', pending;
  H.focusServices = () => { tab = 'preset'; focus = target = ''; };
  H.focusBusiness = (owner,id) => { tab = owner||!id?'mine':'preset'; focus = owner||id||''; target = owner&&id; };
  H.businessParent = (rows, owner) => {
    const group = rows.filter(r => r.kind === 'personal' && r.owner === owner);
    const root = group.find(r => r.id === owner) || group.find(r => r.id === 'main');
    if (root) return root;
    const candidates = group.filter(r => r.template === 'game');
    return candidates.length === 1 ? candidates[0] : null;
  };
  H.pendingBusinessPreview = () => pending;
  const previews = new WeakMap();
  // Keep only the display projection. Do not keep fingerprints, domain
  // samples or a candidate the user could accidentally submit later.
  const stamp = d => JSON.stringify(d);
  const editable = d => S.draft === d && S.businessWrite !== false && !S.saving && H.biz05.canEdit();
  function projection(d, explicit = false) {
    if (!editable(d)) return {};
    const cache = previews.get(d), key = stamp(d);
    if (cache?.stamp === key && cache.saved === S.saved) return cache;
    if (S.businessWrite !== true && !explicit) return {error:t('权限待核实。可手动刷新预设。','Access unknown. Refresh to check presets.')};
    const job = { stamp:key, saved:S.saved, busy:true };
    previews.set(d, job);
    const current = () => editable(d) && previews.get(d) === job && job.saved === S.saved && job.stamp === stamp(d);
    const run = async () => {
      if (!current() || S.route !== 'biz' || tab !== 'preset') {
        if (previews.get(d) === job) previews.delete(d);
        return;
      }
      try {
        const r = await H.biz05.preview(d);
        if (!r?.business_review || !r.defaults_after || typeof r.defaults_after !== 'object' || Array.isArray(r.defaults_after)) throw new Error();
        job.after = r.defaults_after;
        job.before = r.defaults_before || {};
        job.assigned = r.defaults_assigned || {};
        job.blocked = r.business_review.blocked;
      } catch (e) {
        if (e?.code === 'E_DENIED' && current()) {
          S.businessWrite = false;
          if (S.route === 'biz') H.render();
          return;
        }
        job.error = H.biz05.error(e) || t('无法读取预设出口','Cannot read preset exits');
      } finally {
        job.busy = false;
        if (current() && S.route === 'biz' && tab === 'preset' && $('bzServices')) {
          services(d, job, $('bzServices'));
        }
      }
    };
    const task = (pending || Promise.resolve()).then(run, run);
    pending = task;
    task.finally(() => { if (pending === task) pending = null; });
    return job;
  }

  function locate(row) {
    if (!row) return false;
    row.focus({preventScroll:true});
    requestAnimationFrame(() => {
      if (document.activeElement===row) row.scrollIntoView({block:'center'});
    });
    return true;
  }
  function focusService(root,id) {
    const row = [...root.querySelectorAll('[data-edit-svc]')].find(b => b.dataset.editSvc === id)?.closest('.bzSvc');
    if (!row) return false;
    row.tabIndex = -1;
    return locate(row);
  }

  function presets(d) {
    const key = d.business.preset;
    const modes = [
      ['balanced',t('日常均衡','Balanced'),t('常用服务走日常代理，AI 和支付单独安排。','Daily proxy for most services. AI and payments have their own routes.')],
      ['dedicated',t('专线优先','Dedicated'),t('部分服务优先使用专用池。请核对缺少线路时的处理方式。','Prefer dedicated pools for selected services. Check what happens when a pool is empty.')],
      ['blank',t('空白起步','Blank'),t('不使用预设服务，保留个人业务及必要的系统规则。','No preset services. Personal services and essential system rules remain.')]
    ];
    const pins = Object.keys(d.service_routes).length;
    const sensitive = ['ai','hq_ip'].filter(k => d.sensitive?.[k]?.pools?.length === 0);
    return '<section class="card"><div class="bzBar"><h2>' + t('业务预设','Service presets') +
      '</h2><div class="bzChooser">' + modes.map(([id,name]) => '<button data-set-preset="' + id + '" aria-pressed="' +
      (id === key) + '"' + locked(!editable(d)) + '>' + name + '</button>').join('') + '</div></div>' +
      '<div class="bzDesc">' + (modes.find(x => x[0] === key)?.[2] || t('预设不可用','Preset unavailable')) +
      (pins ? ' ' + t('切换到空白前需逐项取消手动指定。','Clear each manual exit before selecting Blank.') : '') + '</div>' +
      (sensitive.length ? '<div class="bzSensitive">' + sensitive.map(k =>
        '<button data-empty="' + k + '"'+locked(!editable(d))+'>' + mark(k) + '<span><b>' +
        (k === 'ai' ? t('AI 专用','AI') : t('高质量 IP','High-quality IP')) + '</b><small>' +
        (d.self_pools.some(p=>p.nodes.length)?t('尚未绑定落地池','No pool selected'):t('无可用落地池','No pools available')) + '</small></span><span>' +
        (d.sensitive[k].fail_closed ? t('拒绝连接','Block connection') : t('回落日常','Use daily proxy')) +
        arrow + '</span></button>').join('') + '</div>' : '') + '</section>';
  }

  function emptyPool(d,key) {
    const original=stamp(d), cfg=d.sensitive[key], reject=cfg.fail_closed;
    const cannotUse=H.biz05.exits(d).find(x=>x.id==='PROXY').disabled;
    const radio=(id,label,picked,disabled=false)=>'<label class="check-pill block"><input type="radio" name="bzFail" id="'+id+'"'+
      (picked?' checked':'')+locked(disabled)+'>'+label+'</label>';
    H.openModal(key==='ai'?t('AI 专用','AI'):t('高质量 IP','Premium IP'),
      '<div translate="no"><p>'+t('没有绑定落地池时，所有使用此出口的服务都会按以下方式处理。','This choice affects all services using this exit while the pool is empty.')+'</p>'+
      radio('bzReject',t('拒绝连接，DNS 不外发','Reject and block DNS'),reject)+
      radio('bzFallback',t('回落日常代理','Use daily proxy'),!reject,cannotUse)+
      (cannotUse?'<p>'+t('日常代理没有可用资源。','No resources available for the daily proxy.')+'</p>':'')+'</div>',
      '<button class="btn" id="bzBind">'+t('管理落地池','Manage pools')+'</button><button class="btn" data-close>'+t('取消','Cancel')+
      '</button><button class="btn primary" id="bzSave">'+t('加入草稿','Add to draft')+'</button>',()=>{
        $('bzBind').onclick=()=>{H.closeModal();H.jumpTo('use_'+key);};
        $('bzSave').onclick=()=>{
          if(!editable(d)||stamp(d)!==original)return H.toast(t('草稿已变化，请重新打开。','Draft changed. Reopen the editor.'));
          if(!$('bzReject').checked&&(cannotUse||!$('bzFallback').checked))return;
          cfg.fail_closed=$('bzReject').checked;
          H.closeModal();H.biz05.changed();
        };
      });
  }

  function services(d, job, update) {
    const edit = editable(d), blank = d.business.preset === 'blank';
    const ids = new Set([...common, ...Object.keys(d.service_routes)]);
    const list = exits(d);
    const note = !edit ? t('只读 · 仅显示手动指定的出口。','Read only · Only manual exits are shown.') :
      job.error || (job.busy ? t('正在读取出口…','Reading exits…') :
      job.blocked ? t('有问题需要处理，请查看改动。','Check the changes for issues.') :
      t('按草稿显示出口，尚未核对规则覆盖范围。','Draft exits. Rule coverage has not been checked.'));
    const notice = '<div class="bzInfo" role="status"><span>' + esc(note) + '</span>' +
      (edit && !job.busy ? '<button class="btn ghost sm" id="bzRefresh">' + t('刷新','Refresh') + '</button>' : '') + '</div>';
    // The projection belongs to this exact draft. Keep row nodes and focus.
    const rows = update?.querySelectorAll('.bzSvc');
    if (update) update.querySelector('.bzInfo').outerHTML = notice;
    const body = [...ids].map((id, i) => {
        const inactive = H.serviceOmitted(d,id), disabled = off(d,id), pin = own(d.service_routes,id), key = esc(id);
        const active = job.after?.[id], target = pin ? d.service_routes[id] : job.assigned?.[id] || active;
        const mode = disabled ? t('不单独分流','No separate route') : inactive ? t('精简模式下暂不使用','Off in Minimal') :
          pin ? t('手动指定出口','Manual exit') : blank ? t('未启用','Inactive') : t('跟随预设','Use preset');
        const name = active === 'REJECT' && target === 'AI' ? t('AI 专用','AI') :
          active === 'REJECT' && target === 'HQ_IP' ? t('高质量 IP','Premium IP') :
          target ? esc(exitName(list,target)) : blank ? t('未启用','Inactive') :
          job.after || !edit || job.error ? t('未读取','Unavailable') : t('读取中…','Loading…');
        const route = disabled || inactive ? (pin ? t('保留指定出口','Choice retained') + ' · ' + name : '—') :
          name + (active === 'REJECT' && target !== active ? badge(t('拒绝','Blocked')) : '');
        const before = job.before?.[id];
        const previous = before && before !== active ? '<small>' + t('已保存','Saved') + ' · ' + esc(exitName(list,before)) + '</small>' : '';
        const pinLocked = !edit || !pin && (blank || disabled || job.busy);
        if (update) {
          rows[i].querySelector('.bzRoute').innerHTML = route + previous;
          rows[i].querySelector('[data-pin-svc]').disabled = pinLocked;
          return '';
        }
        const editAttr = ' data-edit-svc="' + key + '"' + locked(!edit);
        return '<div class="bzSvc"><button class="bzSvcHit"' + editAttr + '>' +
          mark('catalog',id) + '<span><b>' + esc(serviceName(id)) + '</b><small>' + mode + '</small></span>' +
          '<span class="bzRoute">' + route + previous + '</span><span class="bzEdit">' + t('编辑','Edit') + '</span></button>' +
          '<details class="rowMore"><summary>' + t('更多','More') + '</summary><div>' +
          '<button class="btn sm" data-pin-svc="' + key + '"' + locked(pinLocked) + '>' +
          (pin ? t('取消指定','Clear choice') : t('指定当前出口','Keep this exit')) + '</button>' + reviewButton(id+'_domain') + '</div></details></div>';
      }).join('');
    if (!update) return '<div class="bzBar"><h2>' + t('常用服务','Services') + badge(ids.size) +
      '</h2><button class="btn ghost sm" data-bzgo="catalog">' + t('服务目录','Catalog') +
      symbol('M4 12H20M14 6L20 12L14 18') + '</button></div>' + notice + body;
  }

  // A disabled rule keeps its stored binding (including validation).
  // Restore defaults or unpin only on an explicit, per-service action.
  function assign(d, id, mode, target) {
    if (!editable(d)) return;
    if (mode === 'fixed') {
      if (d.business.preset === 'blank' || !exits(d).some(x => x.id === target && !x.disabled)) return;
      d.service_routes[id] = target;
    } else if (mode === 'preset' || mode === 'unpin') {
      delete d.service_routes[id];
    }
    if (mode === 'disabled') (d.general.disabled_rules ||= {})[id] = true;
    else if (mode !== 'unpin' && off(d,id)) {
      delete d.general.disabled_rules[id];
      if (!Object.keys(d.general.disabled_rules).length) delete d.general.disabled_rules;
    }
    H.closeModal();
    H.biz05.changed();
  }

  function serviceEditor(d, id, pinOnly) {
    const cache = previews.get(d);
    const job = cache?.stamp === stamp(d) && cache.saved === S.saved ? cache : {};
    const list = exits(d), blank = d.business.preset === 'blank', saved = d.service_routes[id];
    const initial = saved || job.assigned?.[id] || (job.after?.[id] !== 'REJECT' && job.after?.[id]) || '';
    if (pinOnly && saved) return assign(d,id,'unpin');
    if (pinOnly && initial && !off(d,id) && list.some(x => x.id === initial && !x.disabled)) return assign(d,id,'fixed',initial);
    const mode = pinOnly ? 'fixed' : off(d,id) ? 'disabled' : saved ? 'fixed' : 'preset';
    const snapshot = stamp(d);
    const opt = (val, label, selected, disabled) => '<option value="' + esc(val) + '"' +
      (val === selected ? ' selected' : '') + locked(disabled) + '>' + esc(label) + '</option>';
    const extra = own(onDemand,id);
    const canDisable = H.hasCap('rule_switches') && !['cn','private','ads'].includes(id);
    const omitted = H.serviceOmitted(d,id);
    const follows = common.includes(id);
    const choice = (value, label, hint, disabled=false) =>
      '<label class="bzMethod"><input type="radio" name="bzRouteMode" value="' + value + '"' +
      locked(disabled) + (mode===value?' checked':'') + '><span><b>' + label + '</b><small>' + hint + '</small></span></label>';
    const body = '<div class="bz05form bzRouting" translate="no">' +
      (extra ? '<div id="bzSourceHint" class="field-hint">' +
        t('需额外的服务规则。请核对当前和新版规则。已登记设备先复核并切换到包含此服务的完整规则包，再启用并核对个人设置。',
          'Extra rules required. Check both current and new rules. On a registered device, review and switch to a complete package with this service before enabling it. Then check your settings.') +
        '</div>' : '') +
      '<fieldset id="bzAssign"' + (extra ? ' aria-describedby="bzSourceHint"' : '') + '><legend class="field-label">' +
      t('出口设置','Routing') + '</legend>' +
      choice('preset',t('跟随预设','Use preset'),
        blank ? t('空白起步没有预设出口。','Blank has no preset exit.') :
        follows ? t('换预设时，出口随之调整。','The exit follows the selected preset.') :
        t('预设未单独指定此服务，沿用现有规则。','No preset exit for this service. Existing rules apply.')) +
      choice('fixed',t('手动指定出口','Choose an exit'),
        blank ? t('请先选择其他预设。','Choose another preset first.') :
        t('切换预设时不会覆盖此选择。自动组内的节点仍可按策略切换。','Switching presets keeps this exit. Automatic groups can still switch nodes according to their policy.'),blank) +
      choice('disabled',t('不单独分流（按默认规则走）','Use default rules (no separate route)'),
        canDisable ? t('跳过此规则，交给后续规则判断。此选项不屏蔽服务。','Skip this rule. Later rules decide. This option does not block the service.') :
        t('此规则不可停用。','This rule cannot be disabled.'),!canDisable) +
      '</fieldset><label id="bzFixed"><span class="field-label">' + t('指定出口','Selected exit') +
      '</span><select class="select" id="bzFixedExit" aria-describedby="bzResult">' +
      opt('',t('请选择出口','Select an exit'),initial,true) +
      (initial && !list.some(x => x.id === initial) ? opt(initial,initial + ' · ' + t('此处不可选','Not selectable here'),initial,true) : '') +
      list.map(x => opt(x.id,x.name,initial,x.disabled)).join('') + '</select></label>' +
      '<div id="bzResult" role="status"></div></div>';
    H.openModal(serviceName(id),body,'<button class="btn" data-close>' + t('取消','Cancel') +
      '</button><button class="btn primary" id="bzSave">' + t('加入草稿','Add to draft') + '</button>',() => {
      const a = $('bzAssign'), f = $('bzFixedExit'), result = $('bzResult'), save = $('bzSave');
      function describe(which, id) {
        if (which === 'disabled') return saved ?
          t('保留已指定的出口：','Saved choice retained: ') + exitName(list,saved) : '';
        if (blank) return saved ? t('请取消指定后再使用空白起步。','Clear the choice before using Blank.') : '';
        if (which === 'fixed' && save.disabled) return id ?
          t('此处无法选择该出口。请核对可用线路。','This exit cannot be selected here. Check available routes.') :
          t('请选择出口。','Select an exit.');
        const lead = saved && which === 'preset' ? t('将取消手动指定。','Your manual choice will be cleared. ') : '';
        if (omitted) return lead + t('精简模式下不使用此规则，仅保留设置。','Off in Minimal. Only the setting is retained.');
        if (!id) return lead + t('加入草稿后，请复核出口。','Review the exit after adding to the draft.');
        const route = exitName(list,id) + ' · ';
        if (id === 'DIRECT') return route + t('不经代理，直接连接。','Connect without a proxy.');
        if (id === 'REJECT') return route + t('命中时阻止连接，不再匹配后续规则。','Block matching traffic without trying later rules.');
        if (list.find(x=>x.id===id)?.empty) return route + t('无可用落地时拒绝连接。','Connections are blocked without a destination.');
        if (id === 'DIRECT_FIRST') return route + t('先尝试直连，出口 IP 可能变化。','Try direct first. The exit IP can change.');
        return route + t('按策略自动换节点时，出口 IP 可能变化。','When groups switch nodes automatically, the exit IP may change.');
      }
      function update() {
        const option = a.querySelector('input:checked');
        const fixed = option.value === 'fixed';
        $('bzFixed').hidden = !fixed;
        save.disabled = option.disabled || fixed && (blank || !f.value || f.selectedOptions[0]?.disabled);
        // Assigned includes overrides. Never present the old pin as the preset after unpinning.
        const target = fixed ? f.value : !saved && !off(d,id) && (job.assigned?.[id] || job.after?.[id]);
        result.textContent = describe(option.value,target);
        if (extra && saved && !fixed) result.textContent +=
          t(' 停用生效后，新包才可省略该来源。请保留原文件。',' Only omit the source from a new package after deactivation takes effect. Keep the original files.');
        result.hidden = !result.textContent;
        return option.value;
      }
      a.onchange = f.onchange = update;
      update();
      save.onclick = () => {
        if (!editable(d) || stamp(d) !== snapshot) {
          save.disabled = true;
          result.hidden = false;
          result.textContent = t('草稿已变化，请重新打开。','Draft changed. Reopen the editor.');
          return;
        }
        const value = update();
        if (!save.disabled) assign(d,id,value,f.value);
      };
    });
  }

  function reviewButton(owner, domain='') {
    if (!S.planAdmin || !H.hasCap('network_review')) return '';
    return '<button class="btn ghost sm bzFix" data-rule-review="'+esc(owner)+'" data-domain="'+esc(domain)+'">'+
      t('核对候选与例外','Check candidate & exceptions')+'</button>';
  }

  function mine(d) {
    const groups = new Map(), list = exits(d), lock = locked(!editable(d));
    for (const rule of d.business.rules) {
      if (rule.kind !== 'personal') continue;
      if (!groups.has(rule.owner)) groups.set(rule.owner, []);
      groups.get(rule.owner).push(rule);
    }
    const names = H.biz05.ruleLabels(d.business.rules);
    const packs = [...groups].map(([id,rows]) => {
      const group = H.biz05.group(d,id), parent = H.businessParent(rows,id);
      return {id,rows,group,name:group?.name || parent?.name,icon:group?.icon || parent?.template};
    });
    const titles = H.biz05.labels(packs);
    function subgroup(r) {
      const level = r.layer || 9;
      const stage = level === 2 ? t('优先','Override') : level === 6 ? t('提前','Early') : t('常规','Normal');
      const exact = (d.business.standalone || []).filter(x => H.biz05.matches(r,x.domain));
      const dns = r.exit === 'REJECT' || list.find(x=>x.id===r.exit)?.empty ? t('不外发','Blocked') : (r.dns === 'follow' ?
        t('跟随出口','Follow') : t('独立','Independent') + ' · ' + exitName(list,r.dns)) +
        (exact.length ? t(' · 精确独立 ',' · Exact DNS ')+exact.length : '');
      const grants = (d.business.exceptions || []).filter(e => e.owner === r.id).length;
      return '<div class="bzEntry"><button class="bzSub" data-edit-sg="' + esc(r.id) + '"' + lock + '><span><b>' + esc(names.get(r.id)) +
        '</b>' + (!r.enabled ? badge(t('停用','Off')) : '') + '<small>' +
        (!r.domain ? t('待填写域名','Domain required') : (r.match === 'exact' ? t('精确','Exact') : t('后缀','Suffix')) +
          ' · ' + esc(r.domain)) + (r.exclude?.length ? t(' · 排除 ',' · Excluded ') + r.exclude.length : '') +
        (grants ? t(' · 精确例外 ',' · Exceptions ') + grants : '') + '</small></span>' +
        '<span class="bzOrder">' + stage + '<small>L' + String(level).padStart(2,'0') + ' · #' + (r.priority || 0) +
        '</small></span><span><b>' + esc(exitName(list,r.exit)) + '</b>' +
        (r.strict ? badge(t('固定落地','Locked')) : '') + '<small>' +
        (r.inherit?t('继承','Inherited'):t('固定','Pinned'))+' · DNS ' + esc(dns) + '</small></span>' + arrow + '</button>' +
        (H.biz05.active(d.business,r) ? reviewButton('rule:'+r.id,r.domain) : '')+'</div>';
    }
    return '<div class="bzTools"><h2>' + t('我的业务','My services') + badge(groups.size) + '</h2>' +
      '<button class="btn sm primary" id="btnNewBiz"' + lock + '>' + plus + t('新建个人业务','New service') + '</button></div>' +
      (!groups.size ? '<section class="card"><div class="bzBar"><span>' +
        t('还没有个人业务。可使用模板或填写自己的域名。','Start with a template or your own domain.') +
        '</span><button class="btn ghost sm" data-bzgo="catalog">' + t('打开目录','Open catalog') + arrow + '</button></div></section>' : '') +
      packs.map(({id,rows,group,icon}) => {
        const key = esc(id);
        rows.sort((a,b) => (a.layer || 9) - (b.layer || 9) || (a.priority || 0) - (b.priority || 0) || (a.id < b.id ? -1 : 1));
        return '<section class="card bzPack" data-bzpack="' + key + '" tabindex="-1"><div class="bzBar"><div class="bzPackName">' +
          mark(icon) + '<span><h2>' + esc(titles.get(id)) + (group?.disabled ? badge(t('整组停用','Service disabled')) : '') + '</h2><small>' +
          (group ? t('默认出口','Default exit') + ' · ' + esc(exitName(list,group.exit)) : t('子组各自指定','Individual exits')) +
          '</small></span></div><div class="bzActions">' +
          '<button class="btn sm" data-add-sg="' + key + '"' + lock + '>' + plus + t('子组','Group') + '</button>' +
          '<button class="btn sm" data-edit-biz="' + key + '"' + lock + '>' + t('编辑','Edit') + '</button>' +
          '</div></div>' + rows.map(subgroup).join('') + H.biz05.identifiers(id,rows,names) + '</section>';
      }).join('');
  }

  function directory(d) {
    const templates = [['service',t('普通业务','Service')],['game',t('游戏主体','Game')],['download',t('下载','Downloads')],
      ['payment',t('独立支付','Payments')],['call',t('通话','Calls')]];
    return '<section class="card"><div class="bzBar"><h2>' + t('个人业务模板','Personal templates') +
      '</h2></div><div class="bzTemplates">' + templates.map(([id,name]) =>
        '<button data-template="' + id + '"' + locked(!editable(d)) + '>' + mark(id) + '<span><b>' + name + '</b>' +
        (id === 'call' ? '<small>' + t('空模板 · 默认停用','Empty · Disabled') + '</small>' : '') + '</span>' + plus +
        '</button>').join('') + '</div></section>' +
      '<section class="card"><div class="bzBar"><h2>' + t('服务目录','Catalog') + badge(catalog.length) +
      '</h2><input class="input" type="search" id="bzSearch" autocomplete="off" aria-label="' + t('搜索服务','Find a service') +
      '" placeholder="' + t('搜索服务','Find a service') + '"></div><div id="bzDirectory"></div></section>';
  }

  function filterCatalog(d) {
    const key = $('bzSearch').value.trim().toLowerCase();
    const items = catalog.filter(k => !key || (k + ' ' + serviceName(k)).toLowerCase().includes(key));
    // Bound the visible slice; the filter always searches the entire offline catalog.
    $('bzDirectory').innerHTML = '<div class="bzTemplates">' + items.slice(0,24).map(id => {
      const label = off(d,id) ? t('不单独分流','No separate route') : own(d.service_routes,id) ? t('手动指定出口','Manual exit') :
        common.includes(id) ? t('常用服务','Preset') : t('设置出口','Route');
      return '<button data-edit-svc="' + esc(id) + '"' + locked(!editable(d)) + '>' + mark('catalog',id) +
        '<span><b>' + esc(serviceName(id)) + '</b><small>' + label + (own(onDemand,id) ? t(' · 需额外规则',' · Extra rules required') : '') +
        '</small></span>' + arrow + '</button>';
    }).join('') + '</div>' + (items.length > 24 || !items.length ? '<div class="bzDesc">' +
      (items.length ? t('显示前 24 项。请搜索以缩小范围。','First 24 results. Search to narrow the list.') :
        t('没有匹配的服务','No matching services')) + '</div>' : '');
  }

  H.renderBusiness = function () {
    const d = S.draft;
    const tabs = [['preset',t('常用服务','Presets')],['mine',t('个人业务','My services')],['catalog',t('服务目录','Catalog')]];
    const shortcuts = '<div class="bzTools bzLinks">' + H.savedPlan.updates(true) + H.savedPlan.returnLink() +
      (H.hasCap('network_review') ? '<button id="bizLookup" class="btn sm">' + t('分流查询','Route lookup') + '</button>' : '') +
      '<button class="btn sm" data-short="strategy">' + t('出口策略','Exit policy') + '</button>' +
      '<button class="btn sm" data-short="ruleDetails">' + t('自定义规则','Custom rules') + '</button></div>';
    if (!Array.isArray(d.business?.rules)) {
      $('viewHost').innerHTML = '<div id="biz05" class="stack"><div class="card">' +
        t('无法读取业务配置。','Cannot read the service configuration.') + '</div>' + shortcuts + '</div>';
      if ($('ruleReview')) H.onClick('ruleReview',()=>H.savedPlan.open(true));
      if ($('bizLookup')) H.onClick('bizLookup',H.lookup);
      return;
    }
    const sources = tab === 'preset' && H.hasCap('service_routes') ?
      '<details id="serviceDetails" class="maint-more"' + ($('serviceDetails')?.open ? ' open' : '') + '><summary translate="no">' +
      t('广告、下载与规则来源','Ad blocking, downloads & rule sources') + '</summary></details>' : '';
    $('viewHost').innerHTML = '<div id="biz05" class="stack" translate="no"><div class="bzTabs">' +
      tabs.map(([id,name]) => '<button data-bzgo="' + id + '" aria-pressed="' + (id === tab) + '">' + name + '</button>').join('') +
      '</div>' + (!editable(d) ? '<div class="bzReadonly">' + t('只读 · 暂不可编辑业务','Read only · Editing is unavailable') + '</div>' : '') +
      (tab === 'preset' ? presets(d) + '<section class="card" id="bzServices">' + services(d,projection(d)) +
        '</section>' : tab === 'mine' ? mine(d) : directory(d)) + shortcuts + '</div>' + sources;
    // Source status uses the page dictionary and is fetched on first expansion only.
    const details = $('serviceDetails');
    if (details) {
      details.ontoggle = () => {
        if (!details.isConnected || !details.open || details.querySelector('#cardServices')) return;
        details.insertAdjacentHTML('beforeend',H.serviceCard(d));
        H.bindServiceCard(d);
      };
      details.ontoggle();
    }
    if (tab === 'catalog') {
      $('bzSearch').oninput = () => filterCatalog(d);
      filterCatalog(d);
    }
    const root = $('biz05');
    if(tab==='preset'&&focus){
      const id=focus;
      focus='';
      if (!focusService(root,id)) {
        tab='catalog'; H.render(); $('bzSearch').value=id; filterCatalog(d); $('bzSearch').focus();
      }
    }
    if (tab === 'mine' && focus) {
      const card = [...root.querySelectorAll('[data-bzpack]')].find(x => x.dataset.bzpack === focus);
      const row = target && [...card?.querySelectorAll('[data-edit-sg]')||[]].find(b=>b.dataset.editSg===target);
      focus = target = '';
      locate(row && !row.disabled ? row : card);
    }
    root.onclick = e => {
      const btn = e.target.closest('button');
      if (!btn || btn.disabled || !root.contains(btn) || S.draft !== d) return;
      const a = btn.dataset;
      if (a.bzgo) { tab = a.bzgo; return H.render(); }
      if (btn.id === 'pkResume') return H.savedPlan.resume();
      if (a.ruleReview) return H.savedPlan.service(a.ruleReview,a.domain);
      if (btn.id === 'ruleReview') return H.savedPlan.open(true);
      if (btn.id === 'bizLookup') return H.lookup();
      if (!editable(d)) return;
      if (a.empty) return emptyPool(d,a.empty);
      if (btn.id === 'bzRefresh') { previews.delete(d); projection(d,true); return H.render(); }
      if (a.setPreset) {
        if (a.setPreset === d.business.preset) return;
        if (a.setPreset === 'blank' && Object.keys(d.service_routes).length) {
          H.toast(t('请先逐项取消手动指定，包括不单独分流的服务。','Clear each manual exit first, even for services with no separate route.'));
          focusService(root,Object.keys(d.service_routes)[0]);
          return;
        }
        d.business.preset = a.setPreset;
        return H.biz05.changed();
      }
      if (a.editSvc || a.pinSvc) return serviceEditor(d,a.editSvc || a.pinSvc,!!a.pinSvc);
      if (btn.id === 'btnNewBiz' || a.template) {
        return H.openBusinessEditor('','',a.template || 'service');
      }
      if (a.addSg) return H.openBusinessEditor(a.addSg,'','service');
      if (a.editBiz) return H.editBusinessGroup(a.editBiz);
      const rule = d.business.rules.find(r => r.kind === 'personal' && r.id === a.editSg);
      if (rule) H.openBusinessEditor(rule.owner,rule.id,rule.template || 'service');
    };
  };
})(window.HomeNetUI);
