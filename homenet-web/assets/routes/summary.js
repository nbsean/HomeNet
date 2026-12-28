/* SPDX-License-Identifier: GPL-3.0-or-later */
  // The directory reflects the labelled document. Only the backend decides a hit.
  function savedServices(limit,n) {
    if (!hasCap('service_routes')) return '';
    const d=limit?H.homeDoc(n):S.saved,t=H.biz05.t;
    if(limit){
      const mine=H.personalRows(d).slice(0,6).map(r=>H.serviceTile(d,r.name||r.id,r.exit,r.owner,r));
      const shared=assignedServices(d,'active').slice(0,Math.max(3,limit-mine.length)).map(([id,name,base])=>{
        return H.serviceTile(d,name,d.service_routes?.[id]||base,null,null,id);
      });
      return '<section class="card savedServices"><div class="card-head"><h2 class="card-title">'+H.mark('biz')+
        t('常用业务','Common services')+'</h2><a href="#/biz">'+t('查看全部','View all')+'</a></div>'+
        H.docLabel(n)+'<div class="homeServices"><div class="svcHead"><span>'+t('业务','Service')+'</span><span>'+
        t('出口','Exit')+'</span><span>'+t('断联时','On failure')+'</span></div>'+[...mine,...shared].join('')+'</div></section>';
    }
    const items=assignedServices(d);
    const list=items;
    const rows=list.map(([id,name,base])=>{
      const explicit=d.service_routes?.[id];
      const target=explicit||base;
      const inactive=omitted(d,id);
      const text=off(d,id)?'不启用':inactive?'精简模式下暂不使用':target?ruleTargetText(d,target):'默认规则';
      const brand=Object.hasOwn(brands,id)&&brands[id];
      const art=brand?'<img alt="" src="data:image/svg+xml;charset=utf-8,'+encodeURIComponent(brand)+'">':
        symbol(paths[target==='AI'?'ai':target==='HQ_IP'?'hq_ip':target==='LOW_COST'?'eco':'def']);
      return '<div class="svcRow"><span class="svcMark" aria-hidden="true">'+art+'</span><b>'+esc(name)+'</b><span>'+esc(text)+'</span></div>';
    });
    return '<section class="card savedServices"><div class="card-head"><div><h2 class="card-title">'+
      '服务分流'+'</h2><div class="card-sub">已保存的出口设置</div></div>'+
       '<button class="btn sm" data-short="serviceDetails">管理分流</button>' +
      '</div>'+rows.join('')+'</section>';
  }
