/* SPDX-License-Identifier: GPL-3.0-or-later */
/* Personal rules only. The server owns policy projection and final admission. */
(function () {
  'use strict';
  const H = window.HomeNetUI;
  const { $, S, esc, toast, openModal, closeModal } = H, B = H.biz05;
  const { text, on, show, validName, input, select, check, pair, button, advanced, iconField, footer, choices, fail, mount } = B.form;
  const { norm, within, valid } = B.dns;
  const { matches, t, layer } = B;
  const priority = r => r.priority || 0;
  const resolver = r => r.dns === 'follow' ? r.exit : r.dns;

  function clash(rule, cfg) {
    if (!B.active(cfg,rule)) return;
    return cfg.rules.find(r => r.kind === 'personal' && r.id !== rule.id && B.active(cfg,r) &&
      layer(r) === layer(rule) && priority(r) === priority(rule) &&
      (rule.exit !== r.exit || resolver(rule) !== resolver(r) || (rule.fallback || 'REJECT') !== (r.fallback || 'REJECT')) &&
      (matches(r, rule.domain) || matches(rule, r.domain)));
  }

  function fresh(cfg, child) {
    let id;
    // Concurrent tabs can start from exactly the same set of declarations.
    do {
      const words = window.crypto.getRandomValues(new Uint32Array(2));
      id = (child ? 'g_' : 'p_') + Array.from(words,x => x.toString(36).padStart(7,'0')).join('');
    }
    while (cfg.rules.some(r => r.id === id || r.owner === id) ||
      S.saved?.business?.rules?.some(r => r.id === id || r.owner === id) ||
      (cfg.exceptions || []).some(e => e.owner === id || e.source === id));
    return id;
  }

  function nextPriority(rows, parent) {
    const used = new Set(rows.filter(r => layer(r) === 9).map(priority));
    if (parent && layer(parent) === 9) {
      for (let i = Math.floor(priority(parent) / 2); i >= 0 && i < priority(parent); i--) {
        if (!used.has(i)) return i;
      }
    }
    let i = Math.max(0, ...used) + 10;
    if (i > 65535) for (i = 0; used.has(i); i++) {}
    return i;
  }

  // Only reject an evident mismatch in the local editor. The backend
  // validates the complete graph and the effective front on every path.
  function multipleLandings(draft, target) {
    const nodes = new Set(), general = draft.general || {};
    function pool(id) {
      const p = draft.self_pools?.find(x => x.id === id);
      for (const node of p?.nodes || []) nodes.add(node);
    }
    function proxy() {
      if (general.default_landing_pool) pool(general.default_landing_pool);
      return !!draft.subs?.length;
    }
    if (target === 'DIRECT' || target === 'REJECT') return true;
    if (target === 'LOW_COST' && general.low_cost_pool) pool(general.low_cost_pool);
    if ((target === 'LOW_COST' || target === 'PROXY') && proxy()) return true;
    if (target.startsWith('pool:')) pool(target.slice(5));
    if (target.startsWith('exit:')) {
      const group = draft.exit_groups?.find(g => 'exit:' + g.id === target);
      for (const member of group?.members || []) {
        if (member.startsWith('sub:')) return true;
        if (member.startsWith('pool:')) pool(member.slice(5));
      }
      if (group?.fail_closed === false && proxy()) return true;
    }
    if (target === 'AI' || target === 'HQ_IP') {
      const group = draft.sensitive?.[target.toLowerCase()];
      for (const id of group?.pools || []) pool(id);
      if (group?.fail_closed === false && proxy()) return true;
    }
    return nodes.size > 1;
  }

  B.multiple = multipleLandings;
  B.clash = clash;

  // An exception cannot migrate to a different owner because a group was
  // removed, narrowed or moved ahead. Only offer revocation for that scope.
  function affected(cfg, id, proposed) {
    if (proposed && B.paused(cfg,proposed)) proposed = null;
    const earlier = (a,b) => layer(a) < layer(b) || layer(a) === layer(b) &&
      (priority(a) < priority(b) || priority(a) === priority(b) && a.id < b.id);
    return (cfg.exceptions || []).filter(e => {
      if (e.owner === id) {
        const source = cfg.rules.find(r => r.id === e.source);
        return !matches(proposed,e.domain) || !source || layer(proposed) <= layer(source) ||
          cfg.rules.some(r => r.id !== id && (r.kind === 'personal' || r.kind === 'builtin') &&
            B.active(cfg,r) && earlier(r,proposed) && matches(r,e.domain));
      }
      if (!proposed || !matches(proposed, e.domain)) return false;
      const owner = cfg.rules.find(r => r.id === e.owner);
      return owner && earlier(proposed,owner);
    });
  }

  H.openBusinessEditor = function (owner = '', id = '', template = 'service') {
    const draft = S.draft, cfg = draft?.business;
    if (!B.canEdit() || !Array.isArray(cfg?.rules)) return toast(B.form.unavailable());
    const rows = cfg.rules;
    const old = id && rows.find(r => r.id === id && r.kind === 'personal' && r.owner === owner);
    const parent = owner && H.businessParent(rows, owner);
    if ((id && !old) || (!id && owner && !rows.some(r => r.kind === 'personal' && r.owner === owner))) return toast(B.form.stale());
    if (!id && rows.length >= 256) return toast(t('规则已达上限。', 'The rule limit has been reached.'));
    const creating = !owner;
    const group = owner && B.group(draft,owner);
    const child = !!owner && (!!group || !old || parent?.id !== old.id);
    if (!id) id = fresh(cfg, child);
    if (!owner) owner = id;
    const kinds = {
      service: t('普通业务', 'Service'), game: t('游戏主体', 'Game'),
      call: t('通话', 'Calls'), payment: t('独立支付', 'Payments'), download: t('下载', 'Downloads')
    };
    const kind = old ? old.template || 'service' : Object.hasOwn(kinds, template) ? template : 'service';
    const targets = (dns = false) => B.exits(draft, dns).filter(x => !dns || (x.id !== 'REJECT' && !x.empty && x.id !== 'follow'));
    const exits = targets(), dnsExits = targets(true);
    const defaults = key => {
      const call = key === 'call', pay = key === 'payment';
      return {
        name: key === 'service' ? '' : kinds[key],
        enabled: !call, strict: pay, match: call || pay ? 'exact' : 'suffix',
        exit: call ? 'DIRECT' : pay ? '' : group ? '_inherit' : child ? '' : 'PROXY',
        dns: call ? 'DIRECT' : 'follow'
      };
    };
    const initial = old || defaults(kind);
    const icon = key => ({game:'game', call:'voice', payment:'wallet', download:'download'})[key] || 'person';
    const pick = initial.inherit ? '_inherit' : initial.exit;
    const options = group ? [{id:'_inherit',name:t('继承 · ','Inherit · ') + B.exitName(draft,group.exit)}, ...exits] : exits;
    const title = child ? old ? t('编辑子组', 'Edit group') : t('新增子组', 'New group') :
      old ? t('编辑个人业务', 'Edit personal service') : t('新建个人业务', 'New personal service');
    const domains = 'maxlength="254" spellcheck="false" autocapitalize="none" inputmode="url"';
    const names = B.ruleLabels(rows);
    const service = group ? B.labels(cfg.groups).get(owner) : parent?.name || owner;
    const hint = (field, label) => '<div>' + field + '<small class="field-hint">' + label + '</small></div>';
    const fields = (child ? '<div class="bze-owner">' + esc(t('所属业务', 'Service')) + ' · <b>' + esc(service) + '</b></div>' : '') +
      input('Name', child ? t('子组名称', 'Group name') : t('业务名称', 'Service name'), initial.name || '', 'maxlength="256"' +
        (old && !old.name ? ' placeholder="' + esc(id) + '"' : '')) +
      '<div>' + input('Domain', t('目标域名', 'Domain'), initial.domain || '', domains + ' placeholder="app.example.com"') +
      '<small id="bzRange" class="field-hint"></small></div>' +
      select('Exit', creating ? t('业务默认出口','Default exit') : t('业务出口', 'Exit'), choices(options,pick),pick) +
      check('Enabled', child ? t('启用子组', 'Enable group') : t('启用业务', 'Enable service'), initial.enabled) +
      '<div id="bzImpact" class="bze-note" aria-live="polite" hidden></div>' +
      '<div id="bzPriorityAck" class="bze-note" hidden>' + check('OrderAck', t('确认提前匹配及顺序', 'Confirm earlier matching and order')) + '</div>' +
      '<div id="bzTemplateAck" hidden>' + check('Confirm', t('已核对出口和 DNS', 'I checked the exit and DNS'), old && old.confirmed) + '</div>';
    const optionsPanel = '<div id="bzOptions">' +
      pair(select('Template', t('类型', 'Type'), Object.entries(kinds), kind, !!old),creating ? iconField(icon(kind)) : '') +
      hint(select('Match', t('匹配范围', 'Match'), [['exact', t('精确域名', 'Exact domain')], ['suffix', t('域名及子域', 'Domain and subdomains')]], initial.match),
        t('不想包含子域时选精确域名。','Choose Exact domain to leave subdomains out.')) +
      hint(input('Exclude', t('排除域名（逗号分隔）', 'Excluded domains (comma-separated)'), (initial.exclude || []).join(', '), 'spellcheck="false" autocapitalize="none"'),
        t('让某些子域交给其他规则处理。','Let other rules handle these subdomains.')) +
      pair(hint(select('Layer', t('匹配阶段', 'Match stage'), [
        [9, t('常规匹配', 'Normal')], [6, t('在下载与加速前', 'Before downloads and acceleration')], [2, t('在广告前', 'Before ad blocking')]
      ], old ? layer(old) : 9),t('只有其他规则误拦时才提前。','Move up only if another rule interferes.')),
      hint(input('Priority', t('同阶段顺序', 'Order in stage'), old ? priority(old) : nextPriority(rows, parent),
        'type="number" min="0" max="65535" step="1" inputmode="numeric"'),
        t('范围重叠时，数字小的先匹配。','For overlaps, lower numbers go first.'))) +
      hint(select('Dns', t('子组 DNS','Group DNS'), choices(dnsExits, initial.dns, true), initial.dns),
        t('默认跟随出口。需要单独解析时才改。','Keep Follow exit unless DNS needs a separate route.')) +
      hint(check('Strict', t('固定单落地', 'Lock to one landing'), initial.strict),
        t('支付等需要固定出口时，只允许一个自建落地。','Require one self-hosted destination for payments or other sensitive traffic.')) + '</div>';
    const body = '<div class="bze" id="bzEditor" translate="no"><div id="bzFields">' + fields + '</div>' +
      '<div class="bze-note" id="bzRemoving" hidden></div>' + advanced(optionsPanel + B.dns.fields(dnsExits,domains) +
        (creating ? '' : B.identifiers(owner,old ? [old] : [],names))) +
      '<div id="bzAffected" class="bze-note" hidden>' +
      '<div id="bzScopes"></div>' + check('Revoke', t('撤销上列失效的精确例外', 'Revoke the invalidated exceptions listed above')) + '</div></div>';
    const foot = footer(old ? button('Delete', t('删除', 'Delete'), 'ghost danger-text') +
      button('Keep', t('返回编辑', 'Back'), 'ghost', 'hidden') : '') +
      (old ? button('DeleteConfirm', t('确认删除', 'Confirm deletion'), 'danger', 'hidden') : '');

    openModal(title, body, foot, () => {
      const root = $('bzEditor');
      const current = mount(draft);
      const edited = new Set();
      let removing = false;
      const dns = B.dns.bind(draft,old,current,read,redraw);
      function read() {
        const r = {fallback:'REJECT', ...old, id, owner, kind:'personal', name:text('bzName'), domain:norm(text('bzDomain')),
          match:text('bzMatch'), exit:text('bzExit'), dns:text('bzDns'), enabled:on('bzEnabled'),
          layer:Number(text('bzLayer')), priority:Number(text('bzPriority'))};
        if (!r.name && old && !old.name) delete r.name;
        if (creating || group && r.exit === '_inherit') {
          r.inherit = true;
          if (group) r.exit = group.exit;
        } else if (old?.inherit) delete r.inherit;
        const exclude = [...new Set(text('bzExclude').split(/[,，\s]+/).filter(Boolean).map(norm))];
        if (exclude.length) r.exclude = exclude;
        else delete r.exclude;
        if (on('bzStrict') || old?.strict) r.strict = on('bzStrict');
        const key = text('bzTemplate');
        if (key !== 'service' || old?.template) {
          r.template = key;
          r.confirmed = r.enabled && on('bzConfirm');
        }
        return r;
      }
      const earlier = r => r.enabled && r.layer !== 9 && (!old || !old.enabled || layer(old) !== r.layer ||
        priority(old) !== r.priority || ['match','domain','exit','dns'].some(k => old[k] !== r[k]) ||
        JSON.stringify(r.exclude || []) !== JSON.stringify(old.exclude || []));
      function redraw(e) {
        $('bzError').textContent = '';
        root.querySelectorAll('[aria-invalid]').forEach(el => el.removeAttribute('aria-invalid'));
        if (e) {
          const key = e.target.id;
          edited.add(key);
          if (key === 'bzTemplate' && !old) {
            const d = defaults(text(key));
            if (creating && !edited.has('bzIcon')) {
              $('bzIcon').value = icon(text(key));
              $('bzIcon').onchange();
            }
            for (const [k, v] of Object.entries(d)) {
              const field = 'bz' + k[0].toUpperCase() + k.slice(1);
              if (!edited.has(field)) $(field)[typeof v === 'boolean' ? 'checked' : 'value'] = v;
            }
          }
          if (!['bzName','bzIcon','bzOrderAck','bzConfirm','bzRevoke'].includes(key)) {
            $('bzOrderAck').checked = false;
            $('bzRevoke').checked = false;
            if (key !== 'bzLayer' && key !== 'bzPriority') $('bzConfirm').checked = false;
          }
        }
        const r = read();
        const call = r.template === 'call';
        $('bzMatch').disabled = call && (!old || old.match === 'exact');
        if ($('bzMatch').disabled) $('bzMatch').value = r.match = 'exact';
        $('bzRange').textContent = r.match === 'exact' ? t('仅此域名','Exact domain only') : t('包含子域名','Includes subdomains');
        show('TemplateAck', r.template && r.enabled);
        show('PriorityAck', earlier(r));
        const notes = [];
        if (group?.disabled) notes.push(t('所属业务已停用，子组设置暂不生效。','The service is disabled. Group settings are inactive.'));
        if (call && !r.enabled) notes.push(t('通话模板默认停用。填写精确域名并确认出口和 DNS 后可启用。', 'Calls start off. Enter an exact domain and confirm the exit and DNS to activate.'));
        if (r.strict) notes.push(t('固定单落地只允许同一自建节点，可经多个前置。', 'Use one self-hosted landing. Multiple front nodes are allowed.'));
        if (r.enabled && !group?.disabled) {
          const exit = exits.find(x => x.id === r.exit);
          if (r.exit === 'REJECT' || exit?.empty) notes.push(t('拒绝流量，DNS 不外发。', 'Traffic is rejected. DNS stays blocked.'));
          else if (exit && !exit.disabled) {
            const warning = B.dns.outageWarning(r.exit,r.dns) || dns.warning(r);
            if (warning) notes.push(t('线路故障时','Outage risk · ') + warning);
          }
        }
        if (group) notes.push(r.inherit ? t('继承业务默认出口。','The default exit is inherited.') :
          t('固定出口，不随业务默认值变更。','Pinned exit. Changes to the default do not affect it.'));
        else if (!creating) notes.push(t('未设置业务默认出口，子组各自固定。','No default exit set. Each group is pinned.'));
        if (r.enabled && r.layer !== 9) notes.push(r.layer === 2 ?
          t('提前到广告拦截之前。','This matches before ad blocking.') : t('提前到下载与加速之前。','This matches before downloads and acceleration.'));
        $('bzImpact').textContent = notes.join(' ');
        show('Impact', notes.length);
        if (!e || ['bzDomain','bzMatch','bzExclude','bzEnabled','bzTemplate'].includes(e.target.id))
          dns.render(removing ? null : r,removing);
        const revoke = affected(cfg, id, removing ? null : r);
        show('Affected', revoke.length);
        $('bzScopes').textContent = revoke.map(x => x.domain + ' · ' + x.source).join(' / ');
      }
      function nextRules(r) {
        return !r ? rows.filter(x => x.id !== id) : old ? rows.map(x => x.id === id ? r : x) : [...rows, r];
      }
      function commit(r) {
        if (!current()) return;
        // Match the canonical declaration returned by the next intent_get.
        // A successful save may be followed immediately by another editor.
        if (r && r !== old) {
          if (r.priority === 0) delete r.priority;
          if (!r.strict) delete r.strict;
          if (!r.confirmed) delete r.confirmed;
        }
        const rules = nextRules(r);
        const next = {...cfg,rules};
        if (!dns.apply(next,r)) return;
        const revoke = affected(cfg, id, r);
        if (revoke.length && !on('bzRevoke')) return fail(t('请先核对需要撤销的精确例外。', 'Review the exceptions to revoke first.'), 'Revoke');
        if (revoke.length) next.exceptions = cfg.exceptions.filter(e => !revoke.includes(e));
        if (!r && group && !rules.some(x => x.kind === 'personal' && x.owner === owner))
          next.groups = cfg.groups.filter(g => g.id !== owner);
        for (const k of ['groups','standalone','exceptions']) if (!next[k]?.length) delete next[k];
        if (creating) {
          const icon = text('bzIcon');
          if (!Object.hasOwn(B.icons,icon)) return fail(t('请选择图标。','Choose an icon.'),'Icon');
          draft.business = B.withGroup(next,{id:owner,name:r.name,icon,exit:r.exit});
        } else draft.business = next;
        closeModal();
        if (r && !old && !child) H.focusBusiness(owner);
        B.changed();
      }
      $('bzSave').onclick = () => {
        if (removing || !current()) return;
        const r = read();
        if ((!old || old.name || r.name) && !validName(r.name))
          return fail(t('请填写名称，最多 256 字节。', 'Enter a name of up to 256 bytes.'), 'Name');
        if (r.name && old?.name !== r.name && rows.some(x => x.kind === 'personal' && x.id !== id && x.name?.toLowerCase() === r.name.toLowerCase() &&
          (child ? x.owner === owner : H.businessParent(rows, x.owner)?.id === x.id)))
          return fail(t('名称已使用，请换一个。', 'This name is already in use.'), 'Name');
        if ((r.enabled || !r.template || text('bzDomain')) && !valid(r.domain))
          return fail(t('请输入完整域名。网址、路径和模板占位域名不可用。', 'Enter a full domain without a URL, path or template placeholder.'), 'Domain');
        const exclude = r.exclude || [];
        if (r.enabled && exclude.some(x => within(r.domain,x)))
          return fail(t('排除范围覆盖了整个目标。请移除排除项或停用此规则。', 'The exclusion covers the entire target. Remove it or disable this rule.'), 'Exclude');
        if (exclude.length > 32 || exclude.some(x => !valid(x) || !within(x,r.domain) && (r.enabled || !within(r.domain,x))))
          return fail(t('请填写目标范围内的有效排除域名，最多 32 个。', 'Use up to 32 valid exclusions within this domain.'), 'Exclude');
        if (!/^\d+$/.test(text('bzPriority')) || r.priority > 65535)
          return fail(t('顺序需为 0 至 65535 的整数。', 'Enter a whole number from 0 to 65535.'), 'Priority');
        if ((r.enabled || creating) && !targets().some(x => x.id === r.exit && !x.disabled))
          return fail(t('请选择可用出口。', 'Choose an available exit.'), 'Exit');
        if (r.enabled && r.dns !== 'follow' && !targets(true).some(x => x.id === r.dns && !x.disabled))
          return fail(t('独立 DNS 需要可用的非拒绝出口。', 'Independent DNS needs an available non-reject exit.'), 'Dns');
        if (r.enabled && r.strict && multipleLandings(draft, r.exit))
          return fail(t('请选择只有一个自建落地的出口。', 'Choose an exit with one self-hosted landing.'), 'Exit');
        const tie = clash(r, cfg);
        if (tie) return fail(t('同序重叠，出口或 DNS 不同。请调整顺序。', 'Same order and overlapping domains with different exits or DNS. Change the order.') + ' · ' + names.get(tie.id), 'Priority');
        if (r.enabled && r.template && !r.confirmed) return fail(t('启用模板前请核对出口和 DNS。', 'Check the exit and DNS before enabling this template.'), 'Confirm');
        if (earlier(r) && !on('bzOrderAck')) return fail(t('请确认提前匹配的影响。', 'Confirm the earlier match order.'), 'OrderAck');
        // An override-only edit must preserve even omitted optional rule fields.
        if (old && !edited.size) commit(old);
        else commit(r);
      };
      if (old) {
        function removeMode(value) {
          if (!current() || !dns.ready()) return;
          if (value && !child && rows.some(x => x.kind === 'personal' && x.owner === owner && x.id !== id))
            return fail(t('请先移除该业务的子组。', 'Remove this service’s groups first.'));
          removing = value;
          $('bzRevoke').checked = false;
          for (const key of ['Fields','Options','Save','Delete']) show(key, !removing);
          for (const key of ['Removing','DeleteConfirm','Keep']) show(key, removing);
          const last = group && !rows.some(x => x.kind === 'personal' && x.owner === owner && x.id !== id);
          $('bzRemoving').textContent = (last ?
            t('删除最后一个子组会同时移除此个人业务。','Deleting the last group also removes the personal service.') :
            t('要从草稿中删除此规则吗？', 'Remove this rule from the draft?')) + ' ' + names.get(old.id);
          redraw();
          show('Advanced', !removing || !$('bzDnsPanel').hidden);
          if (removing) $('bzAdvanced').open = true;
          $(removing ? 'bzKeep' : 'bzName').focus();
        }
        $('bzDelete').onclick = () => removeMode(true);
        $('bzKeep').onclick = () => removeMode(false);
        $('bzDeleteConfirm').onclick = () => {if (removing) commit(null);};
      }
      root.oninput = redraw;
      redraw();
    });
  };
})();
