/* SPDX-License-Identifier: GPL-3.0-or-later */
(function (H) {
  'use strict';
  const { $, S, esc, toast } = H, B = H.biz05, { t } = B;
  const text = id => $(id).value.trim();
  const on = id => $(id).checked;
  const show = (key, visible) => { $('bz' + key).hidden = !visible; };
  const validName = name => name && !/[\x00-\x1f\x7f-\x9f]/.test(name) && new TextEncoder().encode(name).length <= 256;
  const option = (v, name, pick, disabled) => '<option value="' + esc(v) + '"' +
    (String(v) === String(pick) ? ' selected' : '') + (disabled ? ' disabled' : '') + '>' + esc(name) + '</option>';
  const field = (label, control) => '<label><span class="field-label">' + esc(label) + '</span>' + control + '</label>';
  const advanced = controls => '<details id="bzAdvanced"><summary>' + t('高级选项','Advanced options') +
    '</summary><div class="bze">' + controls + '</div></details>';
  const input = (key, label, value, attr = '') => field(label, '<input class="input" id="bz' + key +
    '" value="' + esc(value) + '" autocomplete="off" ' + attr + '>');
  const select = (key, label, list, pick, locked) => field(label, '<select class="select" id="bz' + key + '"' +
    (locked ? ' disabled' : '') + '>' + list.map(x => option(x[0], x[1], pick, x[2])).join('') + '</select>');
  const check = (key, label, checked) => '<label class="bze-tick"><input id="bz' + key + '" type="checkbox"' +
    (checked ? ' checked' : '') + '><span>' + esc(label) + '</span></label>';
  const pair = (a, b) => '<div class="bze-pair">' + a + b + '</div>';
  const button = (key, label, cls, attrs = '') => '<button type="button" id="bz' + key + '" class="btn ' + cls + '" ' + attrs + '>' + esc(label) + '</button>';
  const iconField = pick => '<div class="bze-flags"><span id="bzIconPreview">' + B.icon(pick) +
    '</span>' + select('Icon', t('图标','Icon'), Object.entries(B.icons), pick) + '</div>';
  const footer = buttons => '<div id="bzError" class="field-err" role="alert" tabindex="-1" translate="no"></div>' +
    (buttons || '') + button('Cancel', t('取消', 'Cancel'), '', 'data-close') + button('Save', t('加入草稿', 'Add to draft'), 'primary');
  function choices(items, value, dns) {
    const list = dns ? [['follow', t('跟随出口', 'Follow exit')]] : [['', t('选择出口', 'Choose an exit'), true]];
    for (const item of items) list.push([item.id, item.name, item.disabled]);
    if (!list.some(x => x[0] === value)) list.push([value, t('不可用', 'Unavailable') + ' · ' + value, true]);
    return list;
  }
  function fail(message, key) {
    $('bzError').textContent = message;
    const el = key && $('bz' + key);
    if (el) {
      const panel = el.closest('details');
      if (panel) panel.open = true;
      el.setAttribute('aria-invalid', 'true');
    }
    (el || $('bzError')).focus();
  }
  const stale = () => t('草稿已变更，请关闭后重新打开。', 'The draft changed. Close and reopen the editor.');
  const unavailable = () => t('当前无法编辑业务。', 'Service editing is unavailable.');
  function mount(draft) {
    const root = $('bzEditor'), cfg = draft.business, snapshot = JSON.stringify(cfg);
    const session = H.api.planSession(), stamp = H.api.savedStamp();
    root.closest('.modal-card').classList.add('bze-dialog');
    if ($('bzIcon')) $('bzIcon').onchange = () => { $('bzIconPreview').innerHTML = B.icon(text('bzIcon')); };
    return () => {
      if (!root.isConnected) return false;
      if (!B.canEdit() || H.api.planSession() !== session) return fail(unavailable());
      if (draft !== S.draft || cfg !== draft.business || snapshot !== JSON.stringify(cfg) ||
        H.api.savedStamp() !== stamp) return fail(stale());
      return true;
    };
  }
  B.form = {text, on, show, validName, input, select, check, pair, button, advanced, iconField, footer, choices, fail, stale, unavailable, mount};

  // Text only. Use a distinguishing slice of the real IDs, never row numbers.
  B.labels = items => {
    const labels = new Map(), duplicates = new Map();
    for (const {id,name} of items) labels.set(id,name || id);
    for (const [id,label] of labels) {
      const key = label.trim().replace(/\s+/g,' ').toLowerCase();
      if (!duplicates.has(key)) duplicates.set(key,[]);
      duplicates.get(key).push(id);
    }
    for (const ids of duplicates.values()) {
      if (ids.length < 2) continue;
      let hints = ids;
      for (let skip = 0; ids.every(id => id.length > skip); skip++) {
        const parts = ids.map(id => id.slice(-5-skip, skip ? -skip : undefined));
        if (new Set(parts).size !== ids.length) continue;
        hints = parts.map((part,i) => (part.length + skip < ids[i].length ? '…' : '') + part + (skip ? '…' : ''));
        break;
      }
      ids.forEach((id,i) => {
        if (labels.get(id) !== id) labels.set(id, labels.get(id) + ' · ' + hints[i]);
      });
    }
    return labels;
  };
  B.ruleLabels = rows => B.labels(rows.filter(r => r.kind === 'personal'));
  B.identifiers = (owner,rows,names) => {
    const line = (name,id) => '<div>' + esc(name) + ' · <code>' + esc(id) + '</code></div>';
    return '<details class="bzIds"><summary tabindex="0">' + t('完整标识','Full IDs') + '</summary>' +
      line(t('业务','Service'),owner) + rows.map(r => line(names.get(r.id) === r.id ?
        t('子组','Group') : names.get(r.id),r.id)).join('') + '</details>';
  };

  // A matching name or exit is never an instruction to inherit.
  function members(cfg, id) {
    return cfg.rules.filter(r => r.kind === 'personal' && r.owner === id && r.inherit);
  }
  function withGroup(cfg, group, follow, overrides) {
    const groups = cfg.groups || [];
    const next = {...cfg, groups:groups.some(x => x.id === group.id) ?
      groups.map(x => x.id === group.id ? group : x) : [...groups, group]};
    if (!follow) return next;
    const inherited = new Set(members(cfg, group.id));
    next.rules = cfg.rules.map(r => inherited.has(r) ?
      {...r, exit:group.exit, dns:follow.has(r.id) ? 'follow' : r.dns} : r);
    if (overrides.size) next.standalone = cfg.standalone.map(d =>
      overrides.has(d.domain) ? {...d, exit:group.exit} : d);
    return next;
  }
  B.withGroup = withGroup;

  H.editBusinessGroup = function (id) {
    if (!id) return H.openBusinessEditor();
    if (!B.canEdit()) return toast(unavailable());
    const draft = S.draft, cfg = draft.business, group = B.group(draft,id);
    const rows = cfg.rules.filter(r => r.kind === 'personal' && r.owner === id);
    if (!rows.length) return toast(stale());
    const inherited = members(cfg,id);
    const owned = new Set(rows.map(r=>r.id));
    const grants = (cfg.exceptions || []).filter(e=>owned.has(e.owner));
    const overrides = (cfg.standalone || []).filter(d => inherited.some(r => B.matches(r,d.domain)));
    const exits = B.exits(draft);
    const labels = new Map(exits.map(x=>[x.id,x.name]));
    const exitName = key => B.exitName(draft,key,labels);
    const names = B.ruleLabels(cfg.rules);
    const title = r => names.get(r.id);
    const name = group?.name || H.businessParent(rows,id)?.name || id;
    const affected = rows.map(r => title(r) + ' · ' +
      (r.inherit ? t('继承','Inherited') : t('固定','Fixed')) + ' · ' + exitName(r.exit) +
      ' · DNS ' + (r.dns === 'follow' ? t('跟随','Follow') : exitName(r.dns)));
    const list = inherited.filter(r => r.dns !== 'follow');
    const body = '<div class="bze" id="bzEditor" translate="no">' +
      input('Name',t('业务名称','Service name'),name,'maxlength="256"') +
      select('Exit',t('业务默认出口','Default exit'),choices(exits,group?.exit || ''),group?.exit || '') +
      check('Enabled',t('启用业务','Enable service'),!group?.disabled) +
      '<div id="bzPaused" class="bze-note" hidden>' +
      t('停用后所有子组暂停，保留各自开关、出口和 DNS 设置。已登记的修正请先到规则更新中撤回。','All groups pause. Their switches, exits and DNS settings are kept. Withdraw active corrections in Rule updates first.') +
      (grants.length ? '<br>'+grants.map(e=>esc(e.domain+' · '+e.source)).join('<br>')+
        check('Revoke',t('撤销上述精确例外，重新启用时不恢复','Revoke these exact exceptions. Enabling again will not restore them.')) : '')+'</div>' +
      '<div class="bze-note" id="bzBlocked" hidden>' + t('拒绝流量，DNS 不外发。','Traffic is rejected. DNS stays blocked.') + '</div>' +
      '<div class="bze-note">' + t('只有选择继承的子组随默认出口变更。独立 DNS 默认保留。','Only inherited groups follow the default exit. Independent DNS stays unchanged.') +
      '<br>' + t('子组','Groups') + ' · ' + rows.slice(0,3).map(r=>esc(title(r))).join(' / ') + (rows.length>3?' +'+(rows.length-3):'') + '</div>' +
      advanced(iconField(group?.icon || 'person') +
      '<div class="bze-note">' + t('当前设置','Current settings') + '<br>' + affected.map(esc).join('<br>') + '</div>' +
      list.map((r,i) => check('Follow'+i,title(r) + ' · ' + t('DNS 改为跟随出口','Make DNS follow the exit'))).join('') +
      (overrides.length ? '<div class="bze-note">' + t('精确域名 DNS 对所有命中生效，勾选后改用本次新出口，仍保持独立。','Exact DNS affects all matches. Checked domains use this new exit and stay independent.') +
        overrides.map((d,i) => check('Sync'+i,d.domain + ' · ' + exitName(d.exit))).join('') + '</div>' : '') +
      B.identifiers(id,rows,names)) + '</div>';
    H.openModal(t('编辑个人业务','Edit personal service'),body,footer(),() => {
      const current = mount(draft);
      $('bzEnabled').onchange = () => {
        show('Paused',!on('bzEnabled'));
        if (grants.length) $('bzRevoke').checked = false;
      };
      $('bzEnabled').onchange();
      function update() {
        const exit = text('bzExit');
        const selected = exits.find(x => x.id === exit);
        const blocked = selected?.empty || exit === 'REJECT';
        show('Blocked',blocked);
        const allowed = exit !== group?.exit && selected && !selected.disabled && !blocked;
        overrides.forEach((d,i) => {
          const box = $('bzSync'+i);
          box.checked = false;
          box.disabled = !allowed;
        });
      }
      $('bzExit').onchange = update;
      update();
      $('bzSave').onclick = () => {
        if (!current()) return;
        const name = text('bzName'), exit = text('bzExit'), icon = text('bzIcon');
        if (!validName(name)) return fail(t('请填写名称，最多 256 字节。','Enter a name of up to 256 bytes.'),'Name');
        if (!Object.hasOwn(B.icons,icon)) return fail(t('请选择图标。','Choose an icon.'),'Icon');
        if (!B.exits(draft).some(x => x.id === exit && !x.disabled))
          return fail(t('请选择可用出口。','Choose an available exit.'),'Exit');
        const sync = overrides.filter((d,i) => on('bzSync'+i));
        if (sync.length && !B.exits(draft,true).some(x => x.id === exit && !x.disabled))
          return fail(t('独立 DNS 需要可用的非拒绝出口。','Independent DNS needs an available non-reject exit.'),'Exit');
        const parent = {id,name,exit,icon};
        if (!on('bzEnabled')) parent.disabled = true;
        const next = withGroup(cfg,parent, new Set(list.filter((r,i) => on('bzFollow'+i)).map(r => r.id)),
          new Set(sync.map(d => d.domain)));
        if (parent.disabled && grants.length) {
          if (!on('bzRevoke')) return fail(t('请先核对需要撤销的精确例外。','Review the exceptions to revoke first.'),'Revoke');
          next.exceptions = cfg.exceptions.filter(e=>!owned.has(e.owner));
          if (!next.exceptions.length) delete next.exceptions;
        }
        for (const r of next.rules) {
          if (r.kind !== 'personal' || r.owner !== id) continue;
          if (r.inherit && r.enabled && r.strict && B.multiple(draft,exit))
            return fail(t('请选择只有一个自建落地的出口。','Choose an exit with one self-hosted landing.') + ' · ' + title(r),'Exit');
          if (B.clash(r,next))
            return fail(t('子组出现同序冲突，请先调整顺序。','Adjust overlapping groups at the same priority first.') + ' · ' + title(r),'Exit');
        }
        draft.business = next;
        H.closeModal();
        B.changed();
      };
    });
  };
})(window.HomeNetUI);
