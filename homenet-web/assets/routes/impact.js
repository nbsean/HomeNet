/* SPDX-License-Identifier: GPL-3.0-or-later */
  // Reverse configuration references, not live traffic. A selector can be
  // reached through several paths. Keep the strongest reachability per ID
  // and field, never collapse references by display name.
  const backup=1, retained=2, disabledRef=3;
  function usageIndex(d,bindings){
    const edges=new Map(), cfg=d.business||{}, pins=d.service_routes||{};
    const link=(from,key,name,rank=0,meta)=>{
      if(!from||from==='follow')return;
      if(!edges.has(from))edges.set(from,[]);
      edges.get(from).push({key,name,rank,...meta});
    };
    const labels=items=>H.biz05.labels?.(items)||new Map(items.map(x=>[x.id,x.name||x.id]));
    const resources=(items=[])=>labels(items.map(x=>({id:x.id,name:x.label})));
    const fronts=resources(d.front_groups),nodes=resources(d.self_nodes),pools=resources(d.self_pools),exits=resources(d.exit_groups);
    const member=(ref,key,title,i,rank=0)=>{
      const source=ref.startsWith('sub:')?ref.split(':',2).join(':'):ref;
      link(source,key,title,Math.max(rank,i?backup:0));
    };
    // Same subscription order as the configured paths. A region pinned
    // to a role and a low-cost-only front have no other-role fallback.
    const standard=['standard','low_cost','fallback'].flatMap(role=>d.subs.filter(s=>(s.role||'standard')===role));
    const low=standard.filter(s=>s.role==='low_cost');
    function role(user,title,wanted,region){
      const list=region?d.subs.filter(s=>!wanted||s.role===wanted):
        wanted==='low_cost_only'?low:wanted==='low_cost'?[...low,...standard.filter(s=>s.role!=='low_cost')]:standard;
      list.forEach((s,i)=>member('sub:'+s.id,user,title,i));
    }
    for(const g of d.front_groups||[]){
      const key='front:'+g.id;
      g.members.forEach((m,i)=>member(m,key,fronts.get(g.id),i));
      if(g.fallback==='standard')for(const s of d.subs)link('sub:'+s.id,key,fronts.get(g.id),backup);
    }
    // A pool override bypasses the node's own first hop, not the landing.
    for(const n of d.self_nodes){
      const v=n.via,key='via:'+n.id;
      if(n.mode!=='relay'||!v)continue;
      if(v.front_group)link('front:'+v.front_group,key,nodes.get(n.id));
      else if(v.upstream)link('sub:'+v.upstream,key,nodes.get(n.id));
      else role(key,nodes.get(n.id),v.role,v.region);
    }
    for(const p of d.self_pools){
      const key='pool:'+p.id,members=pathNodes(d,p);
      if(p.front_group)link('front:'+p.front_group,key,pools.get(p.id),members.length?0:retained);
      else if(p.front&&p.front!=='direct'&&members.length)role(key,pools.get(p.id),p.front);
      members.forEach((n,i)=>{
        const level=i&&(!p.strategy||p.strategy==='fallback')?backup:0;
        link('node:'+n.id,key,pools.get(p.id),level);
        if(!p.front_group&&!p.front)link('via:'+n.id,key,pools.get(p.id),level);
      });
      for(const id of p.auto?.exclude||[])link('node:'+id,'exclude:'+p.id,pools.get(p.id),retained);
    }
    const dailyPool=d.general.default_landing_pool,costPool=d.general.low_cost_pool;
    const daily=USES[0][1],cost=USES[1][1];
    if(dailyPool)link('pool:'+dailyPool,'PROXY',daily);
    standard.forEach((s,i)=>member('sub:'+s.id,'PROXY',daily,i,dailyPool?backup:0));
    if(costPool)link('pool:'+costPool,'LOW_COST',cost);
    link('PROXY','LOW_COST',cost,costPool?backup:0);
    for(const [id,title] of USES.slice(2)){
      const x=d.sensitive?.[id],key=id.toUpperCase();
      if(!x)continue;
      x.pools.forEach((p,i)=>member('pool:'+p,key,title,i));
      if(x.fail_closed===false)link('PROXY',key,title,x.pools.length?backup:0);
    }
    const selector=(key,title,x,rank=0)=>{
      x.members.forEach((m,i)=>member(m,key,title,i,rank));
      if(x.fail_closed===false)link('PROXY',key,title,Math.max(rank,backup));
    };
    for(const g of d.exit_groups||[])selector('exit:'+g.id,exits.get(g.id),g);

    const active=assignedServices(d,'active'), used=new Set();
    for(const [id,title,base] of active){
      const to=bindings?.[id]||pins[id]||base;
      link(to,'service:'+id,H.biz05.serviceName?.(id)||title,0,{service:id});
      used.add(to);
    }
    for(const [id,to] of Object.entries(pins))
      if(cfg.preset==='blank'||off(d,id)||omitted(d,id))
        link(to,'service:'+id,H.biz05.serviceName?.(id)||serviceName(id),disabledRef,{service:id});
    for(const [id,title,base] of parts){
      const to=cfg.preset!=='blank'&&partExit(d,id,base);
      link(to||d.general.business_parts?.[id],'part:'+id,title,to?0:disabledRef);
      if(to)used.add(to);
    }
    d.custom_rules.forEach((r,i)=>{
      const id='custom:'+i, label='#'+(i+1),level=r.disabled?disabledRef:0;
      link(r.target,id,label,level);
      link(r.dns_target,id+':dns',label+' · DNS',level);
      if(!r.disabled){used.add(r.target);used.add(r.dns_target);}
    });
    if(regionsOK(d))for(const [key,title] of Object.entries(media)){
      if(!used.has(key))continue;
      d.subs.forEach((s,i)=>member('sub:'+s.id,key,title,i));
      link('STREAM',key,title,backup);used.add('STREAM');
    }
    for(const [id,title] of Object.entries(streams)){
      const key=id.toUpperCase(),x=d.general.media_exits?.[id];
      const enabled=d.general.rule_profile!=='minimal'&&used.has(key);
      if(x)selector(key,title,x,enabled?0:retained);
      else if(enabled){
        link('PROXY',key,title);
        link('LOW_COST',key,title);
      }
    }
    const rules=cfg.rules||[],groups=cfg.groups||[];
    const parents=labels(groups),children=labels(rules);
    const following=new Set(rules.filter(r=>r.enabled&&r.inherit).map(r=>r.owner));
    for(const g of groups)link(g.exit,'parent:'+g.id,parents.get(g.id)+' · '+lt('业务默认出口','Default service exit'),
      g.disabled?disabledRef:following.has(g.id)?0:retained,{owner:g.id});
    for(const r of rules){
      const id='rule:'+r.id,personal=r.kind==='personal',preset=r.kind==='builtin'&&!r.fixed;
      const inactive=!H.biz05.active(cfg,r);
      const dedicated=preset&&cfg.preset==='dedicated'&&r.dedicated_exit;
      const target=personal?{owner:r.owner,rule:r.id}:null;
      const title=children.get(r.id)+' · ';
      const add=(field,label,level)=>link(r[field],id+':'+field,title+label,inactive?disabledRef:level,target);
      add('exit',r.inherit?lt('继承','Inherited'):personal||r.fixed?lt('固定','Pinned'):lt('业务出口','Exit'),dedicated?retained:0);
      add('dedicated_exit',lt('专线预设','Dedicated preset'),dedicated?0:retained);
      add('fallback',lt('备用出口','Backup exit'),backup);
      add('dns',lt('独立 DNS','Independent DNS'),0);
    }
    for(const r of cfg.standalone||[]){
      const live=rules.some(x=>(x.kind==='personal'||x.kind==='builtin')&&H.biz05.active(cfg,x)&&H.biz05.matches(x,r.domain));
      link(r.exit,'dns:'+r.domain,r.domain+' · '+lt('精确 DNS','Exact DNS'),live?0:disabledRef,{domain:r.domain});
    }
    // Only referenced selectors can affect a service via a manual proxy choice.
    for(const key of ['DIRECT_FIRST','CHINA'])if(edges.has(key))link('PROXY',key,key,backup);
    return roots=>{
      const queue=[].concat(roots).map(key=>[key,0]), hits=new Map();
      for(const [key,level] of queue)for(const row of edges.get(key)||[]){
        const rank=Math.max(level,row.rank);
        if(hits.get(row.key)?.rank<=rank)continue;
        hits.set(row.key,{...row,rank});
        queue.push([row.key,rank]);
      }
      return [...hits.values()];
    };
  }
  function useText(row){
    const name=row.name;
    if(row.key.startsWith('front:'))return lt('前置组','First-hop group')+' · '+name;
    if(row.key.startsWith('via:'))return lt('节点','Node')+' · '+name;
    if(row.key.startsWith('pool:'))return lt('受影响的落地池','Affected landing pool')+' · '+name;
    if(row.key.startsWith('exit:'))return lt('出口组','Exit group')+' · '+name;
    if(row.key.startsWith('exclude:'))return lt('自动池排除','Excluded from auto pool')+' · '+name;
    if(row.key.startsWith('custom:'))return lt('自定义规则','Custom rule')+' '+name;
    if(row.key.startsWith('part:')||!row.key.includes(':'))return window.HomeNetI18n?.tr?.(name)||name;
    return name;
  }
  const useState=rank=>[lt('已配置','Configured'),lt('备用','Backup'),lt('仅保留','Retained'),lt('停用','Disabled')][rank];
  const useSummary=row=>(row.rank?useState(row.rank)+' · ':'')+useText(row);
  // Existing change summaries show active service names. Inactive stored
  // selectors are listed separately in the usage and replacement dialogs.
  function affected(d,kind,id){
    const roots=Array.isArray(kind)?kind:kind+':'+id;
    return usageIndex(d)(roots).filter(x=>x.rank<retained||x.owner).map(x=>x.owner?useSummary(x):
      x.key.startsWith('front:')?useText(x):x.name);
  }
  function usesSource(v,sub){
    return v?.upstream?v.upstream===sub.id:v?.role?v.role===sub.role:!!v?.region;
  }
  H.nodeImpact=(d,ids)=>{
    const roots=d.self_nodes.filter(n=>ids.some(id=>H.api.sameNode(n.id,id))).map(n=>'node:'+n.id);
    if(!roots.length)return [];
    const rows=usageIndex(d)(roots);
    const last=(d.front_groups||[]).filter(g=>g.fallback==='reject'&&g.members.length&&g.members.every(m=>roots.includes(m)));
    const parts=last.length?[lt('无备用前置','No backup first hop')+' · '+last.map(g=>g.label||g.id).join('、')]:[];
    for(const rank of [0,backup,retained,disabledRef]){
      const names=rows.filter(r=>r.rank===rank).map(useText);
      if(names.length)parts.push(useState(rank)+' · '+names.join('、'));
    }
    return parts;
  };
  function impact(d,kind,id){
    const items=dependents(d,kind+':'+id);
    return items.length?'<details class="field"><summary>可能影响 · '+items.length+'</summary><p class="field-hint" translate="no">'+
      esc(items.join(' · '))+'</p><p class="field-hint">DNS 跟随对应出口，单独指定的 DNS 保持原设置。</p></details>':'';
  }
  H.affected=affected;
  H.routePath=(d,t)=>routeMap(d,t);
  // Compare the two configurations, never the transient controller selection.
  // Multiple services can share a path. Expand each target at most once.
  function routeMap(d,only){
    const g=d.general, entries=new Map(), cache=new Map();
    // Translate UI fragments before joining them with private labels.
    const phrase=ruleLabel;
    const name=m=>exitName(d,m,phrase);
    const names=refs=>refs.map(name).join(' → ');
    function front(p,n){
      const v=p.front?null:n.via;
      const f=d.front_groups.find(x=>x.id===(p.front_group||v?.front_group));
      if(f)return (f.label||f.id)+' ['+names(f.members)+' · '+phrase(pathTail(f))+']';
      if(p.front==='low_cost'||p.front==='low_cost_only')
        return phrase(fronts.low_cost)+' · '+phrase(p.front==='low_cost'?pathFallback.standard:pathFallback.reject);
      if(!v)return phrase(fronts[p.front]||'直连');
      return [v.upstream?groupName(d.subs,v.upstream):phrase(fronts[v.role]),v.region].filter(Boolean).join(' · ');
    }
    function pool(id){
      const p=d.self_pools.find(x=>x.id===id);
      if(!p)return id;
      const paths=pathNodes(d,p).map(n=>front(p,n)+' → '+n.label);
      return p.label+(p.strategy&&p.strategy!=='fallback'?' · '+phrase(STRAT_ZH[p.strategy]):'')+'（'+(paths.join(' / ')||phrase('无匹配节点'))+'）';
    }
    function route(t){
      if(cache.has(t))return cache.get(t);
      const key=t.toLowerCase(), k=({PROXY:'def',LOW_COST:'eco',AI:'ai',HQ_IP:'hq_ip'})[t];
      const cfg=t.startsWith('exit:')?d.exit_groups.find(x=>x.id===t.slice(5)):g.media_exits?.[key];
      let via='',fail='';
      if(cfg){
        via=cfg.members.map(m=>m.startsWith('pool:')?pool(m.slice(5)):name(m)).join(' / '+phrase('备用')+' · ');
        fail=phrase(pathTail(cfg));
      }else if(k){
        via=usePools(d,k).map(pool).join(' → ');
        if(k==='def'&&d.subs.length){
          const subs=d.subs.map(x=>x.label).join(' → ');
          if(via)fail=phrase('回落')+' · '+subs;
          else via=subs;
        }else fail=phrase(useFail(d,k)[1]);
      }else if(t.startsWith('pool:'))via=pool(t.slice(5));
      else if(streams[key])via=phrase('日常默认 / 成本优化');
      else if(media[t]&&regionsOK(d)){
        via=d.subs.map(x=>x.label).join(' → ');
        fail=phrase('回落')+' · '+route('STREAM').filter(Boolean).join(' · ');
      }
      const out=[ruleTargetText(d,t),via,fail];
      cache.set(t,out);
      return out;
    }
    if(only)return route(only);
    function add(id,name,t,dns,position,domain){
      if(dns&&dns===ruleTargetText(d,t))dns='跟随 · '+dns;
      const value=t?[...route(t),dns]:['不启用'];
      if(position)value.push(position);
      entries.set(id,{name,value,domain});
    }
    for(const [id,name,def] of assignedServices(d,'active')){
      const target=d.service_routes[id]||def;
      if(target)add(id,name,target,dnsLabel(d,{target}));
    }
    if(d.business?.preset!=='blank')for(const [id,name,def] of parts){
      const target=partExit(d,id,def);
      add('@'+id,name,target,dnsLabel(d,{target}));
    }
    // The occurrence number prevents one rule silently replacing another.
    // Compare positions locally. The Go compiler alone decides the first hit.
    const counts=new Map();
    d.custom_rules.forEach((r,i)=>{
      if(r.disabled)return;
      const key='#'+r.type+' '+r.value;
      const nth=(counts.get(key)||0)+1;
      counts.set(key,nth);
      const domain=['DOMAIN','DOMAIN-SUFFIX'].includes(r.type);
      const dns=domain?dnsLabel(d,r):'';
      const fixed=dns&&r.dns_target;
      const path=fixed&&dns!=='国内解析'?route(r.dns_target).filter(Boolean).join(' · '):dns;
      const level=rulePosition(r);
      add(key+'\0'+nth,'自定义规则 #'+(i+1),r.target,fixed?'指定 · '+path:dns,level+' · #'+(i+1),domain&&i+1);
    });
    return entries;
  }
  H.routeChanges=(old,d,projected=H.api.routeView(d,old))=>{
    const a=routeMap(old),b=routeMap(projected),groups=new Map();
    for(const id of new Set([...a.keys(),...b.keys()])){
      const absent=d=>[!id.startsWith('@')&&off(d,id)?'不单独分流':'未启用'];
      const x=a.get(id),y=b.get(id), before=x?.value||absent(old), after=y?.value||absent(projected);
      if(before.every((s,i)=>s===after[i])&&before.length===after.length)continue;
      const key=JSON.stringify([before,after]);
      if(!groups.has(key))groups.set(key,{names:[],ids:[],before,after});
      if(id[0]!=='#')groups.get(key).ids.push(id);
      else if((y||x).domain)groups.get(key).domain=(y?1:-1)*(y||x).domain;
      groups.get(key).names.push((y||x).name);
    }
    return [...groups.values()];
  };
