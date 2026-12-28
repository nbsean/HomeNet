/* SPDX-License-Identifier: GPL-3.0-or-later */
  function quickRecheck(id,checked,detail){
    return '<label class="check-pill block"><input id="'+id+'" type="checkbox"'+(checked?' checked':'')+'><span>快速复测</span></label>'+
      '<div class="field-hint">平时保留低频检查，断联后仅加快复测。首选恢复后可能自动切回。固定线路失效时内核可能清除固定选择。'+detail+'</div>';
  }
  // A live selection belongs to the saved path, including its upstream
  // dependencies. Propagate draft edits in hop order, never by label.
  function pendingLines(saved,draft){
    const pending=new Set();
    function check(field,kind,depends){
      const before=new Map(saved[field].map(x=>[x.id,x]));
      for(const item of draft[field]){
        const old=before.get(item.id);
        before.delete(item.id);
        if(JSON.stringify(old)!==JSON.stringify(item)||depends?.(item))pending.add(kind+':'+item.id);
      }
      for(const id of before.keys())pending.add(kind+':'+id);
    }
    const member=ref=>pending.has(ref.split(':',2).join(':'));
    check('subs','sub');
    const subs=pending.size>0;
    check('self_nodes','node');
    check('front_groups','front',g=>g.members.some(member)||g.fallback==='standard'&&subs);
    check('self_pools','pool',p=>{
      if(p.front_group&&pending.has('front:'+p.front_group))return true;
      if(p.front&&p.front!=='direct'&&subs)return true;
      if(p.auto&&autoIDs(draft,p.auto).join()!==p.nodes.join())return true;
      return p.nodes.some(id=>{
        if(pending.has('node:'+id))return true;
        if(p.front_group||p.front)return false;
        const v=draft.self_nodes.find(n=>n.id===id)?.via;
        return v&&(v.front_group?pending.has('front:'+v.front_group):v.upstream?pending.has('sub:'+v.upstream):subs);
      });
    });
    const daily=draft.general.default_landing_pool;
    const proxyChanged=subs||daily!==saved.general.default_landing_pool||pending.has('pool:'+daily);
    check('exit_groups','exit',g=>g.members.some(member)||g.fail_closed===false&&proxyChanged);
    return pending;
  }
  function poolStatus(h){
    for(const key of ['ai','hq_ip']){
      const el=$('use_'+key)?.querySelector('.item-main');
      if(!el)continue;
      el.querySelector('[data-recovery]')?.remove();
      const hint=!h?.busy&&recoveryHint(h,key.toUpperCase());
      if(hint){
        const line=document.createElement('div');
        line.className='item-meta';line.dataset.recovery='';line.textContent=hint;el.appendChild(line);
      }
    }
    if(h?.busy){
      for(const el of H.all('[data-path-live],[data-pool-health]'))el.textContent=probeErrors.busy;
      return;
    }
    const hint=H.healthHint(h);
    const pending=pendingLines(S.saved,S.draft);
    for(const el of H.all('[data-path-live]')){
      const key=el.dataset.pathLive,ref=h?.paths?.[key],s=h?.front_checks?.[key];
      if(hint||pending.has(key)){el.textContent=hint||'尚未生效';continue;}
      el.textContent=ref?'当前选择 · '+exitName(S.saved,ref):h?.low_memory?'内存不足，等待复核':'等待复核';
      if(ref&&s?.to===ref&&s.recheck) el.textContent+=' · '+({target:'检测地址可能异常',landing:'前置正常，请检查落地',unconfirmed:'前置待确认'}[s.recheck]||'正在复核');
    }
    for(const el of H.all('[data-pool-health]')){
      const id=el.dataset.poolHealth,p=S.saved.self_pools.find(x=>x.id===id);
      if(!p||pending.has('pool:'+id)){
        el.textContent='尚未生效';continue;
      }
      const {selected,nodes,summary}=H.poolView(h,p);
      const stat=nodes?.[selected];
      el.textContent=!nodes?summary:['生效中',summary,
        selected?exitName(S.saved,'node:'+selected):'',stat?.alive&&stat.delay>0?stat.delay+' ms':'',
        stat?.front===false?'前置异常':stat?.front?'前置正常':''].filter(Boolean).join(' · ');
    }
  }
  function sortPools(d,cur){
    let order=[...cur];
    const box=$('useOrder');
    const draw=()=>{
      const checked=d.self_pools.filter(p=>$('useP_'+p.id).checked).map(p=>p.id);
      order=order.filter(id=>checked.includes(id)).concat(checked.filter(id=>!order.includes(id)));
      box.innerHTML=order.length<2?'':order.map((id,i)=>'<div class="item-row"><span class="pill accent">'+(i+1)+'</span><span class="item-main">'+esc(exitName(d,'pool:'+id))+'</span><button class="btn ghost sm" data-rank="'+i+'" aria-label="上移"'+(!i?' disabled':'')+'>↑</button></div>').join('');
    };
    for(const p of d.self_pools)$('useP_'+p.id).onchange=draw;
    box.onclick=e=>{const i=Number(e.target.dataset.rank);if(i>0){order.splice(i-1,0,order.splice(i,1)[0]);draw();}};
    draw();return ()=>order;
  }
  H.locateField=path=>{
    const [section,key]=String(path).split(/[.\[\]]+/), i=Number(key);
    const d=S.draft;
    if(section==='service_routes')return H.jumpTo('serviceDetails');
    const id=({subs:'btnAddSub',self_pools:'poolList',self_nodes:'routesNodesMore',custom_rules:'ruleDetails',sensitive:'useList'})[section]||
      ({media_exits:'mediaGroup',default_landing_pool:'use_def',low_cost_pool:'use_eco'})[key]||'routesMore';
    const el=$(id)||$('strategy');
    if(!el)return;
    H.reveal(el);
    el.scrollIntoView({block:'center'});
    if(id==='mediaGroup'){
      const k=path.split('.')[2];
      if($(id)&&Object.hasOwn(streams,k))editMedia(d,k);
    }else if(section==='self_pools'&&d.self_pools[i])openPool(d.self_pools[i].id);
    else if(section==='self_nodes'&&d.self_nodes[i])openNode(d.self_nodes[i].id);
    else if(section==='subs'){
      const sub=d.subs.find(a=>a.id===d.sub_primary);
      const index=d.subs.indexOf([sub,...d.subs.filter(a=>a!==sub)][i]);
      if(index>=0)openEditSub(index);
    }
    else if(section==='custom_rules'&&d.custom_rules[i])openRule(i);
    else if(section==='sensitive'&&['ai','hq_ip'].includes(key))openUse(key);
    else if(id==='use_def'||id==='use_eco')openUse(id.slice(4));
  };
  // Keep selection separate from transport. A front can never list a pool,
  // another group or a relay node. The backend rechecks references on save.
  const pathsEnabled=()=>hasCap('path_groups');
  const pathGroups=d=>[...(d.front_groups||[]),...(d.exit_groups||[])];
  const usesSub=(d,id)=>pathGroups(d).some(g=>g.members.some(m=>m.startsWith('sub:')&&(!id||m.split(':')[1]===id)));
  const groupName=(groups,id)=>groups?.find(x=>x.id===id)?.label||id;
  // Display the stable ID only when two labels in the same list collide.
  const choiceName=H.choiceName=(list,id)=>{
    const name=groupName(list,id);
    return list.some(n=>n.id!==id&&(n.label||n.id)===name)?name+' ('+id+')':name;
  };
  const groupFront=(d,id)=>groupName(d.front_groups,id);
  const groupOptions=(d,id)=>(d.front_groups||[]).map(g=>'<option value="front:'+esc(g.id)+'"'+(id===g.id?' selected':'')+'>'+esc(g.label||g.id)+'</option>').join('');
  const pathRegions=(d,pick)=>((S.enums&&S.enums.regions)||Object.keys(REGION_ZH)).map(r=>'<option value="'+esc(r)+'"'+(pick===r?' selected':'')+'>'+esc(mediaRegions[r]||r)+'</option>').join('');
  const autoIDs=(d,a)=>window.HomeNetApi.autoIDs(d.self_nodes,a);
  function pathNodes(d,p){
    const ids=p.auto?autoIDs(d,p.auto):p.nodes;
    return ids.map(id=>d.self_nodes.find(n=>n.id===id)).filter(Boolean);
  }
  // Summarize the saved pool, not the first subscription cached by the pool editor.
  H.savedFront=(d,p)=>{
    if(p.front_group)return groupFront(d,p.front_group);
    if(p.front==='direct')return '';
    const ways=p.front?[]:pathNodes(d,p).map(n=>n.via);
    const via=ways[0];
    if(ways.some(v=>v?.front_group!==via?.front_group||v?.upstream!==via?.upstream||
        v?.role!==via?.role||v?.region!==via?.region)){
      return ways.every(Boolean)?lt('多条中转','Multiple relays'):lt('部分中转','Mixed relays');
    }
    if(via?.front_group)return groupFront(d,via.front_group);
    const role=p.front||via?.role;
    const text=role==='low_cost_only'?'仅低成本':role&&ROLE_ZH[role];
    const name=via?.upstream?groupName(d.subs,via.upstream):text&&
      (window.HomeNetI18n.lang()==='en'?window.HomeNetI18n.tr(text):text);
    return [name,via?.region].filter(Boolean).join(' · ');
  };
  function poolInfo(d,p){
    const ns=pathNodes(d,p);
    const routes=new Set(ns.map(n=>JSON.stringify(n.via||null)));
    const multi=routes.size>1;
    const pinned=ns.length&&ns.every(n=>n.via?.upstream&&n.via.upstream===ns[0].via.upstream);
    const special=!pinned&&(multi||ns.some(n=>n.via?.front_group||n.via?.region));
    const direct=ns.filter(n=>n.mode==='direct').length;
    const old=S.saved?.self_pools.find(x=>x.id===p.id);
    const drift=old&&p.mode===old.mode&&p.via===old.via&&
      (p.mode==='direct'?direct!==ns.length:p.mode==='relay'&&direct>0);
    const name=p.front_group?groupFront(d,p.front_group):p.front==='low_cost_only'?'仅低成本':fronts[p.front]||
      (drift||p.auto||special||p.mode==='mixed'?(!ns.length?'无匹配节点':direct===ns.length?'直连':direct?lt('混合 · 直连 ','Mixed · Direct ')+direct+lt(' / 中转 ',' / Relay ')+(ns.length-direct):multi?'多条中转':'经中转'):p.mode==='direct'?'直连':'经中转');
    return {name:(p.auto?'自动 · ':'')+name,locked:drift||special||p.auto||p.front_group||p.mode==='mixed',labels:ns.map(n=>n.label).join('、')};
  }
  function frontClash(d,id,nodes){
    return d.front_groups?.find(x=>x.id===id)?.members.some(m=>m.startsWith('node:')&&nodes.includes(m.slice(5)));
  }
  const pathFallback={reject:'拒绝连接',standard:'回落标准前置',direct:'直接连接落地节点'};
  const pathTail=g=>g.fallback?pathFallback[g.fallback]:g.fail_closed?'拒绝连接':'回落日常默认';
  function pathEditor(d,key,g,copy=false){
    const current=lineGuard(d);
    if(!H.biz05.canEdit())return;
    const front=key==='front_groups',list=d[key],members=[...(g?.members||[])];
    const kind=front?'front':'exit',original=kind+':'+g?.id;
    const editing=g&&!copy,id=editing?g.id:newLineId(d,kind);
    if(!editing&&list.length>=8)return toast(lt('最多 8 个分组','Up to 8 groups'));
    const target='exit:'+id;
    const primary=front?d.self_nodes.filter(n=>n.mode==='direct'):d.self_pools;
    const title=front?(editing?'编辑前置组':'添加前置组'):(editing?'编辑出口组':'添加出口组');
    const options=primary.map(n=>(front?'node:':'pool:')+n.id).concat(d.subs.map(a=>'sub:'+a.id));
    const opts=options.map(x=>'<option translate="no" value="'+esc(x)+'">'+esc(x.startsWith('sub:')?choiceName(d.subs,x.slice(4)):exitName(d,x,ruleLabel))+'</option>').join('');
    const foot=(editing?'<button class="btn ghost danger-text" id="pathDelete">删除</button>':'')+H.saveButtons('pathSave','加入草稿');
    openModal(title,(editing?scopeBox(d,original):'')+skipConsent()+
      H.fieldLabel('pathLabel','显示名称')+'<input class="input" maxlength="32" id="pathLabel" value="'+esc(copy?id:g?.label||g?.id||'')+'"></div>'+
      '<div class="field"><div class="field-label">'+(front?'前置顺序 · 仅直连节点和订阅':'出口顺序 · 落地池和订阅')+'</div><div id="pathList"></div>'+
      '<div class="exitPick"><select class="select" id="pathPick" aria-label="选择线路"><option value="">添加线路…</option>'+opts+'</select>'+
      '<select class="select" id="pathRegion" aria-label="订阅地区" hidden><option value="">不限地区</option>'+pathRegions(d)+'</select><button class="btn sm" id="pathAdd">添加</button></div></div>'+
      H.fieldLabel('pathFail','全部断联时')+'<select class="select" id="pathFail"><option value="reject">拒绝连接</option>'+
      (front?((d.subs.length?'<option value="standard">回落标准前置</option>':'')+'<option value="direct">直接连接落地节点</option>'):'<option value="proxy">回落日常默认</option>')+'</select></div>'+
      (front||hasCap('exit_recovery')?quickRecheck('pathFast',g?.fast_recovery,'切换时重连相关 DNS。'):'')+
      '<div class="field-hint" id="pathHint"></div>'+(front?sharedHopNote():''),foot,()=>{
       const fail=$('pathFail'),pick=$('pathPick'),region=$('pathRegion');
       fail.value=g?.fallback||(g?.fail_closed===false?'proxy':'reject');
       pick.onchange=()=>{region.hidden=!pick.value.startsWith('sub:');region.value='';};
       const draw=()=>{
        $('pathList').innerHTML=members.map((m,j)=>'<div class="item-row path-member"><span class="item-main" translate="no">'+(j+1)+' · '+esc(exitName(d,m,ruleLabel))+'</span><button class="btn sm" aria-label="上移" data-pup="'+j+'"'+(!j?' disabled':'')+'>↑</button><button class="btn sm" aria-label="移除" data-pdel="'+j+'">×</button></div>').join('');
        for(const b of H.all('[data-pup]'))b.onclick=()=>{const j=+b.dataset.pup;members.splice(j-1,0,...members.splice(j,1));refresh()};
        for(const b of H.all('[data-pdel]'))b.onclick=()=>{members.splice(+b.dataset.pdel,1);refresh()};
        $('pathHint').textContent=fail.value==='direct'?'前置全部不可用时，路由器会直接连接落地节点。':front?'本组只负责第一跳，不能再经过其他前置。':'DNS 跟随本组出口。';
       };
       const consent=()=>setSkip(front&&fail.value==='direct'&&(!editing||g.fallback!=='direct'||JSON.stringify(members)!==JSON.stringify(g.members)||$('lnScope')?.value!=='all'&&$('lnScope')));
       const refresh=()=>{draw();consent();};
       refresh();fail.onchange=refresh;
       if($('lnScope'))$('lnScope').onchange=consent;
       $('pathAdd').onclick=()=>{
        const m=pick.value+(!region.hidden&&region.value?':'+region.value:'');
        if(!pick.value||members.includes(m)||members.length>=16)return toast('请选择未添加的线路，最多 16 条');
        members.push(m);pick.value="";pick.onchange();refresh();
       };
       const services=front?null:mountServices(target);
       if(editing)$('pathDelete').onclick=()=>replaceLine(d,original);
       $('pathSave').onclick=()=>{
        if(pick.value)return toast('请先添加所选线路或清空选择');
        const label=$('pathLabel').value.trim();
        if(!label||!members.length||!fail.value)return toast('请填写名称、选择线路和断联策略');
        if(list.some(x=>x!==g&&x.label===label))return toast('名称已存在');
        if(front&&d.self_pools.some(p=>p.front_group===id&&pathNodes(d,p).some(n=>members.includes('node:'+n.id))))return toast('前置节点不能同时作为本池落地');
        if(!consentOK())return;
        const item={...(g||{}),id,label,members,...(front?{fallback:fail.value}:{fail_closed:fail.value==='reject'})};
        if($('pathFast')){
          if($('pathFast').checked)item.fast_recovery=true;
          else if(item.fast_recovery!==false)delete item.fast_recovery;
        }
        const next=copyLine(d);
        let single=false;
        try{single=editing&&scopedCopy(next,original,item);}catch(e){return toast(e.message);}
        if(!single){
          if(editing)next[key][list.indexOf(g)]=item;else next[key].push(item);
          if(services)services(target,next);
        }
        saveLine(d,next,$('pathSave'),single||!!editing,current);
       };
      });
  }
