/* SPDX-License-Identifier: GPL-3.0-or-later */
  const media = { MEDIA_HK:'香港流媒体', MEDIA_TW:'台湾流媒体', MEDIA_JP:'日本流媒体' };
  const regionsOK = d => d.subs.length && d.general.rule_profile !== 'minimal';
  // Keep the two columns aligned with compiler.presetServices. The base
  // remains available when restoring a disabled service or an override.
  const presetServices = {
    openai:['AI','AI'], anthropic:['AI','AI'], paypal:['HQ_IP','HQ_IP'],
    telegram:['PROXY','HQ_IP'], google:['PROXY','HQ_IP'], github:['PROXY','PROXY'],
    apple:['DIRECT_FIRST','LOW_COST'], discord:['PROXY','PROXY'], docker:['PROXY','LOW_COST']
  };
  const defaults=d=>d.business?.preset==='blank'?{}:Object.fromEntries(
    Object.entries(presetServices).map(([id,targets])=>[id,targets[d.business?.preset==='dedicated'?1:0]]));
  const parts = [
    ['downloads','大文件下载','LOW_COST'],['downloads_extra','补充下载','LOW_COST'],['apple_cdn','Apple CDN','DIRECT_FIRST'],
    ['ms_cdn','Microsoft CDN','DIRECT_FIRST'],['steam_cn','Steam 中国','DIRECT_FIRST']
  ];
  const sourceNames={sk_download:'Sukka 大文件下载',sk_download_extra:'Sukka 补充下载',sk_apple:'Apple CDN',sk_microsoft:'Microsoft CDN',sk_reject:'Sukka 广告拦截',steam_cn:'Steam 中国',ads:'广告拦截'};
  function sourceSummary(data,d){
    const rows=Object.values(data.sources||{});
    if(!rows.length)return '';
    const reasons={inactive:'已用自定义规则订阅，无需重复开启',shared:'共用一份下载和缓存，保留原规则',target:'出口不同，按优先级匹配',interval:'更新间隔不同，分别更新',format:'解析设置不同，分别加载',priority:'强制规则保留原解析方式'};
    const reason=x=>{
      const rule=d.custom_rules[x.index-1];
      if(x.reason!=='target'||!rule)return reasons[x.reason]||'请核对设置';
      const first=rule.priority==='force';
      return ruleLabel('出口不同，')+ruleLabel(first?'自定义规则':'内置规则')+ruleLabel('先匹配 →')+' '+ruleTargetText(d,first?rule.target:x.target,ruleLabel)+lt('。','. ')+ruleLabel(first?'内置规则':'自定义规则')+' → '+ruleTargetText(d,first?x.target:rule.target,ruleLabel);
    };
    return '<details open><summary>相同订阅源 · '+rows.length+'</summary>'+rows.map(x=>'<p>#'+esc(String(x.index))+' · '+esc(sourceNames[x.provider]||x.provider)+'<br>'+esc(reason(x))+'</p>').join('')+'</details>';
  }
  function memoryHint(mib,active){
    if(mib==null)return '可用内存未知，建议先保持现状';
    const hint=active?'已开启，内存紧张时可关闭':mib<112?'余量较小，建议暂不开启':'余量较充足，可按需开启';
    return '可用内存 '+mib+' MiB · '+hint+'。测试时峰值增加约 24 MiB。';
  }
  function dnsLabel(d,r,phrase=s=>s){
    if(!r||!r.target||r.target==='REJECT')return '';
    const key=r.dns_target||r.target;
    return ['DIRECT','DIRECT_FIRST','CHINA'].includes(key)?phrase('国内解析'):ruleTargetText(d,key,phrase);
  }
  function routeText(d,r){
    if(!r?.target)return ruleLabel('出口待确认');
    const dns=(!r.type||['DOMAIN','DOMAIN-SUFFIX'].includes(r.type))?dnsLabel(d,r,ruleLabel):'';
    return ruleTargetText(d,r.target,ruleLabel)+(dns?' · DNS '+dns:'');
  }
  const peerRule=(d,m)=>m.peer?d.custom_rules[m.peer-1]:m;
  const peerName=m=>m.peer?ruleLabel('规则 #')+m.peer:m.service?ruleLabel(sourceNames[m.service]||serviceName(m.service)):ruleLabel('内置规则');
  function explain(d,r,m){
    const other=peerRule(d,m);
    const name=peerName(m);
    const winner=m.earlier?name:ruleLabel('本条规则');
    const route=routeText(d,m.earlier?other:r);
    return ruleLabel(m.full?'按当前顺序，':'重叠部分，')+lt('先匹配 '+winner,winner+' matches first')+' → '+route+lt('。','. ')+
      (m.earlier?ruleLabel('你的规则排在后面'):name+' '+ruleLabel('排在后面').trim());
  }
  function business(d) {
    if(d.business?.preset==='blank')return openModal('业务分流',
      '<p>空白起步保留个人业务和自定义规则。切回日常均衡或专线优先后，可继续调整保留的分项。</p>');
    const current=inspectionGuard(d);
    const g=d.general, routes=d.service_routes||{}, old=g.business_parts||{};
    const boxes=[
      ['常用服务', {HQ_IP:d.sensitive.hq_ip.pools.length?'google telegram':'', LOW_COST:'apple microsoft'}],
      ['扩充 AI 专用', {AI:d.sensitive.ai.pools.length?'google-gemini github-copilot perplexity xai cursor poe groq huggingface':''}],
      ['地区流媒体', regionsOK(d)?{MEDIA_HK:'mytvsuper viu',MEDIA_TW:'bahamut hamivideo kktv litv',MEDIA_JP:'abema niconico tver unext radiko'}:{}]
    ];
    const visibleParts=parts.filter(([id])=>id!=='downloads_extra'||hasCap('rule_switches'));
    const statusKeys={downloads:['sk_download'],downloads_extra:['sk_download_extra'],ms_cdn:['sk_microsoft'],apple_cdn:['sk_apple'],steam_cn:['steam_cn']};
    const fill=boxes.map(([,groups])=>Object.entries(groups).flatMap(([to,ids])=>ids.split(' ').filter(k=>k&&!routes[k]&&!off(d,k)).map(k=>[k,to])));
    const entries=fill.map((rows,i)=>!rows.length?'':'<label class="check-pill block"><input type="checkbox" id="preset'+i+'"><span>'+boxes[i][0]+'</span></label><div class="field-hint">'+
      [...new Set(rows.map(r=>r[1]))].map(t=>esc(rows.filter(r=>r[1]===t).map(r=>serviceName(r[0])).join(lt('、',', '))+' → '+ruleTargetText(d,t,ruleLabel))).join('<br>')+'</div>').join('');
    openModal('业务分流',
      '<p class="field-hint">保留强制与个人例外。拦截 → AI 与指定更新 → 国内加速 → 大文件下载 → 常规服务。域名解析默认跟随出口。</p>'+
      (hasCap('rule_switches')?'<div class="field-hint">不启用时继续匹配后续规则，保留上次出口。拒绝连接会直接中止。</div>'+
        (g.rule_profile==='standard'||!g.rule_profile?'<label class="check-pill block"><input type="checkbox" id="basicAds"'+(off(d,'@ads')?'':' checked')+'>基础广告拦截</label>':'')+
        '<label class="check-pill block"><input type="checkbox" id="domesticApps"'+(off(d,'@domestic')?'':' checked')+'>国内常用应用直连</label>':'')+
      '<details id="bizParts"><summary>下载与加速</summary><div class="field-hint">Sukka · 下载和 CDN，MetaCubeX · Steam 中国。个人例外请在自定义规则中设为强制。</div>'+
        (g.rule_profile==='standard'||!g.rule_profile?'<label class="check-pill block"><input type="checkbox" id="skReject"'+(g.sukka_reject?' checked':'')+'>附加 Sukka 广告拦截</label><div class="field-hint" id="skAdvice"></div>':'')+visibleParts.map(([id,name,def])=>H.fieldLabel(id,name)+'<select class="select" id="'+id+'"><option value="">'+(id==='downloads_extra'?'跟随大文件下载':'默认 · '+esc(ruleTargetText(d,def)))+'</option>'+offOption(d,'@'+id)+
        ruleTargets(d).filter(t=>regionsOK(d)||!['STREAM','YOUTUBE','NETFLIX'].includes(t)).map(t=>'<option value="'+esc(t)+'"'+(t===old[id]&&!off(d,'@'+id)?' selected':'')+'>'+(t===old[id]&&off(d,'@'+id)?'恢复 · ':'')+esc(ruleTargetText(d,t))+'</option>').join('')+'</select>'+(!off(d,'@'+id)?'<div class="field-hint">'+esc(statusKeys[id].map(serviceTime).join(' / '))+'</div>':'')+'</div>').join('')+'</details>'+
      (entries?'<p>可选预设</p>'+entries+'<p class="field-hint">只补未指定出口的服务。地区节点不可用时回落到流媒体组。</p>':''),
      H.saveButtons('bizPreview','预览变化'));
    const advice=$('skAdvice');
    if(advice){
      const show=st=>{if(advice.isConnected)advice.textContent=memoryHint(st?.mem_free_mib,g.sukka_reject);};
      show(S.status);
      H.api.getStatus().then(show,()=>show(null));
    }
    $('bizPreview').onclick=()=>{
      if(!current())return toast('配置已变化，请重新检查');
      const sub={...routes}, values={...old};
      fill.forEach((rows,i)=>{if($('preset'+i)?.checked)Object.assign(sub,Object.fromEntries(rows));});

      const proposal={...d,service_routes:sub,general:{...g,business_parts:values}};
      if(g.disabled_rules)proposal.general.disabled_rules={...g.disabled_rules};
      for(const [key,id] of [['@ads','basicAds'],['@domestic','domesticApps']])if($(id))toggleRule(proposal.general,key,$(id).checked);
      for(const [id] of visibleParts){
        const value=$(id).value;
        toggleRule(proposal.general,'@'+id,value!=='OFF');
        const route=value==='OFF'?old[id]:value;
        if(route)values[id]=route;else delete values[id];
      }
      if($('skReject')&&($('skReject').checked||g.sukka_reject))proposal.general.sukka_reject=$('skReject').checked;
      previewSources(d,proposal,current);
    };
  }
  const serviceBases=d=>d.business?.preset==='blank'?{}:{...defaults(d),...staticServices};
  // Keep the overview limited to preset and assigned services. Only the
  // catalog includes unassigned choices and profile-omitted rows.
  function assignedServices(d,view='assigned') {
    if(d.business?.preset==='blank')return [];
    const base=view==='assigned'?defaults(d):serviceBases(d);
    const keys=new Set([...Object.keys(base),...Object.keys(d.service_routes||{})]);
    if(view==='catalog')for(const id of ['google-play','onedrive'])keys.add(id);
    return [...keys].filter(id=>view!=='active'||!omitted(d,id)&&!off(d,id))
      .map(id=>[id,serviceName(id),base[id]||'']);
  }
  function serviceSummary(d, target) {
    const names = assignedServices(d,'active').filter(([id, , def]) => (d.service_routes[id] || def) === target).map(row => row[1]);
    return names.length ? names.slice(0, 3).join('、') + (names.length > 3 ? ' 等 ' + names.length + ' 项' : '') : '未分配服务';
  }
  let checkedProviders = '';
  const providerStamp = () => serviceStatus?.available ? JSON.stringify(Object.entries(serviceStatus.providers || {}).sort()) : '';
  let sourceBaseline,serviceStatus, serviceEpoch = 0, serviceRead = 0, serviceBusy = false;
  function serviceTime(key) {
    if (!serviceStatus) return '读取中';
    if (!serviceStatus.available) return '状态不可用';
    const providers = serviceStatus.providers || {};
    if (!(key in providers)) return '未加载';
    return providers[key] ? fmtAt(providers[key]) : '更新时间未知';
  }
  function serviceTimes(id) {
    const via = serviceStatus?.covered?.[id];
    return '<span>域名</span> · ' + (via ? esc('由 ' + serviceName(via) + ' 覆盖 · ') : '') +
      esc(serviceTime((via || id) + '_domain')) +
      (id === 'telegram' ? ' / IP · ' + esc(serviceTime('telegram_ip')) : '');
  }
  async function refreshServiceStatus() {
    if (serviceBusy) return;
    const epoch = serviceEpoch;
    serviceBusy = true;
    try { const st = await H.api.query('service_rules', null, { silent: true }); if (epoch === serviceEpoch) serviceStatus = st; }
    catch (_) { if (epoch === serviceEpoch) serviceStatus = { available: false }; }
    finally {
      if (epoch === serviceEpoch) {
        serviceBusy = false;
        serviceRead = Date.now();
        if(serviceStatus?.available&&!sourceBaseline)sourceBaseline={...serviceStatus.providers};
        const stamp = providerStamp();
        if (stamp && checkedProviders && stamp !== checkedProviders && $('btnInspect')) {
          checkedProviders = '';
          $('btnInspect').textContent = '规则已更新 · 复查';
        }
        for (const [id] of assignedServices(S.draft,'catalog')) {
          if(off(S.draft,id)||omitted(S.draft,id))continue;
          const el = $('serviceTime_' + id);
          if (el) el.innerHTML = serviceTimes(id);
        }
      }
    }
  }
  const rulePosition=r=>priorities[tier(r)];
  // Parse only the generated table. Never render Markdown or trust report labels.
  function countReport(text){
    if(text.length>8192)throw Error();
    if(!text.trim())return {changes:[]};
    const lines=text.trim().split(/\r?\n/);
    const status=lines[2], pinned=status==="本次锁定的公开快照";
    if(lines[0]!=="## 重点服务域名变化"||lines[1]||lines[3]||lines[4]!=="| 服务 | 新增 | 移除 |"||lines[5]!=="|---|---:|---:|"||
        !pinned&&status!=="上游预览，服务目录及包含关系未变，本次未更新锁定快照"||
        lines.length<9||lines.at(-2)||lines.at(-1)!=="仅统计完整域名和域名后缀。请单独核对个人例外、出口及 DNS。")throw Error();
    const changes=lines.slice(6,-2).map(line=>{
      const [,id,a,b]=line.match(/^\| (\S+) \| (\d+) \| (\d+) \|$/);
      return {id,added:{count:+a,examples:[]},removed:{count:+b,examples:[]}};
    });
    return {changes,pinned};
  }
  // Compare a local release preview without submitting router data.
  function partExit(d,id,def){
    const b=d.general.business_parts||{};
    return off(d,'@'+id)?'':b[id]||id==='downloads_extra'&&b.downloads||def;
  }
  function sourceImpact(d){
    const show=(label,items)=>items.length?'<p><strong>'+label+' · '+items.length+'</strong><br>'+esc(items.join('、'))+'</p>':'';
    const valid=id=>typeof id==='string'&&/^[a-z0-9][a-z0-9_.@+!-]{0,95}$/.test(id)&&!Object.prototype.hasOwnProperty.call(Object.prototype,id);
    const current=id=>{
      if(d.business?.preset==='blank'||off(d,id)||omitted(d,id))return '不启用';
      const picked=d.service_routes[id],target=picked||serviceBases(d)[id];
      if(!target)return '未单独分流';
      const dns=dnsLabel(d,{target});
      return (picked?'已指定':'默认规则')+' · '+ruleTargetText(d,target)+(dns?' · DNS '+dns:'');
    };
    // A GEOSITE reference is known from the draft. Only explicit domain samples
    // can suggest a domain overlap. Neither proves which rule will win.
    const refs=new Map();
    d.custom_rules.forEach((r,i)=>{
      if(!r.disabled&&r.type==='GEOSITE'){
        const key=r.value.toLowerCase();
        if(!refs.has(key))refs.set(key,[]);
        refs.get(key).push('#'+(i+1)+' → '+routeText(d,r)+' · '+rulePosition(r));
      }
    });
    function domains(x,counts){
      const rows=x.changes,seen=new Set();
      if(!Array.isArray(rows)||rows.length>32||!counts&&[x.before,x.after].some(h=>typeof h!=='string'||!/^[a-f0-9]{64}$/.test(h)))throw Error();
      const html=rows.map(({id,added,removed})=>{
        if(!valid(id)||seen.has(id))throw Error();
        seen.add(id);
        const sample=({examples,count})=>{
          if(!Number.isSafeInteger(count)||count<0||!Array.isArray(examples)||examples.length>Math.min(10,count)||
              examples.some(s=>typeof s!=='string'||!/^[.=][a-z0-9_.-]{1,253}$/i.test(s)))throw Error();
          return examples;
        };
        const a=sample(added),b=sample(removed),all=a.concat(b);
        if(new Set(all.map(s=>s.toLowerCase())).size!==all.length)throw Error();
        if(!added.count&&!removed.count)return '';
        if(!counts&&x.before===x.after)throw Error();
        const overlaps=[];
        d.custom_rules.forEach((r,i)=>{
          if(!all.length||r.disabled||!['DOMAIN','DOMAIN-SUFFIX'].includes(r.type))return;
          const v=r.value.toLowerCase();
          const hit=s=>{
            const w=s.slice(1).toLowerCase();
            return w===v||s[0]==='.'&&v.endsWith('.'+w)||r.type==='DOMAIN-SUFFIX'&&w.endsWith('.'+v);
          };
          const plus=a.some(hit),minus=b.some(hit);
          if(plus||minus)overlaps.push([plus&&'新增',minus&&'移除','#'+(i+1)+' → '+routeText(d,r),rulePosition(r),
            dnsLabel(d,r)&&(r.dns_target?'独立 DNS':'DNS 跟随出口')].filter(Boolean).join(' · '));
        });
        const direct=refs.get(id)||[];
        return '<details'+(direct.length||overlaps.length?' open':'')+'><summary>'+esc(serviceName(id)+' → '+current(id))+' · +'+added.count+' −'+removed.count+'</summary>'+
          show('直接引用',direct)+show('疑似重叠',overlaps)+show('新增',a)+show('移除',b)+
          (all.length<added.count+removed.count?'<p>未列出的域名无法核对个人例外</p>':'')+'</details>';
      }).join('');
      return html?'<p>'+(counts?(x.pinned?'锁定快照':'上游预览')+' · 仅有数量，无法判断域名重叠':'仅对照当前草稿和域名示例')+
        '，不代表最终匹配结果。</p>'+html:'暂无变化';
    }
    const name=id=>{
      const key=id==='telegram_ip'?'telegram':id.replace(/_domain$/,'');
      const part=({sk_download:'downloads',sk_download_extra:'downloads_extra',sk_apple:'apple_cdn',sk_microsoft:'ms_cdn',steam_cn:'steam_cn'})[key];
      const dest=part?partExit(d,part,parts.find(x=>x[0]===part)?.[2]):d.service_routes[key]||serviceBases(d)[key];
      return (sourceNames[id]||serviceName(key))+(off(d,part?'@'+part:key)||omitted(d,key)?' · 不启用':dest?' → '+ruleTargetText(d,dest):'');
    };
    const a=sourceBaseline,b=serviceStatus?.available&&serviceStatus.providers;
    const diff=(l,r)=>Object.keys(l).filter(k=>!Object.prototype.hasOwnProperty.call(r,k)).map(name);
    const live=a&&b?show('新增',diff(b,a))+show('不再列出',diff(a,b))+show('更新时间变化',Object.keys(b).filter(k=>Object.prototype.hasOwnProperty.call(a,k)&&b[k]!==a[k]).map(name)):'';
    openModal('更新影响','<div class="field-hint">本次登录首次读取与最近一次刷新对比。更新时间变化不代表匹配内容变化。</div>'+
      (live||'<p>'+(a&&b?'暂无变化':'状态不可用')+'</p>')+
      '<label class="field"><span class="field-label">版本规则变更清单 · JSON / MD</span><input id="sourceFile" type="file" accept=".json,.md" style="min-width:0;max-width:100%"></label>'+
      '<div class="field-hint">仅本地预览，不修改自定义规则或出口。</div><div id="sourceResult" role="status"></div>',
      '<button class="btn" data-close>返回</button>');
    const file=$('sourceFile'),box=$('sourceResult');
    file.onchange=async()=>{
      const f=file.files[0];if(!f)return;
      try{
        if(f.size>262144)throw Error();
        const text=await f.text();
        if(file.files[0]!==f)return;
        if(/\.md$/i.test(f.name)){box.innerHTML=domains(countReport(text),true);return;}
        const x=JSON.parse(text);
        if(x.version===2){box.innerHTML=domains(x);return;}
        const list=k=>{
          if(x.version!==1||!Array.isArray(x[k])||x[k].length>4096||new Set(x[k]).size!==x[k].length)throw Error();
          // Older family reports included the partial-coverage marker.
          const names=x[k].map(id=>k==='related'&&typeof id==='string'?id.replace(/^!(?=[a-z0-9])/,''):id);
          return [...new Set(names)].map(id=>{
            if(k==='related'&&(id==='@ads'||id==='@domestic')){
              const on=d.business?.preset!=='blank'&&(!d.general.rule_profile||d.general.rule_profile==='standard')&&!off(d,id);
              return (id==='@ads'?'基础广告拦截':'国内常用应用直连')+' · '+(on?'开启':'不启用');
            }
            if(!valid(id))throw Error();
            return [serviceName(id),current(id),...(refs.get(id)||[])].join(' · ');
          });
        };
        box.innerHTML=show('新增服务',list('added'))+show('移除服务',list('removed'))+show('包含关系变化',list('related'))||'暂无变化';
      }catch(_){if(file.files[0]===f)box.textContent='清单无效，请使用版本准备生成的文件';}
    };
  }
  function serviceCard(d) {
    const routes = d.service_routes || {};
    const rows=assignedServices(d,'catalog');
    return '<section class="card" id="cardServices"><div class="card-head"><div><h2 class="card-title">规则来源</h2>' +
      '<div class="card-sub">MetaCubeX/meta-rules-dat · jsDelivr · 每天检查，去重涉及的规则随版本更新</div></div>' +
      (hasCap('business_rules')&&hasCap('rule_inspection')?'<button class="btn sm" id="bizOpen">广告与下载设置</button>':'')+
      '<button class="btn ghost sm" id="sourceImpact" type="button">更新影响</button><button class="btn ghost sm" id="serviceRefresh" type="button">刷新状态</button></div>' +
      '<div class="row-list">' + rows.map(([id, name, def]) => {
        const inactive = omitted(d,id);
        const options = inactive ? (routes[id]?[routes[id]]:[]) : ruleTargets(d).concat(hasCap("business_rules")&&regionsOK(d)?Object.keys(media):[]).filter(t => t === routes[id] || d.general.rule_profile !== 'minimal' || !['STREAM','YOUTUBE','NETFLIX'].includes(t));
        return '<div class="item-row"><div class="item-main"><div class="item-title">' + name +
          (inactive ? ' <span class="pill">精简模式下暂不使用</span>' : '') + '</div><div class="item-meta" id="serviceTime_' + id + '">' +
          (inactive||off(d,id)?'继续匹配后续规则':serviceTimes(id)) + '</div></div><select class="select" style="width:auto" aria-label="' + name + '" data-service="' + id + '"' +
          (inactive && !routes[id] ? ' disabled' : '') + '><option value="">跟随预设 · ' + esc(inactive?'精简模式下暂不使用':def ? ruleTargetText(d, def) : id === 'onedrive' ? 'Microsoft' : id==='google-play'?'Google':'默认规则') + '</option>' + offOption(d,id) +
          options.map(t => '<option value="' + esc(t) + '"' + (routes[id] === t && !off(d,id)? ' selected' : '') + '>' + (off(d,id)&&routes[id]===t?'恢复 · ':'') +
          esc(ruleTargetText(d, t)) + '</option>').join('') + '</select></div>';
      }).join('') + '</div></section>';
  }
