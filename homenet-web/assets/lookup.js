/* SPDX-License-Identifier: GPL-3.0-or-later */
// One point query per explicit submission. Neither typing nor changing the
// basis sends a domain, inspects an index or invokes a resolver.
(function(H){
  'use strict';
  const {S,$,esc}=H,t=(...x)=>H.biz05.t(...x);
  const basis=()=>({active:t('当前生效','Active'),candidate:t('更新候选','Candidate'),saved:t('已保存','Saved'),draft:t('个人草稿','Draft')});
  const tag=(k,x)=>'<span><small>'+k+'</small><strong>'+esc(x||'—')+'</strong></span>';
  const note=x=>'<p class="field-hint" translate="no">'+esc(x)+'</p>';
  const unknown=()=>t('无法确认','Unknown');
  const dnsMode=m=>({follow:t('跟随','Follow'),independent:t('子组独立','Independent'),standalone:t('精确域名独立','Exact DNS')}[m]||'');
  function identity(v,id){return !id?'—':v&&v!==id&&!v.endsWith('('+id+')')?v+' ('+id+')':v||id;}
  function exit(id,d){
    return id==='NO-MATCH'||id==='NO_MATCH'?t('未命中专用规则','No specific match'):identity(H.savedPlan.target(id,d),id);
  }
  function paths(action,d,info){
    const route=H.savedPlan.path(info);
    if(!action||['DIRECT','NO_MATCH','NO-MATCH','BLOCK','REJECT'].includes(action))return route;
    const [,via,fail]=d?H.routePath(d,action):[];
    const path=route||via||t('路径未核实','Path unverified');
    return fail?path+t(' · 断联策略 · ',' · Failure policy · ')+fail:path;
  }
  function decision(title,v,d,table,partial=false,ip=false){
    const {traffic:a,dns:b}=v;
    const src=id=>identity(H.savedPlan.source(id,d),id);
    function line(hit){
      const hidden=hit.hidden?.split(',').map(src).join(', ');
      return [src(hit.source),hidden&&t('遮挡 ','Shadows ')+hidden].filter(Boolean).join(' · ');
    }
    const no=t('不外发','Blocked'),dns=ip?t('IP 无需域名解析','IP · no DNS lookup'):
      b.target==='BLOCK'?no:!b.target||partial?unknown():t('规则允许','Allowed by policy');
    return '<section class="lookupHit" translate="no"><b>'+esc(title)+'</b><div class="lookupFlow">'+
      tag(t('流量首条','First traffic hit'),line(a))+tag(t('出口','Exit'),exit(a.target,d))+
      tag(t('前置与落地 · 配置','Configured path'),paths(a.target,d,table?.[a.target]))+'</div><div class="lookupDns">'+
      tag(t('DNS 归属','DNS owner'),ip?'—':[line(b),dnsMode(b.dns_mode)].filter(Boolean).join(' · '))+
      tag(t('外发许可','DNS permission'),dns)+tag(t('DNS 通道','DNS path'),ip?'—':[exit(b.target,d),paths(b.target,d,table?.[b.target])].filter(Boolean).join(' · '))+
      '<span><small>'+t('实测证据','Observation')+'</small><strong data-observation>'+t('未实测','Not tested')+'</strong></span>'+'</div></section>';
  }
  function evidence(d,q,left,right,reg){
    if(!d)return '';
    const sides=[left,right],sources=new Set(sides.flatMap(h=>[h?.traffic,h?.dns]).filter(Boolean).flatMap(h=>[h.source,...(h.hidden||'').split(',')]));
    const rules=d.business?.rules||[];
    const rows=rules.filter(r=>sources.has('rule:'+r.id)||r.exclude?.includes(q)).map(r=>{
      const pos=reg?.effective_position;
      const place=pos&&reg.active_recipe?.subgroup?.id===r.id?pos:r;
      return [identity(r.name,'rule:'+r.id),r.match==='suffix'?t('后缀','Suffix'):t('精确','Exact'),r.domain,
        'L'+(place.layer||9)+' / '+(place.priority||0),r.exclude?.length?t('排除 ','Except ')+r.exclude.join(', '):''].filter(Boolean).join(' · ');
    });
    return rows.length?'<details translate="no"><summary>'+t('查看匹配顺序与排除项','Match order and exclusions')+'</summary>'+
      rows.map(note).join('')+'</details>':'';
  }
  function indexed({reg,r,pair},key){
    const c=r.comparison,x=c.query,other=key==='candidate'||pair,d=S.saved;
    const active=(reg.active_generation?t('登记索引','Registered index')+' · '+reg.active_generation:t('当前索引 · 未核实登记','Current index · registration unknown'))+' · '+r.current_index.slice(0,12);
    const show=(name,v,left,doc=d)=>decision(name,v,doc,left?{...c.configured_paths,...c.prior_configured_paths}:c.configured_paths);
    const before=show(active,x.before,true,reg.saved_differs?null:d);
    const detail=(v,name)=>v?'<details><summary>'+name+'</summary>'+show(name,v,false)+'</details>':'';
    const scope=reg.sealed===true?t('已核验封存下载文件。其他动态来源更新后，当前流量和 DNS 仍可能改变。',
      'Sealed download files verified. Other dynamic sources can still change current traffic and DNS.'):
      t('即使候选未生效，动态缓存更新后仍可能改变当前流量和 DNS。',
        'Even without a switch, dynamic cache updates can change current traffic and DNS.');
    return note(scope+t('以下为索引推演，未实测。',' Index predictions only, not live tests.'))+
      (other?before+show(t('候选 · 未生效','Candidate · not applied')+' · '+r.candidate_index.slice(0,12),x.after,false):
      (reg.saved_differs?before+show(t('已保存设置 · 未生效','Saved · not applied')+' #'+reg.saved_revision,x.after,false):
        show(active+' · '+t('已保存','Saved')+' #'+reg.saved_revision,x.after,false)))+
      evidence(d,x.domain,reg.saved_differs?null:x.before,x.after,reg.saved_differs?null:reg)+
      detail(x.uncorrected,t('纠正前','Before corrections'))+detail(x.before_reorder,t('调序前','Before reordering'))+
      note(t('受控配置暂不提供 DNS 实测。','No DNS probe for controlled configurations.'))+
      (other?note(t('候选以未纠正输入对照，请在更新与体检重审。','Uncorrected input. Review corrections in Updates & checks.')):'');
  }
  function local(r,d,key,ip){
    const p=r.preview,service=p.business,raw=key==='draft'||key==='saved';
    const seen=!raw&&r.state==='applied'&&!p.partial&&r.active&&!r.active.partial&&r.active.kind===p.kind&&r.active.target===p.target;
    const source=service?(service.kind==='personal'?'rule:'+service.first:service.first):p.service||(p.index?'#'+p.index:p.kind);
    const v={traffic:{source,target:p.target},dns:{source:p.dns||p.target==='REJECT'?source:null,dns_mode:service?.dns_source,target:p.target==='REJECT'?'BLOCK':p.dns}};
    const label=raw?basis()[key]:seen?t('内核规则与配置对照','Core vs configuration'):t('仅已保存设置推演 · 生效未确认','Saved prediction · active unknown');
    return decision(label+' · '+(p.kind||unknown()),v,d,null,p.partial||!seen&&!raw,ip)+
      note(raw?t('本机缓存推演，不含封存纠正。','Local simulation without sealed corrections.'):t('配置预计结果，请对照内核首条。','Prediction. Check the first core rule below.'))+
      evidence(d,null,{traffic:{source}})+H.reviewUI.routeResult(d,raw?{...r,state:'unknown',active:null,live:null}:r);
  }
  function select(prefix){
    return '<select class="select" id="'+prefix+'Basis" aria-label="'+t('查询依据','Version')+'">'+
      Object.entries(basis()).map(([k,v])=>'<option value="'+k+'">'+v+'</option>').join('')+'</select>';
  }
  function form(prefix){
    const id=k=>' id="'+prefix+k+'"';
    const home=prefix==='home';
    return '<div class="lookupForm" translate="no"><div class="lookupLine">'+
      (home?'<select class="select" id="homeType" aria-label="'+t('目标类型','Target')+'"><option value="domain">'+t('域名','Domain')+'</option><option value="ip">IP</option></select>':'')+
      '<input class="input"'+id('Query')+' autocomplete="off" spellcheck="false" maxlength="253" aria-label="'+t('域名或 IP','Domain or IP')+'" placeholder="'+
      (prefix==='route'?t('域名、IP 或快捷入口','Domain, IP or shortcut'):t('输入域名或 IP 地址','Enter domain or IP'))+'">'+
      (!home?select(prefix):'')+
      '<button type="button" class="btn primary"'+id('Go')+'>'+t('查询','Search')+'</button></div>'+
      '<div class="quickItems"'+id('Items')+'></div></div><div class="lookupResult" role="status"'+id('Result')+'></div>';
  }
  function bind(prefix,doc){
    const el=k=>$(prefix+k),input=el('Query'),pick=el('Basis'),go=el('Go'),box=el('Result'),items=el('Items');
    let seq=0;
    const reset=()=>{seq++;go.disabled=false;box.replaceChildren();};
    pick.onchange=reset;
    const type=el('Type');
    if(type)type.onchange=reset;
    input.oninput=()=>{
      reset();
      if(type)type.value=/:|^[0-9.]+$/.test(input.value.trim())?'ip':'domain';
      H.quickItems(items,input,prefix==='route');
    };
    H.quickItems(items,input,prefix==='route',doc);
    input.onkeydown=e=>{
      if(e.isComposing||e.keyCode===229)return;
      if(e.key==='Enter'){
        e.preventDefault();
        if(items.dataset.exact==='true')items.firstElementChild.click();else go.click();
      }
      if(e.key==='ArrowDown'){e.preventDefault();items.querySelector('button')?.focus();}
    };
    function comparison(result,key,alive){
      if(!alive())return;
      box.innerHTML=indexed(result,key);
      if(key!=='candidate')return;
      const x=result.r.comparison.query;
      const btn=document.createElement('button');
      btn.className='btn sm';
      btn.textContent=t('查看候选与纠正选项','Review candidate and corrections');
      btn.onclick=()=>{
        if(!alive()){box.textContent=t('请重新查询','Search again');return;}
        H.savedPlan.service(H.savedPlan.affected(x),x.domain);
      };
      box.append(btn);
    }
    go.onclick=async()=>{
      reset();
      const q=input.value.trim().toLowerCase().replace(/\.$/,''),key=pick.value;
      const ip=q.includes(':')||/^[0-9.]+$/.test(q);
      if(!H.validHost(q)||!q.includes('.')&&!q.includes(':')||type&&ip!==(type.value==='ip')){
        if(prefix==='route'&&q&&items.firstElementChild){items.firstElementChild.click();return;}
        box.textContent=t('请仅填写域名或 IP','Enter a domain or IP');return;
      }
      const {api}=H,session=api.planSession(),stamp=api.savedStamp(),gen=S.generation,view=S.route,n=seq;
      const d=key==='draft'?S.draft:S.saved,copy=JSON.stringify(d);
      const here=()=>n===seq&&box.isConnected&&session===api.planSession()&&view===S.route;
      const alive=()=>here()&&stamp===api.savedStamp()&&gen===S.generation&&copy===JSON.stringify(key==='draft'?S.draft:S.saved);
      const stale=t('配置或版本已变化，请重新查询。','Version changed. Search again.');
      go.disabled=true;
      box.textContent=t('正在核对…','Checking…');
      try{
        if(!d||S.readError||S.planAdmin!==true)throw {code:'E_DENIED'};
        if((key==='active'||key==='candidate')&&(S.status?.pending_tx||!['controlled','ordinary'].includes(S.audit?.plan_mode)))
          throw {code:S.status?.pending_tx?'E_RECOVERY_REQUIRED':'E_BASELINE_REQUIRED'};
        if(key==='candidate'&&ip){box.textContent=t('候选仅支持域名。','Candidates support domains only.');return;}
        if(key==='draft'&&S.staleDraft)throw {code:'E_CONFLICT'};
        if((key==='active'||key==='candidate'||key==='saved')&&S.audit?.plan_mode==='controlled'&&!ip){
          const result=await H.savedPlan.point(q,key==='candidate',alive);
          comparison(result,key,alive);
        }else if(key==='candidate'){
          const r=await api.query('network_review',{query:'packages:'+q,draft:{lookup:true}},{silent:true});
          if(!r.comparison?.query||r.comparison.query.domain!==q||!r.current_index||!r.candidate_index)throw {code:r.state};
          comparison({reg:{},r,pair:true},key,alive);
        }else{
          const r=await api.review(q,key==='draft'?d:null);
          if(!alive())return;
          if(r.saved_prefix&&stamp!==r.saved_revision+'-'+r.saved_prefix)throw {code:'E_CONFLICT'};
          box.innerHTML=local(r,d,key,ip);
          if(key==='active'&&!ip&&S.audit?.plan_mode==='ordinary'&&!S.status?.pending_tx)
            H.reviewUI.addDNSCheck(box,q,r,alive);
        }
      }catch(e){
        const msg={E_BUSY:t('任务忙，请稍后重试。','Busy. Try again.'),E_CONFLICT:stale,E_SAVED_PENDING:t('请先复核已保存的个人修改。','Review pending saved settings first.'),
          E_NO_CHANGES:t('无法复原当前命中，请核对更新候选与动态缓存。','Unable to verify the current hit. Check the candidate and floating cache.'),
          E_INVALID_PARAM:t('请检查域名、IP 或版本。','Check the domain, IP or version.')}[e.code];
        if(here())box.textContent=msg||H.savedPlan.problem(e.code);
      }finally{
        if(here()){go.disabled=false;if(!alive())box.textContent=stale;}
        else if(n===seq&&box.isConnected){box.replaceChildren();go.disabled=false;}
      }
    };
  }
  H.lookupDecision=decision;
  H.homeLookup=()=>'<section class="card lookupCard"><div class="card-head"><h2 class="card-title">'+H.mark('search')+
    t('分流查询','Route lookup')+'</h2><button class="btn sm" id="routeLookup" aria-keyshortcuts="Control+k">Ctrl K</button>'+
    (H.hasCap('network_review')&&S.planAdmin?select('home'):'')+'</div>'+
    (H.hasCap('network_review')&&S.planAdmin?form('home'):note(t('需要已核实的管理员权限。','Verified administrator required.')))+'</section>';
  H.bindHome=doc=>{if($('homeQuery'))bind('home',doc);$('routeLookup').onclick=H.lookup;};
  H.lookup=()=>{
    if($('modalHost').firstChild||$('authHost').firstChild||!S.saved||S.readError)return;
    const ok=H.hasCap('network_review')&&S.planAdmin;
    H.openModal(t('分流查询与快捷入口','Lookup and shortcuts'),ok?form('route'):'<div class="quickItems" id="routeItems"></div>',
      '<button class="btn" data-close>返回</button>',()=>ok?bind('route'):H.quickItems($('routeItems'),null,true));
  };
})(window.HomeNetUI);
