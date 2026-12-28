/* SPDX-License-Identifier: GPL-3.0-or-later */
/* Saved configuration and a draft only. All decisions come from the backend. */
(function (H) {
  'use strict';
  const { $, S, esc } = H;
  const t = (zh,en) => window.HomeNetI18n.lang()==='en' ? en : zh;
  const layer = r => r.layer || ({personal:9,builtin:11,ad:5,accelerator:7,download:8})[r.kind];
  const normDomain = s => s.trim().toLowerCase().replace(/\.$/,'');
  const paused = (cfg,r) => r.kind==='personal' && cfg.groups?.some(g=>g.id===r.owner&&g.disabled);
  const active = (cfg,r) => r.enabled && !paused(cfg,r) && (r.kind!=='builtin'||r.fixed||cfg.preset!=='blank');
  const canEdit = () => H.api.isAuthed() && S.businessWrite!==false && !!S.draft?.business &&
    !S.readError && !S.staleDraft && !S.status?.pending_tx && !S.saving && !S.submitting && !H.taskRunning();
  function exits(d,dns=false,choice) {
    const list=[];
    const add=(id,name,disabled=false,empty=false)=>{
      if (dns && (empty||id==='REJECT')) return;
      list.push({id,name,disabled,empty});
    };
    const noBase=!!d&&!d.subs.length && !d.general.default_landing_pool;
    add('PROXY',t('日常代理','Daily proxy'),noBase);
    add('LOW_COST',t('成本优先','Low cost'),noBase&&!d.general.low_cost_pool);
    for (const id of ['AI','HQ_IP']) {
      const cfg=d?.sensitive[id.toLowerCase()];
      const empty=!!cfg?.fail_closed && !cfg.pools.length;
      add(id,(id==='AI'?t('AI 专用','AI'):t('高质量 IP','Premium IP'))+
        (empty?t(' · 空池拒绝',' · Empty, reject'):''),false,empty);
    }
    for (const p of d?.self_pools||[]) add('pool:'+p.id,t('落地池 · ','Pool · ')+(choice?choice(d.self_pools,p.id):p.label), !p.nodes.length);
    for (const x of d?.exit_groups||[]) add('exit:'+x.id,t('出口组 · ','Exit group · ')+(choice?choice(d.exit_groups,x.id):x.label||x.id), !x.members?.length);
    add('DIRECT',t('本地直连','Local direct'));
    add('REJECT',t('拒绝连接','Reject'));
    return list;
  }
  // References in different namespaces may legitimately share the same ID.
  function ruleName(d,id,scope) {
    if(!d)return id||'—';
    if(scope==='front'&&id?.startsWith('front:'))return t('跳过前置','Skip first hop')+' · '+(d.front_groups.find(g=>'front:'+g.id===id)?.label||id.slice(6));
    const name=d.business.rules.find(r=>r.id===id)?.name;
    return name&&name!==id?name+' ('+id+')':id||'—';
  }
  const exitLabels = d => new Map(exits(d).map(x=>[x.id,x.name]));
  function exitName(d,id,labels) {
    if (!id) return '—';
    return (labels?labels.get(id):exits(d).find(x=>x.id===id)?.name)||(id==='DIRECT_FIRST'?t('直连优先','Direct first'):id);
  }
  function resource(d,id) {
    const [type,key,...area] = id.split(':');
    const source=type==='sub'?d?.subs:type==='node'?d?.self_nodes:null;
    if(!source)return id;
    const name=source.find(x=>x.id===key)?.label||key;
    return (type==='sub'?t('订阅 ','Subscription '):t('节点 ','Node '))+[name,...area].join(' · ');
  }
  function path(d,p,strategy) {
    if (!p) return strategy? t('按策略选择','By policy')+' · '+strategy:'';
    return (p.front?resource(d,p.front):t('无前置','No first hop'))+' → '+resource(d,p.landing);
  }
  function decision(d,x,names,labels) {
    if (x.action==='unmatched') return t('业务声明未命中','No declared service matched');
    const hop=x.action==='reject'?(x.reason==='empty_sensitive'?t('空池拒绝','Empty pool, reject'):t('拒绝连接','Reject')):path(d,x.path,x.path_selection);
    const via=x.dns_source==='follow'?t('跟随','Follow'):t('独立','Independent');
    const dns=x.dns_allowed?[via,exitName(d,x.dns,labels),
      x.dns_source==='follow'?'':path(d,x.dns_path,x.dns_selection)].filter(Boolean).join(' · '):t('不外发','Blocked');
    const name=names?.[x.first];
    const first=typeof name==='string'&&name!==x.first?name+' ('+x.first+')':ruleName(d,x.first);
    return [t('首条','First')+' '+first,t('归属','Owner')+' '+ruleName(d,x.owner),
      [exitName(d,x.exit,labels),hop].filter((v,i,a)=>v&&a.indexOf(v)===i).join(' · '),'DNS '+dns].join(' / ');
  }
  const copy = {
    SUBGROUP_SHADOWED:['被更早的规则遮挡','Shadowed by an earlier rule'],
    PERMISSION_EXPANDED:['出口范围扩大或跳过前置','Wider exit scope or skipped first hop'],
    DEFAULT_SELECTION_CHANGED:['默认线路选择有变化','Default path selection changed'],
    OWNERSHIP_CHANGED:['业务归属改变','Service owner changed'],
    NEW_AD_BLOCK:['广告规则会误拦业务','Ad rule would block a service'],
    unsupported_order:['原调序不再适用，请恢复子组声明或在规则更新中单独评估撤回。','The current order change no longer applies. Restore the group settings or review removing the change in Rule updates.'],
    WITHDRAWAL_REQUIRED:['请先到规则更新中复核并撤回该子组已生效的精确例外。','Review and withdraw this group’s active exact exception in Rule updates first.'],
    UPSTREAM_TAKEOVER:['上游规则抢占业务','Upstream rule takes over a service'],
    EXCEPTION_RELEASED:['精确例外已解除','Exact exception removed'],
    FORCED_DENY_CONFLICT:['业务与强制拒绝冲突，请核对匹配范围或优先级。','A service conflicts with a forced rejection. Check the match or priority.'],
    PROVIDER_COVERAGE_UNKNOWN:['公共规则覆盖未核实，暂停切换','Public coverage unverified. Switch paused.'],
    COVERAGE_UNKNOWN:['覆盖范围未核实','Coverage unverified'],
    INVALID_EXCEPTION:['精确例外失效','Invalid exact exception'],
    RULE_TIE_CONFLICT:['同序规则的出口或 DNS 冲突','Conflicting exits or DNS at the same priority'],
    INVALID_FIXED_LANDING:['固定落地只允许一个自建落地节点','A fixed destination requires a single self-hosted node'],
    INVALID_EXIT:['出口不可用，请核对资源与回落方式','Check exit resources and fallback'],
    INVALID_DNS_EXIT:['独立 DNS 需要可用出口','Independent DNS needs a usable exit'],
    INVALID_TARGET:['检查域名和排除范围','Check domains and exclusions'],
    UNCONFIRMED_TEMPLATE:['请先填写并确认模板','Complete and confirm the template'],
    INVALID_BUSINESS_CONFIG:['请核对预设、分组与绑定','Check the preset, groups and bindings'],
    E_CONFLICT:['配置或引用已变化，请重新读取并复核','Configuration or references changed. Reload and review.'],
    E_DENIED:['只读权限，无法保存','Read-only access. Saving is unavailable.'],
    E_MALFORMED:['复核信息不完整，请重试','Incomplete review. Try again.'],
    E_TRANSPORT:['连接失败，请重试','Connection failed. Try again.']
  };
  const title = k => Object.hasOwn(copy,k)?t(...copy[k]):k;
  function error(e) {
    if(e.path==='business.rules.exclude')return t('排除的域名或子域没有其他规则接手。请补充对应的后缀规则，或撤销排除。','No rule covers the excluded branch. Add a suffix rule for it or undo the exclusion.');
    const k=e.errors?.[0]?.code||e.detail_code||e.code;
    if(k==='E_NOT_FOUND')return t('对象或方法不存在','Object or method not found')+(e.ref?' ('+e.ref+')':'')+' · '+k;
    return Object.hasOwn(copy,k)?title(k):[H.errText(e),e.path,k!==e.code?k:''].filter(Boolean).join(' · ');
  }
  const presets=()=>({balanced:t('日常均衡','Balanced'),dedicated:t('专线优先','Dedicated'),blank:t('空白起步','Blank')});
  function showReview(input,first,pages,initial) {
    const issues=pages.flatMap(x=>x.issues), changes=pages.flatMap(x=>x.changes);
    const info=first.business_review, before=S.saved, after=initial?before:input;
    const left=exitLabels(before),right=exitLabels(after);
    const section=(name,content,open,attr='')=>content?'<details class="brPart"'+attr+(open?' open':'')+'><summary>'+name+'</summary>'+content+'</details>':'';
    const row=(k,v)=>'<div class="brRow"><strong>'+esc(k)+'</strong><span>'+esc(v)+'</span></div>';
    const settings=initial?'':delta(before,input,left,right).map(([k,v])=>row(k,v)).join('');
    const issuesHtml=issues.map(i=>'<div class="brIssue '+(i.severity==='block'?'deny':'')+'"><b>'+
      esc(title(i.code))+'</b><div>'+esc([i.target&&ruleName(after,i.target,i.scope),i.by&&(i.code==='SUBGROUP_SHADOWED'?t('首条 ','First '):'')+(i.code==='PERMISSION_EXPANDED'||i.code==='DEFAULT_SELECTION_CHANGED'?exitName(after,i.by,right):ruleName(after,i.by)),i.probe].filter(Boolean).join(' · '))+'</div></div>').join('');
    const a=first.defaults_before,b=first.defaults_after;
    const defaults=[...new Set([...Object.keys(a),...Object.keys(b)])].filter(k=>a[k]!==b[k]);
    const defaultsHtml=defaults.map(k=>row(k,exitName(before,a[k],left)+' → '+exitName(after,b[k],right))).join('');
    const changesHtml=changes.map(c=>'<div class="brChange"><b>'+esc(c.after.domain)+'</b><div>'+
      t('已保存','Saved')+' · '+esc(decision(before,c.before,null,left))+'</div><div>'+
      t('候选','Draft')+' · '+esc(decision(after,c.after,null,right))+'</div></div>').join('');
    const preset=presets()[input.business.preset];
    let setup='';
    if(initial) {
      setup=input.type==='node'
        ? row(t('仅自建 · 默认落地池','Self-hosted only · Default pool'),input.label+' · '+input.region+' · '+input.fields.protocol)+
          '<p>'+t('无订阅。直接连接此节点，不回落到本地直连。','No subscription. Connect to this node without a first hop. No local direct fallback.')+'</p>'
        : row(t('订阅','Subscription'),input.label);
      const blocked=Object.keys(b).filter(k=>b[k]==='REJECT' && first.defaults_assigned?.[k] && first.defaults_assigned[k]!=='REJECT');
      if(blocked.length) {
        const labels=exitLabels();
        setup+=row(t('专用池未就绪，拒绝连接','Dedicated pool unavailable, connections blocked'),
          blocked.map(k=>(H.biz05.serviceName?.(k)||k)+' · '+(labels.get(first.defaults_assigned[k])||first.defaults_assigned[k])).join(', '));
      }
    }
    return '<div class="brSummary" translate="no"><b>'+esc(preset)+' · '+
      (info.blocked?t('暂不能保存','Save blocked'):initial?t('首次建档','First setup'):t('查看改动','Review changes'))+'</b>'+
      '<p>'+t('本次保存全部草稿。生效前还需另行确认。','Saves the entire draft. Applying it needs separate confirmation.')+'</p>'+
      '<div class="field-hint">'+t('比较已保存设置与候选配置。域名为本地规则样本，公共来源覆盖未核实。','Saved settings vs. draft. Local rule samples only. Public coverage unverified.')+'</div>'+
      setup+section(t('需留意','Attention')+' · '+issues.length,issuesHtml,true)+
      section(t('业务设置 · 已保存 → 草稿','Service settings · Saved → Draft'),settings,!issues.length,' data-biz-delta')+
      section(t('匹配变化','Match changes')+' · '+changes.length,changesHtml,!issues.length)+
      section(t('默认绑定','Default bindings')+' · '+defaults.length,defaultsHtml,false)+
      (!issues.length&&!changes.length&&!defaults.length?'<p>'+t('未发现业务匹配变化。','No changes to service matches found.')+'</p>':'')+
      (info.requires_permission&&!info.blocked?'<label class="brConsent"><input type="checkbox" id="brAllow"> '+t('单独授权上列出口放宽或跳过前置','Allow the listed wider exits or skipped first hops')+'</label>':'')+'</div>';
  }

  // Check all pages before offering any write. Do not carry an earlier
  // authorization across dialogs, login changes, retries or revisions.
  async function check({input,initial=false,saveOnly=false,current,back,proceed,invalid}) {
    const body=$('modalBody'), foot=$('modalFoot');
    const live=()=>body.isConnected && current();
    const btn=(id,text,primary=false)=>'<button type="button" id="'+id+'" class="btn'+(primary?' primary':'')+'">'+text+'</button>';
    const cancel=btn('brBack',t('返回修改','Back'));
    const failed=e=>{
      if(!live())return;
      if(e.code==='E_DENIED'){ S.businessWrite=false; H.render(); }
      const reload=e.code==='E_CONFLICT'||e.code==='E_SCHEMA_UNSUPPORTED';
      if(invalid && e.code==='E_VALIDATION' && !/^business\b/.test(e.path||'')) return invalid(e);
      const message=initial && e.code==='E_CONFLICT'
        ? t('首建结果尚未确认。请核对路由器上已有的配置、凭据及未登记的同名文件，先备份再重新读取。',
          'Setup could not be confirmed. Check existing settings, credentials and unregistered files with the same name on the router. Back up before reloading.')
        : error(e);
      body.innerHTML='<div class="notice red" role="alert" id="brError" translate="no">'+esc(message)+'</div>';
      foot.innerHTML=cancel+(e.code==='E_DENIED'?'':btn('brRetry',reload?t('重新读取','Reload'):t('重试','Retry'),true));
      $('brBack').onclick=back;
      if($('brRetry')) $('brRetry').onclick=()=>{
        if(!live())return;
        if(reload){ H.closeModal(); H.refreshAfterTask(initial?{}:{keepDraft:true}); }
        else check({input,initial,saveOnly,current,back,proceed,invalid});
      };
    };
    body.innerHTML='<div id="brChecking" role="status">'+t('正在检查改动…','Checking changes…')+'</div>';
    foot.innerHTML=cancel;
    $('brBack').onclick=back;
    const marker=$('brChecking');
    try {
      await H.pendingBusinessPreview?.();
      let first,limit=1;
      const pages=[];
      for (let offset=0;offset<limit;offset+=first.page_size) {
        if(!marker.isConnected||!live())return;
        const r=initial?await H.api.previewInitial(input,offset):await H.api.previewBusiness(input,offset);
        if(!marker.isConnected||!live())return;
        if(!initial&&(S.audit?.plan_mode==='controlled'||r.active_generation)&&(!r.active_generation||r.active_generation!==S.generation||S.audit?.plan_mode!=='controlled'))
          throw {code:'E_CONFLICT'};
        first ||= r;
        const b=r.business_review;
        limit=Math.max(first.issue_count,first.change_count);
        if(limit>8192 || r.offset!==offset || r.issue_count!==first.issue_count || r.change_count!==first.change_count ||
            b.fingerprint!==first.business_review.fingerprint || b.blocked!==first.business_review.blocked ||
            b.requires_permission!==first.business_review.requires_permission) throw {code:'E_MALFORMED'};
        pages.push(b);
        marker.textContent=t('已复核 ','Reviewed ')+Math.min(offset+r.page_size,limit)+' / '+limit;
      }
      const b=first.business_review;
      if (pages.some(p=>p.issues.some(i=>i.severity==='block'))!==b.blocked ||
          pages.some(p=>p.issues.some(i=>i.code==='PERMISSION_EXPANDED'))!==b.requires_permission) throw {code:'E_MALFORMED'};
      if(initial) {
        // The vault can predate the first intent. Check the ref after preview;
        // the server binds the vault digest again at confirmation.
        const refs=await H.api.query('secret_list');
        if(!marker.isConnected||!live())return;
        if(refs.items.some(s=>s.ref===input.ref)) throw {code:'E_CONFLICT'};
      }
      const send=()=>{
        if(!live()||b.blocked||S.businessWrite===false||b.requires_permission&&!$('brAllow')?.checked)return;
        proceed({mode:'confirm',fingerprint:b.fingerprint,changes:true,permission:b.requires_permission},failed);
      };
      // No second prompt for non-policy changes in Check & apply.
      if(!initial&&!saveOnly&&!first.change_count&&!first.issue_count&&!H.diffCount(input.business,S.saved.business)
        && !H.diffCount(first.defaults_before,first.defaults_after) && !changedServices(S.saved,input).length) return send();
      body.innerHTML=showReview(input,first,pages,initial);
      body.scrollTop=0;
      foot.innerHTML=cancel+(b.blocked?'':btn('brConfirm',saveOnly?t('确认保存','Save draft'):t('确认保存并检查','Save and check'),true));
      $('brBack').onclick=back;
      if(b.blocked)return;
      const confirm=$('brConfirm');
      confirm.disabled=b.requires_permission;
      if(b.requires_permission) $('brAllow').onchange=()=>{confirm.disabled=!$('brAllow').checked;};
      confirm.onclick=()=>{if(!confirm.disabled){if(!initial)confirm.disabled=true;send();}};
    } catch(e) { if(marker.isConnected) failed(e); }
  }

  function setup() {
    return '<div class="field" translate="no"><label class="field-label" for="brPreset">'+t('业务预设','Service preset')+'</label>'+
      '<select class="input" id="brPreset">'+Object.entries(presets()).map(([v,name])=>'<option value="'+v+'">'+name+'</option>').join('')+
      '</select><div class="field-hint">'+t('专线优先在敏感池为空时拒绝连接。空白起步不加载默认业务。','Dedicated blocks sensitive services with empty pools. Blank omits default services.')+'</div></div>';
  }
  function initialReview(input,done) {
    const body=$('modalBody'),foot=$('modalFoot'),draft=S.draft;
    const form=[...body.childNodes],actions=[...foot.childNodes];
    const current=()=>body.isConnected&&S.draft===draft;
    check({input,initial:true,current,back(){body.replaceChildren(...form);foot.replaceChildren(...actions);},
      proceed(approval,failed) {
        H.withSave('brConfirm',async alive=>{
          await H.api.createIntent(input,approval);
          if(alive()&&current())await done();
        },failed);
      }});
  }
  function changedServices(before,after) {
    const ids=d=>[...Object.keys(d.service_routes||{}),...Object.keys(d.general?.disabled_rules||{})];
    return [...new Set([...ids(before),...ids(after)])].filter(id=>!id.startsWith('@') &&
      (before.service_routes?.[id]!==after.service_routes?.[id] ||
       !!before.general?.disabled_rules?.[id]!==!!after.general?.disabled_rules?.[id]));
  }
  function delta(before,after,left,right) {
    const x=before?.business,y=after?.business;
    if(!x||!y)return [];
    left ||= exitLabels(before);
    right ||= exitLabels(after);
    const rows=[];
    if(x.preset!==y.preset)rows.push([t('业务预设','Service preset'),presets()[x.preset]+' → '+presets()[y.preset]]);
    // Bound the local settings summary per category. Backend match and
    // permission rows above always include all pages, even for long lists.
    function changes(key,label,identity,describe) {
      const index=cfg=>new Map((cfg[key]||[]).map(item=>[identity(item),item]));
      const a=index(x),b=index(y);
      let count=0;
      const limit=12;
      for(const id of new Set([...a.keys(),...b.keys()])){
        const prev=a.get(id),next=b.get(id);
        if(!H.diffCount(prev,next))continue;
        if(++count>limit)continue;
        const old=prev&&describe(prev,left),fresh=next&&describe(next,right);
        const detail=!prev?t('新增','Added')+' · '+fresh:!next?t('移除','Removed')+' · '+old:
          old===fresh?t('设置已修改','Settings changed'):old+' → '+fresh;
        rows.push([label+' · '+id,detail]);
      }
      if(count>limit)rows.push([label,'+'+(count-limit)+' · '+t('其余设置请在业务页核对','Check remaining settings on the services page')]);
    }
    const target=(labels,id)=>labels.has(id)?labels.get(id)+(/^(pool|exit):/.test(id)?' ('+id+')':''):id;
    // A manual exit may match the preset today. Show the mode itself, even
    // if no route changes or a saved choice is temporarily inactive.
    for(const id of changedServices(before,after)){
      const off=d=>!!d.general?.disabled_rules?.[id], exit=d=>d.service_routes?.[id];
      const describe=(d,labels)=>{
        const name=target(labels,exit(d));
        if(off(d))return t('不单独分流','No separate route')+(name?t(' · 保留指定出口 · ',' · Choice retained · ')+name:'');
        return name?t('手动指定出口 · ','Manual exit · ')+name:t('跟随预设','Use preset');
      };
      rows.push([H.biz05.serviceName?.(id)||id,describe(before,left)+' → '+describe(after,right)]);
    }
    const icons=H.biz05.icons;
    changes('groups',t('个人业务','Personal service'),g=>g.id,(g,labels)=>
      [g.name,g.disabled?t('整组停用','Service disabled'):t('业务启用','Service enabled'),
        t('图标','Icon')+' '+(icons?.[g.icon]||g.icon),t('默认出口','Default exit')+' '+target(labels,g.exit)].join(' · '));
    changes('rules',t('业务规则','Service rule'),r=>r.id,(r,labels)=>[
      r.name,r.owner,!r.enabled&&t('已停用','Disabled'),r.match==='suffix'?t('后缀','Suffix'):t('精确','Exact'),r.domain,
      r.kind==='personal'&&(r.inherit?t('继承','Inherited'):t('固定','Pinned')),target(labels,r.exit),
      r.dns==='follow'?t('DNS 跟随','DNS follows'):t('独立 DNS ','Independent DNS ')+target(labels,r.dns),
      r.strict&&t('固定落地','Locked landing'),layer(r)+' / '+(r.priority||0),
      r.exclude?.length&&t('排除 ','Exclude ')+r.exclude.join(', ')
    ].filter(Boolean).join(' · '));
    const domain=d=>normDomain(d.domain);
    changes('standalone',t('精确域名独立 DNS','Exact domain DNS'),domain,(d,labels)=>target(labels,d.exit));
    changes('exceptions',t('精确例外','Exact exception'),e=>domain(e)+' · '+e.source,e=>e.owner);
    return rows;
  }
  H.biz05={t,layer,normDomain,paused,active,exits,error,title,exitName,ruleName,delta,check,setup,initialReview,canEdit,decision,
    preview:(view,offset=0)=>H.api.previewBusiness(view,offset),
    changed(){H.render();},
    review(){if(canEdit())H.openApplyModal('save');}
  };
})(window.HomeNetUI);
