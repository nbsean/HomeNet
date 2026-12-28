/* SPDX-License-Identifier: GPL-3.0-or-later */
// A single in-tab return point. Keep only the selected rules and identity.
// Every return starts at page one, without a receipt, consent or challenge.
(function(H){
  'use strict';
  const {S,$,esc,savedPlan}=H,{t}=H.biz05;
  let held;
  function forget(){held=null;$('pkResume')?.remove();}
  function current(reg){
    if(!held)return;
    if(held.session!==H.api.planSession()||reg&&(reg.head!==held.head||reg.active_generation!==held.generation||
        H.api.savedStamp()!==held.stamp))forget();
    if(held&&S.planAdmin&&!S.readError)return held;
  }
  function remember(reg,candidate,proposal,domain,owner){
    // A different file in the single local slot can be explored, but it
    // cannot take over the return point before a successful explicit save.
    if(current(reg)&&held.candidate!==candidate)return false;
    held={session:H.api.planSession(),stamp:H.api.savedStamp(),head:reg.head,
      generation:reg.active_generation,candidate,proposal,domain,owner};
    return true;
  }
  savedPlan.service=(owner,domain='')=>savedPlan.open(true,false,false,{owner,domain});
  savedPlan.returnLink=()=>current()?'<button class="btn sm" id="pkResume">'+t('返回候选复核','Return to candidate')+'</button>':'';
  savedPlan.resume=()=>{if(current())return savedPlan.open(true,false,false,{resume:true});};

  function domainField(selection){
    const label=t('按域名核对抢占与精确例外','Check overrides and exceptions by domain');
    return '<div class="brChange"><label for="pkDomain">'+label+'</label>'+
      '<input class="input" id="pkDomain" autocomplete="off" autocapitalize="none" spellcheck="false" maxlength="254" value="'+esc(selection?.domain)+'">'+
      '<div id="pkMessage" role="status"></div><button class="btn sm" id="pkLookup">'+t('核对域名','Check domain')+'</button></div>';
  }
  function bindDomain(check){
    const input=$('pkDomain'),button=$('pkLookup');
    if(!input)return;
    input.onkeydown=e=>{
      if(e.key==='Enter'&&!e.isComposing&&e.keyCode!==229){e.preventDefault();button.click();}
    };
    button.onclick=()=>{
      const name=input.value.trim().toLowerCase().replace(/\.$/,'');
      if(!H.validHost(name)||!/\.[^.]*[a-z][^.]*$/.test(name)||name.includes(':')){
        $('pkMessage').textContent=t('请输入完整域名，不含通配符或 IP。','Enter a full domain without wildcards or IP addresses.');
        input.focus();return;
      }
      return check(name);
    };
  }

  // Only link authoritative rule IDs. A renamed or missing draft row may
  // never silently redirect to another group with the same display name.
  function location(owner,business){
    if(!owner)return;
    if(owner.startsWith('rule:')){
      const rule=S.draft&&H.personalRows(S.draft).find(x=>'rule:'+x.id===owner);
      if(rule&&(!business||rule.owner===business))return [rule.owner,rule.id];
    }else if(owner.endsWith('_domain')){
      const id=owner.slice(0,-7);
      if(window.HomeNetServiceData.serviceCatalog.some(([,ids])=>ids.includes(id)))return ['',id];
    }
  }
  savedPlan.affected=x=>{
    const h=x?.before?.traffic;
    if(!h||h.unknown)return '';
    if(['business','service','fixed'].includes(h.kind))return location(h.source,h.owner)?h.source:'';
    if(['ad','download','accelerator'].includes(h.kind)&&h.hidden&&!h.hidden.includes(',')&&location(h.hidden))return h.hidden;
    return '';
  };
  function links(x){
    const hidden=[x.after.traffic,x.after.dns].flatMap(h=>h.hidden?.split(',')||[]);
    const owners=[...new Set(hidden)].filter(id=>location(id));
    return owners.map(owner=>{
      const name=esc(savedPlan.source(owner)),text=t('定位业务','Locate service');
      return '<button class="btn sm" data-pk-owner="'+esc(owner)+'" data-pk-domain="'+esc(x.domain)+
        '" aria-label="'+text+' · '+name+'">'+text+'</button>'+(owners.length>1?'<small>'+name+'</small>':'');
    }).join('');
  }
  function bindLinks(save){
    for(const button of $('modalBody').querySelectorAll('[data-pk-owner]')){
      button.onclick=()=>{
        const {pkOwner,pkDomain}=button.dataset;
        const row=location(pkOwner);
        if(!row||!save(pkOwner,pkDomain))return H.toast(t('请先核对候选与业务版本。','Check the candidate and service versions first.'));
        H.closeModal();
        H.focusBusiness(...row);
        if(S.route==='biz')H.render();else document.querySelector('[data-tab="biz"]').click();
      };
    }
  }
  // Only point queries carry configured path evidence. Use the exact
  // same two-lane detail view as Overview; never consult the editing draft.
  function details(c){
    const x=c.query,raw=x.uncorrected||x.before_reorder;
    const incomplete=!c.evidence?.every(x=>x?.verified_domain_stream===true);
    const show=(label,hit,paths=c.configured_paths)=>H.lookupDecision(label,hit,S.saved,paths,
      incomplete||!!(hit.traffic.unknown||hit.dns.unknown));
    return '<details class="brPart"><summary>'+t('两路配置路径与断联策略','Configured paths and failure policies')+'</summary>'+
      show(t('登记索引','Registered index'),x.before,{...c.configured_paths,...c.prior_configured_paths})+
      (raw?show(t('未纠正','Uncorrected'),raw):'')+show(t('目标 · 尚未切换','Proposed · not applied'),x.after)+'</details>';
  }
  H.updateContext={forget,current,remember,domainField,bindDomain,links,bindLinks,details};
})(window.HomeNetUI);
