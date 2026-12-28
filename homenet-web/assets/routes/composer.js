/* SPDX-License-Identifier: GPL-3.0-or-later */
  const composeButton=()=>'<button id="lnCompose" class="btn primary sm" data-compose="" translate="no"'+
    (H.biz05.canEdit()?'':' disabled')+'>'+lt('组合出口','Compose exit')+'</button>';

  // Resource changes stay in the preview copy until the exact scope is accepted.
  function prepareComposition(d,spec){
    const result=H.combinations.plan(d,spec);
    if(spec.edit&&$('lnScope')?.value!=='all'){
      const groups=result.draft.exit_groups;
      const i=groups.findIndex(g=>'exit:'+g.id===spec.edit);
      const edited=groups[i];
      groups[i]=copyLine(d.exit_groups[i]);
      if(scopedCopy(result.draft,spec.edit,edited)){
        const clone=groups[groups.length-1];
        result.created.exit_groups.push(clone);
        result.target='exit:'+clone.id;
      }else groups[i]=edited;
    }
    return result;
  }

  function composeLine(d,key){
    if(!pathsEnabled()||!H.biz05.canEdit()||d!==S.draft)return;
    const current=lineGuard(d), form=H.biz05.form;
    const initial=key?H.combinations.read(d,key):{label:'',paths:[],fail_closed:true};
    if(!initial)return toast(lt('请使用高级编辑','Use advanced editing'));
    const {input,check,select,button,pair}=form;
    const fresh=()=>({front:'',landing:'',enabled:true});
    const rows=initial.paths.length?initial.paths.map(p=>({...p,enabled:true})):[fresh()];
    const controls=()=>'<div class="bze" id="lnComposer" translate="no">'+
      input('ExitTitle',lt('出口名称','Exit name'),initial.label,'maxlength="32"')+
      (key?scopeBox(d,key):'')+
      select('Order',lt('切换顺序','Failover order'),[
        ['manual',lt('自定义顺序','Custom order')],['landing',lt('优先保持落地','Keep landing first')],
        ['front',lt('优先保持前置','Keep first hop first')]],'manual')+
      '<div class="bze-note">'+lt('只尝试勾选的路径。无前置会直接连接落地节点，本地直连则不使用代理。','Only checked paths will be tried. Without a first hop, you connect straight to the landing node. Local direct skips all proxies.')+'</div>'+
      '<div id="lnLegs"></div>'+button('AddLeg',lt('添加路径','Add path'),'sm')+
      select('Fallback',lt('全部路径失效时','If all paths fail'),[
        ['reject',lt('拒绝连接','Rejected')],
        ['default',lt('改走日常默认','Use the daily proxy')]],initial.fail_closed?'reject':'default')+
      '<div id="lnPreview" class="bze-note" role="status" tabindex="-1"></div>'+skipConsent()+'</div>';
    openModal(lt('组合出口','Compose exit'),controls(),lineCancel()+
      button('Trial',lt('预览','Preview'),'')+button('Take',lt('加入草稿','Add to draft'),'primary','disabled'),mount);

    function mount(){
      const root=$('lnComposer'), list=$('lnLegs'), report=$('lnPreview');
      const trial=$('bzTrial'), take=$('bzTake'), add=$('bzAddLeg');
      root.closest('.modal-card').classList.add('bze-dialog');
      const options=(type,items)=>items.map(x=>{
        const ref=type+':'+x.id;
        return [ref,viaText(d,ref)];
      });
      const subs=options('sub',d.subs), nodes=options('node',d.self_nodes);
      const hops=[['',viaText(d,'')],...options('node',d.self_nodes.filter(n=>n.mode==='direct'&&!n.via)),...subs];
      const landings=[['',lt('选择落地','Select a landing'),true],...nodes,...subs];
      if(!key)landings.push(['DIRECT',lt('本地直连','Local direct')]);
      let serial=0, accepted;
      function invalidate(){
        serial++;accepted=null;report.replaceChildren();setSkip(false);
        take.disabled=true;trial.disabled=false;
      }
      function row(p,i){
        const action=(op,label,disabled)=>button(op+i,label,'sm','data-op="'+op+'"'+(disabled?' disabled':''));
        return '<div class="lnLeg" data-leg="'+i+'"><div class="lnTools">'+
          check('Use'+i,lt('路径 ','Path ')+(i+1),p.enabled)+action('up',lt('上移','Up'),!i)+
          action('down',lt('下移','Down'),i===rows.length-1)+action('drop',lt('移除','Remove'),false)+'</div>'+
          pair(select('Hop'+i,lt('前置','First hop'),hops,p.front,!p.enabled),
            select('Land'+i,lt('落地或订阅','Landing or subscription'),landings,p.landing,!p.enabled))+'</div>';
      }
      function draw(){
        invalidate();list.innerHTML=rows.map(row).join('');add.disabled=rows.length>=16;
      }
      const focus=i=>($('bzUse'+Math.max(0,Math.min(i,rows.length-1)))||add).focus();
      add.onclick=()=>{if(rows.length<16){rows.push(fresh());draw();focus(rows.length-1)}};
      list.onclick=e=>{
        const b=e.target.closest('[data-op]');
        if(!b||b.disabled)return;
        const i=Number(b.closest('[data-leg]').dataset.leg), op=b.dataset.op;
        const j=i+(op==='up'?-1:1);
        if(op==='drop')rows.splice(i,1);
        else{
          [rows[i],rows[j]]=[rows[j],rows[i]];
          $('bzOrder').value='manual';
        }
        draw();focus(op==='drop'?i:j);
      };
      // Bind both requirements to the last verified preview, including at click time.
      function syncTake(){
        take.disabled=!accepted||accepted.shared||
          (accepted.skip&&!$('lnSkip')?.checked)||(accepted.confirm&&!$('bzWider')?.checked);
        return !take.disabled;
      }
      function changed(e){
        if(e.target.id==='lnSkip'||report.contains(e.target))return syncTake();
        invalidate();
        const line=e.target.closest('[data-leg]');
        if(!line)return;
        const i=Number(line.dataset.leg), p=rows[i];
        p.enabled=$('bzUse'+i).checked;
        for(const k of ['Hop','Land'])$('bz'+k+i).disabled=!p.enabled;
        p.front=$('bzHop'+i).value;p.landing=$('bzLand'+i).value;
      }
      root.oninput=root.onchange=changed;
      const spec=()=>({edit:key,label:$('bzExitTitle').value,order:$('bzOrder').value,
        fail_closed:$('bzFallback').value==='reject',paths:rows.filter(r=>r.enabled).map(({front,landing})=>({front,landing}))});
      const stamp=()=>JSON.stringify([spec(),$('lnScope')?.value]);
      function show(x,reply){
        const p=reply.paths, next=x.draft;
        if(reply.blocked||!p||p.target!==x.target||!H.combinations.confirms(x.paths,spec().fail_closed,p.draft)||
          !Number.isInteger(p.groups)||p.groups<1||p.groups>p.limit||p.limit!==64)
          throw Error(lt('无法确认线路，请检查可用分组和关联业务。','Groups or paths unverified. Check resources and related services.'));
        const count=(list,limit)=>list.length+' / '+limit;
        const part=(name,k,max)=>name+' '+count(next[k],max)+' (+'+x.created[k].length+')';
        const shared=!!x.reused.exit_groups.length;
        const confirm=p.expanded||reply.permission||!spec().fail_closed;
        const ids=x.paths.map(r=>[r.front,r.landing].filter(Boolean).join(' → '));
        report.innerHTML='<b>'+esc(lineLabel(next,x.target))+'</b>'+
          (shared?' · '+lt('复用已有出口','Reusing this exit'):'')+pathDescription(S.saved,next,p)+
          '<details><summary>'+lt('技术详情','Technical details')+'</summary>'+
          esc(x.target)+'<br>'+ids.map(esc).join('<br>')+'<br>'+
          [part(lt('前置','First-hop groups'),'front_groups',8),part(lt('落地池','Landing pools'),'self_pools',16),
            part(lt('出口','Exits'),'exit_groups',8),lt('编译组','Compiled groups')+' '+p.groups+' / '+p.limit].join(' · ')+'</details>'+
          (confirm?check('Wider',lt('我已核对路径和备用出口，保存前还会再次确认。','Confirm these paths and fallbacks. Review is still required when saving.')):'');
        const paired=paths=>paths.some(r=>r.front);
        const bare=x.paths.findIndex(r=>!r.front&&r.landing.startsWith('node:'));
        const skip=bare>=0&&(paired(initial.paths)||paired(x.paths));
        setSkip(skip);
        if(bare>=0&&paired(x.paths.slice(bare+1))){
          report.insertAdjacentHTML('beforeend','<p>'+lt(
            '有些中转排在直接连接落地节点之后。要先试完所有中转，请选自定义顺序，把无前置路径移到最后。',
            'A path without a first hop comes before some relays. To try all relays first, use Custom order and move such paths to the end.')+'</p>');
        }
        if(shared)report.insertAdjacentHTML('beforeend','<p>'+lt('未新增出口，可在业务中选择上方名称。','No exit added. Select the exit shown above in Services.')+'</p>');
        return {shared,skip,confirm};
      }
      trial.onclick=async()=>{
        if(trial.disabled||!current())return;
        invalidate();trial.disabled=true;
        const turn=serial, origin=stamp(), live=()=>root.isConnected&&serial===turn&&origin===stamp()&&current();
        try{
          const x=prepareComposition(d,spec());
          if(x.target==='DIRECT'){
            report.textContent=lt('本地直连不创建资源，请在业务出口中选择直连。','Local direct creates no resources. Select Direct in Services.');
            return;
          }
          report.textContent=lt('正在检查线路…','Checking paths…');
          const proof=await H.api.inspectPaths(x.draft,x.target,savedLineKey(S.saved,key));
          if(!live())return;
          accepted={origin,next:x.draft,...show(x,proof)};
          syncTake();
        }catch(err){
          if(live())report.textContent=err.code?H.biz05.error(err)||lt('无法核对，请重新预览','Check failed. Preview again.'):err.message;
        }finally{
          if(root.isConnected&&turn===serial){
            trial.disabled=false;
            report.focus();
            // A long path preview can push the additional consent below the fold.
            if(accepted?.skip)$('lnConsent').scrollIntoView({block:'nearest',inline:'nearest'});
          }
        }
      };
      take.onclick=()=>{
        if(!syncTake()||accepted.origin!==stamp()||!current())return;
        saveLine(d,accepted.next,take,false,current);
      };
      draw();
    }
  }
