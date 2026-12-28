/* SPDX-License-Identifier: GPL-3.0-or-later */
/* One local pair of rule indices. Only the compiler can propose a trial.
 * Browser choices are ephemeral until an explicit, fingerprinted save. */
(function(H){
  'use strict';
  const {S,$,esc}=H,{t}=H.biz05;
  H.updateRules=function({selection,settled,alive,current,draw,act,run,applied,consent,btn,must,digest,stamp,key,
    note,item,section,pos,source,routes,nextPage,problem,projected,pending,original}){
    const context=H.updateContext;
    let reg,init,ready;
    const click=(id,fn)=>{if($(id))H.onClick(id,()=>act(fn));};
    const alt=(id,label)=>'<button id="'+id+'" class="btn sm">'+label+'</button>';
    const back=()=>alt('pkBack',t('返回','Back'));
    const homeLink=()=>click('pkBack',()=>home());
    const bodyNote=s=>'<div class="notice amber">'+esc(s)+'</div>';
    const tag=x=>String(x||'—').slice(0,10);
    const member=(x,d=reg.saved_differs?null:S.saved)=>x.domain+' · '+source(x.source)+' → '+source(x.owner,d);
    const cuts=p=>p?.exceptions||(p?.exception?[p.exception]:[]);
    const recipe=p=>[...cuts(p),...(p?.preserve?[p.preserve]:[])];
    const activeChoices=()=>[
      ...(reg.active_recipe?.cuts||[]).map(x=>({exceptions:[x]})),
      ...(reg.active_recipe?.order?[{preserve:reg.active_recipe.order}]:[])
    ];
    function changeCuts(proposal,items){
      const next={...proposal};
      delete next.exception;
      delete next.exceptions;
      if(items.length)next.exceptions=items;
      return next;
    }
    function summary(x){
      return '#'+x.sequence+' · '+tag(x.current_index)+' → '+tag(x.candidate_index);
    }
    function status(){
      const dirty=H.dirtyCount()?note(t('个人草稿单独保留，切换成功后更新本次会话唯一副本。','Your draft stays separate. A successful switch replaces the one copy in this tab.')):'';
      return item(init?t('普通配置','Ordinary configuration'):t('当前登记','Registered'),reg.active_generation||'—')+dirty;
    }
    async function inspect(checkOnly=false,message=''){
      if(pending()){
        const action=original(),r=await run(null);
        if(!alive())return;
        if(action==='activate'||action==='withdraw')return applied(r);
        message=t('原任务已结束，请核对最新登记。','Task finished. Check registration.');
      }
      reg=await run({action:'read'});
      if(!alive())return;
      const b=reg.baseline;
      H.merge.observe(reg);
      init=b==='ordinary';
      if(b==='recovery_required')throw {code:'E_RECOVERY_REQUIRED'};
      const valid=(init||b==='registered'&&digest(reg.active_index))&&reg.active_generation&&
        (digest(reg.head)||init&&reg.head==='empty')&&stamp(reg)===key&&typeof reg.saved_differs==='boolean';
      ready=valid&&!reg.saved_differs;
      const why=b==='uncontrolled'?t('已退回普通配置，需先核准基线。','Uncontrolled after rollback. Verify baseline.'):
        !valid?t('未核实生效基线，请先检查本机配置。','No proven baseline. Check local settings.'):
        !ready?t('个人设置已保存但未生效，请先单独处理。','Review your unapplied personal settings separately first.'):'';
      if(!valid||checkOnly||!ready||message){
        if(b==='uncontrolled')S.audit.plan_mode=b;
        await H.refreshAfterTask();
        if(!alive())return;
      }
      if((valid||b==='uncontrolled')&&S.generation===reg.active_generation)settled();
      const last=context.current(reg);
      if(selection?.resume){
        selection=last?{owner:last.owner,domain:last.domain}:null;
        if(ready&&last&&!message&&!checkOnly)return begin('preview',last.proposal,null,last);
        if(!why)message=problem('E_CONFLICT');
      }
      home([message,why].filter(Boolean).join(' '));
    }
    function home(message=''){
      let html=(message?note(message):'')+status()+note(t('本机只有一组候选。主规则与组合规则一起复核，不含 IP 范围。','One local candidate. Main and bundled rules are reviewed together. IP ranges excluded.'));
      if(init)html+=bodyNote(t('首次纳管需要同一版本的两份索引。现用 HTTP 缓存未经核实。','First enrollment needs matching indices. Current HTTP cache is unverified.'));
      if(reg.baseline==='registered'&&reg.saved_differs&&stamp(reg)===key&&
         Object.keys(S.saved?.service_routes||{}).some(id=>H.biz05.onDemand(id)&&!S.saved.general?.disabled_rules?.[id]))
        html+=note(t('若已保存的按需服务需先补规则，请私下保留修改，手动将保存设置恢复到登记值。先更新规则包，再重新编辑并复核个人设置。',
          'If a saved on-demand service needs new rules, keep a private copy of your changes and manually return saved settings to the registered values. Update the package first, then redo and review your edits.'));
      const last=context.current(reg),prior=last||reg.draft,owner=selection?.owner;
      if(owner)html+=item(t('核对业务','Review service'),source(owner,ready?S.saved:null));
      if(ready&&!init){
        if(last)html+=section(t('本页试算 · 尚未保存','In-tab trial · Unsaved'),
          item(tag(last.candidate),recipe(last.proposal).map(x=>member(x)).join(' · ')||last.domain)+
          alt('pkContinue',t('继续复核','Continue review')));
        if(prior)html+=note(t('域名核对会重检原候选与修正。另查新候选需确认，原提案和授权保留。','Domain checks revalidate the prior candidate. Confirm before starting over. Saved proposals and approvals stay separate.'));
        if(selection)html+=context.domainField(selection);
      }
      for(const [p,title,review,drop] of [[reg.draft,t('已保存提案','Saved proposal'),'review','cancel'],[reg.grant,t('待用授权','Unused approval'),'review_grant','revoke']]){
        if(!p)continue;
        html+=section(title,item(summary(p),recipe(p.proposal).map(x=>member(x,null)).join(' · '))+
          (ready?alt('pk'+review,review==='review'?t('复核提案','Review proposal'):t('核对并切换','Verify and switch')):'')+
          alt('pk'+drop,drop==='cancel'?t('取消提案','Cancel proposal'):t('撤销授权','Revoke approval')));
      }
      const remove=activeChoices().filter(x=>!owner||recipe(x)[0].owner===owner);
      if(remove.length&&ready)html+=section(t('已生效纠正','Active corrections'),remove.map((v,i)=>
        item(member(recipe(v)[0]),'')+alt('pkDrop'+i,t('评估撤回','Assess removal'))).join(''));
      draw(html,ready?btn('pkPreview',t('检查候选','Check candidate')):'');
      click('pkContinue',()=>begin('preview',last.proposal,null,last));
      context.bindDomain(domain=>act(()=>{
        selection={domain,owner};
        return begin('preview',prior?.proposal||{},null,{...selection,candidate:last?.candidate||reg.draft?.candidate_index});
      }));
      click('pkPreview',()=>{
        if(!prior||init)return begin('preview',{});
        draw(note(t('重新预览当前文件？不带入原修正。保存新提案前，原提案、试算和个人草稿均保留。',
          'Preview current files without prior corrections? Your previous proposal, trial and personal draft stay until you save a new proposal.')),
          back()+btn('pkFresh',t('重新预览','Start fresh')));
        homeLink();
        click('pkFresh',()=>begin('preview',{},null,{fresh:true}));
      });
      click('pkreview',()=>begin('review',reg.draft.proposal));
      click('pkreview_grant',()=>begin('review_grant',reg.grant.proposal));
      remove.forEach((x,i)=>click('pkDrop'+i,()=>begin('review_withdraw',x)));
      for(const action of ['cancel','revoke'])click('pk'+action,()=>{
        const cancel=action==='cancel',p=cancel?reg.draft:reg.grant;
        draw(item(summary(p),cancel?t('只移除提案，保留授权和当前配置。','Remove proposal only. Approval and active settings stay.'):
          t('只撤销未使用的授权，不会回退当前配置。','Revoke unused approval only. Active settings stay.')),
          back()+btn('pkDrop',t('确认移除','Confirm removal')));
        homeLink();
        click('pkDrop',()=>write({action},cancel?'cancelled':'revoked',t('已移除，当前配置未变。','Removed. Active settings unchanged.')));
      });
    }
    async function write(req,state,message){
      current();
      const r=await run({...req,head:reg.head});
      if(!alive())return;
      must(r.state===state&&r.head!==reg.head&&digest(r.head));
      context.forget();
      selection=null;
      if(state==='registered')return applied(r);
      if(state==='authorized')must(r.precheck==='passed'&&r.grant);
      await inspect(false,message);
    }
    function coverage(c){
      const [a,b]=c.evidence||[];
      if(!a?.sources||!b?.sources)return '';
      const list=b.sources.filter(x=>x.active);
      const fixed=list.filter(x=>x.preview_text_sha256);
      const floating=list.filter(x=>x.status==='FLOATING_REFERENCE'&&!x.preview_text_sha256);
      const changed=c.state==='incomplete'?null:list.filter(x=>x.sha256!==a.sources.find(y=>y.id===x.id)?.sha256);
      return '<details class="brPart"><summary>'+t('规则来源','Sources')+(changed?' · '+changed.length:'')+'</summary>'+
        (changed?item(t('变更','Changed'),changed.map(x=>source(x.id)).join(' · ')||'—'):'')+
        (fixed.length?item(t('本机下载投影','Local download projections'),fixed.map(x=>source(x.id)).join(' · ')):'')+
        item(t('动态来源仅作观测','Observed only'),floating.map(x=>source(x.id)).join(' · ')||'—')+
        item(t('版本','Revision'),tag(c.current_revision)+' → '+tag(c.candidate_revision))+'</details>';
    }
    function pause(r,c){
      const code=r.state==='derived_limit'?r.state:r.download_local_issue||r.reason||
        (r.state==='blocked'&&c.download_status)||r.state;
      const why={
        unavailable:t('候选尚未入库，请先准备本机文件。','Stage the local candidate first.'),
        incomplete:t('缺少规则证据','Missing rule evidence'),blocked:c.existing_overlap?t('既有遮挡仍未解除','Existing overlaps unresolved'):
          c.change_count?t('存在冲突，请检查下方差异。','Check the conflicts below.'):t('无法证明本批调整安全','Safety not proven'),
        invalid_order:t('无法证明整组调序安全。','Group order could not be verified.'),
        invalid_exception:t('无法证明例外归属，请核对来源、业务和域名范围。','Exception ownership unverified. Check the source, service and domain.'),
        other_claim:t('还有其他来源抢占，请核对两路归属。','Another source overrides this host. Check both routes.'),
        unproven_owner:t('无法确认原归属及两路出口。','Original owner and both paths unverified.'),
        unproven_claim:t('无法确认两路被同一来源抢占。','The same override on both routes could not be proved.'),
        destination_changed:t('流量或 DNS 出口已变。','The traffic or DNS destination changed.'),
        output_budget:t('详情超出限额，请返回并分开核对。','Details exceed the limit. Go back and check separately.'),
        personal_order_in_use:t('个人设置已固定顺序，不能直接撤回。','Personal settings pin this order.'),
        derived_limit:t('本代广告衍生文件已满。可复用已有文件，引用未核实时暂停轮换。','Ad files for this version are full. Reuse existing files. Rotation requires verified references.'),
        rule_capacity_unproven:t('整批规则容量未通过检查。请管理员核对目录数、大小和可用空间，再暂存复核。','Check rule directories, total size and free space before staging again.'),
        rule_space:t('规则卷可用空间不足。请管理员核对未引用的整代文件。','Insufficient rule storage. Ask an administrator to check unused versions.'),
        local_space:t('本机留存空间不足，请核对索引和历史占用。','Insufficient storage for local indexes and history.'),
        scratch_space:t('预检临时空间不足，未切换。','Not enough temporary space for preflight.'),
        files_unavailable:t('文件无法核实，请先检查本机文件和凭据。','Verify local files and ownership before retrying.'),
        index_unavailable:t('无法核实留存索引，请核对文件及凭据。','Check the stored index and proof.'),
        ownership_unverified:t('缺少受管凭据，请核对本机暂存方式。','Missing ownership proof. Check local staging.'),
        runtime_guard_required:t('未核实封存条件，请检查本机来源及凭据。','Local files unverified. Check sources and ownership.'),
        suffix_coverage:t('后缀仍有遮挡，不能单点保留。','A suffix still overrides this domain.'),
        baseline_unverified:problem('unproven_baseline'),
        memory:t('可用内存不足','Low memory'),budget:t('超出复核限额','Review limit exceeded')
      }[code]||problem(code);
      let html=bodyNote(t('已暂停 · ','Paused · ')+why+(code==='blocked'?'':' · '+code));
      // Missing is the union across both slots, including unproven pins.
      // A service name or a single source row cannot identify the affected slot.
      if(c.missing?.length){
        const ids=c.missing.map(id=>{
          const label=source(id,null);
          return label===id?id:label+' ('+id+')';
        });
        html+=item(t('待核对来源 · 未区分缺失版本','Sources to check · version unspecified'),ids.join(' · '));
      }
      if(code==='incomplete'||c.missing?.length)html+=note(
        t('请在本地核对当前和候选两代。按各自批准的版本和完整选择重建缺件，核对锁与回执，备齐两批后重审流量和 DNS。',
          'Check both current and candidate rules locally. Rebuild missing review inputs from each approved revision and its full selection. Verify locks and receipts, then stage both batches and review traffic and DNS again.'))+
        note(t('已登记文件或凭据受损时，请保留现场，恢复原版本及凭据。重建复核材料不能替代登记。',
          'If registered files or proofs are damaged, preserve them and recover the original version with its proof. Rebuilding review inputs cannot repair registration.'));
      return html;
    }
    function continuity(rows,proposal,items,offer){
      if(!rows?.length)return '';
      const reason={renew:t('可续用','Renew'),confirmation_required:t('待重新确认','Confirm again'),
        suffix_coverage:t('上游改为后缀','Now a suffix'),no_longer_needed:t('上游已移除','Removed upstream'),
        order_witness_removed:t('调序依据已移除','Order witness removed'),order_scope_changed:t('调序范围改变','Order scope changed'),
        destination_changed:t('出口已变','Destination changed'),unproven:t('归属未核实','Owner unverified'),
        owner_changed:t('归属变化','Owner changed'),retire_obsolete:t('拟结束','Retiring')};
      const keep=[],retire={};
      const same=(x,y)=>x?.domain===y.domain&&x.owner===y.owner&&x.source===y.source;
      let valid=true,drop=false;
      for(const x of rows){
        const v={domain:x.domain,source:x.source,owner:x.owner};
        if(['no_longer_needed','order_witness_removed'].includes(x.state))drop=true;
        else if(['confirmation_required','renew'].includes(x.state)){
          const order=reg.active_recipe?.order;
          if(same(order,v))retire.preserve=v;
          else keep.push(v);
        }else valid=false;
      }
      if(drop)retire.retire_obsolete=true;
      // Rechecking an existing correction must not drop unrelated new trials.
      const move=proposal.preserve;
      if(move&&!rows.some(x=>same(move,x))){
        if(retire.preserve)valid=false;
        else retire.preserve=move;
      }
      for(const x of items){
        const old=rows.find(y=>y.domain===x.domain);
        if(!old)keep.push(x);
        else if(!same(old,x))valid=false;
      }
      if(keep.length)retire.exceptions=keep;
      if(keep.length>8)valid=false;
      const paused=reg.sealed&&drop;
      return section(t('旧纠正','Prior corrections'),rows.map(x=>item(member(x),reason[x.state]||x.state)).join('')+
        (offer&&valid&&!paused?offer(t('重新核实仍需的纠正','Recheck needed corrections'),retire):''))+
        (paused?bodyNote(t('请先单独评估撤回过期纠正，再复核新版本。','Review removal of obsolete corrections before retrying this update.')):'');
    }
    function begin(action,proposal,previous,focus={}){
      const draft=action==='preview',withdraw=action==='review_withdraw',review=action==='review';
      const goBack=()=>previous?begin('preview',previous.proposal,null,previous.focus):home();
      const binding=review?reg.draft:action==='review_grant'?reg.grant:null;
      const chosen=recipe(proposal);
      const scoped=!!(focus.owner&&focus.domain);
      let seal,detail=focus.domain||chosen[0]?.domain,wrongOwner=false;
      const request={action,head:reg.head};
      if(draft)request.proposal=proposal;
      if(withdraw)request.remove=proposal;
      async function page(offset){
        current();
        const req={...request,offset};
        if(detail)req.domain=detail;
        if(seal&&!binding)req.fingerprint=seal.fingerprint;
        const r=await run(req);
        if(!alive())return;
        current();
        const c=r.comparison||{};
        if(r.state==='derived_limit'){
          const rows=c.query?[c.query]:c.changes;
          draw(pause(r,c)+section(t('撤回影响预览 · 未执行','Removal impact only'),routes({...c,changes:rows})),back());
          homeLink();
          return;
        }
        if(c.missing?.length)must(r.state==='incomplete'&&Array.isArray(c.missing)&&c.missing.every(id=>typeof id==='string'));
        if(!r.comparison||!digest(r.fingerprint)){
          draw(pause(r,c),back());click('pkBack',goBack);return;
        }
        if(focus.candidate&&r.candidate_index!==focus.candidate){
          draw(bodyNote(t('本机候选已更换。原试算保留，请返回并明确重新预览。','The local candidate changed. Previous trial kept. Go back and start a fresh preview.')),back());
          homeLink();return;
        }
        const guarded=projected(r,withdraw);
        const fp=r.fingerprint;
        const stampNow=JSON.stringify([r.head,fp,r.current_index,r.candidate_index,r.state,r.change_count,r.challenge]);
        if(!seal)seal={fingerprint:fp,stampNow};
        must(reg.head===r.head&&seal.stampNow===stampNow&&r.saved_revision===reg.saved_revision&&
          digest(r.current_index)&&digest(r.candidate_index)&&(guarded||r.state===c.state),'E_CONFLICT');
        if(binding)must(r.inputs_verified===true&&fp===binding.fingerprint&&r.current_index===binding.current_index&&
          r.candidate_index===binding.candidate_index,'E_CONFLICT');
        const same=r.current_index===r.candidate_index;
        const baseline=init?same:reg.active_index===r.current_index&&r.active_generation===reg.active_generation&&same===withdraw;
        const meta=c.evidence?.[1]?.sources?.some(x=>x.active&&x.status==='META');
        const q=c.query,raw=q?.uncorrected||q?.before_reorder;
        if(q)must(q.domain===detail,'E_CONFLICT');
        // Viewing another correction changes the point shown, never the scope
        // of this review. Only a new review can clear an ownership mismatch.
        if(scoped&&detail===focus.domain&&(q?.before.traffic.source!==focus.owner||q.before.traffic.unknown))wrongOwner=true;
        const ok=!wrongOwner&&baseline&&meta&&r.state==='reviewable'&&(!reg.sealed||guarded)&&c.evidence?.every(x=>x?.verified_domain_stream===true)&&
          c.evidence.length===2&&typeof c.requires_permission==='boolean';
        const canLocate=draft&&baseline&&!init&&!wrongOwner&&!focus.fresh&&(ok||r.state==='blocked'&&
          !r.download_local_issue&&(!c.download_status||c.download_status==='runtime_guard_required'));
        const rows=c.changes||[];
        const next=nextPage(r,offset,[[r.change_count,rows]]);
        const reload=()=>page(0);
        const choices=[];
        const option=(label,value)=>{
          const i=choices.push(value)-1;
          return alt('pkFix'+i,label);
        };
        // The compiler alone decides which temporary keeps a group replaced.
        const g=c.preserve,replaced=g?.replaced_keep?[g.replaced_keep,...(g.additional_replaced_keep||[])]:[];
        const items=cuts(proposal).filter(x=>!g||x.owner!==g.owner||x.source!==g.source||!replaced.includes(x.domain));
        const retained=changeCuts(proposal,items);
        const groups=new Set();
        function fix(x){
          if(x.trial_limit==='ad_suffix')return note(t('广告覆盖整个后缀，不能单点放行。','An ad suffix cannot be bypassed for one domain.'));
          const download=!x.trial&&x.trial_limit==='exact_download';
          if(!draft||init||!baseline||wrongOwner||!x.trial&&!download||scoped&&x.domain!==focus.domain)return '';
          const v={domain:x.domain,source:x.after.traffic.source,owner:x.before.traffic.source};
          if(scoped&&focus.owner!==v.owner)return '';
          if((download||x.trial==='exact')&&!items.some(y=>y.domain===v.domain)){
            if(items.length>=8)return note(t('精确例外已达 8 条。','Eight exact exceptions already selected.'));
            return option(download?t('试算单域保留','Try exact keep'):t('试算精确豁免','Try exact exception'),changeCuts(proposal,items.concat(v)));
          }
          const group=v.owner+' / '+v.source;
          if(x.trial!=='order'||proposal.preserve||groups.has(group))return '';
          groups.add(group);
          return option(t('试算整组调序','Try group reorder'),{...retained,preserve:v});
        }
        let html=note((withdraw?t('撤回影响','Removal impact'):t('本机候选','Local candidate'))+' · '+tag(r.current_index)+' → '+tag(r.candidate_index))+
          (init?bodyNote(t('首次纳管不证明 HTTP 缓存等价。','First enrollment does not prove HTTP equivalence.')):'');
        if(guarded)html+=bodyNote(t('已核对本机下载文件，尚未切换。目标配置使用封存下载规则，重启时仍需核验。','Local downloads checked. The proposed configuration uses sealed download rules. Switching still requires runtime checks at restart.'));
        if(ready&&H.dirtyCount())html+=bodyNote(t('保留本页草稿，切换后需重新比较。','Draft retained. Reconcile after switching.'));
        if(r.state==='incomplete')html+=pause(r,c);
        else if(wrongOwner)html+=bodyNote(t('该域名未核实为所选业务。请返回检查生效归属和排除项。','Ownership not verified for this service. Check the active owner and exclusions.'));
        else if(!baseline)html+=bodyNote(init?t('请先准备同版基线。','Stage matching indices first.'):t('候选未更新或与登记不符。','Candidate unchanged or baseline mismatched.'));
        else if(!meta&&r.state==='reviewable')html+=bodyNote(t('没有受控域名文件，动态观测不能单独切换。','No managed domain file. Observations alone cannot be activated.'));
        else if(!ok)html+=pause(r,c);
        if(!init&&!withdraw&&r.state==='blocked')html+=note(t(
          '阻止候选不会冻结动态规则。原配置加载新缓存后，流量和 DNS 仍可能改道。请核对本机缓存与登记，试算可用修正。若仍有抢占，请准备新候选重审。',
          'Blocking the candidate does not freeze dynamic rules. New cache data can still reroute traffic and DNS. Check the cache against registration and try any available corrections. If conflicts remain, prepare a new candidate for review.'));
        if(scoped)html+=note(t('此处只试算所查域名的已核实变更。其他域名与后缀请逐页核对整个候选。','Trials here cover the requested domain only. Review the full candidate for other names and suffixes.'))+
          alt('pkAll',t('核对整份候选','Review full candidate'));
        if(c.acknowledged_overlap)html+=item(t('原已确认遮挡','Previously acknowledged overlaps'),c.acknowledged_overlap);
        if(c.existing_overlap)html+=item(t('既有遮挡','Existing overlaps')+' · '+c.existing_overlap,c.existing_example||'');
        html+=coverage(c);
        html+=continuity(c.continuity,proposal,items,draft&&!wrongOwner&&r.state==='correction_recheck_required'&&option);
        const show=recipe(retained);
        if(show.length){
          const removable=x=>draft&&!wrongOwner&&!c.continuity?.some(y=>y.domain===x.domain);
          const describe=x=>{
            if(x===proposal.preserve)return withdraw?t('恢复原下载顺序 · 整组','Restore download priority for the group'):t('整组顺序','Group order');
            if(x.source!=='ads_domain')return t('仅该域名','Exact only');
            return withdraw?t('恢复广告拦截，DNS 不外发。','Restore ad blocking and block DNS.'):
              t('只跳过此域名的广告来源，继续匹配。','Skip only this ad source for this domain, then continue matching.');
          };
          html+=section(withdraw?t('本次撤回','Removing'):t('本次纠正','Corrections'),show.map((x,i)=>
            item(member(x),describe(x))+
            (x.domain===detail?(q?note(t('已展开 · 下方核对流量与 DNS','Selected · Check traffic and DNS below')):''):alt('pkSee'+i,t('查看两路','View both routes')))+
            (removable(x)?alt('pkUndo'+i,t('取消本次试算','Undo trial')):'')).join(''));
          if(withdraw){
            const left=activeChoices().filter(x=>x.preserve?!proposal.preserve:!items.some(y=>
              y.source===x.exceptions[0].source&&y.domain===x.exceptions[0].domain&&y.owner===x.exceptions[0].owner));
            html+=section(t('继续保留','Retained corrections'),left.map(x=>
              item(member(recipe(x)[0]),x.preserve?t('整组顺序','Group order'):t('仅该域名','Exact only'))).join(''));
          }
          if(g?.subgroup){
            const sameGroup=g.subgroup.id===reg.active_recipe?.subgroup?.id;
            const old=sameGroup?reg.effective_position:g.subgroup.from;
            html+=item(g.subgroup.id+' · '+t('实际层/优先级','Effective layer/priority'),pos(old)+' → '+pos(g.effective_position));
            if(sameGroup)html+=item(t('个人声明','Declared'),pos(reg.declared_position)+' · '+t('原纠正依据','Original basis')+' '+pos(g.subgroup.from));
          }
          if(replaced.length)html+=item(t('替代临时保留项','Replaced temporary keeps'),replaced.join(' · '));
          if(c.retire_obsolete)html+=bodyNote(t('上游已移除部分规则，相关纠正将结束。','Obsolete corrections will end.'));
        }
        if(q&&baseline&&!init){
          const {before,after}=q;
          if(raw?.traffic.source==='ads_domain'&&before.traffic.source&&before.dns.source&&before.traffic.source!==raw.traffic.source&&
            after.traffic.source===before.traffic.source&&after.dns.source===before.dns.source&&
            before.traffic.target==='REJECT'&&after.traffic.target==='REJECT'&&after.dns.target==='BLOCK')
            html+=bodyNote(t('归属已交还业务，该业务仍拒绝连接。','The service regains ownership and still rejects the connection.'));
          const point=x=>routes({...c,changes:[x]});
          html+=raw?section(t('登记索引 → 未纠正','Registered index → raw'),point({...q,after:raw,risks:[]}))+
            section(t('未纠正 → 纠正后','Raw → corrected'),point({...q,before:raw})):
            section(t('域名核对','Domain check'),point(q));
          html+=context.details(c);
        }
        const count=r.change_count;
        if(r.state!=='incomplete')html+=section(t('索引对照 · 当前 → 目标','Indexes · current → proposed')+' · '+(count?offset+1:0)+'–'+(offset+rows.length)+'/'+count,
          routes(c,x=>fix(x)+(canLocate?context.links(x):''))||note(t('本页没有命中差异。','No match changes on this page.')));
        const footer=back();
        const finish=(title,labels,fn)=>consent(html,labels,title,fn,footer);
        if(next!==offset){
          draw(html,footer+btn('pkNext',t('下一页','Next page')));
          click('pkNext',()=>page(next));
        }else if(!ok){
          draw(html,footer);
        }else if(draft){
          const labels=reg.draft?{replace_draft:t('替换已保存提案，待用授权不变','Replace saved proposal only')}: {};
          finish(t('保存提案','Save proposal'),labels,()=>write({action:'save',proposal,fingerprint:fp,
            replace_draft:!!reg.draft},'saved',t('提案已保存，尚未批准。','Saved. Approval pending.')));
        }else if(binding&&!review){
          must(r.grant_state==='revalidated'&&(init?r.activation==='unverified_http':guarded?r.activation==='runtime_check_required':!r.activation),'E_CONFLICT');
          const labels={};
          if(init)labels.accept_unverified_http=t('允许首次纳管，接受现用 HTTP 缓存未经核实','Enroll despite unverified HTTP cache');
          labels.window_confirmed=t('允许本次重启代理，网络会短暂中断','Allow restart and brief interruption');
          html+=note(summary(binding)+t(' · 将使用本次授权，个人草稿不会提交。',' · Consumes this approval. Unsaved edits stay separate.'));
          finish(t('确认切换','Switch now'),labels,()=>write({action:'activate',grant_sequence:binding.sequence,
            initialize:init,accept_unverified_http:init,window_confirmed:true,confirm:true},'registered'));
        }else{
          must(digest(r.challenge));
          const flags={permission:c.requires_permission,order_permission:!!c.preserve,accept_scope_change:!!c.corrected_scope_changed};
          if(withdraw){
            must(r.scope==='active_withdrawal'&&typeof r.requires_restore_ads==='boolean'&&typeof r.requires_restore_download==='boolean');
            Object.assign(flags,{restore_ads:r.requires_restore_ads,restore_download:r.requires_restore_download,
              order_permission:r.requires_order_confirmation,accept_scope_change:r.requires_scope_confirmation,window_confirmed:true});
          }else{
            html+=note(t('批准将执行预检，不会切换。','Approval runs preflight only.'));
            flags.replace_grant=!!reg.grant;
            flags.confirm_retirement=!!c.retire_obsolete;
          }
          const labels={
            permission:t('允许本次放宽或保留例外','Allow listed scope or exceptions'),
            order_permission:t('允许调整下载顺序','Allow download reordering'),
            accept_scope_change:t('接受适用范围变化','Accept scope changes'),
            confirm_retirement:t('结束已失效的纠正','Retire obsolete corrections'),
            replace_grant:t('替换待用授权','Replace unused approval'),
            restore_ads:t('恢复拦截，DNS 不外发','Restore block including DNS'),
            restore_download:t('恢复下载优先','Restore download priority'),
            window_confirmed:t('允许重启代理并短暂断网','Allow restart and brief interruption')
          };
          for(const k of Object.keys(labels))if(!flags[k])delete labels[k];
          finish(withdraw?t('撤回并生效','Remove and apply'):t('预检并批准','Preflight and approve'),labels,
            ()=>write(withdraw?{action:'withdraw',confirm:true,challenge:r.challenge,fingerprint:fp,remove:proposal,...flags}:
              {action:'approve',confirm:true,challenge:r.challenge,...flags},withdraw?'registered':'authorized',
              t('预检通过，已批准。尚未切换。','Approved. Switch pending.')));
        }
        click('pkBack',goBack);
        const candidate=r.candidate_index;
        // Keep a prior successful trial on errors or when starting afresh.
        if(canLocate){
          const remember=(owner,name)=>alive()&&S.planAdmin&&!S.readError&&H.api.savedStamp()===key&&
            context.remember(reg,candidate,retained,name,owner);
          if(focus.edit)remember('',detail);
          context.bindLinks(remember);
        }
        // Back holds one set of choices, not a chain of old review responses.
        const prior={proposal,focus:{...focus,candidate}};
        click('pkAll',()=>begin('preview',proposal,prior,{candidate}));
        const edit=v=>begin('preview',v,prior,{candidate,edit:true,fresh:focus.fresh,domain:scoped?focus.domain:undefined});
        show.forEach((x,i)=>{
          click('pkSee'+i,()=>{detail=x.domain;return reload();});
          click('pkUndo'+i,()=>{
            const next=changeCuts(retained,items.filter(y=>y!==x));
            if(x===proposal.preserve)delete next.preserve;
            return edit(next);
          });
        });
        choices.forEach((v,i)=>click('pkFix'+i,()=>edit(v)));
      }
      return page(0);
    }
    return {inspect};
  };
})(window.HomeNetUI);
