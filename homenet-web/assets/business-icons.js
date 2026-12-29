/* SPDX-License-Identifier: GPL-3.0-or-later */
(function(H){
  'use strict';
  const {symbol,biz05:B}=H,{t}=B,{brands}=window.HomeNetServiceData;
  const own=(obj,id)=>Object.hasOwn(obj,id);
  // These catalog labels describe how to prepare a package, never its contents.
  const onDemand = {whatsapp:'WhatsApp', signal:'Signal', slack:'Slack', notion:'Notion', line:'LINE', gitlab:'GitLab'};
  const titles = { ...window.HomeNetMessages.serviceTitles, ...onDemand, docker:'Docker Hub', discord:'Discord' };
  const serviceName = id => id === 'bilibili' ? t('哔哩哔哩','Bilibili') : id === 'twitter' ? 'X (Twitter)' :
    own(titles,id) ? titles[id] : id;
  H.biz05.serviceName=serviceName;
  H.biz05.onDemand=id=>own(onDemand,id);
  const aliases={person:'service',voice:'call',wallet:'payment',shield:'hq_ip'};
  Object.defineProperty(B,'icons',{get:()=>({
    person:t('个人','Personal'),game:t('游戏','Game'),voice:t('通话','Voice'),wallet:t('支付','Payment'),
    download:t('下载','Downloads'),shield:t('安全','Security'),ai:'AI',video:t('视频','Video'),
    music:t('音乐','Music'),globe:t('网络','Web')
  })});
  B.group=(d,id)=>d.business?.groups?.find(g=>g.id===id);
  const art = {
    ai:'M10 3Q10 11 2 12Q10 13 10 21Q11 13 18 12Q11 11 10 3ZM19 2V8M16 5H22',
    hq_ip:'M12 2L21 6V12Q21 18 12 22Q3 18 3 12V6ZM8 12L11 15L16 9',
    game:'M8 6H16Q20 6 21 13L22 17Q21 21 18 19L15 16H9L6 19Q2 21 2 17L3 12Q4 6 8 6ZM6 11H10M8 9V13M15 12H15.2M18 10H18.2',
    payment:'M3 5H21V19H3ZM3 10H21M7 15H11',
    download:'M12 3V16M6 10L12 16L18 10M3 16V21H21V16',
    call:'M4 3H8L10 8L7 10Q9 15 14 17L16 14L21 16V20Q20 23 12 19Q3 14 3 5Z',
    service:'M4 21V19Q4 14 12 14Q20 14 20 19V21M16 7A4 4 0 1 1 8 7A4 4 0 1 1 16 7Z',
    video:'M3 5H16V19H3ZM16 10L22 7V17L16 14Z',
    music:'M9 17V5L21 3V15M9 17A3 3 0 1 1 3 17A3 3 0 1 1 9 17M21 15A3 3 0 1 1 15 15A3 3 0 1 1 21 15',
    globe:'M2 12H22M22 12A10 10 0 1 1 2 12A10 10 0 1 1 22 12M12 2Q3 12 12 22Q21 12 12 2',
    docker:'m3 7 9-5 9 5v10l-9 5-9-5zM3 7l9 5 9-5M12 12v10',
    catalog:'M3 3H10V10H3ZM14 3H21V10H14ZM3 14H10V21H3ZM14 14H21V21H14Z'
  };
  function mark(kind, brand) {
    const icon = brand === 'docker' ? 'docker' : own(art,kind) ? kind : 'service';
    const logo = own(brands,brand) && brands[brand];
    return '<span class="svcMark bzIcon ' + (logo ? 'brand' : icon) + '" aria-hidden="true">' +
      (logo ? '<img alt="" src="data:image/svg+xml;charset=utf-8,' + encodeURIComponent(logo) + '">' : symbol(art[icon])) + '</span>';
  }
  B.icon=(id,brand)=>mark(own(aliases,id)?aliases[id]:id,brand);
})(window.HomeNetUI);
