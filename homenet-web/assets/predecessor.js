/* SPDX-License-Identifier: GPL-3.0-or-later */
(function(H){
  'use strict';
  const {S,$,esc}=H,{t}=H.biz05;
  const back=()=>t('回退上一代','Restore previous version');
  const dirty=()=>!!H.dirtyCount();
  function card(copyOnly=false){
    const plan=H.savedPlan,held=H.merge.available();
    if(!S.saved||!held&&(copyOnly||S.audit?.plan_mode!=='controlled'))return '';
    const button=(id,v,off)=>'<button class="btn sm" id="'+id+'" '+(off?'disabled':'')+'>'+v+'</button>';
    return '<section class="card"><div class="card-head"><div><h2 class="card-title">'+H.mark('restore')+
      (copyOnly?t('草稿副本','Draft copy'):t('上一代与草稿','Previous version & draft'))+'</h2><div class="card-sub">'+
      (held?t('本页保留一份副本。先处理当前草稿才能取回，退出即清除。','One copy in this tab. Resolve your draft first. Cleared on sign-out.'):
        t('先核对变更，确认后才重启。','Review changes before restarting.'))+'</div></div><div class="item-actions">'+
      (held?button('takeCopy',t('取回并比对','Retrieve & compare'),!plan.ready()||dirty()||plan.pending()||plan.switchPending()):'')+
      (copyOnly?'':button('prevReview',back(),!plan.ready()))+'</div></div></section>';
  }
  function bind(){
    $('prevReview')?.addEventListener('click',()=>H.savedPlan.open(false,false,true));
    $('takeCopy')?.addEventListener('click',H.merge.retrieve);
  }
  function reason(r){
    const why=[r.before,r.after].find(x=>x?.reason)?.reason||r.reason;
    return ({
      projection_unverified:t('无法核实封存版本，请检查留存文件、凭据与当前运行配置。','Check retained files, credentials and current runtime. Sealed version unverified.'),
      missing_files:t('缺少留存材料。请核对原文件与凭据。','Check missing retained files and records.'),
      inputs_unverified:t('文件或凭据未核实。请保留原件并重查。','Inputs unverified. Keep the originals and recheck.'),
      invalid_history_intent:t('个人设置副本校验失败。','Retained settings could not be verified.'),
      rebuild_required:t('需先重建并核实规则文件。','Rule files need rebuilding and verification.'),
      unapplied_intent:t('已保存的修改尚未生效。可查看差异，请先复核已保存设置。','Saved changes are not applied. Compare here, then review saved settings first.'),
      unproven_baseline:t('无法核实当前登记。请核对本机文件。','Check local files. Registration unverified.'),
      already_restored:t('已由此记录恢复','Already restored from this record'),
      revision_limit:t('保存修订已达上限。','Revision limit reached.'),
      no_predecessor:t('没有可回退的上一代。','No previous version available.'),
      withdrawal_barrier:t('不能恢复已撤回的纠正。','Withdrawn corrections cannot be restored.'),
      uncontrolled_target:t('上一代未受控。','Previous version was unmanaged.'),
      floating_cache_mismatch:t('动态缓存与登记不符。回退不会还原缓存，请先核对两代所需来源与本机文件，再重新预览。',
        'Dynamic cache differs from registration. Rollback cannot restore the cache. Check local files against both versions, then preview again.'),
      saved_revision_conflict:t('保存修订冲突或已达上限。','Saved revision conflicts or limit reached.'),
      subscription_sources_changed:t('订阅来源不同，暂不能回退。','Subscription sources differ.'),
      runtime_unverified:t('运行中的配置未通过核验。','Runtime configuration not verified.'),
      invalid_snapshot:t('快照校验失败。','Snapshot verification failed.'),
      missing_snapshot:t('缺少前驱快照。','Previous snapshot missing.'),
      recheck_required:t('命中或权限有冲突，暂不能回退。','Review conflicting matches or permissions before restoring.'),
      credentials_changed:t('凭据已变化。','Credentials changed.')
    })[why]||t('当前无法核实，请检查留存依据','Cannot verify. Check retained evidence')+' · '+(why||r.state);
  }
  H.previous={card,bind,reason};
  H.predecessor=function({back:mode,selection,alive,current,draw,run,consent,must,digest,stamp,key,settled,
      note,item,section,pos,source,pending,original,pages,status}){
    let reg,seal;
    const branch=mode==='history',label=branch?t('独立历史','Independent history'):t('上一代','Previous');
    const execute=branch?'restore_history':'rollback_predecessor';
    function side(x){
      const fix=x.recipe, group=fix?.subgroup;
      return item(x.generation_id,'#'+x.revision+' · '+x.index.slice(0,12))+
        (fix?.cuts||[]).map(c=>item(c.domain,source(c.source,null)+' → '+source(c.owner,null,x.rule_names))).join('')+
        (fix?.order?item(t('下载调序','Download order'),fix.order.domain+' · '+source(fix.order.source,null)+' → '+source(fix.order.owner,null,x.rule_names)):'')+
        (group?item(group.id,t('声明 ','Declared ')+pos(x.declared_position)+t(' · 生效 ',' · Effective ')+pos(x.effective_position)):'');
    }
    async function inspect(checkOnly){
      if(pending()){
        const action=original(),r=await run(null);
        if(!alive())return;
        if(action===execute)return finish(r);
        checkOnly=true;
      }
      reg=await run({action:'read'});
      if(!alive())return;
      current();
      if(reg.baseline!=='registered'||stamp(reg)!==key||reg.active_generation!==S.generation){
        await H.refreshAfterTask();
        throw {code:reg.baseline==='recovery_required'?'E_RECOVERY_REQUIRED':'E_CONFLICT'};
      }
      settled();
      if(checkOnly)return draw(status(reg)+note(t('请重新打开并复核。','Reopen to review.')));
      if(mode==='list'){
        const list=await run({action:'history',head:reg.head});
        if(!alive())return;
        current();
        const prev=await run({action:'preview_predecessor',head:reg.head});
        if(!alive())return;
        current();
        return H.versions.display(reg,list,prev,must,digest);
      }
      must((!branch||selection)&&(!selection||selection.head===reg.head&&selection.active===reg.active_generation),'E_CONFLICT');
      await review(0,0);
    }
    async function review(offset,personal_offset){
      current();
      const req={action:branch?'preview_history':'preview_predecessor',head:reg.head,offset,personal_offset};
      if(selection)req.generation_id=selection.id;
      if(seal)Object.assign(req,{generation_id:seal.id,fingerprint:seal.fp});
      const r=await run(req);
      if(!alive())return;
      current();
      must(r.head===reg.head,'E_CONFLICT');
      const point=branch?r.history?.[0]:r.predecessor;
      if(r.state!=='reviewable'){
        const notice=note(reason(r));
        if(!r.before||!r.after)return draw(notice);
        const info=notice+section(t('当前登记','Registered'),side(r.before))+section(label,side(r.after));
        if(!r.personal||!r.comparison||!digest(r.fingerprint))return draw(info);
        if(!seal)seal={fp:r.fingerprint,id:r.after.generation_id};
        must(!seal.binding&&r.fingerprint===seal.fp&&r.after.generation_id===seal.id);
        const body=pages(r,offset,personal_offset,review,info);
        if(body)draw(body);
        return;
      }
      const {before:a,after:b,comparison:c,personal:p}=r;
      const flags={permission:r.requires_permission,personal_permission:r.requires_personal_permission,
        exception_permission:r.requires_exception_confirmation,order_permission:r.requires_order_confirmation};
      // Unsealed branch previews bind the current saved digest in the challenge
      // but don't return the extra runtime fields of a sealed edge.
      const guarded=!branch||reg.sealed===true;
      must(branch?!r.kind&&r.history.length===1&&r.saved_differs===false&&
        (!guarded||r.saved_action==='restore_new_revision'):r.kind==='predecessor'&&r.generation_id===b.generation_id);
      must(!guarded||r.runtime_verified===true&&r.restart_required===true&&
        digest(r.saved_digest)&&r.saved_revision+'-'+r.saved_digest.slice(0,12)===key&&
        ['preserve','restore_new_revision'].includes(r.saved_action));
      must(r.can_request_restore===true&&r.window_required===true&&r.fresh_approval_required===true&&
        a.inputs_match===true&&b.inputs_match===true&&r.active_generation===reg.active_generation&&
        a.generation_id===reg.active_generation&&a.index===reg.active_index&&a.intent_digest===reg.active_intent_digest&&
        point.state==='reviewable'&&point.generation_id===b.generation_id&&point.intent_digest===b.intent_digest&&
        b.index===point.index&&b.generation_id!==a.generation_id&&digest(b.index)&&digest(b.intent_digest)&&
        r.saved_revision===reg.saved_revision&&r.saved_differs===reg.saved_differs&&
        (!selection||b.generation_id===selection.id&&b.index===selection.index)&&
        digest(r.fingerprint)&&digest(r.challenge)&&c.state==='compared'&&p.business_review.blocked===false&&
        !p.business_review.issues.some(i=>i.severity==='block')&&Object.values(flags).every(v=>typeof v==='boolean'));
      const binding=JSON.stringify([r.fingerprint,r.challenge,b.generation_id,c.change_count,p.change_count,p.issue_count,flags]);
      if(!seal)seal={binding,id:b.generation_id,index:b.index,fp:r.fingerprint,draft:S.draft,content:JSON.stringify(S.draft)};
      must(binding===seal.binding,'E_CONFLICT');
      const body=pages(r,offset,personal_offset,review,
        note(t(branch?'恢复前会重新预检。':'回退前会重新预检。','Preflight runs before restart. ')+
          t('这里只对比配置。动态缓存不会随配置回退，实际命中可能不同。','Configuration comparison only. Dynamic caches do not roll back with settings. Actual matches may differ.'))+
        (branch?note(t('可申请恢复 · 将登记新版本，历史许可不会沿用。','Eligible for review. Creates a new version with fresh approval.')):'')+
        (r.restores_overlap?note(t('已确认的遮挡范围将变化，需重新确认。','Previously accepted coverage changes. Review it again.')):'')+
        (r.reinstates_withdrawn?note(t('此次回退将恢复已撤回的纠正，请核对新增范围。','This rollback reinstates withdrawn corrections. Check the added scope.')):'')+
        section(t('当前登记','Registered'),side(a))+section(label,side(b))+
        item(t('已保存','Saved')+' #'+r.saved_revision,r.saved_action==='preserve'?
          t('保留原稿，未生效修改仍需复核。','Kept. Unapplied changes need review.'):
          t('将目标设置保存为新修订。','Save target settings as a new revision.')));
      if(!body)return;
      const labels={confirm:branch?t('已核对历史设置和恢复影响','I reviewed the historical settings and impact'):t('已核对回退范围与影响','I reviewed the rollback and its impact'),
        permission:t('允许以上规则与出口权限变化','Allow these rule and route changes'),
        personal_permission:t('单独允许个人出口或 DNS 范围扩大','Allow broader personal routes or DNS'),
        exception_permission:r.restores_overlap?t('确认精确例外的变化','Confirm exact exception changes'):t('恢复列出的精确例外','Restore listed exact exceptions'),
        order_permission:r.restores_overlap?t('确认调序的变化','Confirm ordering changes'):t('恢复列出的下载调序','Restore the listed download order'),
        window_confirmed:t('允许本次重启代理，网络会短暂中断','Allow restart and brief interruption')};
      for(const k in flags)if(!flags[k])delete labels[k];
      const choice=dirty()?note(t('保留时将替换本页唯一副本，草稿不会生效。','Keeping replaces the single tab copy. Draft stays unapplied.'))+
        '<label class="field">'+t('个人草稿','Personal draft')+'<select class="input" id="draftChoice"><option value="keep">'+
        t('保留并重新比对','Keep and rebase')+'</option><option value="drop">'+t('放弃当前草稿','Discard draft')+
        '</option></select></label><div id="dropAck" hidden><label class="brConsent"><input id="dropOK" type="checkbox" autocomplete="off">'+
        t('确认放弃当前草稿','Confirm discard')+'</label></div>':'';
      const discard=()=>$('draftChoice')?.value==='drop';
      const update=consent(body+choice,labels,H.versions.title(mode),async()=>{
        must(unchanged()&&S.generation===a.generation_id,'E_CONFLICT');
        const drop=discard();
        const result=await run({action:execute,head:r.head,generation_id:seal.id,
          fingerprint:r.fingerprint,challenge:r.challenge,confirm:true,window_confirmed:true,...flags});
        if(alive())await finish(result,drop);
      },'',()=>!discard()||$('dropOK').checked);
      if(choice){
        $('draftChoice').onchange=()=>{$('dropAck').hidden=!discard();$('dropOK').checked=false;update();};
        $('dropOK').onchange=update;
      }
    }
    const unchanged=()=>S.draft===seal.draft&&JSON.stringify(S.draft)===seal.content;
    async function finish(r,drop=false){
      if(branch){
        must(r.state==='registered'&&r.applied===true&&r.activation==='registered'&&r.runtime==='verified_at_apply'&&
          r.original_generation_id&&r.active_generation===r.generation_id&&r.active_generation!==r.original_generation_id&&
          r.active_index===r.candidate_index&&digest(r.active_index)&&(!seal||r.original_generation_id===seal.id&&
          r.active_index===seal.index&&r.current_index===reg.active_index&&r.head!==reg.head&&
          r.active_generation!==reg.active_generation&&(!reg.sealed||r.verified===true)));
        const now=await run({action:'read'});
        if(!alive())return;
        must(now.baseline==='registered'&&now.active_generation===r.active_generation&&now.active_index===r.active_index&&
          now.original_generation_id===r.original_generation_id&&(!seal||now.saved_revision>=reg.saved_revision+1),'E_CONFLICT');
        r=now;
      }else must(r.state==='rolled_back'&&r.rolled_back===true&&r.pending===false&&r.baseline==='registered'&&
        r.runtime==='verified_at_rollback'&&r.from_generation&&r.active_generation&&digest(r.active_index)&&
        (!seal||r.active_generation===seal.id&&r.from_generation===reg.active_generation));
      await H.refreshAfterTask({discarding:drop&&unchanged()});
      if(!alive())return;
      must(H.savedPlan.ready()&&stamp(r)===H.api.savedStamp()&&r.active_generation===S.generation,'E_CONFLICT');
      settled();
      if(drop&&unchanged()){
        H.merge.reset();S.draft=H.clone(S.saved);
      }else if(drop&&dirty())H.merge.stash();
      H.render();
      draw((branch?note(t('已恢复并核验运行配置。原始历史版本 ','Runtime configuration restored and verified. Original version ')+r.original_generation_id):
        note(t('已回退，运行中的配置核验通过。','Rolled back. Runtime configuration verified.')))+
        note(t('动态缓存未随配置回退。请另行核对实际流量和 DNS。','Dynamic caches were not rolled back. Check actual traffic and DNS separately.'))+status(r)+
        (r.declared_position?item(t('登记声明 → 生效','Declared → effective'),pos(r.declared_position)+' → '+pos(r.effective_position)):''));
    }
    return {inspect};
  };
})(window.HomeNetUI);
