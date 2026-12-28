/* SPDX-License-Identifier: GPL-3.0-or-later */
/* One private slot. Keep only the handle in tab memory, never credentials or a replay body. */
(function(H){
  'use strict';
  let job, flight, unconfirmed=false;
  const {S,$,esc}=H, {t,title,decision}=H.biz05;
  const mode=()=>S.audit?.plan_mode;
  function unavailable(updates=false){
    if(S.status?.pending_tx)return problem('E_RECOVERY_REQUIRED');
    if(!updates&&mode()==='uncontrolled')return t('已回退到未受控配置，请先核实登记。','Uncontrolled after rollback. Check registration first.');
    if(!(updates?['ordinary','uncontrolled','controlled'].includes(mode()):mode()==='controlled')||S.readError)return t('无法核实生效版本，请刷新后再试。','Active version unknown. Refresh before continuing.');
    if(!H.hasCap('public_tasks'))return t('设备未启用受控任务。','Controlled tasks unavailable.');
    if(!S.planAdmin)return t('需要管理员权限','Administrator access required');
  }
  function reset(){
    job=flight=null;unconfirmed=false;H.updateContext?.forget();H.versions?.reset();H.merge?.forget();
    if($('planClose'))H.closeModal();
  }
  function pending(){
    if(job&&job.session!==H.api.planSession())reset();
    return !!job;
  }
  const switching=a=>['activate','withdraw','apply_saved','rollback_predecessor','restore_history'].includes(a);
  const updateTitle=()=>t('规则更新','Rule updates');
  function updates(short){
    if(!S.saved||!H.hasCap('public_tasks'))return '';
    const why=unavailable(true);
    const button='<button id="ruleReview" class="btn sm" '+(why?'disabled':'')+'>'+
      (short?updateTitle():pending()&&job.updates?t('查看任务','Check task'):t('检查规则','Check rules'))+'</button>';
    if(short)return button;
    return '<section class="card"><div class="card-head"><div><h2 class="card-title">'+H.mark('check')+updateTitle()+
      '</h2><div class="card-sub">'+(why||t('检查规则更新，查看对现有分流的影响。应用前需要确认。','See how updates affect routing. You confirm before applying.'))+'</div></div>'+button+'</div></section>';
  }
  function card(){
    if(mode()==='ordinary'||!S.saved)return '';
    const why=unavailable(), resume=pending();
    return '<section class="card"><div class="card-head"><div><h2 class="card-title">'+H.mark('restore')+
      t('受控配置','Controlled settings')+'</h2><div class="card-sub">'+(why||
        (S.audit.intent_drift?t('已保存，尚未生效','Saved, not applied'):t('保存与登记一致','Saved settings match registration')))+
      (H.dirtyCount()?t(' · 草稿另存于本页',' · Separate draft in this tab'):'')+'</div></div>'+
      '<button id="savedReview" class="btn sm" '+(why?'disabled':'')+'>'+
      (resume?t('查看任务','Check task'):S.audit?.intent_drift?t('复核已保存设置','Review saved'):t('查看登记','Check registration'))+'</button></div></section>';
  }
  const problem=code=>({
    E_RECEIPT_UNAVAILABLE:t('缺少任务回执，请核对登记。不要重复提交。','Receipt unavailable. Check registration before any new submission.'),
    E_NOT_FOUND:t('任务详情已失效，请核对登记。','Task details expired. Check registration.'),
    E_BUSY:t('已有任务在执行，请稍后查看。','Another task is running. Check again later.'),
    E_TIMEOUT:t('等待超时，请核实原任务和登记状态。','Timed out. Check the original task and registration.'),
    E_ACTIVATION_RESTORED:t('启动失败，已恢复原配置。动态缓存未随配置回退，请另查实际流量和 DNS。','Start failed. Previous configuration restored. Dynamic caches were not rolled back. Check actual traffic and DNS separately.'),
    E_RECOVERY_REQUIRED:S.status?.retry?.startsWith('adopt_restore:')?
      t('撤销接管未完成。请在「更新与体检 → 快照与回滚」核对。','Undoing adoption is incomplete. Check Updates & checks → Snapshots and rollback.'):
      t('恢复未完成。请在「更新与体检 → 快照与回滚」核对。','Recovery incomplete. Check Updates & checks → Snapshots and rollback.'),
    E_CONFLICT:t('配置或授权已变，请刷新后重新复核。','Settings or approval changed. Refresh and review again.'),
    E_NO_CHANGES:t('没有待应用的修改。','No saved changes to apply.'),
    unproven_baseline:t('生效依据与本机规则不一致，请核实后重新复核。','Active baseline cannot be verified. Check local rules.'),
    correction_recheck_required:t('原纠正需重新复核。请核对原业务和适用范围。','Review the original service and correction scope.'),
    unsupported_order:H.biz05.title('unsupported_order'),
    overlap_recheck_required:t('遮挡范围、业务归属或 DNS 已变化，原授权不适用。请在个人业务核对同域规则和解析，恢复原设置后再复核。','Coverage, owner or DNS changed. Prior consent no longer applies. Check overlapping personal rules and DNS, restore the previous settings and review again.'),
    E_MEMORY:t('可用内存不足，已暂停。','Paused due to low memory.'),
    E_DENIED:t('需要管理员权限','Administrator access required'),
    E_AUTH:t('会话已失效，请重新登录。','Session expired. Sign in again.'),
    E_TRANSPORT:t('连接中断，提交状态未确认。请勿重复提交。','Disconnected. Submission unconfirmed. Do not resubmit.'),
    E_HISTORY_RECHECK_REQUIRED:t('恢复条件已变化，请重新复核版本。','Conditions changed. Review the version again.'),
    E_HISTORY_INCOMPLETE:t('缺少历史凭据，请核对本机留存，保留现有文件。','Incomplete history. Keep and verify local files.'),
    E_PRECHECK_FAILED:t('预检失败，请检查配置与规则文件。','Precheck failed. Check settings and rule files.')
  }[code]||t('无法确认结果，请检查登记和本机规则。','Result unconfirmed. Check registration and local rules.'));
  const must=(ok,code='E_MALFORMED')=>{if(!ok)throw {code};};
  const stamp=r=>r.saved_revision+'-'+r.saved_prefix;
  const digest=x=>typeof x==='string'&&/^[0-9a-f]{64}$/.test(x);
  // The compiler deliberately keeps the runtime guard on sealed trials.
  // Only an explicit local review can make that trial eligible for consent.
  function projected(r,saved){
    const c=r.comparison;
    return r.state==='reviewable'&&r.projection_review==='runtime_check_required'&&
      c?.state==='blocked'&&c.download_status==='runtime_guard_required'&&
      r.download_check===(saved?'sealed_files_verified':'candidate_cache_verified');
  }
  const pos=p=>p?p.layer+'/'+p.priority:'—';
  const item=(k,v)=>'<div class="brChange"><b>'+esc(k)+'</b><div>'+esc(v)+'</div></div>';
  const section=(k,s)=>s?'<details class="brPart" open><summary>'+esc(k)+'</summary>'+s+'</details>':'';
  const pair=(a,b)=>a===b?a:a+' → '+b;
  const service=H.biz05.serviceName;
  function target(id,d=S.saved){
    if(id==='NO_MATCH')return t('未命中专用规则','No specific match');
    if(id==='BLOCK')return t('不外发','Blocked');
    return H.biz05.exitName(d,id);
  }
  function source(id,d=S.saved,names){
    if(id==='MATCH')return t('兜底','Fallback');
    if(!d&&id?.startsWith('rule:')){
      const label=names?.[id.slice(5)];
      return typeof label==='string'&&label!==id?label+' ('+id+')':id;
    }
    if(!id)return '—';
    if(id.startsWith('rule:')){
      const label=d.business.rules.find(r=>r.id===id.slice(5))?.name;
      return label&&label!==id?label+' ('+id+')':id;
    }
    if(id==='ads_domain')return t('广告拦截','Ad block');
    if(id==='sk_download')return t('下载','Downloads');
    if(id==='sk_download_extra')return t('补充下载','Extra downloads');
    const key=id.replace(/_domain$/,'');
    return service(key)===key?id:service(key);
  }
  function path(info){
    const p=info?.path;
    if(p)return (p.front||t('无前置','No first hop'))+' → '+p.landing;
    return info?.selection?t('按策略选择','Policy selection')+' · '+info.selection:'';
  }
  function lane(x,c,k,d,old){
    const a=x.before[k],b=x.after[k];
    const describe=(v,prior)=>{
      const doc=prior?old:d,id=v.target,name=target(id,doc),names=prior?c.oldNames:c.newNames,hit=source(v.source,doc,names);
      const how={independent:t('子组独立','Subgroup DNS'),standalone:t('精确域名独立','Exact DNS'),follow:t('跟随','Follow')}[v.dns_mode];
      const route=path(prior&&!d?c.prior_configured_paths?.[id]:(prior&&c.prior_configured_paths?.[id])||c.configured_paths?.[id]);
      const key=id.includes(':')&&name!==id?' ('+id+')':'';
      const hidden=v.hidden?.split(',').map(id=>{
        const label=source(id,doc,names);
        return label===id||id.startsWith('rule:')?label:label+' ('+id+')';
      }).join(', ');
      const proof=hit===v.source||a.source!==b.source&&source(a.source,old)===source(b.source,d)?v.source:hit;
      return [how,name+key,proof,route,hidden&&t('遮挡 ','Shadows ')+hidden].filter(Boolean).join(' · ');
    };
    return pair(describe(a,true),describe(b,false));
  }
  function routes(c,action,d=S.saved,old=d){
    const risks={EXPAND:t('流量范围扩大','Traffic expanded'),DNS_EXPAND:t('DNS 范围扩大','DNS expanded'),
      EXCEPTION_DESTINATION:t('豁免后流量或 DNS 仍未回到原业务，请检查下一条命中。','Traffic or DNS still does not match the original service after the exception. Check the next matching rule.'),
      UNSAFE_DNS:t('流量已拒绝，但 DNS 仍可能外发。请核对 DNS 规则。','Traffic is rejected, but DNS queries may still be sent. Check the DNS rules.'),
      DNS_BLOCKS_TRAFFIC:t('DNS 已拦截，流量规则允许连接。请核对两路规则。','DNS is blocked. The traffic rule allows connections. Check both rules.'),
      OVERLAP_CHANGED:t('原有遮挡变化','Coverage changed'),RELEASE:t('解除流量拒绝','Traffic unblocked'),DNS_RELEASE:t('解除 DNS 拦截','DNS unblocked')};
    return (c.changes||[]).map((x,i)=>{
      const traffic=lane(x,c,'traffic',d,old),dns=lane(x,c,'dns',d,old);
      const label=traffic===dns?t('流量与 DNS','Traffic & DNS'):t('流量','Traffic');
      const risk=[...new Set((x.risks||[]).map(k=>risks[k]||({
        PERSONAL_FALLBACK:t('移除个人规则，改用兜底','Personal rule removed, fallback applies'),
        BUSINESS_HIDDEN:t('业务被抢占','Service overridden'),OWNER_LOST:t('归属改变','Owner changed'),
        SOURCE_HIDDEN:t('来源被遮挡','Source hidden'),RESTORE_REJECT_BLOCK:t('恢复拦截','Restore block'),
        RESTORE_DOWNLOAD:t('恢复下载优先','Restore download priority')
      })[k.replace(/^DNS_/,'')]||k))].join(' · ');
      return '<div class="brChange"><b>'+esc(x.domain)+(x.branch_example?t(' · 子域示例',' · Sample subdomain'):'')+'</b><div>'+label+' · '+esc(traffic)+'</div>'+
        (traffic===dns?'':'<div>DNS · '+esc(dns)+'</div>')+(risk?'<strong>'+esc(risk)+'</strong>':'')+(action?action(x,i):'')+'</div>';
    }).join('');
  }
  function note(msg){return '<div class="brSummary" role="status">'+esc(msg)+'</div>';}
  function summary(p){
    const names={general:t('常规','General'),business:t('业务','Business'),subs:t('订阅','Subscriptions'),
      self_nodes:t('自建节点','Nodes'),self_pools:t('落地池','Pools'),front_groups:t('前置','First hops'),
      exit_groups:t('出口组','Exits'),service_routes:t('服务分流','Services'),custom_rules:t('自定义规则','Rules'),
      sensitive:t('敏感业务','Sensitive services'),inbound:t('回连','Inbound'),credentials:t('凭据','Credentials')};
    const changed=(p.changed_sections||[]).map(k=>Object.hasOwn(names,k)?names[k]:t('其他设置','Other settings'));
    return note(t('将应用整份已保存配置。命中对比仅包含分流变化。','The whole saved configuration applies. Matches cover routing changes only.')+
      (changed.length?' · '+changed.join(' / '):''));
  }
  function personal(p,d,paths){
    const a=p.defaults_before,b=p.defaults_after,v=p.business_review;
    return [...new Set([...Object.keys(a),...Object.keys(b)])].filter(k=>a[k]!==b[k])
      .map(k=>item(service(k),pair(target(a[k],d),target(b[k],d)))).join('')+
      v.issues.map(x=>item(title(x.code),[!d||x.scope||d.business.rules.some(r=>r.id===x.target)?H.biz05.ruleName(d,x.target,x.scope):service(x.target),
        x.by&&target(x.by,d),x.probe].filter(Boolean).join(' · '))).join('')+
      v.changes.map(x=>item(x.after.domain,pair(decision(d,x.before,paths.oldNames),decision(d,x.after,paths.newNames)))).join('');
  }
  function fixes(reg,p,c){
    const recipe=reg.active_recipe, group=c.preserve;
    let text=(recipe?.cuts||[]).map(x=>item(x.domain,source(x.source)+' → '+source(x.owner))).join('');
    if(group){
      text+=item(group.domain,source(group.source)+' → '+source(group.owner));
      if(group.subgroup){
        must(p.subgroup_id===group.subgroup.id&&p.active_declared_position&&p.saved_declared_position&&p.active_effective_position&&group.effective_position);
        text+=item(t('个人设置 · ','Declared · ')+p.subgroup_id,pair(pos(p.active_declared_position),pos(p.saved_declared_position)))+
          item(t('实际顺序 · 层/优先级','Effective layer/priority'),pair(pos(p.active_effective_position),pos(group.effective_position)));
      }
    }
    return text;
  }
  // The two reports have different offsets and may describe different revisions.
  function nextPage(page,offset,sets){
    must(page.offset===offset && Number.isInteger(page.page_size)&&page.page_size>0);
    let total=0;
    for(const [n,items] of sets){
      must(Number.isSafeInteger(n)&&n>=0&&Array.isArray(items)&&items.length===Math.max(0,Math.min(n-offset,page.page_size)));
      total=Math.max(n,total);
    }
    return offset+page.page_size<total?offset+page.page_size:offset;
  }
  // Private plans share one task handle, one polling loop and one session fence.
  // A detached worker may finish after closing. Never queue the next step then.
  async function worker(req,session,alive,draw,updates,back,lookup=false){
    const api=H.api;
    must(alive());
    const handle=req?{session,action:req.action,updates,back}:job;
    // A lost start reply gives us no task ID. Keep ordinary writes fenced
    // until an explicit registration read, including after modal close.
    if((updates||back)&&switching(handle.action))unconfirmed=true;
    const call=(method,v)=>api.planCall(session,method,v);
    draw(note(switching(handle.action)?t('正在应用，请勿重复提交。','Applying. Do not resubmit.'):t('正在核对本机记录…','Checking local records…')));
    if(req){
      const start=await call('task_start_public',req);
      handle.id=start.task_id;
      if(!lookup&&session===api.planSession())job=handle;
    }
    const until=Date.now()+180000;
    while(alive()){
      must(Date.now()<until,'E_TIMEOUT');
      const s=await call('task_status',handle.id);
      if(!alive())return;
      if(s.stale){job=null;throw {code:'E_TIMEOUT'};}
      if(s.state==='running'||s.state==='queued'){
        await new Promise(r=>setTimeout(r,switching(handle.action)?900:280));
        continue;
      }
      must(['succeeded','failed','recovered','recovery_failed','timed_out'].includes(s.state));
      const code=s.state==='recovery_failed'?'E_RECOVERY_REQUIRED':s.state==='recovered'?'E_ACTIVATION_RESTORED':
        s.state==='timed_out'?'E_TIMEOUT':s.result_code;
      if(code==='E_RECEIPT_UNAVAILABLE'){job=null;throw {code};}
      if(code==='E_RECOVERY_REQUIRED'||code==='E_ACTIVATION_RESTORED'||code==='E_TIMEOUT'){
        job=null;
        throw {code};
      }
      const r=(await call('public_result',handle.id)).outcome;
      if(!alive())return;
      job=null;
      must(r?.ok===true&&s.state==='succeeded',r?.code||code);
      return r;
    }
  }
  // Queries share task serialization and polling. They never replace a
  // pending confirmation or leave a handle that can resume a write.
  async function point(domain,candidate,alive){
    const api=H.api,session=api.planSession(),stampNow=api.savedStamp();
    must(!flight&&!pending()&&!unconfirmed&&!S.saving&&!S.submitting&&!H.taskRunning(),'E_BUSY');
    must(!unavailable()&&stampNow,'E_BASELINE_REQUIRED');
    const token=flight={};
    const call=req=>worker(req,session,alive,()=>{},false,false,true);
    const check=()=>must(alive()&&session===api.planSession()&&api.savedStamp()===stampNow&&!unavailable(),'E_CONFLICT');
    try{
      const reg=await call({action:'read'});
      check();
      must(reg.baseline==='registered'&&reg.active_generation&&digest(reg.active_index)&&digest(reg.head)&&
        stamp(reg)===stampNow&&typeof reg.saved_differs==='boolean','E_BASELINE_REQUIRED');
      const head=reg.head;
      if(candidate&&reg.saved_differs)throw {code:'E_SAVED_PENDING'};
      // A live HTTP cache may already contain the candidate. Compare the
      // registered pair directly, without using that cache as the old side.
      if(!reg.sealed&&!reg.modified&&!reg.saved_differs){
        const r=await api.query('network_review',{query:'packages:'+domain,draft:{lookup:true}},{silent:true});
        check();
        if(r.comparison?.query?.domain===domain&&r.current_index===reg.active_index&&
           r.active_generation===reg.active_generation&&r.saved_revision===reg.saved_revision)return {reg,r,pair:true};
        if(candidate)throw {code:r.state||'E_CONFLICT'};
      }
      const r=await call(candidate?{action:'preview',proposal:{},head,domain}:{action:'review_saved',head,domain});
      check();
      must((r.scope==='registered_intent'&&!r.head||r.head===head)&&r.saved_revision===reg.saved_revision&&r.current_index===reg.active_index&&
        r.active_generation===reg.active_generation&&r.comparison?.query?.domain===domain,r.state||'E_CONFLICT');
      if(!candidate)must(r.state==='reviewable'&&r.candidate_index===reg.active_index&&
        r.scope===(reg.saved_differs?'saved_intent':'registered_intent')&&(!reg.sealed||projected(r,true)),'E_CONFLICT');
      return {reg,r};
    }finally{if(flight===token)flight=null;}
  }
  function open(updates=false,merge=false,back=false,selection){
    const audit=selection?.audit;
    const generation=audit?.generation_id;
    const sameAudit=()=>audit===S.audit&&audit.projectionPending&&audit.summary.fail===1&&
      generation&&generation===audit.generation_id&&generation===S.generation;
    if(audit&&!sameAudit())return H.toast(problem('E_CONFLICT'));
    if(audit&&(pending()||unconfirmed))return H.toast(t('请先核对上一项任务','Check the previous task first'));
    if(pending()){updates=job.updates;back=job.back;merge=false;selection=null;}
    else if(unconfirmed&&back!=='list'){updates=true;back=false;merge=false;selection=null;}
    const api=H.api, session=api.planSession(), key=api.savedStamp();
    if(flight||S.saving||S.submitting||H.taskRunning())return H.toast(t('已有任务在执行','Task busy'));
    if(unavailable(updates))return H.toast(unavailable(updates));
    let closed=false,verified=false,reg,seal,seenPublic=false,seenPersonal=false;
    function expired(){
      if(closed)return;
      reset();
      H.openLogin(true).then(()=>H.refreshAfterTask());
    }
    const alive=()=>{
      if(!closed&&session!==api.planSession()){
        if(verified)H.closeModal();
        else expired();
      }
      if(!closed&&verified&&(!sameAudit()||unavailable()||key!==api.savedStamp())){
        verified=false;
        $('modalBody').innerHTML=note(problem('E_CONFLICT'));
      }
      return !closed;
    };
    const current=()=>must(alive()&&key&&key===api.savedStamp()&&!unavailable(updates),'E_CONFLICT');
    const btn=(id,s)=>'<button class="btn primary" id="'+id+'">'+s+'</button>';
    function draw(body,extra=''){
      if(!alive())return;
      $('modalBody').innerHTML=body;
      $('modalBody').scrollTop=0;
      $('modalFoot').innerHTML='<button class="btn" id="planClose">'+t('关闭','Close')+'</button>'+extra;
      H.onClick('planClose',H.closeModal);
      $('modalBody').setAttribute('translate','no');
      const modal=$('modalBody').closest('.modal-card');
      modal.scrollTop=0;
      modal.focus();
    }
    function status(r){
      must(r.baseline==='registered'&&r.active_generation&&digest(r.active_index)&&digest(r.head)&&typeof r.saved_differs==='boolean',
        r.baseline==='recovery_required'?'E_RECOVERY_REQUIRED':'E_BASELINE_REQUIRED');
      return '<div class="brSummary">'+t('当前登记','Registered')+' · '+esc(r.active_generation)+'<br>'+
        t('已保存','Saved')+' #'+esc(r.saved_revision)+(r.saved_differs?t(' · 尚未生效',' · Not applied'):t(' · 与登记一致',' · Matches registration'))+'</div>'+
        (H.dirtyCount()?note(t('本页还有草稿，不会一并提交。','Your draft in this tab stays separate.')):'');
    }
    const run=req=>worker(req,session,alive,draw,updates,back,!!audit);
    async function act(fn){
      if(flight||!alive())return;
      const token=flight={};
      try{await fn();}
      catch(e){
        if(!alive())return;
        if(e.code==='E_AUTH')return expired();
        if(back&&e.code==='E_ACTIVATION_RESTORED'){
          draw(note(problem(e.code)+t('请重新核对登记和历史依据。',' Recheck registration and history.')));
          await H.refreshAfterTask();
          return;
        }
        if(updates&&e.code==='E_ACTIVATION_RESTORED'){
          // A failed enrollment may have consumed its approval and returned
          // to unverified HTTP. Invalidate first, even if the dialog closes.
          S.audit.plan_mode='unknown';
          H.render();
          const msg=problem(e.code)+t('请核实登记和剩余授权。',' Check registration and remaining approvals.');
          draw(note(msg));
          await H.refreshAfterTask();
          if(alive())await rules.inspect(false,msg);
          return;
        }
        if(e.code==='E_RECOVERY_REQUIRED'){
          S.status.pending_tx=true;
          H.render();
          draw(note(problem(e.code)));
          // A generic status snapshot may predate the worker's pending marker.
          await H.refreshAfterTask({recoveryRequired:true});
          return;
        }
        if(['E_NOT_FOUND','E_DENIED'].includes(e.code))job=null;
        if(e.code==='E_DENIED'){
          H.updateContext.forget();H.merge.reset();S.draft=S.saved?H.clone(S.saved):null;S.planAdmin=false;
          H.render();
        }
        const resume=pending(), code=e.code||'E_MALFORMED';
        const explain=back&&code==='E_CONFLICT'?t('版本或核验依据已变化。请保留原文件，重新读取登记和版本历史。','Version or evidence changed. Keep the files and recheck registration and history.'):problem(code);
        draw(note(explain)+'<div class="field-hint">'+esc(code)+'</div>',
          btn('planAgain',resume?t('重查原任务','Check original task'):t('核对登记','Check registration')));
        H.onClick('planAgain',()=>act(()=>inspect(true)));
      }finally{
        if(flight===token){flight=null; if(!alive()&&session===api.planSession()&&back!=='list')H.render();}
      }
    }
    function consent(body,labels,title,commit,back='',extraReady=()=>true){
      const keys=Object.keys(labels);
      draw(body+keys.map(k=>'<label class="brConsent"><input type="checkbox" id="plan_'+k+'"><span>'+labels[k]+'</span></label>').join(''),
        back+btn('planApply',title));
      const enabled=()=>extraReady()&&keys.every(k=>$('plan_'+k).checked);
      const update=()=>$('planApply').disabled=!enabled();
      update();
      for(const k of keys)$('plan_'+k).onchange=update;
      H.onClick('planApply',()=>act(async()=>{current();must(enabled());await commit();}));
      return update;
    }
    async function applied(r){
      must(r.applied===true&&r.state==='registered'&&r.runtime==='verified_at_apply'&&r.active_generation&&digest(r.active_index));
      draw(note(t('已生效，启动检查通过。','Applied. Startup verified.'))+item(t('生效版本','Active version'),r.active_generation));
      if(H.dirtyCount()&&S.generation!==r.active_generation){
        H.merge.track(S.saved,'controlled',S.generation,true);
        H.merge.observe(r);
        if(updates)H.merge.stash();
      }
      await H.refreshAfterTask();
      if(updates&&alive()&&S.generation===r.active_generation)unconfirmed=false;
    }
    let rules;
    async function inspect(checkOnly){
      // Explicit read only. Do not continue into saved review, resume a write
      // or reuse a positive result for another generation or future page load.
      if(audit){
        const r=await run({action:'read'});
        if(!alive())return;
        current();
        const info=status(r);
        must(sameAudit()&&r.sealed===true&&
          ['registered','previous','rolled_back'].includes(r.activation)&&
          r.active_generation===generation&&digest(r.active_intent_digest)&&stamp(r)===key&&
          /^[a-f0-9]{12}$/.test(r.saved_prefix)&&(r.saved_differs||r.active_intent_digest.startsWith(r.saved_prefix))&&
          r.saved_differs===audit.intent_drift,'E_CONFLICT');
        verified=true;
        draw('<div data-projection-verified>'+info+note(t('本次已核对固定版本的文件、DNS、发布与运行中的配置。未测试连通性。','Sealed files, DNS and both policy copies verified for this read. Connectivity was not tested.'))+'</div>');
        return;
      }
      if(updates||back)return rules.inspect(checkOnly);
      const resume=pending(), action=resume?job.action:'read';
      const r=await run(resume?null:{action});
      if(!alive())return;
      if(action==='apply_saved')return applied(r);
      if(action==='review_saved'){
        draw(note(t('原复核已结束，请重新打开并核对所有变更。','Review ended. Reopen to check all changes.')));
        return;
      }
      reg=r;
      if(r.baseline!=='registered'){
        if(r.baseline==='recovery_required')S.status.pending_tx=true;
        else S.audit.plan_mode=r.baseline==='uncontrolled'?'uncontrolled':'unknown';
        H.render();
        draw(note(unavailable()));
        await H.refreshAfterTask();
        return;
      }
      const info=status(r);
      if(!merge)H.merge.observe(r);
      if(merge&&!resume&&!checkOnly){
        const verify=async snapshot=>{
          current();
          if(snapshot.baseline!=='registered'||snapshot.active_generation!==S.generation||
              stamp(snapshot)!==key||!digest(snapshot.active_intent_digest)||!digest(snapshot.active_index)||snapshot.active_index!==r.active_index||
              snapshot.active_intent_digest!==r.active_intent_digest){
            await H.refreshAfterTask({keepDraft:true});
            throw {code:'E_CONFLICT'};
          }
        };
        await verify(r);
        return H.merge.dialog(r,{draw,note,item,pos,btn,act,commit:async accept=>{
          current();
          const check=await run({action:'read'});
          if(!alive())return;
          await verify(check);
          if(alive())accept();
        }});
      }
      if(checkOnly||resume||!r.saved_differs||stamp(r)!==key){
        draw(info+note(t('登记不代表运行正常。已刷新配置，修改后请重新复核。','Registration does not verify runtime. Refreshing settings. Review again after edits.')));
        await H.refreshAfterTask();
        return;
      }
      await review(0,0);
    }
    function pages(r,offset,personal_offset,more,intro,extra=''){
      const {comparison:c,personal:p}=r,v=p.business_review;
      // A previous generation cannot borrow labels or paths from the saved edit.
      const history=!!back,d=history?null:S.saved;
      const paths=history?{...c,oldNames:r.before.rule_names,newNames:r.after.rule_names,
        prior_configured_paths:r.before.paths||{...c.configured_paths,...c.prior_configured_paths},
        configured_paths:r.after.paths||c.configured_paths}:c;
      const total=r.change_count??c.change_count;
      const a=nextPage(r,offset,[[total,c.changes||[]]]);
      const b=nextPage(p,personal_offset,[[p.change_count,v.changes||[]],[p.issue_count,v.issues||[]]]);
      const count=Math.max(p.change_count,p.issue_count);
      const suffix=count>p.page_size?' · '+ (personal_offset+1)+'–'+Math.min(count,personal_offset+p.page_size)+'/'+count:'';
      const done=note(t('已阅','Reviewed'));
      const body=intro+
        section(t('个人设置','Personal settings')+suffix,seenPersonal?done:personal(p,d,paths))+
        section(t('公共规则命中','Rule matches')+' · '+(offset+(total?1:0))+'–'+(offset+(c.changes?.length||0))+'/'+total,seenPublic?done:routes(paths,null,d,null))+
        extra;
      if(a!==offset||b!==personal_offset){
        draw(body,btn('planNext',t('下一页','Next page')));
        seenPersonal=b===personal_offset;
        seenPublic=a===offset;
        H.onClick('planNext',()=>act(()=>more(a,b)));
        return null;
      }
      return body;
    }
    async function review(offset,personal_offset){
      current();
      const req={action:'review_saved',head:reg.head,offset,personal_offset};
      if(seal)req.fingerprint=seal.fingerprint;
      const r=await run(req);
      if(!alive())return;
      current();
      must(r.state==='reviewable'&&r.scope==='saved_intent',
        r.state==='correction_recheck_required'&&r.reason==='overlap_recheck_required'?r.reason:r.state);
      must(stamp(r)===key&&r.active_generation===reg.active_generation&&r.head===reg.head&&
        r.current_index===reg.active_index&&r.candidate_index===reg.active_index&&digest(r.challenge)&&digest(r.fingerprint),'E_CONFLICT');
      const c=r.comparison,p=r.personal,v=p.business_review;
      const flags={permission:c.requires_permission,personal_permission:r.requires_personal_permission,
        order_permission:r.requires_order_confirmation,accept_scope_change:r.requires_scope_confirmation};
      must((reg.sealed?projected(r,true):c.state==='reviewable')&&v.blocked===false&&!v.issues.some(i=>i.severity==='block')&&Object.values(flags).every(b=>typeof b==='boolean'));
      const binding=JSON.stringify([r.challenge,r.fingerprint,r.change_count,p.change_count,p.issue_count,flags]);
      if(!seal)seal={fingerprint:r.fingerprint,binding,draft:JSON.stringify(S.draft)};
      must(seal.binding===binding,'E_CONFLICT');
      const body=pages(r,offset,personal_offset,review,
        status(reg)+summary(p)+note(t('当前生效 → 已保存 · 尚未执行启动预检','Active → saved · Startup precheck pending')),
        section(t('沿用的纠正','Retained corrections'),fixes(reg,p,c)));
      if(!body)return;
      const labels={
        permission:t('允许保留上述公共纠正','Allow the listed corrections'),
        personal_permission:t('允许扩大个人出口或 DNS 范围','Allow broader personal routes or DNS'),
        order_permission:t('允许继续调整下载顺序','Keep the download order adjustment'),
        accept_scope_change:t('接受纠正适用范围的变化','Accept the changed correction scope'),
        window_confirmed:t('允许本次重启代理，网络会短暂中断','Allow a proxy restart and brief interruption')
      };
      for(const k of Object.keys(flags))if(!flags[k])delete labels[k];
      consent(body,labels,t('确认生效','Apply saved'),async()=>{
        must(seal.draft===JSON.stringify(S.draft),'E_CONFLICT');
        const result=await run({action:'apply_saved',head:r.head,confirm:true,window_confirmed:true,
          fingerprint:r.fingerprint,challenge:r.challenge,...flags});
        if(alive())await applied(result);
      });
    }
    if(updates||back)rules=(back?H.predecessor:H.updateRules)({back,selection,pages,status,settled:()=>{unconfirmed=false;},alive,current,draw,act,run,applied,consent,btn,must,digest,stamp,key,
      note,item,section,pos,source,routes,nextPage,problem,projected,pending,original:()=>job?.action});
    // Local SID generation only; no timer issues requests.
    const watch=setInterval(alive,700);
    H.openModal(audit?t('检查固定版本的规则','Check pinned rules'):back?H.versions.title(back):merge?t('合并个人草稿','Merge personal draft'):updates?updateTitle():t('复核已保存设置','Review saved settings'),'','',null,()=>{closed=true;clearInterval(watch);$('modalBody')?.removeAttribute('translate');});
    act(()=>inspect(false));
  }
  const verify=()=>S.audit?.projectionPending&&open(false,false,false,{audit:S.audit});
  H.savedPlan={verify,point,target,source,path,problem,card,updates,open,unavailable,pending,reset,switchPending:()=>unconfirmed||pending()&&switching(job.action),ready:()=>!unavailable()};
})(window.HomeNetUI);
