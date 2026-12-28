/* SPDX-License-Identifier: GPL-3.0-or-later */
  // The menu contains declarations only. The preview, not the menu, determines
  // the first match, eligible outages, actual exit and resolver policy.
  function outageDomains(view){
    const b=view.business, labels=H.biz05.ruleLabels(b.rules), samples=new Map();
    const exact=(b.standalone||[]).map(item=>H.biz05.normDomain(item.domain));
    for(const row of b.rules){
      if(row.kind!=='personal'||!H.biz05.active(b,row)||!row.domain)continue;
      const add=domain=>{
        const k=domain+' '+row.exit;
        if(samples.has(k))samples.get(k).label='';
        else samples.set(k,{domain,exit:row.exit,label:labels.get(row.id)});
      };
      const root=H.biz05.normDomain(row.domain);
      add(root);
      if(row.match==='suffix')for(const name of exact)if(name!==root&&H.biz05.matches(row,name))add(name);
    }
    return [...samples.values()];
  }
  function outageRef(d,id){
    if(!id)return viaText(d,id);
    const label=lineLabel(d,id);
    return label===id.split(':')[1]||label===id?id:label+' ('+id+')';
  }
  function outageFaults(d,keys){
    const parts=[[],[],[]];
    for(const code of keys){
      const pair=code.includes('>'),bucket=pair?1:/^(node|sub):/.test(code)?0:2;
      const label=code.split('>').map(k=>outageRef(d,k)).join(' → ');
      parts[bucket].push('<label class="bze-tick"><input type="checkbox" value="'+esc(code)+'"><span>'+esc(label)+'</span></label>');
    }
    const titles=[lt('中断节点或订阅','Disconnect a node or subscription'),lt('仅中断指定路径','Drop only this path'),
      lt('中断池或出口','Disconnect a pool or exit')];
    return (keys.length?'<p class="field-hint">'+lt('可选 16 项，最多列出 64 项。','Choose up to 16. Up to 64 are listed.')+'</p>':'')+
      parts.map((rows,i)=>rows.length?'<section><b>'+titles[i]+'</b>'+rows.join('')+'</section>':'').join('')+
      (parts[1].length?sharedHopNote():'');
  }

  function outageResult(view,x,domain){
    const ref=id=>outageRef(view,id);
    const route=(p,mode)=>p?ref(p.front)+' → '+ref(p.landing):
      mode?lt('动态选择','Dynamic choice')+' · '+mode:'';
    const reason={
      empty_sensitive:lt('空池拒绝','Empty pool, rejected'),denied:lt('拒绝连接','Rejected'),
      paths_unavailable:lt('无可用路径，拒绝连接','No path available, rejected'),
      fallback:lt('改用备用出口','Fallback exit'),dns_unavailable:lt('DNS 路径不可用','DNS path unavailable')
    };
    const lines=[];
    if(domain){
      const first=view.business.rules.find(r=>r.id===x.first);
      if(first?.kind!=='personal'||first.owner!==x.owner||first.exit!==x.exit||!H.biz05.matches(first,domain))
        throw {code:'E_MALFORMED'};
      const owner=H.biz05.group(view,x.owner);
      const rule=H.biz05.ruleName(view,x.first), service=owner&&owner.name!==owner.id?owner.name+' ('+owner.id+')':x.owner;
      lines.push([x.domain,rule,rule===service?'':service]);
    }
    lines.push([lt('流量','Traffic'),ref(x.exit),route(x.path,x.path_selection),reason[x.reason]]);
    if(domain){
      const dns=x.dns_source==='standalone'?lt('精确独立','Exact override'):
        x.dns_source==='independent'?lt('子组独立','Group override'):lt('跟随出口','Follow exit');
      // A failed traffic path cannot prove that an independent resolver
      // stopped sending requests. The simulator short-circuits on rejection.
      const warning=x.reason==='paths_unavailable'&&x.dns_source!=='follow'&&H.biz05.dns.outageWarning(x.exit,x.dns);
      const evidence=warning?[ref(x.dns),warning]:
        x.dns_allowed?[ref(x.dns),route(x.dns_path,x.dns_selection)]:[lt('不外发','Blocked')];
      lines.push(['DNS',dns,...evidence]);
    }
    return lines.map(items=>'<div>'+esc(items.filter(Boolean).join(' · '))+'</div>').join('');
  }

  function openOutage(d,key){
    const B=H.biz05, current=lineGuard(d);
    if(!current())return;
    const option=(v,name)=>'<option value="'+esc(v)+'">'+esc(name)+'</option>';
    const select=(id,name,options='')=>'<label><span class="field-label">'+name+'</span><select class="select" id="out'+id+'">'+options+'</select></label>';
    const body='<div class="bze" id="outBox" translate="no">'+
      '<div class="bze-note">'+lt('仅按所选配置预演，不探测、不修改草稿或保存。公共规则覆盖与运行状态请另查。','Configuration only. No probes, edits or saves. Check public rules and live status separately.')+'</div>'+
      '<div class="bze-pair">'+select('Source',lt('配置','Settings'),option('draft',lt('草稿','Draft'))+
        (S.saved?option('saved',lt('已保存','Saved')):''))+select('Target',lt('出口','Exit'))+'</div>'+
      select('Domain',lt('个人业务域名（同时选择对应出口）','Personal domain (also selects its exit)'))+
      '<div id="outResult" class="bze-note" role="status" tabindex="0"></div><div id="outFaults"></div></div>';
    const foot='<button class="btn" data-close>'+lt('关闭','Close')+'</button>'+
      '<button class="btn" id="outReset" disabled>'+lt('重置演示','Reset')+'</button>'+
      '<button class="btn primary" id="outRun">'+lt('预演','Simulate')+'</button>';
    openModal(lt('断联演示','Failure simulation'),body,foot,()=>{
      const root=$('outBox'), source=$('outSource'), target=$('outTarget'), domain=$('outDomain');
      const box=$('outFaults'), result=$('outResult'), run=$('outRun'), reset=$('outReset');
      root.closest('.modal-card').classList.add('bze-dialog');
      let sequence=0, view, samples, choices=[], baseline='', busy=false;
      const live=()=>{
        if(!root.isConnected)return false;
        if(current())return true;
        closeModal();
        return false;
      };
      const checked=()=>[...box.querySelectorAll('input:checked')].map(el=>el.value);
      const reveal=()=>{if([run,reset,document.body].includes(document.activeElement))result.focus();};
      function buttons(){
        run.disabled=busy||!target.value;
        reset.disabled=busy||!checked().length;
      }
      function clear(){
        sequence++;
        choices=[];baseline='';box.replaceChildren();
        result.textContent=target.value?lt('先预演正常路径，再选择故障。','Simulate first, then select outages.'):
          lt('此配置没有该出口，请重新选择。','This exit is absent. Choose another.');
        buttons();
      }
      function load(preferred){
        view=source.value==='saved'?S.saved:d;
        samples=outageDomains(view);
        target.innerHTML=B.exits(view).map(x=>option(x.id,outageRef(view,x.id))).join('');
        target.value=preferred;
        domain.innerHTML=option('',lt('只看出口，不判断 DNS','Exit only, no DNS assessment'))+
          samples.map(x=>'<option value="'+esc(x.domain)+'" data-exit="'+esc(x.exit)+'">'+
            esc([x.label,x.domain,x.exit].filter(Boolean).join(' · '))+'</option>').join('');
        clear();
      }
      source.onchange=()=>{if(live())load(target.value)};
      target.onchange=()=>{if(live()){domain.value='';clear();}};
      domain.onchange=()=>{
        if(!live())return;
        if(domain.value)target.value=domain.selectedOptions[0].dataset.exit;
        clear();
      };
      box.onchange=()=>{
        if(!live())return;
        sequence++;
        result.textContent=lt('故障选择已变，请重新预演。','Selection changed. Simulate again.');
        buttons();
      };
      async function preview(){
        if(busy||!live()||!target.value)return;
        const failures=checked(), name=domain.value, exit=target.value;
        if(failures.length>16||failures.some(k=>!choices.includes(k))){
          result.textContent=lt('请选择列表内最多 16 项故障。','Choose up to 16 listed outages.');
          return reveal();
        }
        const ticket=++sequence;
        busy=true;buttons();
        result.textContent=lt('正在预演…','Simulating…');
        try{
          if(name&&!samples.some(x=>x.domain===name&&x.exit===exit))throw {code:'E_INVALID_PARAM'};
          const {paths:p,blocked}=await H.api.inspectPaths(view,exit,undefined,{failures,...(name?{domain:name}:{})});
          if(!live()||ticket!==sequence)return;
          if(blocked||p.draft.state==='unknown'){
            clear();
            result.textContent=lt('配置需修正，请先复核业务和路径。','Review the service and path settings first.');
            return reveal();
          }
          if(failures.length&&(p.faults.length!==choices.length||p.faults.some((k,i)=>k!==choices[i]))){
            clear();
            result.textContent=lt('故障选项已变，请重新预演。','Outage options changed. Simulate again.');
            return reveal();
          }
          const html=outageResult(view,p.simulation,name);
          if(!failures.length){
            choices=p.faults;
            baseline=html;
            box.innerHTML=outageFaults(view,choices);
          }
          result.innerHTML='<b>'+lt('正常路径','Baseline')+'</b>'+baseline+
            (failures.length?'<hr><b>'+lt('模拟故障','Simulated outages')+' · '+failures.length+'</b>'+html:
              choices.length?'':'<div>'+lt('无可选故障','No outages available')+'</div>');
          reveal();
        }catch(e){
          if(!live()||ticket!==sequence)return;
          if(['E_DENIED','E_MALFORMED','E_CONFLICT'].includes(e.code))clear();
          result.textContent=e.code==='E_INVALID_PARAM'?lt('无法核对首条业务与出口，请检查匹配范围和路径。','Cannot verify the first match and exit. Check the scope and paths.'):
            e.code==='E_DENIED'?lt('无权预演。','Simulation unavailable with this access.'):B.error(e);
          reveal();
        }finally{
          busy=false;
          if(root.isConnected)buttons();
        }
      }
      run.onclick=preview;
      reset.onclick=()=>{
        if(!reset.disabled&&live()){
          for(const el of box.querySelectorAll('input:checked'))el.checked=false;
          return preview();
        }
      };
      load(key||'PROXY');
    });
  }
