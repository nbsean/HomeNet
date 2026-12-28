/* SPDX-License-Identifier: GPL-3.0-or-later */
/* Three-way merge of the editable view only. Never project a public rank
   into a personal declaration just because it is the active rank. */
(function(H){
  'use strict';
  const {S,$,esc}=H,{t}=H.biz05;
  const same=(a,b)=>!H.diffCount(a,b);
  const has=(o,k)=>Object.hasOwn(o,k)?o[k]:undefined;
  const union=(...lists)=>[...new Set(lists.flat())];
  const record=x=>x&&typeof x==='object'&&!Array.isArray(x);
  const rank=x=>({layer:x.layer??9,priority:x.priority??0});
  const valid=x=>x&&[2,6,9].includes(x.layer)&&Number.isInteger(x.priority)&&x.priority>=0&&x.priority<=65535;
  const keyed=xs=>xs.every(x=>record(x)&&typeof x.id==='string'&&x.id);

  const exactKey=x=>x.domain.toLowerCase().replace(/\.$/,'')+(x.source?' / '+x.source:'');

  // Two tabs can independently allocate the same line ID. Picking one
  // definition would also retarget every binding from the other tab.
  const lineKinds=['front_groups','self_pools','exit_groups'];
  function declaration(kind,row){
    if(kind!=='self_pools')return row;
    // For a new pool the adapter derives these fields from the nodes.
    const {mode,via,viaRole,bulkScope,nodes,...pool}=row;
    if(!pool.auto)pool.nodes=nodes;
    pool.strategy ||= 'fallback';
    return pool;
  }
  function duplicateLine(draft){
    const {front_groups,self_pools,exit_groups,...other}=draft;
    const used=window.HomeNetApi.intentIDs(other);
    for(const rows of [front_groups,self_pools,exit_groups])for(const {id} of rows||[]){
      if(used.has(id))return id;
      used.add(id);
    }
  }

  function merge(base,mine,next,projection,held,choices){
    const changes=[];
    let conflict;
    // Resolve the intent of a bulk toggle against the original, never the
    // enlarged membership on the other side. The adapter also filters out
    // newly shared/locked members at the eventual write boundary.
    const pools=mine.self_pools?.length?H.Api._adapter.changedPools(mine,base):[];
    const scope=new Map(pools.map(p=>[p.id,p.nodes]));
    const routes=d=>new Map((d.self_nodes||[]).map(n=>[n.id,{mode:n.mode,via:n.via}]));
    const oldRoutes=routes(base),newRoutes=routes(next);
    function ask(path,a,b,c,position){
      const id=JSON.stringify(path);
      held.add(id);
      const choice=choices.get(id);
      changes.push({id,path,a,b,c,position});
      if(choice==='mine')return b;
      if(position&&valid(choice))return choice;
      return c;
    }
    function rows(path,a,b,c,identity=x=>x.id,unordered=false){
      const all=[a,b,c], ids=all.map(list=>list.map(identity));
      if(ids.some(list=>new Set(list).size!==list.length))return ask(path,a,b,c);
      const maps=all.map(list=>new Map(list.map(x=>[identity(x),x])));
      const out=new Map();
      for(const id of union(...ids)){
        const value=visit([...path,id],...maps.map(m=>m.get(id)));
        if(value!==undefined)out.set(id,value);
      }
      // Decide relative order before resolving deletions. Otherwise keeping
      // a deleted row can create a new question after the last dialog.
      const [from,draft,live]=ids;
      if(unordered)return union(live,draft).filter(id=>out.has(id)).map(id=>out.get(id));
      const complete=(first,other)=>{
        const seen=new Set(first),bins=new Map();
        let anchor;
        for(let i=other.length-1;i>=0;i--){
          const id=other[i];
          if(seen.has(id))anchor=id;
          else{
            if(!bins.has(anchor))bins.set(anchor,[]);
            bins.get(anchor).push(id);
          }
        }
        const before=k=>(bins.get(k)||[]).reverse();
        return first.flatMap(id=>[...before(id),id]).concat(before(undefined));
      };
      const savedOrder=complete(live,draft),mineOrder=complete(draft,live);
      const changed=list=>{const keys=new Set(list);return !same(list,from.filter(x=>keys.has(x)));};
      let order=changed(draft)?mineOrder:savedOrder;
      if(!same(mineOrder,savedOrder)&&(changed(draft)&&changed(live)||
          new Set([...draft,...live]).size!==Math.min(draft.length,live.length))){
        order=ask([...path,'#order'],from,mineOrder,savedOrder);
      }
      return order.filter(id=>out.has(id)).map(id=>out.get(id));
    }
    function visit(path,a,b,c){
      const key=path.at(-1);
      if(path.length===2&&lineKinds.includes(path[0])&&!a&&b&&c){
        if(!same(declaration(path[0],b),declaration(path[0],c)))conflict ||= key;
        return c;
      }
      const rule=path.length===3&&path[0]==='business'&&path[1]==='rules';
      const scoped=rule&&projection?.id===key;
      // A projected rule is bound to its whole predicate and destination.
      // An independent rename can survive rejecting the draft's new binding.
      if((scoped||held.has(JSON.stringify(path)))&&a&&!same(a,b)&&(!b||!c))return ask(path,a,b,c);
      let bound;
      if(rule&&a&&b&&c&&(scoped||held.has(JSON.stringify([...path,'#binding'])))){
        const binding=({name,layer,priority,...other})=>other;
        const k=[...path,'#binding'];
        if(!same(binding(a),binding(b))||held.has(JSON.stringify(k))){
          const selected=ask(k,binding(a),binding(b),binding(c));
          const name=visit([...path,'name'],a.name,b.name,c.name);
          bound={...selected};
          if(name!==undefined)bound.name=name;
        }
      }
      if(bound||rule&&a&&b&&c&&a.kind==='personal'&&b.kind===a.kind&&c.kind===a.kind){
        const strip=({layer,priority,...rest})=>rest;
        const result=bound||fields(path,strip(a),strip(b),strip(c));
        const pos=[...path,'#position'],old=rank(a),own=rank(b),fresh=rank(c);
        const active=scoped?projection.effective:null;
        const move=!same(old,own);
        const value=held.has(JSON.stringify(pos))||move&&(
          active&&(!same(active,fresh)||projection.declared&&!same(projection.declared,fresh))||!same(old,fresh)&&!same(own,fresh))?
          ask(pos,old,own,fresh,active||fresh):move?own:fresh;
        // If accepting the saved declaration preserve even omitted defaults.
        if(value===fresh){
          if(Object.hasOwn(c,'layer'))result.layer=c.layer;
          if(Object.hasOwn(c,'priority'))result.priority=c.priority;
        }else Object.assign(result,value);
        return result;
      }
      if(same(a,b))return c;
      if(path.length===2&&path[0]==='general'&&['disabled_rules','business_parts','media_exits'].includes(key)){
        const map=fields(path,a||{},b||{},c||{});
        return Object.keys(map).length?map:undefined;
      }
      if(path.length===2&&path[0]==='business'&&['exceptions','standalone','groups'].includes(key)){
        const value=rows(path,a||[],b||[],c||[],key==='groups'?x=>x.id:exactKey,true);
        return value.length?value:undefined;
      }
      if(key==='exclude'&&path[0]==='business'){
        a=a||[];b=b||[];c=c||[];
      }
      const all=[a,b,c];
      if(all.every(record))return fields(path,a,b,c);
      if(all.every(Array.isArray)){
        if(all.every(keyed)&&all.some(list=>list.length))return rows(path,a,b,c);
        if(['exclude','lan_allow','vps_whitelist','tools'].includes(key)&&all.flat().every(x=>typeof x==='string'))
          return union(c.filter(x=>!a.includes(x)||b.includes(x)),b.filter(x=>!a.includes(x)));
      }
      if(!held.has(JSON.stringify(path))&&(same(a,c)||same(b,c)))return b;
      return ask(path,a,b,c);
    }
    function fields(path,a,b,c){
      const out=[];
      // Select the whole binding. A fixed choice of the previous default
      // must never acquire a concurrent edit to its parent's destination.
      const personal=path.length===3&&path[0]==='business'&&path[1]==='rules'&&a.kind==='personal';
      const group=personal?['owner','inherit','exit']:path.length===2&&['self_nodes','self_pools'].includes(path[0])?
        ['mode','via','viaRole','front','front_group']:null;
      if(group){
        const [old,edit,live]=[a,b,c].map(x=>Object.fromEntries(Object.entries(x).filter(
          ([k,v])=>group.includes(k)&&(k!=='inherit'||v))));
        const ids=path[0]==='self_pools'&&scope.get(a.id);
        const affected=ids&&ids.filter(id=>!same(oldRoutes.get(id),newRoutes.get(id)));
        const k=[...path,personal?'#exit':'#route'];
        let chosen;
        if(affected?.length){
          const show=(x,table)=>({...x,members:affected.map(id=>[id,table.get(id)])});
          const proposed={...edit,members:ids};
          chosen=ask(k,show(old,oldRoutes),proposed,show(live,newRoutes))===proposed?edit:live;
        }else chosen=same(old,edit)?live:!held.has(JSON.stringify(k))&&(same(old,live)||same(edit,live))?
          edit:ask(k,old,edit,live);
        if(path[0]==='self_pools'&&chosen===edit&&!same(edit,live))out.push(['bulkScope',ids||[]]);
        out.push(...Object.entries(chosen));
      }
      for(const key of union(...[a,b,c].map(Object.keys))){
        if(group&&(key==='bulkScope'||group.includes(key)))continue;
        const value=visit([...path,key],has(a,key),has(b,key),has(c,key));
        if(value!==undefined)out.push([key,value]);
      }
      return Object.fromEntries(out);
    }
    // New, unrelated parents can collide even when their exits agree.
    // Choose their members together, never attach the losing side's children.
    const sides=[mine,next];
    for(const group of mine.business?.groups||[]){
      const member=r=>r.kind==='personal'&&r.owner===group.id;
      if(base.business?.rules?.some(member))continue;
      const other=next.business?.groups?.find(g=>g.id===group.id);
      if(!other)continue;
      const [left,right]=[group,other].map((g,i)=>({...g,members:sides[i].business.rules.filter(member)}));
      if(same(left,right))continue;
      const i=ask(['business','groups',group.id,'#members'],undefined,left,right)===left?1:0;
      const d=sides[i],cfg=d.business;
      const rules=cfg.rules.map(r=>member(r)?base.business?.rules?.find(old=>old.id===r.id):r).filter(Boolean);
      sides[i]={...d,business:{...cfg,rules,groups:cfg.groups.filter(g=>g.id!==group.id)}};
    }
    let draft=visit([],base,...sides);
    conflict ||= duplicateLine(draft);
    if(conflict)return {changes,conflict};
    // Only the chosen rows establish the new membership. For example a
    // second editor may have added a follower of the previous default.
    if(changes.every(row=>choices.has(row.id)))draft=resolveDependencies(draft,changes,choices);
    return {draft,changes};
  }

  function resolveDependencies(draft,changes,choices){
    const cfg=draft.business;
    if(!cfg?.rules)return draft;
    const groups=new Map((cfg.groups||[]).map(g=>[g.id,g.exit])),used=new Set();
    function decide(section,key,details){
      const path=['business',section,key,details.entry?'#scope':'#parent'],id=JSON.stringify(path);
      changes.push({path,id,repair:true,...details});
      return choices.get(id);
    }
    const rules=cfg.rules.map(r=>{
      if(r.kind!=='personal')return r;
      used.add(r.owner);
      const parent=groups.get(r.owner);
      if(!r.inherit||parent===r.exit)return r;
      const choice=decide('rules',r.id,{owner:r.owner,exit:r.exit,parent});
      if(choice==='follow'&&parent)return {...r,exit:parent};
      if(choice==='fixed'){
        const {inherit,...fixed}=r;
        return fixed;
      }
      return r;
    });
    const kept=cfg.groups?.filter(g=>used.has(g.id)||decide('groups',g.id,{owner:g.id})!=='drop');
    const business={...cfg,rules};
    if(kept?.length)business.groups=kept;
    else delete business.groups;

    // A DNS override can move to another covering rule. An exception
    // cannot move to another source or to a newly higher-ranked owner.
    if(cfg.standalone?.length||cfg.exceptions?.length){
      const {matches,layer}=H.biz05;
      const active=rules.filter(r=>r.enabled&&(r.kind!=='builtin'||r.fixed||cfg.preset!=='blank'));
      function check(section,valid){
        if(!cfg[section]?.length)return;
        const kept=cfg[section].filter(entry=>valid(entry)||decide(section,exactKey(entry),{entry})!=='drop');
        if(kept.length)business[section]=kept;
        else delete business[section];
      }
      check('standalone',d=>active.some(r=>matches(r,d.domain)));
      if(cfg.exceptions?.length){
        const owners=active.filter(r=>(r.kind==='personal'||r.kind==='builtin')&&!H.biz05.paused(business,r))
          .sort((a,b)=>layer(a)-layer(b)||(a.priority||0)-(b.priority||0)||(a.id<b.id?-1:a.id>b.id?1:0));
        check('exceptions',e=>{
          const owner=owners.find(r=>matches(r,e.domain));
          const source=active.find(r=>r.id===e.source);
          return owner&&owner.id===e.owner&&matches(source,e.domain)&&layer(source)<layer(owner)&&
            (e.kind==='ads'?source.kind==='ad':e.kind==='keep'&&['download','accelerator'].includes(source.kind));
        });
      }
    }
    return {...draft,business};
  }

  // Track a pending draft against the first diverging saved view. Never
  // advance it on a refresh, a cancelled merge or a proposal head change.
  let source,copy;
  // Only the redacted editor model, never the transport, grants or vault.
  function stash(unknown=false){
    if(!source||!S.draft||!S.planAdmin&&!unknown)return;
    const {gen,held,saved}=source;
    copy={gen,held:new Set(held),saved:H.clone(saved),mine:H.clone(S.draft),session:H.api.planSession()};
  }
  function available(){
    if(copy&&H.api.planSession()!==copy.session)copy=null;
    return !!copy&&S.planAdmin;
  }
  function retrieve(){
    if(!available()||H.dirtyCount()||!H.savedPlan.ready()||H.savedPlan.pending()||H.savedPlan.switchPending()||
        S.saving||S.submitting||H.taskRunning())return;
    source={saved:copy.saved,gen:copy.gen,held:new Set(copy.held)};
    S.draft=H.clone(copy.mine);
    S.staleDraft=true;
    H.render();
    H.savedPlan.open(false,true);
  }
  function reset(){source=null;S.staleDraft=false;}
  function track(saved,mode,gen,stale){
    if(!source&&!stale)return;
    if(!source&&(mode==='controlled'||S.audit?.plan_mode==='controlled'))
      source={saved,gen,held:new Set()};
    S.staleDraft=true;
  }

  function observe(r){
    // A verified switch receipt names the projected group but has no
    // effective position. Latch the conflict, then use read for the values.
    const id=r?.active_recipe?.subgroup?.id;
    if(source&&id&&r.runtime==='verified_at_apply'){
      const find=d=>d.business?.rules?.find(x=>x.id===id);
      const old=find(source.saved),own=find(S.draft);
      if(old&&own&&!same(rank(old),rank(own)))source.held.add(JSON.stringify(['business','rules',id,'#position']));
    }
    if(source&&r?.baseline==='registered'&&r.active_generation===S.generation&&r.active_recipe?.subgroup&&valid(r.effective_position))
      merge(source.saved,S.draft,S.saved,{id:r.active_recipe.subgroup.id,effective:r.effective_position,declared:r.declared_position},source.held,new Map());
  }

  function dialog(r,{draw,note,item,pos,btn,act,commit}){
    const start=source,mine=S.draft,saved=S.saved;
    const group=r.active_recipe?.subgroup;
    const projection=group&&{id:group.id,effective:r.effective_position,declared:r.declared_position};
    if(!start||!mine||group&&(!group.id||!valid(projection.effective)||!valid(r.declared_position)))
      throw {code:'E_CONFLICT'};
    const choices=new Map();
    const label=k=>({__proto__:null,'#order':t('排列顺序','Sequence'),'#binding':t('调序绑定变化，需重新复核','Reorder binding changed. Review required'),
      '#route':t('前置选择','First hop'),'#position':t('匹配顺序','Position'),
      '#members':t('新业务 ID 相同，请连同子组选择','Same new service ID. Choose one service with its groups'),
      '#exit':t('归属、继承与出口','Owner, inheritance and exit')})[k]||k;
    const plan=()=>merge(start.saved,mine,saved,projection,start.held,choices);
    const {changes,conflict}=plan();
    if(conflict)return draw(note(t('两个版本的资源标识冲突，合并可能改错线路。草稿已保留。','Resource ID collision. Merging may reroute services. Your draft is intact.'))+
      item(t('冲突标识','Conflicting ID'),conflict)+
      note(t('关闭后用“变更预览”核对并记下要保留的修改，再选择“放弃修改”，基于最新配置重建。','Close and use Preview changes to note the edits you need. Then choose Discard changes and recreate them on the latest settings.')));
    const show=(x,row)=>{
      if(x===undefined)return t('不存在','Absent');
      if(row.position)return pos(x);
      if(row.path.at(-1)==='#exit')return x.owner+' · '+(x.inherit?t('继承','Inherited'):t('固定','Fixed'))+' · '+x.exit;
      if(row.path.some(k=>/url|secret|token|pass|key/i.test(k)))return t('内容已隐藏','Hidden');
      return typeof x==='object'?JSON.stringify(x,(k,v)=>/url|secret|token|pass|key/i.test(k)?'…':v):String(x);
    };
    function view(i,rows=changes){
      const count=rows.length,row=rows[i],last=i+1>=count,back=i||rows!==changes;
      const option=(v,label)=>'<option value="'+v+'">'+label+'</option>';
      let html=note(t('仅合并本页草稿，不保存或生效。','Merge in this tab only. Nothing is saved or applied.'))+
        '<details class="brPart"><summary>'+t('登记版本','Registered')+' · #'+esc(r.saved_revision)+'</summary>'+item(start.gen,r.active_generation)+'</details>';
      if(row?.repair){
        const entry=row.entry,step=(i+1)+' / '+count+' · ';
        let options;
        if(entry){
          const dns=row.path[1]==='standalone';
          html+=note(step+(dns?t('合并后没有规则覆盖此域名。','No rule covers this domain after merging.'):
            t('合并后原例外的来源、归属或顺序不再适用。','The original exception no longer matches its source, owner or order.'))+
            t('请确认移除此项或取消合并。',' Confirm removal or cancel the merge.'))+
            item(entry.domain,dns?'DNS · '+entry.exit:entry.source+' → '+entry.owner);
          options=option('drop',dns?t('移除此精确 DNS','Remove this exact DNS override'):t('撤销此精确例外','Revoke this exact exception'));
        }else{
          const remove=row.path[1]==='groups';
          const why=remove?t('合并后该业务没有子组，请确认移除或取消合并。','No groups remain. Confirm removal or cancel the merge.'):
            row.parent?t('合并后子组与业务默认出口不一致，请重新选择。','The merged group no longer matches its service default. Choose an exit.'):
            t('合并后业务默认出口已移除，请固定子组出口或取消合并。','The service default was removed. Pin the group exit or cancel the merge.');
          html+=note(step+why)+item(t('业务','Service'),row.owner);
          if(!remove)html+=item(t('子组','Group'),row.path[2]);
          options=remove?option('drop',t('移除空业务','Remove empty service')):option('fixed',t('固定','Pin exit')+' · '+esc(row.exit))+
            (row.parent?option('follow',t('继承','Inherit')+' · '+esc(row.parent)):'');
        }
        html+='<label class="field">'+t('合并方式','Merge choice')+'<select class="input" id="mgChoice">'+
          option('',t('请选择','Choose'))+options+'</select></label>';
      }else if(row){
        html+='<div class="mgRows"><b>'+esc((row.path[0]==='business'&&row.path[1]==='rules'?row.path.slice(2):row.path).map(label).join(' / '))+' · '+(i+1)+' / '+count+'</b>'+
          item(t('原声明','Original'),show(row.a,row))+item(t('我的修改','My draft'),show(row.b,row))+
          item(t('最新保存','Latest saved'),show(row.c,row));
        if(row.position&&projection?.id===row.path[2])html+=item(t('登记原声明','Registered declaration'),pos(projection.declared))+item(t('当前生效','Active'),pos(row.position));
        html+='</div>';
        html+='<label class="field">'+t('只处理这一项','Resolve this item')+'<select class="input" id="mgChoice">'+
          option('',t('请选择','Choose'))+option('live',row.position&&projection?.id===row.path[2]&&!r.saved_differs?t('采纳新位置，不改声明','Accept position, keep declaration'):t('采用新值','Use latest'))+
          option('mine',t('保留我的修改','Keep mine'))+(row.position?option('edit',t('明确修改个人层级与顺序','Set personal position')):'')+'</select></label>';
        if(row.position)html+='<div id="mgEdit" hidden><label>'+t('层级','Layer')+'<select id="mgLayer" class="input">'+[2,6,9].map(n=>option(n,n)).join('')+
          '</select></label><label>'+t('顺序','Priority')+'<input id="mgRank" class="input" type="number" min="0" max="65535" step="1"></label></div>';
      }else html+=note(t('没有冲突，可保留独立修改。','No conflicts. Independent edits will be kept.'));
      draw(html,(back?'<button id="mgPrev" class="btn">'+t('上一项','Previous')+'</button>':'')+
        btn('mgNext',last?t('合并到草稿','Merge draft'):t('下一项','Next')));
      const select=$('mgChoice'),next=$('mgNext');
      if(back)$('mgPrev').onclick=()=>i?view(i-1,rows):view(changes.length-1);
      function pick(){
        if(!select)return true;
        const edit=row.position&&select.value==='edit';
        if(row.position)$('mgEdit').hidden=!edit;
        const v=edit?{layer:+$('mgLayer').value,priority:$('mgRank').valueAsNumber}:select.value;
        const options=!row.repair?['live','mine']:row.path[1]!=='rules'?['drop']:
          row.parent?['fixed','follow']:['fixed'];
        next.disabled=edit?!valid(v):!options.includes(v);
        if(!next.disabled)choices.set(row.id,v);
        return !next.disabled;
      }
      if(row){
        const value=choices.get(row.id);
        select.value=record(value)?'edit':value||'';
        if(row.position){
          const p=record(value)?value:row.position;
          $('mgLayer').value=p.layer;$('mgRank').value=p.priority;
          $('mgRank').oninput=$('mgLayer').onchange=pick;
        }
        select.onchange=pick;pick();
      }
      next.onclick=()=>{
        if(!pick())return;
        if(!last)return view(i+1,rows);
        act(async()=>{
          const check=()=>source===start&&S.draft===mine&&saved===S.saved;
          if(!check())throw {code:'E_CONFLICT'};
          const out=plan();
          if(!row?.repair){
            const repairs=out.changes.filter(x=>x.repair);
            if(repairs.length){
              for(const x of repairs)choices.delete(x.id);
              return view(0,repairs);
            }
          }
          if(out.conflict||out.changes.some(x=>!choices.has(x.id)))throw {code:'E_CONFLICT'};
          await commit(()=>{
            if(!check())throw {code:'E_CONFLICT'};
            S.draft=H.clone(out.draft); reset(); H.closeModal(); H.render();
            H.toast(t('已合并，请重新检查','Merged. Review again.'));
          });
        });
      };
    }
    view(0);
  }
  H.merge={merge,reset,track,observe,dialog,stash,available,retrieve,forget(){copy=null;reset();},pending:()=>!!source};
})(window.HomeNetUI);
