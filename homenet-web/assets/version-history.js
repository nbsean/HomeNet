/* SPDX-License-Identifier: GPL-3.0-or-later */
// A secondary view of System. Only the button starts a read. No approval
// or preview body survives leaving this page or choosing a different row.
(function(H){
  'use strict';
  const {S,$,esc}=H,{t}=H.biz05;
  let listing;
  const reset=()=>{listing=null;};
  const title=mode=>mode==='list'?t('版本历史','Version history'):
    mode==='history'?t('恢复历史版本','Restore historical version'):t('回退上一代','Restore previous version');
  function link(tool=false){
    if(!H.hasCap('public_tasks'))return '';
    return '<button data-versions type="button"'+(tool?' class="btn"':'')+
      (S.versions?' aria-current="page"':'')+'>'+title('list')+'</button>';
  }
  function open(){
    H.closeModal();
    reset();
    if(!S.versions){
      try{history.pushState(history.state,'','#/inbound?history');}catch(_){ /* LuCI srcdoc */ }
      S.route='inbound';S.versions=true;
      window.scrollTo(0,0);
    }
    H.render();
    if($('versionRows')&&H.savedPlan.ready())H.savedPlan.open(false,false,'list');
  }
  function page(){
    const why=S.audit?.plan_mode==='ordinary'?t('普通配置请在维护页核对快照。','For unmanaged settings, check snapshots in Maintenance.'):
      H.savedPlan.unavailable();
    $('pageTitle').textContent=title('list');
    $('viewHost').innerHTML='<section class="card"><div class="card-head"><h2 class="card-title">'+H.mark('restore')+title('list')+'</h2>'+
      '<button class="btn sm" data-versions '+(why?'disabled':'')+'>'+t('重新读取','Read again')+'</button></div>'+
      '<div id="versionRows" class="row-list" tabindex="-1" translate="no"><div class="card-sub">'+
      (why||t('请主动读取本机版本。','Read local versions to continue.'))+'</div></div></section>'+H.previous.card(true);
    H.previous.bind();
    if(!why&&listing?.session===H.api.planSession()&&listing.reg.active_generation===S.generation&&listing.stamp===H.api.savedStamp())rows();
    else reset();
  }
  function row(id,label,description,action=''){
    return '<div class="item-row"><div class="item-main"><div class="item-title">'+label+'</div>'+
      (id?'<div class="item-meta mono">'+esc(id)+'</div>':'')+
      '<div class="item-meta">'+esc(description)+'</div></div>'+action+'</div>';
  }
  // Keep only the identity that the user actually saw. Preview must prove it again.
  function display(reg,h,p,must,digest){
    const list=$('versionRows'),entries=h.history;
    must(list&&S.versions&&Array.isArray(entries)&&entries.length<=1&&p.head===reg.head&&h.head===reg.head&&
      (!p.active_generation||p.active_generation===reg.active_generation)&&
      (!h.active_generation||h.active_generation===reg.active_generation),'E_CONFLICT');
    const prior=p.predecessor,branch=entries[0];
    for(const x of [prior,branch])if(x)must(x.generation_id&&digest(x.index));
    const entry=x=>x&&({generation_id:x.generation_id,original_generation_id:x.original_generation_id,index:x.index,
      state:x.state,reason:x.reason,rebuild_required:x.rebuild_required});
    // Session-only listing. No policies, drafts, previews or challenges.
    const {head,active_generation,original_generation_id,saved_revision,saved_differs}=reg;
    listing={session:H.api.planSession(),stamp:H.api.savedStamp(),prior:entry(prior),branch:entry(branch),
      reg:{head,active_generation,original_generation_id,saved_revision,saved_differs},
      canPreview:!!prior&&p.after?.generation_id===prior.generation_id,state:p.state,
      reason:p.before?.reason||p.after?.reason||p.reason};
    H.closeModal();
    rows();
    $('versionRows').focus({preventScroll:true});
  }
  function rows(){
    const {reg,prior,branch,canPreview}=listing,reason=H.previous.reason;
    const saved=t('已保存','Saved')+' #'+reg.saved_revision+(reg.saved_differs?t(' · 尚未生效',' · Not applied'):t(' · 与登记一致',' · Matches registration'));
    const origin=x=>x.original_generation_id?t(' · 来源 ',' · Origin ')+x.original_generation_id:'';
    function button(id,text){
      return '<button class="btn sm" id="'+id+'">'+text+'</button>';
    }
    const independent=branch?.state==='needs_review';
    $('versionRows').innerHTML=row(reg.active_generation,t('当前登记','Registered'),saved+origin(reg),
      reg.saved_differs?button('historySaved',t('复核个人设置','Review saved settings')):'')+
      row(prior?.generation_id,t('上一代','Previous version'),
        (listing.state==='reviewable'&&canPreview?t('可重新复核','Ready for review'):reason(listing))+(prior?origin(prior):''),
        canPreview?button('historyPrevious',t('预览回退','Preview rollback')):'')+
      row(branch?.generation_id,t('独立历史','Independent history'),
        !branch?t('暂无独立历史','No independent history'):
        (independent?(branch.rebuild_required?reason({reason:'rebuild_required'}):t('需重新复核','New review required')):
          t('仅有记录 · ','Record only · ')+reason(branch))+origin(branch),
        independent?button('historyReview',t('预览恢复','Preview restore')):'');
    function bind(id,mode,x){
      const el=$(id);
      if(el){
        const selection={head:reg.head,id:x.generation_id,index:x.index,active:reg.active_generation};
        el.onclick=()=>H.savedPlan.open(false,false,mode,selection);
      }
    }
    bind('historyPrevious',true,prior);
    bind('historyReview','history',branch);
    $('historySaved')?.addEventListener('click',()=>H.savedPlan.open());
  }
  H.versions={link,open,page,title,display,reset};
})(window.HomeNetUI);
