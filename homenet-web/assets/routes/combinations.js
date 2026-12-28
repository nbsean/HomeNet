/* SPDX-License-Identifier: GPL-3.0-or-later */
  // One explicit pool per pair: a shared multi-member dialer cannot fail
  // over an individual pair. Keep dynamic policies in the advanced editor.
  H.combinations=(()=>{
    const node=(d,key)=>d.self_nodes.find(n=>'node:'+n.id===key);
    const sub=(d,key)=>d.subs.find(s=>'sub:'+s.id===key);
    const front=(d,key)=>d.front_groups.find(g=>g.id===key);
    const exit=(d,key)=>d.exit_groups.find(g=>'exit:'+g.id===key);
    const simple=g=>g?.fallback==='reject'&&!g.fast_recovery&&g.members?.length===1;
    const same=(a,b)=>a?.landing===b.landing&&a.front===b.front;
    const alias=(a,b)=>a===b||a.startsWith('node:')&&b.startsWith('node:')&&H.api.sameNode(a.slice(5),b.slice(5));
    const direct=n=>n?.mode==='direct'&&!n.via;
    const labelOK=s=>s&&!/[\x00-\x1f\x7f-\x9f]/.test(s)&&new TextEncoder().encode(s).length<=32;

    function check(d,paths){
      if(!paths.length||paths.length>16)return lt('请选择 1 至 16 条路径','Select 1 to 16 paths');
      for(const [i,p] of paths.entries()){
        if(!p||typeof p.front!=='string'||typeof p.landing!=='string'||p.enabled===false||p.disabled)
          return lt('请检查路径选择','Check the selected paths');
        if(p.landing==='DIRECT'){
          if(p.front||paths.length!==1)return lt('本地直连只能单独选择','Use local direct on its own');
          continue;
        }
        if(p.front&&!sub(d,p.front)&&!direct(node(d,p.front)))
          return lt('前置只能选直达自建节点或订阅','Use a direct node or subscription as the first hop');
        if(!node(d,p.landing)&&(p.front||!sub(d,p.landing)))
          return lt('请选择有效落地，订阅出口不能再加前置','Choose a landing. Subscription exits cannot use a first hop.');
        if(alias(p.front,p.landing))return lt('前置和落地不能是同一节点','The first hop and landing must differ');
        if(paths.some((q,j)=>j<i&&alias(p.front,q.front)&&alias(p.landing,q.landing)))
          return lt('请移除重复路径','Remove the duplicate path');
      }
    }

    function pair(d,p){
      if(!p||p.auto||p.nodes?.length!==1||p.strategy&&p.strategy!=='fallback')return null;
      const landing='node:'+p.nodes[0];
      if(p.front==='direct'&&!p.front_group)return {front:'',landing};
      const g=front(d,p.front_group);
      return !p.front&&simple(g)?{front:g.members[0],landing}:null;
    }
    function read(d,edit){
      const g=exit(d,edit);
      if(!Array.isArray(g?.members)||g.fast_recovery||typeof g.fail_closed!=='boolean')return null;
      const paths=g.members.map(m=>sub(d,m)?{front:'',landing:m}:pair(d,d.self_pools.find(p=>'pool:'+p.id===m)));
      if(check(d,paths))return null;
      return {label:g.label||g.id,paths,order:'manual',fail_closed:g.fail_closed,edit};
    }

    function plan(d,{paths:input,order='manual',label='',fail_closed,edit}){
      if(!Array.isArray(input)||!['manual','front','landing'].includes(order)||typeof fail_closed!=='boolean')
        throw Error(lt('请核对顺序和断联处理','Check the order and failure policy'));
      const issue=check(d,input);
      if(issue)throw Error(issue);
      const paths=input.map(({front,landing})=>({front,landing}));
      if(order!=='manual'){
        const keys=[...new Set(paths.map(p=>p[order]))];
        paths.sort((a,b)=>keys.indexOf(a[order])-keys.indexOf(b[order]));
      }
      const draft=copyLine(d);
      const empty=()=>({front_groups:[],self_pools:[],exit_groups:[]});
      const created=empty(),reused=empty();
      const result=target=>({draft,target,paths,created,reused});
      if(paths[0].landing==='DIRECT'){
        if(edit||!fail_closed)throw Error(lt('本地直连无需出口组或回落','Local direct needs no exit group or fallback'));
        return result('DIRECT');
      }
      label=typeof label==='string'?label.trim():'';
      if(!labelOK(label))throw Error(lt('请填写名称，最多 32 字节','Enter a name up to 32 bytes'));
      if(!fail_closed&&!d.subs.length&&!d.self_pools.some(p=>p.id===d.general.default_landing_pool))
        throw Error(lt('尚未配置日常默认出口','Configure the daily proxy first'));

      // Preserve the specific resource IDs already used by this exit. A
      // second equivalent pool may have a different name and other users.
      const prior=edit?read(d,edit):draft.exit_groups.map(g=>read(d,'exit:'+g.id)).find(x=>
        x&&x.fail_closed===fail_closed&&x.paths.length===paths.length&&x.paths.every((p,i)=>same(p,paths[i])));
      if(edit&&!prior)throw Error(lt('请重新打开或使用高级编辑','Reopen or use advanced editing'));
      const group=prior&&exit(draft,prior.edit);
      function add(kind,name,value){
        const key=refKind[kind],list=draft[key];
        if(list.length>=(kind==='pool'?16:8))
          throw Error(lt('前置和出口各限 8 组，落地池限 16 个','Limit: 8 first-hop groups, 8 exits and 16 landing pools'));
        const id=newLineId(draft,kind);
        const item={id,label:labelOK(name)?name:id,...value};
        list.push(item);
        created[key].push(item);
        return item;
      }
      function use(kind,item){
        const key=refKind[kind];
        if(!created[key].includes(item)&&!reused[key].includes(item))reused[key].push(item);
      }
      const members=paths.map(path=>{
        const n=node(d,path.landing);
        if(!n)return path.landing;
        const old=group?.members[prior.paths.findIndex(p=>same(p,path))];
        let pool=draft.self_pools.find(p=>'pool:'+p.id===old)||draft.self_pools.find(p=>same(pair(draft,p),path));
        if(pool){
          use('pool',pool);
          if(pool.front_group)use('front',front(draft,pool.front_group));
        }else{
          const config={nodes:[n.id],mode:n.mode,strategy:'fallback'};
          let name=n.label||n.id;
          if(path.front){
            const ref=node(d,path.front)||sub(d,path.front);
            let g=draft.front_groups.find(f=>simple(f)&&f.members[0]===path.front);
            if(g)use('front',g);
            else g=add('front',ref.label||ref.id,{members:[path.front],fallback:'reject'});
            config.front_group=g.id;
            name=(g.label||g.id)+' → '+name;
          }else config.front='direct';
          pool=add('pool',name,config);
        }
        return 'pool:'+pool.id;
      });
      let target=group;
      if(edit){
        if(prior.label!==label)group.label=label;
        Object.assign(group,{members,fail_closed});
      }else if(group)use('exit',group);
      else target=add('exit',label,{members,fail_closed});

      // Pool-wide mode edits are resolved by the wire adapter. Adding a
      // front can lock a node, so recheck the resulting view before review.
      if(created.front_groups.some(g=>g.members[0].startsWith('node:'))){
        const before=H.api.routeView(d),after=H.api.routeView(draft);
        if(paths.some(p=>p.front.startsWith('node:')&&(!direct(node(before,p.front))||!direct(node(after,p.front)))))
          throw Error(lt('前置连接方式待确认，请先核对落地池','Review pending pool mode edits before using this first hop'));
      }
      return result('exit:'+target.id);
    }
    // Each selected pair contributes one distinct path. Only an explicit
    // daily fallback may append paths after that ordered prefix.
    function confirms(paths,closed,summary){
      return summary?.state==='paths'&&Array.isArray(summary.paths)&&
        Number.isSafeInteger(summary.count)&&summary.paths.length===Math.min(16,summary.count)&&
        (!closed||summary.count===paths.length)&&paths.every((p,i)=>{
          const q=summary.paths[i];
          return q&&(q.front??'')===p.front&&q.landing===p.landing;
        });
    }
    return {read,plan,confirms};
  })();
