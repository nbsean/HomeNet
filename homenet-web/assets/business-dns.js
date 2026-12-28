/* SPDX-License-Identifier: GPL-3.0-or-later */
/* DNS overrides are keyed by domain, not by the rule being edited. */
(function (H) {
  'use strict';
  const { $, esc } = H, B = H.biz05, { t } = B;
  const { input, select, pair, button, choices, text, fail, show } = B.form;
  const norm = B.normDomain;
  const within = (s, root) => s === root || s.endsWith('.' + root);
  const valid = s => s.length <= 253 && s.includes('.') && /[a-z]/.test(s.split('.').pop()) &&
    !/(^|\.)tpl-[^.]+\.example$/.test(s) &&
    s.split('.').every(x => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(x));
  const matches = (r, name) => {
    if (!r?.enabled) return false;
    const d = norm(name), root = norm(r.domain);
    return (d === root || r.match === 'suffix' && within(d,root)) &&
      !(r.exclude || []).some(x => within(d,norm(x)));
  };
  B.matches = matches;

  // Keep edits local to this dialog, including removals awaiting confirmation.
  // A remaining rule can still need a DNS override outside the new scope.
  function records(cfg, old) {
    const original = new Map((cfg.standalone || []).map(d => [norm(d.domain),d]));
    let pending = new Map(original);
    const other = cfg.rules.filter(x => x !== old && x.enabled &&
      (x.kind !== 'builtin' || x.fixed || cfg.preset !== 'blank'));
    function entries(rule) {
      const rows = [];
      for (const [domain, value] of pending) {
        const prior = original.get(domain), here = matches(rule,domain);
        if (!here && value === prior && !matches(old,domain)) continue;
        const orphan = value && !here && !other.some(x => matches(x,domain));
        rows.push({domain, value, prior, here, orphan});
      }
      return rows;
    }
    function remove(domain) {
      if (original.has(domain)) pending.set(domain,null);
      else pending.delete(domain);
    }
    return {
      entries, remove, has:domain => pending.has(domain),
      checkpoint() {
        const edits = new Map(pending);
        return () => {pending = edits;};
      },
      put(domain,exit) {
        const prior = original.get(domain);
        pending.set(domain, prior?.exit === exit ? prior : {domain,exit});
      },
      restore(domain) {pending.set(domain,original.get(domain));},
      list:() => [...pending.values()].filter(Boolean)
    };
  }
  function fields(exits, attrs) {
    return '<div id="bzDnsPanel" class="bze-note"><b>' + t('精确域名独立 DNS','Exact domain DNS') + '</b><div>' +
      t('只想让一个完整域名单独解析时才添加。删除后按规则解析。规则明确拒绝时 DNS 不外发，线路故障时独立 DNS 仍可能外发。',
        'Add only if one exact domain needs its own DNS route. Removal restores rule DNS. Explicit rejection blocks DNS. Independent DNS queries may still go out during an outage.') +
      '</div><div id="bzDnsRows" tabindex="-1"></div><div id="bzDnsForm">' +
      pair(input('DnsDomain',t('完整域名','Exact domain'),'',attrs),
        select('DnsExit',t('解析出口','DNS exit'),choices(exits,''),'')) +
      '<div class="bze-flags">' + button('DnsAdd',t('添加独立 DNS','Add DNS override'),'sm') +
      button('DnsCancel',t('取消编辑','Cancel edit'),'ghost sm','hidden') + '</div></div></div>';
  }
  function bind(draft, old, current, read, notify) {
    const data = records(draft.business,old), rows = $('bzDnsRows');
    const domain = $('bzDnsDomain'), target = $('bzDnsExit');
    const add = t('添加独立 DNS','Add DNS override');
    let editing = '', removing = false, undo;
    const pending = () => editing || domain.value.trim() || target.value;
    const action = (name,id,label) => '<button type="button" class="btn ghost sm" data-dns-' + name +
      '="' + esc(id) + '">' + label + '</button>';
    const exitNames = new Map(B.exits(draft).map(x => [x.id,x.name]));
    function render(rule, deleting) {
      if (deleting && !removing) undo = data.checkpoint();
      if (!deleting && removing) undo();
      removing = deleting;
      const list = data.entries(rule);
      show('DnsPanel', !deleting || list.length);
      show('DnsForm', !deleting);
      rows.innerHTML = list.map(({domain:id,value,prior,here,orphan}) => {
        const state = !value ? t('待删除','Will remove') : orphan ? t('无规则匹配，请删除或调整范围','Unmatched. Remove or adjust scope.') :
          !here ? t('其他规则仍覆盖','Still covered by another rule') : '';
        const name = (value || prior).exit;
        return '<div><b>' + esc(id) + '</b> · ' + esc(exitNames.get(name) || name) +
          (state ? ' · ' + state : '') + '<div class="bze-flags">' +
          (value && here ? action('edit',id,t('修改','Edit')) : '') +
          (value ? action('remove',id,t('删除','Remove')) : '') +
          (prior && value !== prior ? action('restore',id,t('恢复','Restore')) : '') + '</div></div>';
      }).join('');
    }
    function reset() {
      editing = domain.value = target.value = '';
      domain.readOnly = false;
      $('bzDnsAdd').textContent = add;
      show('DnsCancel',false);
    }
    function changed() {
      reset();
      notify();
      rows.focus({preventScroll:true});
    }
    const finish = () => fail(t('请先添加、更新或取消正在编辑的独立 DNS。','Add, update or cancel the DNS edit first.'),'DnsDomain');
    $('bzDnsForm').oninput = e => {
      e.stopPropagation();
      $('bzError').textContent = '';
      show('DnsCancel',!!pending());
    };
    $('bzDnsCancel').onclick = () => {if (current()) {reset(); notify(); domain.focus();}};
    rows.onclick = e => {
      const btn = e.target.closest('button');
      if (!btn || !current()) return;
      if (pending()) return finish();
      const {dnsEdit, dnsRemove, dnsRestore} = btn.dataset;
      if (dnsEdit) {
        editing = domain.value = dnsEdit;
        domain.readOnly = true;
        target.value = data.entries(read()).find(x => x.domain === dnsEdit).value.exit;
        $('bzDnsAdd').textContent = t('更新独立 DNS','Update DNS override');
        show('DnsCancel',true);
        target.focus();
      } else {
        if (dnsRemove) data.remove(dnsRemove);
        else data.restore(dnsRestore);
        changed();
      }
    };
    $('bzDnsAdd').onclick = () => {
      if (removing || !current()) return;
      const id = norm(domain.value), exit = text('bzDnsExit');
      if (!valid(id) || !matches(read(),id))
        return fail(t('请填写当前启用范围内、未排除的完整域名。','Enter an exact, non-excluded domain in the enabled scope.'),'DnsDomain');
      if (editing !== id && data.has(id))
        return fail(t('域名已有记录，请修改或恢复原项。','Edit or restore the existing entry.'),'DnsDomain');
      if (!B.exits(draft,true).some(x => x.id === exit && !x.disabled))
        return fail(t('独立 DNS 需要可用的非拒绝出口。','Independent DNS needs an available non-reject exit.'),'DnsExit');
      if (!editing && data.list().length >= 256)
        return fail(t('独立 DNS 已达上限。','DNS override limit reached.'),'DnsDomain');
      data.put(id,exit);
      changed();
    };
    function apply(next, rule) {
      if (pending()) return finish();
      const lost = data.entries(rule).find(x => x.orphan);
      if (lost) return fail(t('请先处理失去匹配规则的独立 DNS','Resolve this unmatched DNS override first') + ' · ' + lost.domain,'DnsRows');
      const list = data.list();
      if (list.length > 256) return fail(t('独立 DNS 已达上限。','DNS override limit reached.'),'DnsRows');
      if (list.length || next.standalone) next.standalone = list;
      return true;
    }
    const warning = r => data.list().some(d => d.exit !== r.exit && matches(r,d.domain)) &&
      t('精确域名的独立 DNS 仍可能外发。','An exact DNS override may still send queries.');
    return {render, apply, warning, ready:() => !pending() || finish()};
  }
  const outageWarning = (exit,dns) => dns && dns !== 'follow' && dns !== exit &&
    t('独立 DNS 仍可能外发。敏感业务建议跟随出口。',
      'Independent DNS queries may still go out. For sensitive services, use Follow exit.');
  B.dns = {norm, within, valid, records, fields, bind, outageWarning};
})(window.HomeNetUI);
