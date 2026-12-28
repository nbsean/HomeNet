/* SPDX-License-Identifier: GPL-3.0-or-later */
(function(H){
  'use strict';
  const {S,$,esc,mark}=H,t=(...x)=>H.biz05.t(...x);
  const tab=k=>document.querySelector('[data-tab="'+k+'"]').click();
  H.homeDoc=(n=H.dirtyCount())=>n?S.draft:S.saved;
  H.docLabel=n=>'<div class="card-sub" translate="no">'+(n?t('本页个人草稿','Local draft'):t('已保存设置','Saved settings'))+
    t(' · 配置关系，未实测',' · Configuration, not measured')+'</div>';
  H.personalRows=d=>(d.business?.rules||[]).filter(r=>r.kind==='personal');
  function business(owner,id){
    H.focusBusiness(owner,id);
    if(S.route==='biz')H.render();else tab('biz');
  }
  H.serviceTile=(d,name,exit,owner,r,id)=>{
    const [,path,fail]=exit?H.routePath(d,exit):[];
    const group=r&&H.biz05.group(d,owner);
    const art=H.biz05.icon(group?.icon||r?.template||'catalog',id);
    if(group&&group.name!==name)name=group.name+' · '+name;
    const off=r&&(!r.enabled||group?.disabled),route=off?t('已停用','Disabled'):H.biz05.exitName(d,exit)||t('按规则','Policy');
    return '<details translate="no"><summary class="homeSvc"><b>'+art+'<span>'+esc(name)+'</span></b>'+
      '<span>'+esc(route)+'</span><small>'+esc(off?'—':fail||t('按规则','Policy'))+' ▾</small></summary>'+
      '<div class="servicePath">'+esc([r?.domain||id,!off&&path].filter(Boolean).join(' · '))+
      '<button class="btn sm" data-svc="'+esc(id||r.id)+'" data-owner="'+esc(owner||'')+'">'+t('查看业务','View service')+'</button></div></details>';
  };
  H.attention=(au,d)=>{
    const issues=[];
    if(S.status.pending_tx)issues.push(['recoveryCard',t('有待恢复的事务','Recovery pending')]);
    else if(S.audit?.intent_drift||S.audit?.not_applied)issues.push(['review',t('已保存设置待核对','Review saved changes')]);
    if(au.fail||au.warn||au.error)issues.push(['audit',au.error?t('审计结果不可用','Audit unavailable'):
      t('安全审计待核对','Review audit')+' · '+(au.fail+au.warn)]);
    if(S.status.oom_known&&S.status.oom_count)issues.push(['maintMore',t('有内存溢出记录','Out-of-memory events')+' · '+S.status.oom_count]);
    if(d?.sensitive&&H.biz05.exits(d).some(e=>e.empty))
      issues.push(['useList',t('专用池为空 · 失效即拒绝','Empty protected pool · reject on failure')]);
    return '<section class="card"><h2 class="card-title">'+mark('check')+t('需要留意','Needs attention')+'</h2>'+
      (issues.map(([id,title])=>'<button class="homeAction" data-issue="'+id+'">'+esc(title)+' ›</button>').join('')||
      '<p class="card-sub">'+t('当前记录中没有待处理项','No outstanding items in this snapshot')+'</p>')+'</section>';
  };
  function resources(d){
    return [['sources','cloud',t('上游订阅','Subscriptions'),d.subs],['routesNodesMore','server',t('自建节点','Self-hosted nodes'),d.self_nodes],
      ['frontCard','entry',t('前置组','First-hop groups'),d.front_groups],['poolList','routes',t('落地池','Landing pools'),d.self_pools],
      ['pathPanel','world',t('出口组','Exit groups'),d.exit_groups],['personal','biz',t('个人业务','My services'),new Set(H.personalRows(d).map(x=>x.owner))],
      ['ruleDetails','list',t('自定义规则','Custom rules'),d.custom_rules]];
  }
  function visit(id){if(id==='personal')business();else H.jumpTo(id);}
  H.homeLinks=n=>{
    const d=H.homeDoc(n);
    $('summaryTools').innerHTML=H.docLabel(n)+'<div id="railLinks">'+resources(d).map(([id,icon,name,list])=>
      '<button type="button" '+(id==='personal'?'data-personal':'data-short="'+id+'"')+'>'+mark(icon)+'<span>'+name+'</span><small>'+(list?.length??list?.size??0)+'</small></button>').join('')+'</div>';
    $('railLinks').querySelector('[data-personal]').onclick=()=>{business();};
    for(const btn of document.querySelectorAll('[data-svc]'))btn.onclick=()=>business(btn.dataset.owner,btn.dataset.svc);
    for(const btn of document.querySelectorAll('[data-issue]'))btn.onclick=()=>{
      if(btn.dataset.issue==='review')return S.audit.plan_mode==='controlled'?H.savedPlan.open():H.openApplyModal();
      if(btn.dataset.issue!=='audit')return H.jumpTo(btn.dataset.issue);
      if(!S.auditOpen)$('btnToggleAudit').click();
      $('btnToggleAudit')?.scrollIntoView({block:'center'});
    };
    H.bindHome(d);
  };
  H.quickItems=(box,input,modal,d=H.homeDoc())=>{
    const filter=(input?.value||'').trim().toLowerCase();
    const entries=modal?[]:H.personalRows(d).filter(r=>r.domain).map(r=>[r.name||r.id,r.domain,()=>{input.value=r.domain;input.oninput();input.focus();},true]);
    if(modal){
      for(const [id,label] of Object.entries(H.tabLabels))entries.push([t(...label),id,()=>tab(id)]);
      if(filter){
        entries.push([t('版本历史','Version history'),'history',H.versions.open]);
        for(const [id,,name] of resources(d))entries.push([name,id,()=>visit(id)]);
        for(const g of d.business?.groups||[])entries.push([g.name,g.id,()=>business(g.id),false,'',g.icon]);
        for(const r of H.personalRows(d))entries.push([r.name||r.id,'rule:'+r.id,()=>business(r.owner,r.id),false,r.owner,H.biz05.group(d,r.owner)?.icon||r.template||'person']);
        for(const [id,name] of H.assignedServices(d,'catalog'))entries.push([name,id,()=>business('',id),false,'','catalog']);
        const exits=H.biz05.exits(d).slice();
        for(const [kind,rows] of [['front',d.front_groups],['node',d.self_nodes],['sub',d.subs]])
          for(const g of rows||[])exits.push({id:kind+':'+g.id,name:g.label||g.id});
        for(const {id,name} of exits)entries.push([name,id,()=>H.lineInfo(S.draft||d,id)]);
      }
    }
    const exact=([name,id])=>[name,id,id.replace(/^rule:/,'')].some(s=>s.toLowerCase()===filter);
    const list=entries.filter(([name,id,,,owner])=>!filter||[name,id,owner].join(' ').toLowerCase().includes(filter))
      .sort((a,b)=>Number(exact(b))-Number(exact(a))).slice(0,modal?24:4);
    box.dataset.exact=String(!!(modal&&filter&&list.length&&exact(list[0])));
    box.innerHTML=list.map(([name,id,,fill,,icon])=>'<button type="button">'+(icon?H.biz05.icon(icon,icon==='catalog'?id:undefined):modal?mark(fill?'search':'entry'):'')+esc(name)+(modal?'<small>'+esc(filter?id:'›')+'</small>':'')+'</button>').join('');
    const buttons=[...box.children];
    buttons.forEach((b,i)=>{
      b.onclick=()=>{const [,,go,fill]=list[i];if(!fill)H.closeModal();go();};
      b.onkeydown=e=>{
        if(e.key==='ArrowDown'||e.key==='ArrowUp'){
          e.preventDefault();(buttons[i+(e.key==='ArrowDown'?1:-1)]||input)?.focus();
        }
      };
    });
  };
  H.quickLinks=()=>{
    if(!$('fastLookup')){
      $('prefs').insertAdjacentHTML('beforebegin','<button class="btn sm fast" id="fastLookup" translate="no" aria-keyshortcuts="Control+k"></button><button class="btn sm fast" id="fastHealth" translate="no"></button>');
      $('fastLookup').onclick=H.lookup;
      $('fastHealth').onclick=()=>{if(!$('modalHost').firstChild)H.diagnose();};
    }
    function action(id,icon,label){
      const b=$(id);
      b.hidden=!S.saved||!!S.readError||!S.planAdmin||!H.hasCap('network_review');
      if(b.getAttribute('aria-label')===label)return;
      b.setAttribute('aria-label',label);b.innerHTML=mark(icon)+'<span>'+label+'</span>';
    }
    action('fastLookup','search',t('分流查询','Search'));
    action('fastHealth','status',t('网络诊断','Diagnostics'));
  };
  document.addEventListener('keydown',e=>{
    if(!e.isComposing&&e.keyCode!==229&&(e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='k'&&!e.altKey&&
      !$('modalHost').firstChild&&!$('authHost').firstChild&&!e.target.closest?.('input,textarea,select,[contenteditable]')&&S.saved){
      e.preventDefault();H.lookup();
    }
  });
})(window.HomeNetUI);
