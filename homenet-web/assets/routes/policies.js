/* SPDX-License-Identifier: GPL-3.0-or-later */
  const lt=(zh,en)=>H.biz05.t(zh,en);
  const copyLine=v=>JSON.parse(JSON.stringify(v));
  const refKind={pool:'self_pools',front:'front_groups',exit:'exit_groups'};
  const lineLabel=(d,key)=>{
    const [kind,id]=key.split(':');
    if(kind==='node'||kind==='sub')return groupName(kind==='node'?d.self_nodes:d.subs,id);
    if(kind==='front')return groupFront(d,id);
    if(kind==='exit')return groupName(d.exit_groups,id);
    if(kind==='pool')return groupName(d.self_pools,id);
    return H.biz05.exits(d).find(x=>x.id===key)?.name||key;
  };
  // Only direct bindings have setters. Indirect users appear in the impact
  // list, never as a second set of edits to the same shared resource.
  function lineRefs(d,key){
    const rows=[];
    function add(object,field,label,parent='',prefix='',dns=false,binding){
      if(!object||!Object.hasOwn(object,field)||prefix+object[field]!==key)return;
      rows.push({label,parent,dns,field,...binding,change:val=>{object[field]=val.slice(prefix.length)}});
    }
    const member=(g,parent,label,prefix='')=>g.forEach((_,i)=>add(g,i,label,parent,prefix));
    const label=g=>g.label||g.id;
    for(const p of d.self_pools)add(p,'front_group',lt('落地池','Landing pool')+' · '+label(p),'pool:'+p.id,'front:');
    for(const n of d.self_nodes)add(n.via,'front_group',lt('节点','Node')+' · '+label(n),'node:'+n.id,'front:');
    for(const g of d.exit_groups)member(g.members,'exit:'+g.id,lt('出口组','Exit group')+' · '+label(g));
    for(const [id,x] of Object.entries(d.general.media_exits||{}))member(x.members,id.toUpperCase(),streams[id]||id);
    for(const [id,x] of Object.entries(d.sensitive))member(x.pools,id.toUpperCase(),lineLabel(d,id.toUpperCase()),'pool:');
    for(const [k,ref] of [['default_landing_pool','PROXY'],['low_cost_pool','LOW_COST']])
      add(d.general,k,lineLabel(d,ref),ref,'pool:');
    for(const id of Object.keys(d.service_routes)){
      const stored=off(d,id)||omitted(d,id);
      add(d.service_routes,id,(stored?lt('保留固定项','Pin retained'):lt('固定服务','Pinned'))+' · '+id);
    }
    for(const id of Object.keys(d.general.business_parts||{}))add(d.general.business_parts,id,lt('内置分项','Built-in')+' · '+id);
    const title=x=>x.name&&x.name!==x.id?x.name+' ('+x.id+')':x.id;
    for(const group of d.business.groups||[])add(group,'exit',title(group)+' · '+lt('业务默认出口','Default service exit'),'','',false,{group});
    for(const rule of d.business.rules){
      const prefix=title(rule)+' · ';
      add(rule,'exit',prefix+lt('业务出口','Exit'),'','',false,{rule});
      add(rule,'dedicated_exit',prefix+lt('专线预设','Dedicated preset'),'','',false,{rule});
      add(rule,'fallback',prefix+lt('备用','Backup'));
      add(rule,'dns',prefix+lt('独立 DNS','Independent DNS'),'','',true);
    }
    for(const rec of d.business.standalone||[])add(rec,'exit',rec.domain+' · '+lt('精确 DNS','Exact DNS'),'','',true);
    d.custom_rules.forEach((r,i)=>{
      const name=lt('自定义规则','Custom rule')+' #'+(i+1);
      add(r,'target',name);add(r,'dns_target',name+' · DNS','','',true);
    });
    return rows;
  }

  function dependents(d,key,bindings){return usageIndex(d,bindings)(key).map(useSummary);}
  const useBtn=(d,key)=>'<button class="btn sm" data-ln-info="'+esc(key)+'" translate="no">'+lt('关联','Usage')+'</button>';
  const inheritedExit=ref=>ref.field==='exit'&&ref.rule?.inherit;
  const scopeBox=(d,key)=>{
    const uses=lineRefs(d,key);
    if(!uses.length)return '';
    const action=r=>r.group?lt('复制并同步继承子组','Copy for default and inherited groups'):
      inheritedExit(r)?lt('复制并改为固定','Copy and pin this group'):lt('复制一份，仅改','Copy only for');
    return '<div class="field lnScope" translate="no"><label for="lnScope">'+lt('修改范围','Edit scope')+'</label><select class="select" id="lnScope">'+
      '<option value="all">'+lt('修改共享配置，影响所有引用','Edit for every user')+'</option>'+
      uses.map((r,i)=>'<option value="'+i+'">'+action(r)+' · '+esc(r.label)+'</option>').join('')+
      '</select>'+(key.startsWith('pool:')?'':'<div class="field-hint">'+esc(dependents(d,key).join(' · '))+'</div>')+'</div>';
  };
  function savedLineKey(d,key){
    if(!key)return;
    const [kind,id]=key.split(':');
    return d?.[refKind[kind]]?.some(g=>g.id===id)?key:undefined;
  }
  function newLineId(d,kind){
    const {freeID,intentIDs}=window.HomeNetApi;
    return freeID(intentIDs(d),kind+'_');
  }
  function copyLabel(label,id){
    const tail=' · '+id, utf8=new TextEncoder();
    let name='', remaining=32-utf8.encode(tail).length;
    for(const ch of label){
      remaining-=utf8.encode(ch).length;
      if(remaining<0)break;
      name+=ch;
    }
    return name.trimEnd()+tail;
  }
  function viaText(d,ref){
    if(!ref)return lt('无前置','No first hop');
    const [kind,id,area]=ref.split(':');
    const name=choiceName(kind==='sub'?d.subs:d.self_nodes,id);
    return (kind==='sub'?lt('订阅','Subscription')+' · ':'')+name+(area?' · '+area:'');
  }
  function pathText(d,projection,key){
    if(projection.state==='unknown'){
      const target=H.biz05.exits(d).find(x=>x.id===key);
      if(!target)return lt('未配置','Not configured');
      if(target.disabled)return lt('暂无可用线路','No available path');
      return lt('路径未判定','Paths unknown');
    }
    if(projection.state==='direct')return lt('本地直连','Local direct');
    if(projection.state==='reject')return lt('拒绝连接，DNS 不外发','Reject, no DNS requests');
    return projection.paths.map(p=>p.landing.startsWith('sub:')?viaText(d,p.landing):
      viaText(d,p.front)+' → '+viaText(d,p.landing)).join(' / ')+
      (projection.count>projection.paths.length?' … '+lt('共','Total')+' '+projection.count:'');
  }
  const lineCancel=()=>'<button class="btn" data-close>'+lt('取消','Cancel')+'</button>';
  function pathDescription(before,d,p){
    return '<div class="lnCompare"><small>'+lt('已保存','Saved')+'</small><b>'+esc(pathText(before,p.saved,p.previous))+
      '</b><small>'+lt('草稿','Draft')+'</small><b>'+esc(pathText(d,p.draft,p.target))+'</b></div>';
  }
  const sharedHopNote=()=>'<p class="field-hint" translate="no">'+lt('同组前置共用选路。某个前置到单个落地故障时，不保证换用下一前置。要分别切换，可为同一落地建两个池，各指定一个前置，再按顺序加入出口。','A first-hop group selects one shared route. Failure to one landing may not switch first hops. For independent paths, use two pools for the same landing with different first hops, then order them in the exit.')+'</p>';
  function usageRows(d,rows){
    function item(x){
      const jump=(owner,id,text)=>'<button class="btn sm" data-ln-biz="'+esc(owner)+'"'+
        (id?' data-ln-rule="'+esc(id)+'"':'')+' data-ln-ref="'+esc(x.key)+'">'+esc(text)+'</button>';
      const text=useText(x);
      if(x.owner||x.service)return jump(x.owner||'',x.rule||x.service,text);
      if(x.domain){
        // A single exact DNS entry can apply to several overlapping groups.
        const groups=d.business.rules.filter(r=>r.kind==='personal'&&H.biz05.matches(r,x.domain));
        if(groups.length)return groups.map(r=>jump(r.owner,r.id,text+' · '+r.id)).join('');
      }
      return '<span>'+esc(text)+'</span>';
    }
    return '<b>'+lt('引用与影响','Used by')+' · '+rows.length+'</b>'+
      [0,backup,retained,disabledRef].map(rank=>{
        const items=rows.filter(r=>r.rank===rank);
        return items.length?'<p>'+useState(rank)+'</p><div class="lnTags" data-ln-rank="'+rank+'">'+items.map(item).join('')+'</div>':'';
      }).join('')+(!rows.length?lt('暂无显式关联','No explicit references'):'');
  }
  function lineInfo(d,key){
    const saved=S.saved,current=lineGuard(d,()=>true);
    const title=lineLabel(d,key),id=key.split(':')[1];
    openModal(lt('线路关联','Path usage')+' · '+title+(id&&id!==title?' ('+id+')':''),
      '<div id="lnInfo" translate="no"><div id="lnWhere"></div>'+sharedHopNote()+'<div id="lnUsers"></div></div>',
      '<button class="btn" data-close>'+lt('关闭','Close')+'</button>',async()=>{
        const box=$('lnWhere'),users=$('lnUsers');
        const live=()=>box.isConnected&&current();
        users.onclick=e=>{
          const b=e.target.closest('[data-ln-biz]');
          if(!b||!live())return;
          closeModal();
          H.focusBusiness(b.dataset.lnBiz,b.dataset.lnRule);
          if(S.route==='biz')H.render();else document.querySelector('[data-tab="biz"]').click();
        };
        const note=lt('配置路径，未检测在线状态。','Configured paths. Availability not measured.');
        const unknown=lt('路径未判定','Paths unknown');
        box.textContent=note;
        try{
          const view=H.api.routeView(d);
          const rows=usageIndex(view)(key);
          users.innerHTML=usageRows(view,rows);
          const [kind,id]=key.split(':');
          if(kind==='front'||kind==='node'||kind==='sub'){
            const line=(kind==='front'?view.front_groups:kind==='node'?view.self_nodes:view.subs).find(g=>g.id===id);
            if(!line)box.textContent=lt('未配置','Not configured');
            else if(kind==='front')box.textContent=line.members.length?lt('前置顺序','First-hop order')+' · '+
              line.members.map(m=>viaText(d,m)).join(' → ')+' · '+note:lt('需要修正','Needs correction');
            return;
          }
          const exit=H.biz05.exits(view).find(x=>x.id===key);
          const pool=kind==='pool'&&view.self_pools.find(p=>p.id===id);
          if(!exit||(pool?.auto?!pathNodes(view,pool).length:exit.disabled)){
            box.textContent=!exit?lt('未配置','Not configured'):lt('需要修正，暂无可用线路','Needs correction. No available path.');
            return;
          }
          if(!H.biz05.canEdit()){box.textContent=unknown;return;}
          const r=await H.api.inspectPaths(d,key);
          if(!live())return;
          const assigned={...serviceBases(view),...view.service_routes};
          if(r.defaults&&Object.entries(r.defaults).some(([id,to])=>to!==assigned[id])){
            const focus=users.contains(document.activeElement)&&document.activeElement.dataset;
            users.innerHTML=usageRows(view,usageIndex(view,r.defaults)(key));
            if(focus)Array.from(users.querySelectorAll('button')).find(b=>b.dataset.lnRef===focus.lnRef&&b.dataset.lnRule===focus.lnRule)?.focus({preventScroll:true});
          }
          box.innerHTML=pathDescription(saved,d,r.paths)+'<p class="field-hint">'+(r.blocked?lt('需要修正','Needs correction')+' · ':'')+note+'</p>';
        }catch(e){if(live())box.textContent=H.biz05.error(e)||unknown;}
      });
  }

  function replaceLine(d,key){
    if(!H.biz05.canEdit())return;
    const [kind,id]=key.split(':'), field=refKind[kind], saved=S.saved, current=lineGuard(d);
    const refs=lineRefs(d,key), hasDNS=refs.some(r=>r.dns);
    const targets=kind==='exit'?H.biz05.exits(d,hasDNS).filter(x=>!x.disabled):
      d[field].map(g=>({id:kind+':'+g.id,name:g.label||g.id}));
    const choices=targets.filter(x=>x.id!==key);
    const names=H.biz05.labels(choices);
    const userList=dependents(d,key);
    const title=lt('删除与替换','Remove or replace');
    const requires=refs.length>0;
    openModal(title+' · '+lineLabel(d,key),
      '<div translate="no"><p>'+esc(userList.join(' · ')||lt('没有显式引用','No explicit references'))+'</p>'+
      (requires?'<label for="lnPick">'+lt('替换全部引用','Replace all references')+'</label><select class="select" id="lnPick"><option value="">'+
      (choices.length?lt('选择替代项','Choose a replacement'):lt('请先添加替代项','Add another resource first'))+'</option>'+
      choices.map(x=>'<option value="'+esc(x.id)+'">'+esc(names.get(x.id))+'</option>').join('')+'</select>':'')+
      (hasDNS?'<p class="field-hint">'+lt('包含独立 DNS，不能选择拒绝出口。','Independent DNS cannot use a rejecting exit.')+'</p>':'')+
      '<div id="lnPreview" aria-live="polite"></div></div>',lineCancel()+'<button id="lnReplace" class="btn danger" disabled>'+lt('从草稿删除','Remove from draft')+'</button>',()=>{
        const btn=$('lnReplace'),output=$('lnPreview'),pick=$('lnPick');
        let serial=0;
        const live=()=>btn.isConnected&&current();
        const prepare=async()=>{
          const token=++serial;
          btn.disabled=true;btn.onclick=null;output.replaceChildren();
          const to=pick?.value;
          if(!live()||requires&&!choices.some(x=>x.id===to))return;
          const next=copyLine(d);
          const changes=lineRefs(next,key);
          for(const r of changes)r.change(to);
          next[field]=next[field].filter(x=>x.id!==id);
          const gated=changes.filter(x=>x.rule?.strict&&H.biz05.multiple(next,x.rule[x.field]));
          if(gated.length){
            output.innerHTML='<p class="notice amber">'+lt('替代出口允许其他落地。解除固定将同时影响日常和专线预设，请单独确认。','The replacement allows other landings. Unlocking applies to both balanced and dedicated presets. Confirm separately.')+'</p>'+
              '<label class="check-pill"><input id="lnUnlock" type="checkbox">'+esc(gated.map(x=>x.label).join(' · '))+'</label>';
            const check=document.createElement('div');
            output.append(check);
            const unlock=$('lnUnlock');
            unlock.onchange=()=>{
              if(token!==serial||!live())return;
              if(!unlock.checked){prepare();return;}
              for(const r of gated)r.rule.strict=false;
              validate(check);
            };
          }else await validate(output);
          async function validate(output){
            if(!live()||token!==serial)return;
            output.textContent=lt('核对引用中…','Checking references…');
            const old=savedLineKey(saved,key);
            try{
              const scope=requires&&kind!=='front'?await H.api.inspectPaths(next,to,old):null;
              const check=scope||await H.biz05.preview(next);
              if(!live()||token!==serial)return;
              if(scope?scope.blocked||scope.paths.draft.state==='unknown':check.business_review.blocked)
                throw {code:'INVALID_EXIT'};
              const wider=gated.length||scope?.paths.expanded||scope?.permission||check.business_review?.requires_permission;
              output.innerHTML=(scope?pathDescription(saved,next,scope.paths):'')+
                (wider?'<label class="brConsent"><input type="checkbox" id="lnExpand">'+lt('我同意调整以上引用和路径范围。提交时仍须复核。','Allow changing these bindings and paths. Final review is still required.')+'</label>':'');
              const consent=$('lnExpand');
              if(consent)consent.onchange=()=>{btn.disabled=!consent.checked};
              btn.disabled=!!consent;
              btn.onclick=()=>{
                if(token!==serial||!live()||pick?.value!==to||gated.length&&!$('lnUnlock')?.checked||
                  consent&&(!consent.checked||consent.isConnected===false))return;
                S.draft=next;closeModal();render();
              };
            }catch(e){
              if(live()&&token===serial){
                output.textContent=H.biz05.error(e)||lt('无法替换，请核对重复成员、固定落地和 DNS。','Check duplicate members, fixed landings and DNS.');
                const b=document.createElement('button');b.className='btn sm';b.textContent=lt('重试','Retry');b.onclick=prepare;output.append(b);
              }
            }
          }
        };
        if(pick)pick.onchange=prepare;
        else prepare();
      });
  }

  // A scoped copy edits one binding. Inherited exits mirror the parent,
  // while copying a child alone pins it. Replace-all keeps inheritance.
  function scopedCopy(next,key,edited){
    const mode=$('lnScope')?.value;
    if(!mode||mode==='all')return false;
    const kind=key.split(':')[0],list=next[refKind[kind]];
    const ref=lineRefs(next,key)[Number(mode)];
    if(!ref||list.length>=(kind==='pool'?16:8))throw Error(lt('请检查分组数量和引用','Check group limits and bindings'));
    const clone={...edited,id:newLineId(next,kind)};
    if(clone.label&&list.some(x=>x.label===clone.label))clone.label=copyLabel(clone.label,clone.id);
    const exit=kind+':'+clone.id;
    if(ref.group)next.business=H.biz05.withGroup(next.business,{...ref.group,exit},new Set(),new Set());
    else{
      ref.change(exit);
      if(inheritedExit(ref))delete ref.rule.inherit;
    }
    list.push(clone);
    return true;
  }

  // Capture the base when opening, not when the user eventually clicks.
  // A read of the same confirmed revision may replace S.saved mid-check.
  function lineGuard(d, editable=H.biz05.canEdit){
    const base=S.savedStamp, gen=S.generation, saved=S.saved;
    const session=H.api.planSession?.(), draft=JSON.stringify(d);
    return ()=>{
      if(d===S.draft&&gen===S.generation&&session===H.api.planSession?.()&&draft===JSON.stringify(d)&&editable()&&
        (base?base===S.savedStamp&&base===H.api.savedStamp():saved===S.saved))return true;
      toast(lt('配置已变化或尚未核实，请重新读取后再编辑。','Settings changed or unavailable. Refresh before editing.'));
      return false;
    };
  }
  async function saveLine(d, next, button, inspect, current){
    if(button.disabled||!current())return;
    const body=$('modalBody');
    const live=()=>button.isConnected&&current();
    const edit=()=>{changed=true};
    let changed=false;
    button.disabled=true;
    body.addEventListener('input',edit);body.addEventListener('change',edit);body.addEventListener('click',edit);
    try {
      if(inspect){
        const r=await H.api.inspectPaths(next);
        if(r.blocked)throw {code:'INVALID_EXIT'};
      }
      if(!live())return;
      if(changed)return toast(lt('编辑已变化，请重新保存。','Edited while checking. Save again.'));
      S.draft=next;
      closeModal();render();
    }catch(e){
      if(live())toast(H.biz05.error(e)||lt('请检查前置、落地及关联业务。','Check first hops, landings and linked services.'));
    }finally{
      body.removeEventListener('input',edit);body.removeEventListener('change',edit);body.removeEventListener('click',edit);
      if(button.isConnected)button.disabled=false;
    }
  }

  function policyCard(d,projected){
    const enabled=pathsEnabled(),disabled=H.biz05.canEdit()?'':' disabled';
    const summary=ref=>{
      if(!ref.startsWith('pool:'))return viaText(d,ref);
      const pool=d.self_pools.find(p=>'pool:'+p.id===ref);
      if(!pool||!projected)return lt('未配置或未判定','Not configured or unknown');
      const nodes=pathNodes(projected,pool),label=pool.label||pool.id;
      if(!nodes.length)return label+' · '+lt('无匹配节点','No matching nodes');
      const view=nodes.slice(0,2).map(n=>{
        const via=pool.front||pool.front_group?null:n.via;
        const group=pool.front_group||via?.front_group;
        let start=lt('无前置','No first hop');
        if(group){
          const g=d.front_groups.find(x=>x.id===group);
          start=g?.members.length===1&&g.fallback==='reject'?viaText(d,g.members[0]):groupFront(d,group);
        }else if(via?.upstream)start=viaText(d,'sub:'+via.upstream+(via.region?':'+via.region:''));
        else if((pool.front&&pool.front!=='direct')||via)start=lt('自动','Auto')+(via?.region?' · '+via.region:'');
        return start+' → '+(n.label||n.id);
      });
      const automatic=pool.auto||pool.strategy&&pool.strategy!=='fallback';
      return label+' · '+(automatic?lt('动态选择','Dynamic')+' · ':'')+view.join(' / ')+(nodes.length>2?' …':'');
    };
    const groupCard=(g,front)=>{
      const key=(front?'front:':'exit:')+g.id;
      const members=g.members.map(summary);
      const rules=d.business.rules.filter(r=>[r.exit,r.dedicated_exit].includes(key));
      const kind=front?'hop':rules.some(r=>r.template==='payment')?'pay':rules.some(r=>r.template==='game')?'game':'route';
      const icon={hop:'M4 4h6v6H4zM14 14h6v6h-6zM7 10v7h7M10 7h7v7',
        game:'M8 6h8q4 0 5 9l1 4-2 1-5-4H9l-5 4-2-1 1-5Q4 6 8 6M6 11h4M8 9v4M15 12h.3M18 10h.3',
        pay:'M3 5h18v14H3zM3 10h18M7 15h4',route:'M5 8v6q0 3 3 3h12m-4-4 4 4-4 4M7 6a2 2 0 1 1-4 0 2 2 0 0 1 4 0'};
      const ref=esc(key);
      return '<div class="lnRow"><div class="lnTitle"><span class="lnArt '+kind+'">'+H.symbol(icon[kind])+'</span><div><strong translate="no">'+
        esc(g.label||g.id)+'</strong></div></div>'+
        '<div translate="no"><b>'+esc(members[0])+'</b>'+(members.length>1?'<small>'+lt('备用','Backup')+' · '+esc(members.slice(1).join(' / '))+'</small>':'')+'</div>'+
        '<div><span>'+pathTail(g)+'</span>'+(g.fast_recovery?'<small>快速复测</small>':'')+'<small data-path-live="'+ref+'"></small></div>'+
        '<div class="lnBtns"><button class="btn sm" data-path="'+(front?'front':'exit')+'_groups" data-id="'+esc(g.id)+'"'+disabled+'>编辑</button>'+
        moreMenu(useBtn(d,key)+(!front&&H.combinations?.read(d,key)?'<button class="btn sm" data-compose="'+ref+'" translate="no"'+disabled+'>'+lt('编辑路径组合','Edit path order')+'</button>':'')+
          '<button class="btn sm" data-ln-copy="'+ref+'" translate="no"'+disabled+'>'+lt('复制','Copy')+'</button><button class="btn sm danger-text" data-ln-remove="'+ref+'" translate="no"'+disabled+'>'+lt('删除与替换','Remove or replace')+'</button>')+'</div></div>';
    };
    return '<div id="pathPanel">'+(enabled?      (d.exit_groups.length?'<div class="lnRow lnHead" translate="no"><span>'+lt('出口','Exit')+'</span><span>'+lt('首选与备用','Preferred / backup')+'</span><span>'+lt('断联时','On failure')+'</span><span>'+lt('操作','Actions')+'</span></div>':'')+
      d.exit_groups.map(g=>groupCard(g,false)).join(''):'')+usesBlock(d)+
      '<div class="field-hint lnHelp" translate="no">'+lt('无前置仍经过落地节点。本地直连不使用任何节点。','No first hop still uses a landing node. Local direct uses neither.')+'</div></div>'+
      mediaBlock(d)+(enabled?'<div id="frontCard"><div class="lnHeading"><b translate="no">'+lt('前置池','First-hop pools')+' · '+d.front_groups.length+'</b>'+
      '<button class="btn sm" data-path="front_groups"'+(d.front_groups.length>=8?' disabled':disabled)+'>+ 添加前置组</button></div>'+
      (d.front_groups.map(g=>groupCard(g,true)).join('')||'<p class="field-hint" translate="no">'+lt('选用直达的自建节点或订阅，为落地池提供中转。','Relay to a landing through a direct self-hosted node or subscription.')+'</p>')+'</div>':'');
  }
  function bindPolicies(d,projected){
    const strategy=$('strategy');
    const usage=projected&&usageIndex(projected);
    for(const b of H.all('[data-ln-info]')){
      const key=b.dataset.lnInfo;
      if(usage)b.textContent=lt('关联','Usage')+' '+usage(key).length;
      b.onclick=()=>lineInfo(d,key);
    }
    for(const b of H.all('[data-ln-remove]'))b.onclick=()=>replaceLine(d,b.dataset.lnRemove);
    for(const b of H.all('[data-ln-copy]'))b.onclick=()=>{
      const [kind,id]=b.dataset.lnCopy.split(':'),field=refKind[kind];
      const g=d[field].find(g=>g.id===id);
      if(kind==='pool')openPool(id,true);
      else pathEditor(d,field,g,true);
    };
    for(const b of H.all('[data-path]'))b.onclick=()=>pathEditor(d,b.dataset.path,d[b.dataset.path].find(g=>g.id===b.dataset.id));
    if(!H.biz05.canEdit()){
      for(const b of strategy.querySelectorAll('button,select,input'))
        if(b.id!=='poolRefresh'&&!b.dataset.lnInfo)b.disabled=true;
    }
  }
  const skipConsent=()=>'<label class="brConsent" id="lnConsent" translate="no" hidden><input type="checkbox" id="lnSkip">'+
    lt('我同意直接连接落地节点，节点可能看到本地公网 IP。共用这条线路的业务也会受影响。','Allow a direct connection to the landing node. It may see my public IP. This affects all services sharing the route.')+'</label>';
  function setSkip(value){
    $('lnConsent').hidden=!value;
    $('lnSkip').checked=false;
  }
  function consentOK(){
    if(!$('lnConsent').hidden&&!$('lnSkip').checked){
      toast(lt('请先确认直接连接落地节点的风险。','Confirm skipping the first hop first.'));
      $('lnSkip').focus();return false;
    }
    return true;
  }
