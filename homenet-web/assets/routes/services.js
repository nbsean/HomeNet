/* SPDX-License-Identifier: GPL-3.0-or-later */
  // MetaCubeX geosite directory. Service assignments are stored in the intent draft.
  const { serviceCatalog, brands } = window.HomeNetServiceData;
  const serviceTitles = {...window.HomeNetMessages.serviceTitles,'apple-cn':'Apple 中国','apple-update':'Apple 更新','win-update':'Windows 更新','google-play':'Google Play','google-gemini':'Gemini','github-copilot':'GitHub Copilot'};
  // Static provider rows survive independently of the nine preset owners.
  const streamServices = {youtube:'YOUTUBE',netflix:'NETFLIX',spotify:'STREAM'};
  const staticServices = {...streamServices,microsoft:'DIRECT_FIRST',bilibili:'DIRECT',
    'apple-cn':'DIRECT_FIRST','apple-update':'LOW_COST','win-update':'LOW_COST'};
  const omitted = (d,id) => d.general.rule_profile==='minimal' && Object.hasOwn(streamServices,id);
  H.serviceOmitted=omitted;
  function element(tag, cls, txt) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (txt) n.textContent = txt;
    return n;
  }
  function button(txt, fn) {
    const b = element('button', 'btn ghost sm', txt);
    b.type = 'button';
    b.onclick = fn;
    return b;
  }

  const off=(d,k)=>d.general.disabled_rules?.[k]===true;
  function toggleRule(g,k,enabled){
    if(!enabled)(g.disabled_rules||={})[k]=true;
    else if(g.disabled_rules){delete g.disabled_rules[k];if(!Object.keys(g.disabled_rules).length)delete g.disabled_rules;}
  }
  const offOption=(d,k)=>hasCap('rule_switches')?'<option value="OFF"'+(off(d,k)?' selected':'')+'>'+(k.startsWith('@')?'不启用':'不单独分流（按默认规则走）')+'</option>':'';
  const serviceName = id => Object.hasOwn(serviceTitles,id) ? serviceTitles[id] : id;

  // Inspect reports both services and non-assignable sources. Use the entire
  // row, including peers that already agree with the proposed target.
  function wholeService(d,r,row) {
    if (!hasCap('service_routes') || d.business?.preset==='blank' || r.dns_target ||
        row.limited || row.matches?.length!==1) return;
    const {service:id,peer,full}=row.matches[0];
    if (!id || peer || !full || off(d,id) || omitted(d,id)) return;
    if (serviceCatalog.some(([,ids])=>ids.includes(id))) return id;
  }
  // Only IDs and the service draft go to the read-only Go planner.
  async function servicePlan(d, target, routes, parent = '', edited=[]) {
    if(d.business?.preset==='blank')throw new Error('服务接管检查不可用');
    // Send only preset and actual overrides. PlanServices supplies the
    // static owners, including the optional business providers.
    const plan = { business:true, target, routes:{...defaults(d), ...routes}, parent, profile: d.general.rule_profile || 'standard',
      pools: d.self_pools.map(p => p.id) };
    if(pathsEnabled()){
     const ids=(d.exit_groups||[]).map(g=>g.id);
     if(target.startsWith('exit:')&&!ids.includes(target.slice(5)))ids.push(target.slice(5));
     if(ids.length)plan.exits=ids;
    }
    const disabled={...d.general.disabled_rules};
    for(const k of [parent,...edited])delete disabled[k];
    if(Object.keys(disabled).length)plan.disabled=disabled;
    const result = await H.api.query('service_rules', { plan }, { silent: true });
    if (!result?.conflicts || !result.take) throw new Error('服务接管检查不可用');
    return result;
  }
  function mountServices(key, client) {
    const d = S.draft;
    if (!client && (!hasCap('service_routes') || d.business?.preset==='blank')) return () => {};
    const preset = serviceBases(d);
    const base = (id) => preset[id] || '';
    const owner = (id) => off(d,id)?'':d.service_routes[id] || base(id);
    const label = (t) => client ? ruleLabel(t === key ? '回家' : '本机直连') :
      t===key&&key.startsWith('exit:')?$('pathLabel').value.trim()||ruleLabel('自定义出口组'):
      t === 'pool:' ? $('poolLabel').value.trim() || ruleLabel('新落地池') : t ? ruleTargetText(d, t, ruleLabel) : ruleLabel('默认规则');
    const title = id=>ruleLabel(serviceName(id));
    const catalog = serviceCatalog;
    const container = client ? client.root : $('modalBody');
    const section = element('div', 'field svc-section');
    const pending = new Map();
    // A fork changes only the selected binding. Keep already edited service
    // selections visible until the user explicitly undoes or saves them.
    const scope = client ? null : $('lnScope');
    if (scope) scope.addEventListener('change', () => {
      if (scope.value !== 'all' && pending.size) {
        scope.value='all';
        toast(lt('请先保存或撤销服务勾选，再单独复制。','Save or undo your service selections before copying.'));
      }
      section.inert = scope.value !== 'all';
    });

    const effective = id => client ? (client.ids.has(id) ? key : 'DIRECT') : pending.has(id) ? pending.get(id) : owner(id);
    const selected = id => effective(id) === key;
    const common = [
      ['AI', ['openai', 'anthropic', 'google-gemini', 'github-copilot', 'cursor', 'xai']],
      ['影音', ['youtube', 'netflix', 'spotify', 'bilibili', 'apple-music', 'tiktok']],
      ['通讯', ['telegram', 'discord', 'twitter']],
      ['平台与支付', ['microsoft', 'apple', 'google', 'github', 'paypal', 'onedrive']],
      ['游戏', ['steam', 'epicgames', 'nintendo']],
    ];
    const enabled = id => client || !omitted(d,id);
    const all = catalog.flatMap(([, ids]) => ids).filter(enabled);
    const commonIds = new Set(common.flatMap(([, ids]) => ids));
    const summaries = [];
    const settings = element('details');
    const summary = element('summary');
    const pool = key.startsWith('pool:'),exit=key.startsWith('exit:');
    const describe = () => {
      summary.textContent = exit?ruleLabel('出口顺序 · ')+ruleLabel($('pathFail').selectedOptions[0].textContent):pool
        ? ruleLabel('成员与策略  ·  ') + ruleLabel(document.querySelector('#poolStrategy').selectedOptions[0].textContent)
        : ruleLabel('全部落地池失效时  →  ') + ruleLabel(document.querySelector('#useReject').checked ? '直接拒绝' : '改走代理出口');
    };
    if (!client) {
      settings.append(summary, ...container.childNodes);
      container.append(settings);
      settings.open = true;
      settings.onchange = describe;
      describe();
    }
    container.append(section);
    const headline = element('strong', 'field-label');
    const tree = element('div');
    const note = element('div', 'field-hint change-note');
    note.setAttribute('translate','no');
    note.setAttribute('aria-live', 'polite');
    if (!client) $('modalFoot').prepend(note);
    const tools = element('div', 'svc-tools');
    tools.append(headline);
    section.append(tools);
    if (pool)
      section.append(
        element('div', 'field-hint', '直接分给此池的服务只用池内节点，全池失效时跳过原组的回落或拒绝设置。'),
      );
    const exceptions = element('div', 'svc-exceptions');
    const saveButton = document.querySelector(exit?'#pathSave':pool ? '#poolSave' : '#useSave');
    note.before(exceptions);
    section.append(tree);
    if (!client) saveButton.addEventListener('click', () => {
      queueMicrotask(() => {
        if (settings.querySelector('.field-err:not([style*="display: none"])')) settings.open = true;
      });
    });
    function setOwner(id, value) {
      if (value === owner(id)) pending.delete(id);
      else pending.set(id, value);
    }
    function toggle(id, on) {
      if (client) { if (on) client.ids.add(id); else client.ids.delete(id); return; }
      if (on === selected(id)) return;
      if (!on && owner(id) !== key) {
        pending.delete(id);
        return;
      }
      setOwner(id, on ? key : base(id) === key ? 'PROXY' : base(id));
    }
    const current = element('div', 'field-hint');
    tree.append(current);
    const more = element('details');
    const search = element('input', 'input');
    search.type = 'search';
    search.placeholder = '查找服务名称';
    search.setAttribute('aria-label', '查找更多服务');
    const categoryFilter = element('select', 'select');
    categoryFilter.setAttribute('aria-label', '更多服务分类');
    categoryFilter.add(new Option('所有分类', ''));
    for (const [name] of catalog) categoryFilter.add(new Option(name, name));
    const results = element('div');
    let offset = 0;
    function renderMore() {
      if (!more.open) return;
      results.replaceChildren();
      const query = search.value.trim().toLowerCase();
      const ids = catalog
        .filter(([name]) => !categoryFilter.value || name === categoryFilter.value)
        .flatMap(([, items]) => items)
        .filter(id => enabled(id) && (query || categoryFilter.value || !commonIds.has(id)) && (id + ' ' + title(id)).toLowerCase().includes(query));
      const page = ids.slice(offset, offset + 10);
      results.append(
        element(
          'div',
          'field-hint',
          ids.length ? offset + 1 + '–' + (offset + page.length) + ' / ' + ids.length : '没有匹配的扩展服务',
        ),
      );
      for (const id of page) {
        const row = element('div', 'item-row'),
          field = element('label', 'check-pill'),
          box = element('input');
        box.type = 'checkbox';
        box.checked = selected(id);
        box.dataset.service = id;
        box.onchange = () => {
          toggle(id, box.checked);
          refresh();
        };
        field.append(box, document.createTextNode(title(id)));
        row.append(field, element('span', 'item-meta', label(effective(id))));
        results.append(row);
      }
      if (offset)
        results.append(
          button('上一页', () => {
            offset -= 10;
            renderMore();
          }),
        );
      if (offset + 10 < ids.length)
        results.append(
          button('下一页', () => {
            offset += 10;
            renderMore();
          }),
        );
    }
    search.oninput = categoryFilter.onchange = () => {
      offset = 0;
      renderMore();
    };
    more.ontoggle = renderMore;
    more.append(element('summary', '', '更多服务'), search, categoryFilter, results);
    let checkVersion = 0;
    async function checkExceptions() {
      const version = ++checkVersion;
      exceptions.replaceChildren();
      const routes = { ...d.service_routes };
      for (const [id, to] of pending) {
        if (to) routes[id] = to;
        else delete routes[id];
      }
      // Opening the editor must never block a strategy-only change.
      saveButton.disabled = pending.size > 0;
      if (!pending.size && !Object.values({...preset,...routes}).includes(key)) return;
      try {
        const plan = await servicePlan(d,key,routes,'',pending.keys());
        if (version !== checkVersion || !exceptions.isConnected) return;
        saveButton.disabled = false;
        const children = Object.entries(plan.conflicts);
        if (!children.length) return;
        const names = children.map(([id, parent]) =>
          title(parent) + ' 下的 ' + title(id) + ' → ' + label(effective(id)));
        const take = button('一并接管 ' + children.length + ' 项', () => {
          for (const [id, value] of Object.entries(plan.take)) setOwner(id, value);
          refresh();
        });
        exceptions.append(element('span', '', '保存时保留例外 · ' + names.join('、')), take);
      } catch (_) {
        if (version !== checkVersion || !exceptions.isConnected) return;
        exceptions.append('服务接管检查失败', button('重试', checkExceptions));
      }
    }
    function refresh() {
      const active = all.filter(selected);
      const extras = active.filter((id) => !commonIds.has(id));
      current.replaceChildren();
      if (extras.length) {
        current.append(document.createTextNode('其他已选 '));
        const showSelected = (limit) => {
          for (const id of extras.slice(0, limit))
            current.append(
              button(title(id) + ' ×', () => {
                toggle(id, false);
                refresh();
              }),
            );
          if (extras.length > limit)
            current.append(
              button('展开其余 ' + (extras.length - limit) + ' 项', () => {
                current.replaceChildren();
                showSelected(extras.length);
              }),
            );
        };
        showSelected(6);
      }
      renderMore();
      for (const s of summaries) {
        const n = s.ids.filter(selected).length;
        s.box.checked = n === s.ids.length;
        s.box.indeterminate = n > 0 && n < s.ids.length;
        s.count.textContent = n + ' / ' + s.ids.length;
        for (const [id, box] of s.rows) {
          box.checked = selected(id);
          box.parentElement.title = title(id) + ' · ' + label(effective(id));
        }
      }
      headline.textContent = lt('适用服务　已选 ' + active.length + ' 项', 'Services selected: ' + active.length);
      if (client) { client.update(); return; }
      undo.hidden = !pending.size;
      checkExceptions();
      const moves = [...pending].filter(([id, to]) => to === key && owner(id) &&
        (d.service_routes[id] || ['AI', 'HQ_IP'].includes(owner(id))));
      saveButton.textContent = moves.length ? '接管并加入草稿' : '加入草稿';
      const change = ([id,to]) => title(id) + lt('：',': ') + label(owner(id)) + ' → ' + label(to);
      const changes = [...pending].slice(0, 2).map(change);
      note.replaceChildren();
      if (changes.length) {
        note.append(lt('待保存 ' + pending.size + ' 项 · ', 'Pending: ' + pending.size + ' · ') + changes.join(lt('；','; ')));
        if (pending.size > 2) {
          const detail = element('details');
          detail.append(element('summary', '', lt('查看其余 ' + (pending.size - 2) + ' 项','Show remaining: ' + (pending.size - 2))));
          for (const item of [...pending].slice(2)) detail.append(element('div', '', change(item)));
          note.append(detail);
        }
      }
    }
    for (const [category, items] of common) {
      const ids = items.filter(id => all.includes(id));
      if (!ids.length) continue;
      const group = element('div', 'quick'),
        head = element('label', 'category'),
        check = element('input');
      check.type = 'checkbox';
      check.dataset.group = category;
      check.setAttribute('aria-label', lt('全选' + category, 'Select all ' + ruleLabel(category)));
      const count = element('small');
      head.append(check, document.createTextNode(' ' + category), count);
      const choices = element('div', 'choices'),
        rows = new Map();
      for (const id of ids) {
        const field = element('label', 'check-pill'),
          box = element('input');
        box.type = 'checkbox';
        box.dataset.service = id;
        box.onchange = () => {
          toggle(id, box.checked);
          refresh();
        };
        const short = {
          'google-gemini': 'Gemini',
          'github-copilot': 'Copilot',
          twitter: 'X',
          steam: 'Steam',
          epicgames: 'Epic Games',
          nintendo: 'Nintendo',
          tiktok: 'TikTok',
          discord: 'Discord',
          cursor: 'Cursor',
        };
        const logo = element('img', 'brand-icon');
        logo.src = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(brands[id]);
        logo.alt = '';
        logo.classList.toggle(
          'mono',
          [
            'openai',
            'anthropic',
            'github-copilot',
            'cursor',
            'xai',
            'twitter',
            'apple',
            'github',
            'epicgames',
            'tiktok',
          ].includes(id),
        );
        field.append(box, logo, element('span', 'brand-name-label', short[id] || title(id)));
        choices.append(field);
        rows.set(id, box);
      }
      summaries.push({ ids, box: check, count, rows });
      check.onchange = () => {
        for (const id of ids) toggle(id, check.checked);
        refresh();
      };
      group.append(head, choices);
      tree.append(group);
    }
    const undo = button('撤销勾选', () => {
      pending.clear();
      refresh();
    });
    const reset = button('恢复本组默认', () => {
      for (const id of all) if (selected(id) || base(id) === key) setOwner(id, base(id));
      refresh();
    });
    if (client) tools.append(button('清空选择', () => { client.ids.clear(); refresh(); }));
    else tools.append(undo, reset);
    tree.append(more);
    refresh();
    return (finalKey, destination=d) => {
      for (const [id, value] of pending) {
        const to = value === 'pool:' ? finalKey : value;
        toggleRule(destination.general,id,true);
        if (to === base(id)) delete destination.service_routes[id];
        else destination.service_routes[id] = to;
      }
    };
  }
