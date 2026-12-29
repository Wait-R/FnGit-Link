'use strict';
(() => {
const base='/app/fngitlink',origin=location.origin,appUrl=origin+base+'/';
const $=x=>document.getElementById(x);
const h=x=>String(x??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const icons={
 issues:'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M14 12a2 2 0 1 1-4 0 2 2 0 1 1 4 0',
 pulls:'M5 7v10M12 5h4q3 0 3 3v9M15 2l-3 3 3 3M7.5 5a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0M7.5 19a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0M21.5 19a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0',
 done:'m5 12 5 5 10-10',chat:'M3 4h18v13H10l-5 4v-4H3z',
 download:"M12 3v12m-5-5 5 5 5-5M3 15v5h18v-5",
 tag:'M3 3h8l10 10-8 8L3 11z M7.5 7.5h.01',pulse:'M1 13h5l4-10 5 18 3-8h5',star:'m12 2 3.1 6.5 7.1 1-5.1 5 1.2 7-6.3-3.3-6.3 3.3 1.2-7-5.1-5 7.1-1z',
 gear:'m10 2-.7 2.6-2 .9-2.5-1.1L2.6 8l2 2-.2 2 .2 2-2 2 2.2 3.6 2.5-1.1 2 .9.7 2.6h4l.7-2.6 2-.9 2.5 1.1 2.2-3.6-2-2 .2-2-.2-2 2-2-2.2-3.6-2.5 1.1-2-.9L14 2zM15.5 12a3.5 3.5 0 1 0-7 0 3.5 3.5 0 1 0 7 0',
 branch:'M6 5v14M19 7c0 8-13 3-13 11 M9 5a3 3 0 1 0-6 0 3 3 0 1 0 6 0 M22 5a3 3 0 1 0-6 0 3 3 0 1 0 6 0 M9 19a3 3 0 1 0-6 0 3 3 0 1 0 6 0',
 repo:'M5 18V5a2 2 0 0 1 2-2h12v18H7a2 2 0 0 1 0-4h12M9 3v7l2-1 2 1V3',lock:'M5 10h14v11H5z M8 10V7a4 4 0 1 1 8 0v3M12 14v3',
 add:'M5 12h14M12 5v14',find:'M17 10a7 7 0 1 0-14 0 7 7 0 1 0 14 0 M15 15l6 6',
 home:'m3 10 9-7 9 7v11h-6v-7H9v7H3z',code:'m7 7-5 5 5 5m10-10 5 5-5 5m-4-13-2 16',
 history:'M3 11a9 9 0 1 1 2.4 7 M3 5v6h6m3-4v6l4 2',copy:'M9 8h12v13H9zM5 16H3V3h12v2',
 edit:'m5 15 12-12 4 4L9 19l-6 2zM14 6l4 4',close:'M5 5l14 14M5 19 19 5',file:'M5 3h9l5 5v13H5zM14 3v6h5',
 folder:'M3 5h7l2 2h9v13H3zM3 10h18',refresh:'M21 4v6h-6 M3 20v-6h6M4 9a8 8 0 0 1 16-1l1 2M20 15a8 8 0 0 1-16 1l-1-2',
 settings:'M4 7h5m5 0h6M4 17h9m5 0h2M13 7a2 2 0 1 1-4 0 2 2 0 1 1 4 0M17 17a2 2 0 1 1-4 0 2 2 0 1 1 4 0',
 screen:'M3 4h18v13H3zM12 17v4m-5 0h10',down:'m6 9 6 6 6-6',book:'M12 6Q8 3 2 5v15q6-2 10 1 4-3 10-1V5q-6-2-10 1v15',
 archive:'M3 4h18v5H3zM5 9v12h14V9M10 13h4',trash:'M4 6h16M9 6V3h6v3M6 6l1 15h10l1-15m-8 4v7m4-7v7',
 server:'M3 4h18v6H3zM3 14h18v6H3zM7 7h1m-1 10h1',commit:'M7 12H2m20 0h-5m0 0a5 5 0 1 0-10 0 5 5 0 1 0 10 0'
};
const ico=(k,n=17)=>`<svg width="${n}" height="${n}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${icons[k]}"/></svg>`;
const url=p=>'#'+new URLSearchParams(Object.entries(q.owner&&p.name&&p.name===q.name?{owner:q.owner,...p}:p).filter(([k,v])=>v!==''&&v!=null)).toString();
const a=(p,txt,cls='')=>`<a class="${cls}" href="${h(url(p))}">${txt}</a>`;
const btn=(key,txt,cls='',val='')=>`<button type="button" class="${cls}" data-do="${key}" data-val="${h(val)}">${txt}</button>`;
const chip=state=>`<span class="pill">${ico('lock',12)} 私有</span>${state==='archived'?'<span class="pill amber">已归档</span>':''}`;
const when=t=>{const d=(Date.now()/1000-t);return d<0||d>86400*10?new Date(t*1000).toLocaleDateString('zh-CN'):d<60?'刚刚':d<3600?Math.floor(d/60)+' 分钟前':d<86400?Math.floor(d/3600)+' 小时前':Math.floor(d/86400)+' 天前'};
const av=name=>`<span class="avatar">${h(Array.from(String(name||'N'))[0].toUpperCase())}</span>`;
let q={},data={},uid='',seq=0,tab='active',timer,query='',order='recent',currentBranch='',saving=false;
Object.assign(icons,{
 menu:'M4 6h16M4 12h16M4 18h16',sun:'M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5M17 12a5 5 0 1 1-10 0 5 5 0 1 1 10 0',
 moon:'M20 15a9 9 0 0 1-11-11a9 9 0 1 0 11 11z',right:'m9 6 6 6-6 6',check:'m4 12 5 5L20 6',clock:'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0 M12 7v5l3 2',
 dot:'M15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0',link:'M9 15l6-6m-5 9-2 2a4 4 0 0 1-6-6l4-4a4 4 0 0 1 6 0m2-4 2-2a4 4 0 0 1 6 6l-4 4a4 4 0 0 1-6 0'
})
const themeKey='fngit.appearance';
const themes={system:['screen','跟随系统'],light:['sun','浅色'],dark:['moon','深色']};
const system=window.matchMedia('(prefers-color-scheme: dark)');
let theme='system';
try{const saved=localStorage.getItem(themeKey);if(Object.hasOwn(themes,saved))theme=saved}catch{}
function applyTheme(){
 const real=theme==='system'?(system.matches?'dark':'light'):theme;
 document.documentElement.dataset.theme=real;
 if($('theme-icon'))$('theme-icon').innerHTML=ico(themes[real][0],18);
 if($('theme-select'))$('theme-select').value=theme
}
applyTheme();system.addEventListener('change',applyTheme);
$('workspace').innerHTML=`<header class="mast"><div class="top">
 <button data-do="menu" class="icon" title="仓库导航" aria-label="仓库导航">${ico('menu',18)}</button>
 ${a({},'<svg class="gatewayLogo" viewBox="0 0 32 32" aria-hidden="true"><defs><linearGradient id="blue" x2="1" y2="1"><stop stop-color="#0894fe"/><stop offset="1" stop-color="#503cf2"/></linearGradient></defs><rect x="1" y="1" width="30" height="30" rx="7" fill="url(#blue)"/><path d="M8 22.5V12l8-4.6M8 18l7-4M16 24.6l8-4.6v-4.6l-8 4.6" fill="none" stroke="white" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/><circle fill="#52f4d6" cx="22.7" cy="9.4" r="3.3"/></svg><b>FnGit Link</b>','brand')}
 <div id="context"></div><div class="grow"></div>
 <button data-do="search" class="quick" aria-label="全局搜索仓库">${ico('find',16)}<span>搜索仓库…</span><kbd>/</kbd></button>
 <span class="divider"></span>
 <button data-do="create" title="新建仓库" class="icon new" aria-label="新建仓库">${ico('add',19)}</button>
 <button data-do="connect" title="下载或连接桌面助手" class="icon" aria-label="下载或连接桌面助手">${ico('screen',18)}</button>
 <button hidden id="dataLocation" data-do="location" class="icon" title="带宽与数据存储" aria-label="带宽与数据存储">${ico('server',17)}</button>
 <label class="appearance" title="切换主题"><span id="theme-icon"></span><select aria-label="主题" id="theme-select">${Object.entries(themes).map(([k,v])=>`<option value="${k}">${v[1]}</option>`).join('')}</select>${ico('down',13)}</label>
 <span id="identity"></span></div><div id="navbar"></div></header>
 <div id="page" aria-live="polite"></div>
 <footer>${ico('branch',16)} FnGit Link 0.4.4-3 <span>飞牛私有 Git 服务</span>${btn('connect','下载桌面助手','link')}</footer>
 <dialog id="modal"></dialog><div id="notice" role="status" hidden></div>`;
applyTheme()
$('theme-select').onchange=e=>{theme=e.target.value;try{localStorage.setItem(themeKey,theme)}catch{}applyTheme()}
const page=$('page'),modal=$('modal');
async function findRepo(menu=false){
 open(menu?'仓库导航':'搜索仓库',`<input id="lookup" type="search" placeholder="按名称或描述查找…" aria-label="按名称或描述查找"><div id="matches" class="results">正在读取仓库…</div>`)
 const box=$('lookup'),results=$('matches')
 box.focus()
 try{
  const all=(q.name?await api('repositories'):data).repositories.filter(x=>x.State!=='trash')
  function render(){
   const term=box.value.trim().toLowerCase()
   const list=all.filter(x=>(x.Name+' '+x.Description).toLowerCase().includes(term))
   results.innerHTML=(menu&&!term?a({},ico('home')+' 我的仓库','entry')+a({state:'archived'},ico('archive')+' 已归档','entry')+a({state:'trash'},ico('trash')+' 回收站','entry')+'<hr>':'')+list.map(x=>a({name:x.Name,owner:x.Shared?x.Owner:''},ico('repo')+projectLabel(x)+chip(x.State),'entry')).join('')+(!list.length?'<p>没有匹配的仓库</p>':'')
  }
  box.oninput=render;box.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();results.querySelector('a')?.click()}};render()
 }catch(e){results.textContent=e.message}
}
document.addEventListener('keydown',e=>{
 if(e.key==='/'&&!modal.open&&!e.ctrlKey&&!e.altKey&&!e.metaKey&&!e.target.matches('input,select,textarea')){
  e.preventDefault();findRepo()
 }
})
modal.addEventListener('click',e=>{if(e.target.closest('a'))modal.close()})
function toast(msg){$('notice').hidden=false;$('notice').textContent=msg;clearTimeout(timer);timer=setTimeout(()=>$('notice').hidden=true,2800)}
async function copy(value){
 try{await navigator.clipboard.writeText(value)}catch{
  const area=document.createElement('textarea');area.value=value;area.className='clipboard';(modal.open?modal:document.body).append(area);area.select();
  const ok=document.execCommand('copy');area.remove();if(!ok){toast('请手动选中文字复制');return}
 }
 toast('已复制到剪贴板')
}
async function api(path,body,signal){
 if(q.owner&&(path==='repository'||path.startsWith('repository?')||path==='sync'))path+=(path.includes('?')?'&':'?')+'owner='+encodeURIComponent(q.owner)
 const res=await fetch(base+'/v1/'+path,{signal,method:body?'POST':'GET',redirect:'error',mode:'same-origin',credentials:'same-origin',cache:'no-store',headers:body?{'Content-Type':'application/json','X-FnGit-Origin':origin}:{},body:body?JSON.stringify(body):undefined});
 let j;try{j=await res.json()}catch{throw Error('请重新登录飞牛，并从应用中心打开 FnGit Link。')}
 if(!res.ok)throw Error(j.error||'请求失败');
 return j
}
function open(title,body,action='',submit='保存',danger=false){
 const close=btn('close',ico('close'),'icon close');
 modal.innerHTML=`<form data-action="${action}"><div class="dialoghead"><h2>${title}</h2>${close}</div><div class="inside">${body}<div id="err" role="alert"></div></div>${action?`<div class="foot">${btn('close','取消')}<button class="${danger?'danger':'primary'}" type="submit">${submit}</button></div>`:''}</form>`;
 modal.querySelector('.close').setAttribute('aria-label','关闭');if(!modal.open)modal.showModal();modal.querySelector('input:not([type=checkbox])')?.focus()
}
api('location').then(v=>{$('dataLocation').hidden=!v.admin}).catch(()=>{})
async function dataSettings(){
 try{
  const {state:s,options,admin}=await api('location')
  if(!admin)throw Error('只有飞牛管理员可以修改存储位置')
  const pending=!!s.Pending
  const path=(label,value)=>`<p><b>${label}</b></p><code class="dataPath">${h(value)}</code>`
  open('带宽与数据存储',`<div class="bar"><h3>大文件上行限速</h3><div class="grow"></div>${btn('bandwidth','设置带宽','small')}</div><p>全站共享一个下载额度，优先响应 Git 查询和模型流。</p><hr><h3>数据存储</h3><p>此设置影响全站的仓库、协作记录、Release 附件、LFS 和同步配置。</p>
    ${path('当前目录',s.Active)}
    ${s.Previous?path('保留的上一次源目录',s.Previous):''}
    ${s.Result?'<p class="hint">'+h(s.Result)+'</p>':''}
    ${hidden('Current',s.Active)}
    ${pending?path('已计划迁移到',s.Pending)+'<p>重启前可以取消。请先备份并停止所有推送与同步，再到飞牛应用中心重启 FnGit Link。</p>':
      options?.length?`<label>新位置<select name="Dest" required><option value="">选择授权目录…</option>${options.map(p=>'<option value="'+h(p)+'">'+h(p)+'</option>').join('')}</select></label>
      <p>重启时暂停服务，在新位置复制并逐文件校验。校验通过后才切换，原目录保留。迁移期间不要停止应用。</p>
      <label class="approve"><input type="checkbox" required> 我已备份，确认目标仅供本应用使用、空间充足，且不对其他用户共享。</label>`:
      '<p>暂无可选目录。请在飞牛应用中心的 FnGit Link 设置中授权一个专用的可读写目录，再重启应用。已有 FnGitLink-data 子目录的位置不会被覆盖。</p>'}`,pending?'cancelLocation':options?.length?'scheduleLocation':'',pending?'取消迁移':'计划重启时迁移',!pending)
 }catch(e){toast(e.message)}
}
async function findFile(){
 const id=seq,name=q.name,ref=currentBranch,sha=data.commit?.Hash
 if(!name||!sha)return
 open('转到文件',`<input type="search" id="fileQuery" placeholder="输入文件名或路径…" aria-label="查找文件"><small id="fileTotal">正在读取 ${h(ref)}…</small><div id="filesFound" class="results"></div>`)
 const input=$('fileQuery'),result=$('filesFound')
 try{
  const {paths,limited}=await api('repository?'+new URLSearchParams({name,ref,view:'find',sha}))
  if(id!==seq||input!==$('fileQuery'))return
  function filter(){
   const terms=input.value.toLowerCase().trim().split(/\s+/)
   const matches=paths.filter(p=>terms.every(t=>p.toLowerCase().includes(t)))
   $('fileTotal').textContent=matches.length+' 个匹配项'+(matches.length>100?'，显示前 100 个':'')+(limited?' · 大仓库仅索引前部分路径':'')
   result.innerHTML=matches.slice(0,100).map(path=>a({name,ref,path,view:'file',sha:q.sha},ico('file',16)+h(path),'entry')).join('')||'<p>没有匹配的文件</p>'
  }
  input.oninput=filter;input.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();result.querySelector('a')?.click()}};filter()
 }catch(e){result.textContent=e.message}
}
document.addEventListener('keydown',e=>{
 if(e.key==='t'&&!modal.open&&!e.ctrlKey&&!e.altKey&&!e.metaKey&&!e.target.matches('input,select,textarea')&&data.commit){
  e.preventDefault();findFile()
 }
})
function copyLine(text){return `<div class="copyline"><code>${h(text)}</code>${btn('copy',ico('copy')+'复制','small',text)}</div>`}
async function helperDownloads(){
 const pane=$('downloads')
 if(!pane)return
 pane.innerHTML='<small>正在读取飞牛上的安装文件…</small>'
 try{
  const {Version,Packages}=await api('helpers')
  if(!Array.isArray(Packages)||!Packages.length)throw Error('当前安装包没有可下载的助手。')
  const windows=/Windows/i.test(navigator.userAgent),linux=/Linux/i.test(navigator.userAgent)&&!/Android/i.test(navigator.userAgent)
  pane.innerHTML=`<div class="download-head"><strong>下载 Fn统一网关</strong><span class="pill">v${h(Version)}</span></div>`+
   Packages.map(p=>{
    const win=p.Platform==='windows-x64',title=win?'Windows x64':'Linux x64',selected=win?windows:linux
    if(!/^[A-Za-z0-9][A-Za-z0-9.-]{1,90}$/.test(p.Name)||!/^[a-f0-9]{64}$/.test(p.SHA256))throw Error('下载文件信息无效')
    const line=win?'Windows 10 / 11 · 单文件 EXE':'Linux amd64 · 需要 Python 3 和 Tk'
    return `<div class="download-row">
     <div class="download-top"><div class="grow"><strong>${title}</strong>${selected?'<span class="pill">当前系统</span>':''}<small>${line} · ${(p.Size/1048576).toFixed(1)} MiB</small></div>
     <a href="${base}/v1/helpers/${h(p.Name)}" class="button ${selected?'primary':''}" aria-label="下载 ${title} 助手">${ico('download',16)} 下载</a></div>
     <details><summary>SHA-256 校验${win?'':'与启动命令'}</summary>${copyLine(p.SHA256)}${win?'':copyLine('chmod +x '+p.Name+'\n./'+p.Name)}</details>
    </div>`
   }).join('')+'<small>文件来自当前飞牛应用，开发版未签名。升级时请先退出旧助手，保留原配置和端口。</small>'
 }catch(e){pane.innerHTML='<div class="hint">'+h(e.message)+' '+btn('retryDownloads','重新读取','link')+'</div>'}
}
function connect(){
 open('桌面助手',`<div id="downloads" aria-live="polite"></div><hr><h3>连接这台飞牛</h3><p>在电脑上启动 FnGit Link，输入 FN Connect 地址或复制下方地址，点击「登录并连接」。</p>${copyLine(appUrl)}<div class="hint">${location.protocol==='http:'?'当前是明文 HTTP，仅适合可信局域网。':'请使用当前设备的完整 HTTPS 地址。'}<br>连接成功后，可以从仓库页复制 Git 命令。Git 无需配置 HTTP 端口映射。</div>${location.protocol==='https:'?'<details><summary>Linux 首次使用 FN Connect</summary><p>请先在 Linux 助手中点击「登录并连接」。点击下方按钮后，在助手内确认本页设备域名。</p><label>本机助手端口<input id="offer-port" type="number" value="19540" min="1" max="65535"></label>'+btn('offer','发送到 Linux 助手','primary')+'</details>':''}`)
 helperDownloads()
}
function overview(){
 tab=['archived','trash'].includes(q.state)?q.state:'active';
 const repos=data.repositories
 const owned=repos.filter(x=>x.State!=='trash')
 const recent=owned.filter(x=>x.Commit)
 const tabs=[['active','repo','我的仓库'],['archived','archive','已归档'],['trash','trash','回收站']].map(([k,icon,v])=>a({state:k},ico(icon,16)+v+' <em>'+repos.filter(x=>x.State===k).length+'</em>',tab===k?'on':'')).join('');
 $('context').innerHTML='<span>/</span><b>工作台</b>'
 $('navbar').innerHTML=''
 page.className='home'
 page.innerHTML=`<div class="dashboard">
  <aside class="sidebar">
   <div class="sidehead"><b>仓库</b>${btn('create',ico('repo',15)+'新建','primary small')}</div>
   <label class="search">${ico('find',16)}<input type="search" id="side-search" aria-label="查找仓库" placeholder="查找仓库…"></label>
   <div id="side-list"></div>
   <div class="side-links">${a({state:'archived'},ico('archive',16)+'已归档') }${a({state:'trash'},ico('trash',16)+'回收站')}</div>
  </aside>
  <main class="feed">
   <div class="heading"><h1>仓库</h1><div class="grow"></div>${btn('create',ico('add')+'新建仓库','primary')}</div>
   <nav>${tabs}</nav>
   <div class="bar"><label class="search">${ico('find',17)}<input type="search" id="search" aria-label="搜索仓库" placeholder="按名称或描述筛选…" value="${h(query)}"></label><select aria-label="排序" id="order"><option value="recent">最近更新</option><option value="name">名称排序</option></select>${btn('reload',ico('refresh'),'icon')}</div>
   <section id="rows"></section>
  </main>
  <aside class="activity">
   <section class="panel"><h3>最近提交</h3><div class="timeline">${recent.slice(0,7).map(x=>`<article>
    <time>${when(x.Updated)}</time>${a({name:x.Name,owner:x.Shared?x.Owner:''},projectLabel(x),'recent-name')}
    ${a({name:x.Name,view:'diff',sha:x.Commit},h(x.Message)||'无标题','recent-msg')}
    <small>${ico('branch',13)} ${h(x.Default)} · ${h(x.Commit.slice(0,7))}</small></article>`).join('')||'<p>有提交后会显示在这里。</p>'}</div></section>
   <div class="server">${ico('server',16)} NAS ${h(uid)} <span class="ok">●</span> 已连接</div>
   ${btn('copy',ico('copy',15)+'复制飞牛应用地址','link',appUrl)}
  </aside></div>`
 const side=$('side-search')
 const sideList=()=>{
  const hits=owned.filter(x=>x.Name.toLowerCase().includes(side.value.toLowerCase()))
  $('side-list').innerHTML=hits.map(x=>a({name:x.Name,owner:x.Shared?x.Owner:''},ico('lock',15)+'<span class="truncate">'+projectLabel(x)+'</span>')).join('')||'<p>'+(side.value?'没有匹配的仓库':'暂无仓库')+'</p>'
 }
 side.oninput=sideList;sideList()
 $('order').value=order;
 $('search').oninput=e=>{query=e.target.value;list()};$('order').onchange=e=>{order=e.target.value;list()};list()
}
function list(){
 const rows=data.repositories.filter(x=>x.State===tab&&(x.Name+' '+x.Description).toLowerCase().includes(query.toLowerCase()));
 if(order==='name')rows.sort((a,b)=>a.Name.localeCompare(b.Name));else rows.sort((a,b)=>b.Updated-a.Updated)
 $('rows').innerHTML=rows.map(x=>`<article class="row"><div class="rowname">${tab==='trash'?'<b>'+projectLabel(x)+'</b>':a({name:x.Name,owner:x.Shared?x.Owner:''},projectLabel(x),'name')}${x.Starred?'<span class="starred" title="已收藏">'+ico('star',16)+'</span>':''}${chip(x.State)}${x.Shared?'<span class="pill">协作 · '+roleText(x.Role)+'</span>':''}<div class="grow"></div>${x.State==='active'||x.Shared?a({name:x.Name,owner:x.Shared?x.Owner:'',view:'history'},ico('history',16)+'提交','button small'):btn('restore','恢复','small',x.Name)}</div>
 ${x.Description?'<p>'+h(x.Description)+'</p>':''}
 <div class="meta">${ico('branch',15)}${h(x.Default)}<i></i>${x.Busy?'正在写入…':x.Commit?`<span class="hash">${h(x.Commit.slice(0,7))}</span><span class="truncate">${h(x.Message)}</span>`:'空仓库'}<time>${when(x.Updated)}</time></div></article>`).join('')||
 `<div class="panel empty"><div class="stamp">${ico(tab==='trash'?'trash':tab==='archived'?'archive':'repo',32)}</div><h2>${query?'没有匹配的仓库':tab==='trash'?'回收站为空':tab==='archived'?'还没有归档的仓库':'创建你的第一个仓库'}</h2><p>${query?'换一个关键词试试。':tab==='active'?'使用 README 开始新项目，或创建空仓库推送已有代码。':'这里的仓库可以随时恢复。'}</p>${!query&&tab==='active'?btn('create',ico('add')+'新建仓库','primary'):''}</div>`
}
function dialogCreate(){
 open('新建仓库',`<div class="hint">${ico('lock',15)} 私有仓库 · 仅 NAS 用户 ${h(uid)} 可以访问</div>
 <label>仓库名称<input name="Name" required maxlength="64" placeholder="MyProject" autocomplete="off"></label><small>以字母或数字开头，可用点、短横线和下划线，最多 64 个字符。</small>
 <label>描述 <small>可选</small><input name="Description" maxlength="280" placeholder="这个项目用来做什么？"></label>
 <label>默认分支<input name="Default" value="main" required maxlength="128"></label>
 <label>Git 对象格式<select name="ObjectFormat"><option value="sha1">SHA-1（默认）</option><option value="sha256" ${data?.backend==='Git Smart HTTP'?'':'disabled'}>SHA-256${data?.backend==='Git Smart HTTP'?'':'（需要系统 Git）'}</option></select></label>
  <small>已有项目请先执行 <code>git rev-parse --show-object-format</code>，选择相同格式。创建后无法切换。</small>
  <label class="check"><input type="checkbox" name="Readme" checked>添加 README.md</label>
 <label class="check"><input type="checkbox" name="Ignore">添加通用 .gitignore</label>
 <small>准备推送已有项目时，取消两项初始化选项，避免提交历史冲突。</small>`,'create','创建仓库')
}
function clone(){
 const repo=data.repo;
 open('克隆仓库',`<small>远程地址 · ${h(data.backend)} · ${repo.ObjectFormat==='sha256'?'SHA-256':'SHA-1'}</small>${copyLine(appUrl+'git/'+(data.owner||uid)+'/'+repo.Name+'.git')}<label>本机助手端口<input type="number" min="1" max="65535" value="19540" id="port"></label><div id="commands"></div><p>配置只写入当前项目。请确认助手已连接同一台飞牛和同一用户。</p>`);
 const port=$('port')
 const render=()=>{
  if(!port.value||!port.validity.valid){$('commands').textContent='端口范围为 1 到 65535';return}
  const remote=appUrl+'git/'+(data.owner||uid)+'/'+repo.Name+'.git',local='http://127.0.0.1:'+Number(port.value)+'/git/'+(data.owner||uid)+'/'+repo.Name+'.git';
  const rule='"url.'+local+'.insteadOf='+remote+'"'
  $('commands').innerHTML='<h3>克隆到新目录</h3>'+copyLine('git clone -c '+rule+' "'+remote+'"')+
   (!canWrite()?'<div class="hint">当前只能读取。</div>':'<h3>关联已有本地 Git 仓库</h3>'+copyLine('git config --local '+rule.replace('.insteadOf=','.insteadOf" "')+'\\ngit remote add fngit "'+remote+'"\\ngit push fngit HEAD')+'<small>仅在已有提交、尚无 fngit 远程的项目中执行。建议推送到空仓库。</small>')
 }
 port.oninput=render;render()
}

function md(text){
 let block=false
 const html=text.split('\n').map(s=>{
  if(s.startsWith('~~~')||s.startsWith('\x60\x60\x60')){block=!block;return block?'<pre>':'</pre>'}
  if(block)return h(s)+'\n';
  const inline=h(s).replace(/\x60([^\x60]+)\x60/g,'<code>$1</code>').replace(/\*\*([^*]+)\*\*/g,'<b>$1</b>');
  const title=inline.match(/^(#{1,4})\s+(.+)/)
  return title?'<h'+title[1].length+'>'+title[2]+'</h'+title[1].length+'>':/^[-*] /.test(inline)?'<div>• '+inline.slice(2)+'</div>':'<p>'+inline+'</p>'
 }).join('')
 return html+(block?'</pre>':'')
}
function lines(text,diff=false){
 const tokens=/(\/\/.*$|#.*$|"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|\b(?:const|let|var|async|await|class|import|from|def|func|function|return|for|range|if|else|go|package|type|struct|true|false|null|nil|int|string|new|public|private|interface|export|break|case|switch|try|catch)\b|\b\d+\b)/g
 return '<pre class="source">'+text.split('\n').map((s,i)=>{
  const cls=diff?(s.startsWith('+')?'plus':s.startsWith('-')?'minus':s.startsWith('@@')?'at':''):''
  const code=diff||s.length>3000?h(s):s.split(tokens).map((v,j)=>j%2?`<span class="${v[0]==='#'||v.startsWith('//')?'comment':v[0]==='"'||v[0]==="'"?'str':'kw'}">${h(v)}</span>`:h(v)).join('')
  return `<div class="${cls}"><span class="ln">${i+1}</span>${code}</div>`
 }).join('')+'</pre>'
}
const colors={
 'C':'#555555','C++':'#f34b7d','C#':'#178600',Python:'#3572A5',Vue:'#41b883',TypeScript:'#3178c6',PowerShell:'#012456',JavaScript:'#f1e05a',Go:'#00add8',HTML:'#e34c26',CSS:'#663399',Rust:'#dea584',Java:'#b07219',Shell:'#89e051',PHP:'#4f5d95',Swift:'#f05138',Kotlin:'#a97bff',Ruby:'#701516',Lua:'#000080',Dart:'#00b4ab',Dockerfile:'#384d54',SCSS:'#c6538c',Svelte:'#ff3e00',Makefile:'#427819',CMake:'#da3434','Objective-C':'#438eff',Assembly:'#6e4c13',Zig:'#ec915c',Other:'#ededed'
};
function sidebar(m,ref){
 const home={name:m.Name,ref};
 return `<aside class="about">
  <div class="rowname"><h3>About</h3><div class="grow"></div>${own()&&m.State==='active'?btn('edit',ico('gear',18),'icon plain'):''}</div>
  <p>${h(m.Description)||'<i class="muted">No description, website, or topics provided.</i>'}</p>
  ${data.readme?btn('readme',ico('book',16)+'Readme','link'):''}
  ${data.branches.length?a({...home,view:'history'},ico('pulse',16)+'Activity'):''}
  <button ${own()?'':'hidden'} class="link starline${m.Starred?' selected':''}" data-do="star" aria-pressed="${m.Starred}" title="${m.Starred?'取消收藏':'收藏仓库'}">${ico('star',16)}<span><b>${m.Starred?1:0}</b> ${m.Starred?'star':'stars'}</span></button>
  ${a({...home,view:'branches'},ico('branch',16)+'<span><b>'+data.branches.length+'</b> '+(data.branches.length===1?'branch':'branches')+'</span>')}
  <div id="insights" aria-live="polite"><hr><span class="muted">正在读取仓库统计…</span></div>
 </aside>`
}
function languages(s){
 const all=s.Languages||[],total=all.reduce((n,l)=>n+l.Bytes,0),rows=all.slice(0,6)
 if(!total)return '<span class="muted">暂无可统计的源码</span>'
 if(all.length>6)rows.push({Name:'Other',Bytes:all.slice(6).reduce((n,l)=>n+l.Bytes,0)})
 const langs=rows.map(l=>({...l,pct:l.Bytes*100/total,color:colors[l.Name]||'#8b949e'}))
 return `<div class="langs" aria-hidden="true">${langs.map(l=>`<span style="flex-grow:${l.Bytes};background:${l.color}" title="${h(l.Name)} · ${l.Bytes.toLocaleString()} B"></span>`).join('')}</div>
 <ul class="langlist">${langs.map(l=>`<li title="${l.Bytes.toLocaleString()} B"><i style="background:${l.color}"></i><b>${h(l.Name)}</b> ${l.pct<.05?'&lt;0.1':l.pct.toFixed(1)}%</li>`).join('')}</ul>`
}
const latestBadge='<span class="latest">Latest</span>'
const badge=count=>count?' <em>'+count+'</em>':''
function person(p){
 return `<span title="${h(p.Name)} · ${p.Commits} 次提交" class="person">${av(p.Name)}<b class="truncate">${h(p.Name)}</b></span>`
}
async function insights(id){
 const name=data.repo.Name,releases={name,view:'releases'}
 try{
  const info=await api('repository?'+new URLSearchParams({name,view:'sidebar'}))
  if(seq!==id||!$('insights'))return
  const r=info.latest,s=info.stats,people=s.Contributors||[]
  data.stats=s
  if($('commitTotal')&&currentBranch===data.repo.Default&&s.Commits)$('commitTotal').textContent=s.Commits+(s.AuthorsPartial?'+':'')+' 次提交'
  const names=people.slice(0,3).map(person).join('')
  $('insights').innerHTML=`<hr><h3>${a(releases,'Releases'+badge(info.releaseCount))}</h3>
   ${r?`${a(releases,ico('tag',17)+'<strong class="truncate">'+h(r.Title)+'</strong>'+(r.Prerelease?'<span class="pill">Pre-release</span>':latestBadge),'newest')}<time title="${new Date(r.Published*1000).toLocaleString()}">${when(r.Published)}</time>${info.releaseCount>1?a(releases,'+ '+(info.releaseCount-1)+' releases','more'):''}`:`<span class="muted">No releases published</span>${data.repo.State==='active'?a(releases,'Create a new release','more'):''}`}
   <hr><h3>Packages</h3><span class="muted" title="当前版本尚未提供包注册表">No packages published</span>
   <hr><h3>${people.length?btn('authors','Contributors'+badge(s.Authors+(s.AuthorsPartial?'+':'')),'plain'):'Contributors'}</h3>
   ${names||'<span class="muted">暂无贡献者</span>'}${s.Authors>3?btn('authors','+ '+(s.Authors-3)+' contributors','link more'):''}
   <hr><h3 title="默认分支的源码字节占比，忽略依赖目录和构建产物">Languages</h3>
   ${languages(s)}
   ${s.AuthorsPartial||s.LanguagesPartial?`<small>${[s.AuthorsPartial?'贡献者':'',s.LanguagesPartial?'语言':''].filter(Boolean).join('、')}仅显示部分统计</small>`:''}`
 }catch(e){if(seq===id&&$('insights'))$('insights').innerHTML='<hr>'+h(e.message)+' '+btn('stats','重试','link')}
}
function releasesPage(m){
 const rows=data.releases||[],tags=data.tags||[]
 const canPublish=own()&&canWrite()
 return `<div class="bar"><h2>Releases ${badge(rows.length)}</h2><div class="grow"></div>${canPublish?btn('publish','发布新版本','primary'):''}</div>
 ${rows.map((r,i)=>`<article class="panel release"><div class="entry">${ico('tag',18)}<code>${h(r.Tag)}</code>${btn('copy',ico('copy',14)+' 复制标签','small',r.Tag)}<div class="grow"></div>${a({name:m.Name,sha:r.Commit},ico('commit',15)+' '+r.Commit.slice(0,8),'hash')}<time>${when(r.Published)}</time></div><div class="prose"><h2>${h(r.Title)} ${r.Prerelease?'<span class="pill">Pre-release</span>':i===rows.findIndex(x=>!x.Prerelease)?latestBadge:''}</h2>${md(r.Notes)}</div>${assetsBlock(r,i,canPublish)}</article>`).join('')||'<div class="panel empty">'+ico('tag',32)+'<h2>还没有发布版本</h2><p>先用 Git 推送一个标签，再为它填写发布说明。</p></div>'}
 <div class="bar"><h2>Tags ${badge(tags.length)}</h2></div><div class="panel">${tags.map(t=>`<div class="entry">${ico('tag',16)}<code>${h(t)}</code></div>`).join('')||'<div class="entry">还没有 Git 标签</div>'}</div>${data.tagsLimited?'<small>仅列出前 4096 个标签。</small>':''}`
}
function releaseForm(){
 const used=new Set(data.releases.map(r=>r.Tag)),tags=data.tags.filter(t=>!used.has(t))
 if(!tags.length&&!data.tagsLimited){
  open('先推送新标签','<p>在本地项目中执行以下命令。请把版本号换成新标签，并使用当前项目的远程名称。</p>'+copyLine('git tag -a v1.0.0 -m "v1.0.0"\ngit push origin refs/tags/v1.0.0')+'<p>推送成功后，刷新此页即可发布。</p>'+btn('reload','刷新标签','primary'))
  return
 }
 const options=tags.map(t=>'<option>'+h(t)+'</option>').join('')
 open('发布新版本',`<label>Git 标签${data.tagsLimited?'<input name="Tag" list="tags" required><datalist id="tags">'+options+'</datalist>':'<select name="Tag" required>'+options+'</select>'}</label><label>版本标题<input name="Title" maxlength="120" placeholder="留空则使用标签名"></label><label>发布说明<textarea name="Notes" rows="7" maxlength="4000" placeholder="此版本有哪些改动？支持基础 Markdown"></textarea></label><small>发布后记录标签当前指向的提交。启用 GitHub 同步后，此版本及附件也会同步。</small>`,'release','发布版本')
}
const roleText=r=>({owner:'所有者',write:'读写',discuss:'讨论',read:'只读'})[r]||'所有者'
const own=()=>!data.role||data.role==='owner'
const canWrite=()=>data.repo.State==='active'&&(own()||data.role==='write')
const canDiscuss=()=>canWrite()||data.repo.State==='active'&&data.role==='discuss'
const projectLabel=x=>h((x.Shared?x.Owner+' / ':'')+x.Name)
const hidden=(name,value)=>`<input type="hidden" name="${name}" value="${h(value)}">`
const stateName=state=>({open:'Open',closed:'Closed',merged:'Merged'})[state]||'Closed'
function ticketsPage(view){
 const pr=view==='pulls',rows=data.items||[],closed=q.status==='closed'
 const matches=rows.filter(t=>(t.State==='open')!==closed)
 const name=data.repo.Name,baseQ={name,view}
 const action=pr?'新建 Pull Request':'新建 Issue'
 return `<div class="bar issuebar"><h2>${pr?'Pull requests':'Issues'}</h2><div class="grow"></div>${(pr?canWrite():canDiscuss())?btn('ticket',action,'primary',view):''}</div>
 <section class="panel issuebox"><header>${a(baseQ,ico(pr?'pulls':'issues')+' '+rows.filter(t=>t.State==='open').length+' Open',closed?'':'current')}${a({...baseQ,status:'closed'},ico('done')+' '+rows.filter(t=>t.State!=='open').length+' Closed',closed?'current':'')}</header>
 ${matches.map(t=>`<div class="entry issueitem"><span class="mark ${t.State}">${ico(t.State==='closed'?'done':view,19)}</span>
 <div class="grow">${a({name,view:'ticket',number:t.Number},h(t.Title),'ititle')} ${metadata(t.Details)}
 <div class="issueinfo">#${t.Number} · ${h(t.Author)} · ${when(t.Updated)}更新${pr?' · '+h(t.Head)+' → '+h(t.Base):''}${t.Remote?' · GitHub #'+t.Remote:''}${t.State==='merged'?' · Merged':''}</div></div>
 ${t.Comments?ico('chat',16)+' '+t.Comments:''}</div>`).join('')||`<div class="empty">${ico(view,32)}<h2>${closed?'没有已关闭的记录':pr?'暂无待合并的请求':'暂无未解决的 Issue'}</h2><p>${closed?'关闭或合并后，记录会保留在这里。':pr?'推送功能分支后，在这里审阅差异并合并。':'记录问题，讨论修复方案，跟踪进展。'}</p></div>`}</section>`
}
function metadata(d){
 if(!d)return ''
 return (d.Labels||[]).map(v=>'<span class="topic">'+h(v)+'</span>').join('')+
  (d.Assignees||[]).map(v=>'<span class="pill">@'+h(v)+'</span>').join('')+
  (d.Milestone?'<span class="pill">'+ico('tag',13)+' '+h(d.MilestoneTitle||'里程碑')+' #'+d.Milestone+'</span>':'')
}
function classificationForm(){
 const d=data.ticket.Details||{}
 open('编辑分类',`<label>标签（每行一个）<textarea name="Labels" rows="4" maxlength="8000">${h((d.Labels||[]).join('\n'))}</textarea></label>
 <label>负责人（GitHub 用户名）<input name="Assignees" placeholder="alice, bob" value="${h((d.Assignees||[]).join(', '))}"></label>
 <label>里程碑编号<input name="Milestone" type="number" min="1" max="2147483647" placeholder="使用 GitHub 仓库已有的编号" value="${d.Milestone||''}"></label>
 <small>留空可移除。负责人不自动获得 NAS 访问权限。开启分类同步后会尝试写入 GitHub，请使用有效的负责人和里程碑。</small>`,'classify')
}
function conflictPage(){
 const name=data.repo.Name,s=data.sync,latest=s.History?.[0],failures=latest?.Failures||[]
 const version=(v,side)=>{
  const c=v.conflict,right=side==='remote'
  const contents=c.Field==='metadata'?metadata(right?c.Details:v.details)||'未分类':
   `<b>${h(right?c.RemoteTitle:v.title)}</b> · ${h(right?c.RemoteState:v.state)}<pre>${h(right?c.RemoteBody:v.body)}</pre>`
  return `<section><h4>${right?'GitHub':'飞牛'}</h4><div>${contents}</div></section>`
 }
 return `<div class="bar"><h2>同步冲突</h2><div class="grow"></div>${a({name,view:'settings'},'返回设置')}${s.Enabled?btn('syncPause','暂停同步'):s.Paused?btn('syncResume','恢复同步'):''}${btn('reload','刷新')}</div>
 <p>${h(s.Repo||'尚未绑定 GitHub 仓库')} · ${h(s.Detail||'尚无运行记录')}</p>
 ${failures.map(f=>`<section class="panel conflict"><h3>${ico('branch')} ${h(f.Ref)}</h3><p>${h(f.Message)}</p><p>飞牛 <code>${h(f.NAS||'不存在')}</code></p><p>GitHub <code>${h(f.Hub||'不存在')}</code></p>
 <small>请在本地核对两个远程的历史。分支冲突可在新分支上合并、测试，再走 PR。标签冲突请核对发布记录，保留原标签并改用新名称发布。</small></section>`).join('')}
 ${data.items.length?'<p>先暂停同步并备份两端版本，再选择正文或分类。采用 GitHub 会更新本地记录。采用飞牛会在恢复同步时尝试更新 GitHub。</p>':''}
 ${data.items.map((v,i)=>`<section class="panel conflict"><h3>${a({name,view:'ticket',number:v.conflict.Number},'#'+v.conflict.Number+' '+h(v.title))} · ${v.conflict.Field==='text'?'标题、正文和状态':'分类'}</h3>
 <div class="versions">${version(v,'local')}${version(v,'remote')}</div>
 ${s.Paused?btn('chooseVersion','采用飞牛','',i+':local')+' '+btn('chooseVersion','采用 GitHub','',i+':remote'):''}</section>`).join('')}
 ${!data.items.length&&!failures.length?'<div class="panel empty">暂无可选择版本的冲突。其他异常请查看设置中的同步记录。</div>':''}
 <small>最多列出最近一轮的 10 个引用问题和 50 条协作冲突。此页面不会强推、删除分支或替人合并。</small>`
}
function threadPage(){
 const t=data.ticket,pr=t.Kind==='pulls',writable=canWrite()||canDiscuss()&&!pr&&t.Author==='NAS '+uid,canMerge=canWrite()&&pr&&t.State==='open'&&data.headID&&data.baseID&&!t.ExternalHead
 const card=(author,date,body)=>`<article class="panel conversation"><header>${av(author)}<b>${h(author)}</b> <span class="muted">${when(date)}</span></header><div class="prose">${body?md(body):'<i class="muted">没有填写说明。</i>'}</div></article>`
 return `<div class="thread"><div class="bar"><h2>${h(t.Title)} <span class="muted">#${t.Number}</span></h2><div class="grow"></div>${writable?btn('editTicket','编辑','small'):''}</div>
 <div class="statusline"><span class="state ${t.State}">${ico(t.Kind)} ${stateName(t.State)}</span>${h(t.Author)} · ${(t.Comments||[]).length} 条评论${t.Remote?' · GitHub #'+t.Remote:''}${pr?`<code>${h(t.Head)}</code> → <code>${h(t.Base)}</code>`:''}</div>
 <div class="bar triage">${metadata(t.Details)||'<span class="muted">尚未分类</span>'}<div class="grow"></div>${canWrite()?btn('classify',ico('tag')+' 分类','small'):''}</div>
 ${card(t.Author,t.Created,t.Body)}
 ${pr?`<details open class="panel patch"><summary>${ico('code')} 分支差异 ${t.MergeID?' · '+h(t.MergeID.slice(0,8)):''}</summary>${data.patch?lines(data.patch,true):'<p class="hint">'+h(t.ExternalHead?'来自外部 Fork，请在 GitHub 端审阅和合并。':t.State==='merged'?'已合并到目标分支。':data.diffNote||'没有可显示的差异，请核对分支。')+'</p>'}</details>`:''}
 ${(t.HubReviews||[]).map(v=>card('GitHub · @'+v.User.Login+' · '+v.State,Date.parse(v.submitted_at)/1000,v.Body?.replace(/\n\n<!-- fngit-review:[^>]+-->$/,'')||v.commit_id)).join('')}
 ${t.Review?.Note?card('NAS '+t.Review.UID+' · '+(data.approved?'已审批':'历史审批'),t.Review.At,t.Review.Note):''}
 ${(t.Comments||[]).map(c=>card(c.Author,c.Created,c.Body)).join('')}
 ${pr&&t.State==='open'&&!t.ExternalHead?`<div class="panel reviewLine"><div class="grow"><b>${data.repo.Protected&&t.Base===data.repo.Default?'默认分支需要独立审批':'代码审阅'}</b>
 <p>${data.approved?'NAS '+h(t.Review.UID)+' 已审批当前提交':t.Review?'此前审批已失效，请重新审阅。':'等待其他有读写权限的成员审阅。'}</p></div>${canMerge&&t.Author!=='NAS '+uid&&!data.approved?btn('approve',ico('check')+' 审批通过'):''}</div>`:''}
 <div class="bar">${canMerge&&(!data.repo.Protected||t.Base!==data.repo.Default||data.approved)?btn('merge',ico('pulls')+' 合并 Pull Request','primary'):''}<div class="grow"></div>${writable&&t.State!=='merged'?btn('state',t.State==='open'?'关闭':'重新打开','',t.State==='open'?'closed':'open'):''}
 ${canDiscuss()?btn('comment','添加评论',canMerge?'':'primary'):''}</div></div>`
}
function ticketForm(kind){
 const edit=kind==='editTicket',t=edit?data.ticket:{},pr=kind==='pulls'
 if(pr&&data.branches.length<2){open('先准备两个分支','<p>在本地推送功能分支，或先从「分支」页面创建分支，再提交需要合并的改动。</p>');return}
 const opts=selected=>data.branches.map(b=>`<option ${selected===b?'selected':''}>${h(b)}</option>`).join('')
 open(edit?'编辑标题和说明':pr?'新建 Pull Request':'新建 Issue',
 `${edit?'':hidden('Kind',kind)}${pr?`<div class="compare"><label>目标分支<select name="Base">${opts(currentBranch)}</select></label><label>来源分支<select name="Head">${opts(data.branches.find(b=>b!==currentBranch))}</select></label></div>`:''}
 <label>标题<input required name="Title" value="${h(t.Title)}" maxlength="180"></label>
 <label>说明<textarea name="Body" rows="9" maxlength="16000" placeholder="支持基础 Markdown">${h(t.Body)}</textarea></label>`,edit?kind:'ticket',edit?'保存':'创建')
}
function settingsExtras(m){
 const members=Object.entries(data.members||{})
 return `<hr><div class="bar"><h3>协作者 ${badge(members.length)}</h3><div class="grow"></div>${btn('member','添加协作者','small')}</div>
 <p>用飞牛本地账号的 UID 授权。只读可查看和克隆。讨论可再创建和管理自己的 Issue，并评论 Issue 和 PR。读写还可推送、管理议题和合并 PR。</p>
 ${members.map(([id,role])=>`<div class="entry acl">${av(id)}<b>NAS ${h(id)}</b><div class="grow"></div><span class="pill">${roleText(role)}</span>${btn('member','修改','small',id)}${btn('revoke','移除','small red',id)}</div>`).join('')}
 <hr><div class="bar"><h3>默认分支保护</h3><span class="pill">${m.Protected?'已开启':'未开启'}</span><div class="grow"></div>${canWrite()&&(m.Protected||data.branches.includes(m.Default)&&data.backend==='Git Smart HTTP')?btn(m.Protected?'unprotect':'protect',m.Protected?'关闭保护':'开启保护','small'):''}</div>
 <p>保护 <code>${h(m.Default)}</code> 后，禁止直接推送和同步写入。合并到此分支需要另一位读写成员审批，任一分支的新提交会使审批失效。</p>
 <hr><div class="bar"><h3>大文件存储</h3><div class="grow"></div>${btn('storage','统计用量','small')}</div>
 <p>按仓库内的文件大小统计，包含尚未回收的对象。每个文件最大 2 GiB，未完成的分片在闲置 24 小时后清理。</p>
 <div id="storage-info" class="storage-info" aria-live="polite"></div>
 <hr><section id="sync-panel">${syncPanel()}</section>`
}
function syncPanel(){
 const m=data.repo,s=data.sync||{},enabled=s.Enabled,paused=s.Paused
 const ready=m.State==='active'&&data.backend==='Git Smart HTTP',secure=origin.startsWith('https://')
 const busy=['running','queued'].includes(s.Status),attention=paused&&s.Status==='attention'
 const limited=s.Limited&&s.Next>Date.now()/1000
 const tokenLabel=enabled||paused?'更换令牌并同步':'启用同步'
 const offerToken=attention||!(enabled||paused)
 const stamp=n=>new Date(n*1000).toLocaleString('zh-CN',{hour12:false})
 const label=st=>({queued:'等待执行',running:'同步中',canceled:'已取消',paused:'已暂停',attention:'需要处理',ok:'已完成',off:'已关闭',error:'读取失败'})[st]||'已关闭'
 const commit=hash=>hash?`<code title="${h(hash)}">${h(hash.slice(0,12))}</code>`:'已删除或不存在'
 const history=s.History||[]
 return `<div class="bar"><h3>GitHub 双向同步</h3><span class="pill">${attention?'已暂停 · 需要处理':s.Attempts?'等待重试':label(s.Status)}</span><div class="grow"></div>${a({name:m.Name,view:'conflicts'},'处理冲突'+badge(s.Conflicts),'button small')}${btn('syncRefresh','刷新状态','small')}</div>
 <p id="sync-stale" class="hint caution" role="status" hidden>状态刷新失败，当前显示上次读取的结果。请检查网络后点「刷新状态」。若飞牛登录已失效，请从应用中心重新打开。</p>
 ${s.Repo?`<p><b>${h(s.Repo)}</b>${enabled&&!s.Attempts?' · 每 5 分钟':''}</p>
 <small>${s.Last?'上次完成 '+stamp(s.Last):'尚未完成同步'}${s.Next?(s.Attempts?' · 自动重试 ':' · 预计下次 ')+stamp(s.Next):''}</small>
 <p>已记录 ${s.Refs} 个分支和标签 · ${s.Issues} 条 Issue 和 PR · ${s.Releases} 个 Release · ${s.Assets} 个附件</p>`:''}
 <p>同步分支、标签与 Git LFS${s.SkipTickets?'':'、Issue、PR 和评论'}${s.SkipReleases?'':'、Release 和附件'}。分支分歧时尝试自动合并，不强推、不传播删除。</p>
 ${s.Detail?`<p id="sync-detail" class="hint ${['attention','error'].includes(s.Status)?'caution':''}">${h(s.Detail)}</p>`:''}
 ${!ready?'<p>仅支持使用系统 Git 的可写仓库。</p>':!secure?'<p>配置令牌请从 HTTPS 飞牛页面打开此仓库。</p>':''}
 <div class="bar">
 ${ready&&!busy&&!limited&&secure?btn('syncEnable',tokenLabel,offerToken?'primary':''):''}
 ${ready&&!secure&&offerToken?`<button disabled>${tokenLabel}</button>`:''}
 ${enabled&&!busy&&!limited?btn('syncNow','立即同步'):''}
 ${limited?'<small>GitHub 限流中，到期后可再次提交同步请求。</small>':''}
 ${paused&&ready?btn('syncScope','修改同步范围'):''}
 ${enabled?btn('syncPause','暂停同步'):paused&&ready&&!limited?btn('syncResume','恢复同步',attention?'':'primary'):''}
 ${enabled||paused?btn('syncDisable','停止并清除令牌','red'):''}</div>
 ${history.length?`<h4>最近运行记录 · ${history.length} / 20</h4>${history.map((r,i)=>`<details class="run" data-run="${h([r.Started,r.Finished,r.Trigger,r.Status].join('/'))}" ${!i&&r.Status==='attention'?'open':''}><summary>${stamp(r.Started)} · ${h(r.Trigger)} · ${label(r.Status)} · ${Math.max(0,r.Finished-r.Started)} 秒</summary>
 <p>分支与标签 · 推送 ${r.Sent} · 拉取 ${r.Received} · 自动合并 ${r.Merged} · 需处理 ${r.Failed}</p>
 <p>${h(r.Detail)}</p>${(r.Failures||[]).map(f=>`<div class="ref-failure"><b>${h(f.Ref)}</b> · ${h(f.Message)}<br>飞牛 ${commit(f.NAS)} · GitHub ${commit(f.Hub)}</div>`).join('')}
 ${r.Failed?'<small>最多显示 10 条。网络中断后会重新核对两端。分支内容冲突时请在本地合并后普通推送。LFS 失败时先核对对象和校验结果。</small>':''}</details>`).join('')}`:''}`
}
let syncPoll,syncRead
function scheduleSync(){
 clearTimeout(syncPoll)
 const s=data.sync
 if(!s||!(s.Enabled||s.Paused&&s.Limited)||!$('sync-panel'))return
 const id=seq
 syncPoll=setTimeout(()=>{if(id===seq){if(document.hidden||modal.open||saving)scheduleSync();else refreshSync()}},['queued','running'].includes(s.Status)?6000:30000)
}
async function refreshSync(manual=false){
 const id=seq,panel=$('sync-panel')
 if(!panel)return
 // 手动刷新可抢先于下一次轮询。只取消过时的状态查询，不打断后台同步。
 clearTimeout(syncPoll)
 syncRead?.abort()
 const read=syncRead=new AbortController()
 const timer=setTimeout(()=>read.abort(),15000)
 try{
  const s=await api('sync?'+new URLSearchParams({owner:uid,name:data.repo.Name}),undefined,read.signal)
  if(id!==seq||syncRead!==read)return
  $('sync-stale').hidden=true
  const raw=JSON.stringify(s)
  if(raw!==JSON.stringify(data.sync)){
   // 运行中只有阶段或秒数改变时保留已展开的历史、键盘焦点和滚动位置。
   const detail=$('sync-detail')
   const onlyProgress=detail&&s.Status==='running'&&s.Detail&&raw===JSON.stringify({...data.sync,Detail:s.Detail})
   data.sync=s
   if(onlyProgress)detail.textContent=s.Detail
   else{
    // 新一轮插到列表首位时，按同一条记录恢复展开状态，不按行号匹配。
    const prior=new Map(Array.from(panel.querySelectorAll('details.run'),el=>[el.dataset.run,el.open]))
    panel.innerHTML=syncPanel()
    for(const el of panel.querySelectorAll('details.run')){
     if(prior.has(el.dataset.run))el.open=prior.get(el.dataset.run)
    }
   }
  }
  if(manual)toast('同步状态已刷新')
 }catch{
  if(id===seq&&syncRead===read)$('sync-stale').hidden=false
 }finally{
  clearTimeout(timer)
  if(syncRead===read){
   syncRead=null
   if(id===seq)scheduleSync()
  }
 }
}
function scopeInputs(){
 return `<p>分支、标签与 Git LFS 始终同步。暂停后可以单独调整以下范围。</p>
 <label class="confirm-sync"><input type="checkbox" name="Tickets" ${data.sync?.SkipTickets?'':'checked'}>Issue、Pull Request 和评论</label>
 <label class="confirm-sync"><input type="checkbox" name="Details" ${data.sync?.Details?'checked':''}>同步分类、里程碑与负责人</label>
 <label class="confirm-sync"><input type="checkbox" name="Reviews" ${data.sync?.Reviews?'checked':''}>读取 GitHub PR 审查，将飞牛审批以署名评论发往 GitHub</label>
 <small>分类和审查依赖 Issue 与 PR 同步。两端的审批权限独立。</small>
 <label class="confirm-sync"><input type="checkbox" name="Releases" ${data.sync?.SkipReleases?'':'checked'}>Release 和附件</label>`
}
function setupSync(){
 const repo=data.sync?.Repo||''
 open(data.sync?.Enabled||data.sync?.Paused?'更换 GitHub 令牌并同步':'启用 GitHub 双向同步',`<label>GitHub 仓库<input name="Repo" value="${h(repo)}" ${repo?'readonly':''} required placeholder="owner/repo"></label>
 <label>个人访问令牌<input type="password" name="Token" autocomplete="new-password" maxlength="512" required></label>
 <small>请先核对两端 Git 对象格式相同，使用仅限此仓库的令牌，授予 Contents、Issues、Pull requests 读写权限。停用后会清除保存的凭据。</small>
 ${scopeInputs()}
 <label class="confirm-sync"><input type="checkbox" name="Confirm" required>我确认允许向此 GitHub 仓库发送勾选范围内的数据和代码，也允许将远端内容合并到飞牛。若远端公开，这些内容可被任何人查看。</label>`,'syncEnable','确认并开始同步')
}
const prettyBytes=n=>n<1024?n+' B':n<1048576?(n/1024).toFixed(1)+' KiB':n<1073741824?(n/1048576).toFixed(1)+' MiB':(n/1073741824).toFixed(2)+' GiB'
function releaseAsset(r,i,f,j,canPublish){
 // Let the server's Content-Disposition choose the filename. Some embedded
 // browsers cancel the HTML download path even after receiving all the bytes.
 const href=assetURL(r,f.Name)+'&digest='+encodeURIComponent(f.SHA256)
 return `<div class="entry asset-row"><div class="asset-main">${ico('file',16)}<div class="grow">
 <a class="asset-name" href="${h(href)}">${h(f.Name)}</a>
 <small>SHA-256 · ${h(f.SHA256)}</small></div><span class="muted">${prettyBytes(f.Size)}</span></div>
 <div class="asset-actions">
 <a class="button small" href="${h(href)}" aria-label="下载 ${h(f.Name)}">${ico('download',15)}下载</a>
 ${btn('copy','复制链接','small',origin+href)}${btn('copy','复制 SHA-256','small',f.SHA256)}
 ${canPublish?btn('removeFile','移除','red small',i+','+j):''}</div></div>`
}
function assetsBlock(r,i,canPublish){
 const list=r.Assets||[]
 return `<div class="releasefiles"><div class="bar"><b>Assets ${badge(list.length)}</b><div class="grow"></div>
 ${canPublish?btn('editRelease','编辑说明','small',i)+btn('upload','上传附件','small',i)+`<input id="asset${i}" type="file" hidden multiple data-release="${i}">`:''}</div>
 ${list.map((f,j)=>releaseAsset(r,i,f,j,canPublish)).join('')}
 ${list.length?'<small class="file-note">下载由浏览器管理。也可在桌面助手的「Git 仓库」中选择本仓库，点击「Release 附件」校验后保存。</small>':''}</div>`
}
function assetURL(r,file){
 return base+'/v1/asset?'+new URLSearchParams({owner:data.owner||uid,name:data.repo.Name,tag:r.Tag,file})
}
async function sendAsset(path,file){
 const res=await fetch(path,{method:'POST',mode:'same-origin',redirect:'error',headers:{'X-FnGit-Origin':origin,'Content-Type':'application/octet-stream'},body:file})
 if(!res.ok)throw Error((await res.json().catch(()=>({}))).error||'附件传输失败，请检查网络或飞牛上传限制')
}
let upload
function rememberPart(item,clear=false){
 try{if(clear)localStorage.removeItem(item.key);else localStorage.setItem(item.key,JSON.stringify({id:item.id,at:Date.now()}))}catch{}
}
function pendingPart(key){
 try{
  const saved=JSON.parse(localStorage.getItem(key))
  if(saved&&/^[a-f0-9]{32}$/.test(saved.id)&&Date.now()-saved.at<86400000)return saved.id
  localStorage.removeItem(key)
 }catch{}
 return ''
}
async function verifyParts(u,signal){
 const {file,url}=u.files[u.index],secure=!!crypto.subtle
 const total=u.offset
 for(let start=0;start<total;start+=4194304){
  const end=Math.min(start+4194304,total),piece=file.slice(start,end)
  showUpload(u,'正在核对上次的文件内容 · '+prettyBytes(end)+' / '+prettyBytes(total))
  const digest=secure?Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',await piece.arrayBuffer())),b=>b.toString(16).padStart(2,'0')).join(''):''
  const res=await fetch(url+'&op=verify&offset='+start+(secure?'&mode=digest':''),{method:'POST',mode:'same-origin',redirect:'error',headers:{'X-FnGit-Origin':origin,'Content-Type':'application/octet-stream'},body:secure?null:piece,signal})
  const obj=await res.json()
  if(!res.ok||obj.offset!==end||secure&&digest!==obj.sha256)throw Error(obj.error||'文件内容不同，请取消后重新上传')
 }
}
function showUpload(u,text){
 const {file}=u.files[u.index],pct=file.size?Math.floor(100*u.offset/file.size):100
 const rate=(u.offset-u.startedAt)/Math.max(.1,(performance.now()-u.began)/1000)
 const info=rate>0&&!u.paused?' · '+prettyBytes(Math.floor(rate))+'/s · 约 '+Math.ceil((file.size-u.offset)/rate)+' 秒':''
 const panel=$('transfer')
 panel.innerHTML=`<div class="bar"><b>Release 附件 · ${u.index+1} / ${u.files.length}</b><div class="grow"></div><span>${pct}%</span></div>
 <div class="transfer-name" title="${h(file.name)}">${h(file.name)}</div>
 <progress aria-label="已上传" value="${u.offset}" max="${file.size||1}"></progress>
 <div class="bar"><small>${prettyBytes(u.offset)} / ${prettyBytes(file.size)}${info}</small><div class="grow"></div>
 ${u.finalizing?'':`<button class="small" data-transfer="${u.paused?'resume':'pause'}">${u.paused?'继续上传':'暂停'}</button><button class="small red" data-transfer="cancel">取消</button>`}</div>
 <small role="status">${h(text||'关闭页面后，24 小时内在同一浏览器重选原文件即可核对续传。')}</small>`
}
async function sendPart(u,op,signal){
 const {file,url}=u.files[u.index],offset=u.offset
 const body=op==='append'?file.slice(offset,offset+4194304):null
 for(let attempt=0;;attempt++){
  try{
   const res=await fetch(url+'&op='+op+'&offset='+offset,{method:'POST',mode:'same-origin',redirect:'error',headers:{'X-FnGit-Origin':origin,'Content-Type':'application/octet-stream'},body,signal})
   const obj=await res.json().catch(()=>({error:'飞牛会话可能已过期，请重新登录'}))
   if(!res.ok||obj.error)throw Object.assign(Error(obj.error||'附件传输失败'),{stop:res.status<500&&![408,429].includes(res.status)})
   if(op!=='finish'&&(!Number.isSafeInteger(obj.offset)||obj.offset<0||obj.offset>file.size))throw Error('进度校验失败')
   return obj
  }catch(e){
   if(signal?.aborted||e.stop||attempt>=3||op==='cancel')throw e
   showUpload(u,'传输中断，正在重试 '+(attempt+1)+' / 3')
   await new Promise(resolve=>setTimeout(resolve,600*2**attempt))
   signal?.throwIfAborted()
  }
 }
}
async function continueUpload(u){
 const controller=u.controller=new AbortController(),signal=controller.signal
 u.paused=false
 try{
  while(u.index<u.files.length){
   showUpload(u,'正在确认上传进度…')
   let state=await sendPart(u,'status',signal)
   signal.throwIfAborted()
   u.offset=state.offset
   if(!state.done&&u.offset>0&&u.verified!==u.offset)await verifyParts(u,signal)
   u.verified=u.offset
   signal.throwIfAborted()
   u.startedAt=u.offset;u.began=performance.now()
   while(!state.done&&u.offset<u.files[u.index].file.size){
    showUpload(u)
    const before=u.offset
    rememberPart(u.files[u.index])
    state=await sendPart(u,'append',signal)
    signal.throwIfAborted()
    if(state.offset===u.offset)throw Error('分片未写入，请重试')
    u.offset=state.offset
    if(state.recheck||u.offset!==Math.min(before+4194304,u.files[u.index].file.size))await verifyParts(u,signal)
    u.verified=u.offset
   }
   if(!state.done){
    u.finalizing=true
    showUpload(u,'飞牛正在计算 SHA-256 并保存附件…')
    await sendPart(u,'finish',signal)
    u.finalizing=false
   }
   rememberPart(u.files[u.index],true)
   u.index++;u.offset=0;u.verified=0;u.began=0;u.startedAt=0
  }
  endUpload(u,'已上传 '+u.index+' 个附件')
 }catch(e){
  if(signal.aborted||upload!==u)return
  u.paused=true;u.finalizing=false
  showUpload(u,e.message+'。已暂停，可继续上传或取消。')
 }
}
function endUpload(u,message){
 if(u!==upload)return
 $('transfer').remove();upload=null
 toast(message)
 if(q.name===u.name&&(q.owner||uid)===u.owner&&q.view==='releases'&&!modal.open)load()
}
document.addEventListener('click',async e=>{
 const action=e.target.closest('[data-transfer]')?.dataset.transfer,u=upload
 if(u&&e.target.closest('.releasefiles a[href]')){e.preventDefault();toast('请先完成或取消当前上传，或使用桌面助手下载附件。');return}
 if(!action||!u||u.finalizing)return
 if(action==='resume'){if(u.paused)continueUpload(u);return}
 u.controller.abort()
 if(action==='pause'){u.paused=true;showUpload(u,'已暂停，请在此页面继续上传。');return}
 u.finalizing=true
 rememberPart(u.files[u.index],true)
 showUpload(u,'正在取消…')
 try{await sendPart(u,'cancel');endUpload(u,'已取消，先前完成的附件已保留')}
 catch{endUpload(u,'已停止上传，临时分片将在 24 小时后清理')}
})
window.addEventListener('beforeunload',e=>{if(upload){e.preventDefault();e.returnValue=''}})
document.addEventListener('change',e=>{
 const input=e.target
 if(!input.matches?.('input[data-release]')||saving||!input.files.length)return
 const r=data.releases[+input.dataset.release],files=Array.from(input.files)
 input.value=''
 if(upload){toast('请先完成或取消当前上传');return}
 if(files.some(f=>f.size>2147483648)){toast('单个附件不能超过 2 GiB');return}
 if(files.some(f=>r.Assets?.some(a=>a.Name===f.name))||new Set(files.map(f=>f.name)).size!==files.length){toast('同一版本不能上传同名附件');return}
 const panel=document.createElement('section');panel.id='transfer';panel.className='panel';panel.setAttribute('aria-label','附件上传');document.body.append(panel)
 upload={name:data.repo.Name,owner:data.owner||uid,index:0,offset:0,files:files.map(file=>{
  const key='fngit.upload.'+JSON.stringify([uid,data.owner||uid,data.repo.Name,r.Tag,file.name,file.size])
  const id=pendingPart(key)||Array.from(crypto.getRandomValues(new Uint8Array(16)),v=>v.toString(16).padStart(2,'0')).join('')
  return {file,key,id,url:assetURL(r,file.name).replace('/v1/asset?','/v1/upload?')+'&id='+id+'&size='+file.size}
 })}
 continueUpload(upload)
})
async function storageUsage(){
 const node=$('storage-info')
 node.textContent='正在统计对象大小…'
 try{
  const res=await api('storage?'+new URLSearchParams({owner:uid,name:data.repo.Name}))
  node.innerHTML=Object.entries({lfs:'Git LFS',assets:'Release 附件',partials:'未完成上传'}).map(([k,label])=>`<div><small>${label} · ${res[k].Count} 个</small><b>${prettyBytes(res[k].Bytes)}</b></div>`).join('')
 }catch(e){node.textContent=e.message}
}
async function editBandwidth(){
 try{
  const {rate}=await api('bandwidth')
  open('大文件上行限速',`<label>全站共享上限（KiB/s）<input required type="number" min="0" max="1048576" step="1" name="Rate" value="${Number(rate)}"></label>
    <div class="bar">${btn('slowLink','2 Mbps 上行 · 160 KiB/s','small')}${btn('fullSpeed','不限速','small')}</div>
    <p>输入 0 关闭，最低 16 KiB/s。Release、LFS、Git 大包及普通 HTTP 大响应共享额度，包含局域网。Git 协商和模型流优先，交互期间大文件暂降至 75%。</p>
    <div class="hint">仅影响 FnGit Link 的响应数据。系统管理、其他应用和协议开销不在额度内。应用后正在进行的下载也会调整。</div>`,'bandwidth','应用到全站')
 }catch(e){toast(e.message)}
}
async function submitExtra(action,values){
 if(action==='bandwidth'){
  await api('bandwidth',{Rate:Number(values.Rate)})
  modal.close();toast('已更新全站大文件限速');return true
 }
 if(action==='scheduleLocation'||action==='cancelLocation'){
  await api('location',{...values,Action:action==='scheduleLocation'?'schedule':'cancel'})
  modal.close();await dataSettings();return true
 }
 const name=data.repo?.Name,number=data.ticket?.Number
 if(action==='protect'||action==='unprotect'){
  await api('repository',{Action:action,Name:name,Confirm:data.repo.Default})
  modal.close();load();return true
 }
 if(action==='classify'){
  values.Labels=values.Labels.split(/\r?\n/).map(v=>v.trim()).filter(Boolean)
  values.Assignees=values.Assignees.split(/[\s,，]+/).filter(Boolean)
  values.Milestone=Number(values.Milestone||0)
 }
 if(action==='chooseVersion'){
  const c=data.items[Number(values.index)].conflict
  await api('sync',{Action:'resolve',Name:name,Confirm:true,Number:c.Number,Field:c.Field,Local:c.Local,Hub:c.Hub,Choice:values.choice})
  modal.close();load();return true
 }
 if(['classify','approve','ticket','editTicket','comment','state','merge','member'].includes(action)){
  const response=await api('repository',{Action:action,Name:name,...values,...(!['ticket','member'].includes(action)?{Number:number}:{}),...(['approve','merge'].includes(action)?{BaseID:data.baseID,HeadID:data.headID}:{})})
  modal.close();go(action==='member'?{name,view:'settings'}:{name,view:'ticket',number:response.Number});return true
 }
 if(action==='leave'){await api('repository',{Action:action,Name:name,...values});modal.close();go({});return true}
 if(action.startsWith('sync')){
  if(action==='syncEnable'||action==='syncScope'){
   values.Details=!!(values.Details&&values.Tickets);values.Reviews=!!(values.Reviews&&values.Tickets)
   values.SkipTickets=!values.Tickets;values.SkipReleases=!values.Releases
   delete values.Tickets;delete values.Releases
  }
  await api('sync',{Name:name,...values,Action:action.slice(4).toLowerCase(),Confirm:!!values.Confirm})
  modal.close();modal.innerHTML='';load();return true
 }
 if(action==='removeFile'){
  const [i,j]=values.File.split(','),r=data.releases[i],f=r.Assets[j]
  await sendAsset(assetURL(r,f.Name)+'&remove=1&digest='+f.SHA256,null)
  modal.close();load();return true
 }
 return false
}
function diffCount(patch){
 if(!patch)return ''
 const rows=patch.split('\n')
 return '<b>+'+rows.filter(v=>/^\+(?!\+\+)/.test(v)).length+'</b> <i>−'+rows.filter(v=>/^-(?!--)/.test(v)).length+'</i>'
}
function detail(){
 const m=data.repo,n=m.Name,ref=currentBranch=data.ref||m.Default,view=q.view||'tree';
 const baseQ={name:n,ref},tree={...baseQ,sha:q.sha};
 const nav=[['tree','code','代码'],['issues','issues','Issues'],['pulls','pulls','Pull requests'],['history','history','提交'],['branches','branch','分支'],['releases','tag','Releases'],['settings','settings','设置']];
 const active=({file:'tree',diff:'history',conflicts:'settings',ticket:data.ticket?.Kind})[view]||view;
 page.className='repo-page wrap'
 $('context').innerHTML=`<span>/</span>${a({},'NAS '+h(data.owner||uid))}<span>/</span>${a({name:n},h(n),'current')}`
 $('navbar').innerHTML=`<nav>${nav.map(([key,icon,label])=>a({...baseQ,view:key},ico(icon)+label+(key==='branches'?' <em>'+data.branches.length+'</em>':badge(data.counts?.[key])),key===active?'on':'')).join('')}</nav>`
 const head=`<div class="heading repohead">${av('N')}${a({name:n},h(n),'repotitle')}${chip(m.State)}${own()?'':'<span class="pill">协作 · '+roleText(data.role)+'</span>'}${m.ObjectFormat==='sha256'?'<span class="pill">SHA-256</span>':''}<div class="grow"></div>${own()?btn('star',ico('star',16)+(m.Starred?'Starred':'Star')+badge(m.Starred?1:0),'small headStar'+(m.Starred?' starred':'')):''}${btn('connect',ico('screen',16)+'桌面助手','small desktopbtn')}${btn('reload',ico('refresh',16),'icon')}</div>`
 let body='';
 if(view==='conflicts'){body=conflictPage()}else if(view==='issues'||view==='pulls'){body=ticketsPage(view)}else if(view==='ticket'){body=threadPage()}else  if(view==='releases'){body=releasesPage(m)}else if(view==='settings'){
  body=!own()?`<div class="panel settings"><h2>仓库权限</h2><p>NAS ${h(data.owner)} 与你共享了此仓库。你拥有${roleText(data.role)}权限。</p><p>${data.role==='write'?'可推送分支、管理议题和合并 PR。':data.role==='discuss'?'可克隆、创建和管理自己的 Issue、评论 Issue 和 PR。':'可查看和克隆仓库、下载附件。'}</p>${btn('leave','退出协作','red')}</div>`:`<div class="panel settings"><h2>仓库设置</h2><p>Git 服务 · ${h(data.backend)} · ${m.ObjectFormat==='sha256'?'SHA-256':'SHA-1'}</p><p>${h(m.Description)||'暂无描述'}</p>${m.State==='active'?btn('edit',ico('edit')+'修改描述'):''}
  ${settingsExtras(m)}  <hr><div class="bar"><div class="grow"><b>${m.State==='active'?'归档仓库':'恢复写入'}</b><p>归档后仍可查看和克隆代码，所有推送将被拒绝。</p></div>${btn(m.State==='active'?'archive':'restore',m.State==='active'?'归档':'恢复','',n)}</div>
  <hr><div class="bar"><div class="grow"><b>移入回收站</b><p>保留 Git 数据并关闭仓库访问。可从回收站恢复。</p></div>${btn('trash','移入回收站','red')}</div></div>`
 }else if(!data.branches.length){
  body=`<div class="panel empty"><div class="stamp">${ico('repo',32)}</div><h2>仓库已准备好</h2><p>还没有提交。可以克隆空仓库，也可以从现有项目推送到 <code>${h(m.Default)}</code>。</p>${btn('clone',ico('code')+'查看 Git 命令','primary')}</div>`
 }else if(view==='branches'){
  body=`<div class="bar"><h2>全部分支</h2><div class="grow"></div>${canWrite()?btn('branch',ico('add')+'新建分支'):''}</div><div class="panel">${data.branches.map(b=>`<div class="entry">${ico('branch')}${a({name:n,ref:b},h(b))} ${b===m.Default?'<span class="pill">默认</span>':''}</div>`).join('')}</div>`
 }else{
  const path=q.path||'',parts=path.split('/').filter(Boolean)
  const select=`<label class="selector">${ico('branch')}<select id="refs" aria-label="切换分支">${data.branches.map(b=>`<option ${b===ref?'selected':''}>${h(b)}</option>`).join('')}</select></label>`;
  const trail=parts.map((part,i)=>' / '+(i===parts.length-1?h(part):a({...tree,path:parts.slice(0,i+1).join('/')},h(part)))).join('');
  const rev=c=>`<div class="commit">${av(c.Author)} <b>${h(c.Author)}</b>${a({...baseQ,view:'diff',sha:c.Hash},h(c.Subject)||'无标题','truncate')}<div class="grow"></div>${btn('copy',c.Hash.slice(0,8)+' '+ico('copy',13),'hash small',c.Hash)}<time>${when(c.Time)}</time>${atRoot?a({...baseQ,view:'history'},ico('history',16)+'<span id="commitTotal">提交</span>','commitHistory'):''}</div>`
  const atRoot=view==='tree'&&!path&&!q.sha
  const tools=`<div class="bar repobar">${select}
   ${atRoot?a({...baseQ,view:'branches'},ico('branch',16)+'<b>'+data.branches.length+'</b> 分支','branchlink'):'<div class="crumb">'+(view==='history'?'最近 100 次提交':a(tree,h(n))+trail)+'</div>'}
   ${atRoot?a({...baseQ,view:'releases'},ico('tag',16)+'<b>'+(data.tagCount||0)+(data.tagCount===4096?'+':'')+'</b> 标签','branchlink tagLink'):''}
   <div class="grow"></div>${q.sha?a(baseQ,'回到分支最新版本'):''}
   ${atRoot?btn('findfile',ico('find',16)+'转到文件 <kbd>t</kbd>','fileFinder'):''}
   ${atRoot&&canWrite()?btn('branch',ico('add',16)+'新建分支','newbranch'):''}
   ${btn('clone',ico('code',18)+'代码'+ico('down',14),'primary')}</div>`
  body=tools
  if(view==='history'){
   body+='<div class="panel">'+data.history.map(rev).join('')+'</div>'
  }else if(view==='diff'){
   body+=`<div class="panel">${rev(data.commit)}</div><div class="bar"><b>文件变更 · ${data.changes.length}${data.limited?'（已截取）':''}</b><div class="grow"></div>${a(tree,'浏览此版本')}</div>`;
   for(const f of data.changes)body+=`<details class="panel patch" open><summary><span class="pill">${f.Status}</span> ${h(f.Name)} <span class="diffCount">${diffCount(f.Patch)}</span></summary>${f.Patch?lines(f.Patch,true):'<p>文件过大或无可显示的文本差异。</p>'}</details>`
  }else if(view==='file'){
   body+=`<div class="panel">${rev(data.commit)}<div class="entry">${ico('file')}<span class="grow">${data.file.Size.toLocaleString()} 字节</span>${!data.file.Note?btn('contents',ico('copy')+'复制内容','small'):''}</div>${data.file.Note?'<p class="hint">'+h(data.file.Note)+'</p>':lines(data.file.Text)}</div>`
  }else{
   const listing=`<div class="panel files">${rev(data.commit)}${path?a({...tree,path:parts.slice(0,-1).join('/')},ico('folder')+'..','entry'):''}
    ${data.entries.map(f=>{
     const label=ico(f.Kind==='dir'?'folder':'file',17)+'<span class="truncate">'+h(f.Name)+'</span>'
     const file=f.Kind==='submodule'?'<span class="filename">'+label+' · 子模块</span>':a({...tree,path:[path,f.Name].filter(Boolean).join('/'),view:f.Kind==='dir'?'tree':'file'},label,'filename '+f.Kind)
     return `<div class="file-entry">${file}${f.Change?a({...baseQ,view:'diff',sha:f.Change.Hash},h(f.Change.Subject)||'无标题','filechange truncate')+'<time>'+when(f.Change.Time)+'</time>':'<span class="muted" title="最近 48 次主线提交中未查到变更">—</span>'}</div>`
    }).join('')}</div>`;
   const readme=data.readme?`<article id="readme" class="panel readme"><h3>${ico('book')} README</h3><div class="prose">${data.readme.Note?h(data.readme.Note):md(data.readme.Text)}</div></article>`:'';
   const about=sidebar(m,ref)
   body=atRoot?`<div class="layout"><section>${tools}${listing}${readme}</section>${about}</div>`:tools+listing+readme
  }
 }
 if(!data.branches.length&&view==='tree')body='<div class="layout"><section>'+body+'</section>'+sidebar(m,ref)+'</div>'
 page.innerHTML=head+(view!=='settings'&&view!=='conflicts'&&['attention','error'].includes(data.sync?.Status)?`<aside class="hint caution"><b>${data.sync.Attempts?'GitHub 同步等待重试':'GitHub 同步需要处理'}</b> · ${h(data.sync.Detail)} ${data.sync.Conflicts?a({name:n,view:'conflicts'},'查看冲突'):a({name:n,view:'settings'},'查看同步设置')}</aside>`:'')+body
 if(view==='settings')scheduleSync()
 if($('insights'))insights(seq)
 if($('refs'))$('refs').onchange=e=>go({name:n,ref:e.target.value,view:view==='history'?'history':''})
}
function go(target){if(location.hash===url(target)||(!location.hash&&url(target)==='#'))load();else location.hash=url(target)}
async function load(){
 const id=++seq;q=Object.fromEntries(new URLSearchParams(location.hash.slice(1)));if(modal.open)modal.close()
 const named=!!q.name;
 const params=new URLSearchParams({name:q.name||'',ref:q.ref||'',view:q.view||'',path:q.path||'',sha:q.sha||'',number:q.number||''});
 page.setAttribute('aria-busy','true');
 try{
  const answer=await api(named?'repository?'+params:'repositories');if(id!==seq)return
  data=answer;uid=data.uid;
  $('identity').innerHTML=av('N')+'<b>NAS '+h(uid)+'</b>'
  document.title=(named?q.name:'我的仓库')+' · FnGit Link'
  if(named)detail();else overview()
  document.querySelectorAll('[data-do=edit]').forEach(b=>{b.title='编辑仓库描述';b.setAttribute('aria-label','编辑仓库描述')})
  document.querySelectorAll('[data-do=clone]').forEach(b=>b.title='克隆仓库')
  window.scrollTo(0,0)
  document.querySelectorAll('[data-do=reload]').forEach(b=>{b.title='刷新';b.setAttribute('aria-label','刷新')})
 }catch(e){if(id!==seq)return;page.innerHTML=`<div class="panel empty"><h2>暂时无法打开</h2><p>${h(e.message)}</p>${btn('reload','重试')} ${a({},'返回仓库列表')}</div>`}
 finally{if(id===seq)page.removeAttribute('aria-busy')}
}
document.addEventListener('click',e=>{
 const target=e.target.closest('[data-do]');if(!target||saving)return
 const {do:op,val}=target.dataset
 switch(op){
  case 'location':dataSettings();break
  case 'bandwidth':editBandwidth();break
  case 'slowLink':case 'fullSpeed':modal.querySelector('[name=Rate]').value=op==='slowLink'?160:0;break
 case 'findfile':findFile();break
 case 'ticket':ticketForm(val);break
  case 'editTicket':ticketForm(op);break
  case 'comment':open('添加评论','<label>评论内容<textarea name="Body" rows="7" maxlength="16000" required></textarea></label>',op,'发表评论');break
  case 'state':open(val==='open'?'重新打开':'关闭记录',hidden('State',val)+'<p>'+h(data.ticket.Title)+'</p>',op,'确认');break
  case 'classify':classificationForm();break
 case 'chooseVersion':{
  const [i,choice]=val.split(':')
  open('确认冲突选择',hidden('index',i)+hidden('choice',choice)+'<p>采用'+(choice==='remote'?' GitHub 的版本并更新本地内容':'飞牛的版本，恢复同步后写入 GitHub')+'。请先保留需要的内容。</p>',op,'确认选择',true)
  break
 }
 case 'approve':open('审批当前提交',`<p>确认已审阅本次变更。审批仅对以下两个提交有效。</p><label>审阅意见（可选）<textarea name="Body" maxlength="4000" rows="4"></textarea></label><p>开启审查同步后会向 GitHub 发布署名评论。</p><code>${h(data.headID?.slice(0,12))} → ${h(data.baseID?.slice(0,12))}</code>`,op,'审批通过');break
 case 'protect':open('开启默认分支保护','<p>确认禁止直接推送到 '+h(data.repo.Default)+'。需要其他有读写权限的成员审批 PR 后才能合并。</p>',op,'开启保护');break
 case 'unprotect':open('关闭默认分支保护','<p>确认重新允许直接推送到 '+h(data.repo.Default)+' 和自动同步写入。</p>',op,'关闭保护',true);break
 case 'syncScope':open('修改同步范围',scopeInputs()+hidden('Confirm','yes')+'<p>修改范围不会删除两端已有内容。恢复同步后按新范围处理。</p>',op);break
 case 'merge':open('合并 Pull Request',`<p>将 <b>${h(data.ticket.Head)}</b> 合并到 <b>${h(data.ticket.Base)}</b>。若分支已变化或存在冲突，将停止合并。</p><code>${h(data.headID?.slice(0,12))} → ${h(data.baseID?.slice(0,12))}</code>`,op,'确认合并');break
  case 'storage':storageUsage();break
  case 'leave':open('退出协作',hidden('Confirm',data.role)+'<p>退出后将失去仓库访问权，已有提交和评论会保留。再次加入需要所有者重新授权。</p>',op,'确认退出',true);break
  case 'member':open(val?'修改协作权限':'添加协作者',`<label>飞牛本地账号 UID<input type="text" inputmode="numeric" pattern="[1-9][0-9]{0,9}" name="User" value="${h(val)}" ${val?'readonly':''} required></label><small>请对方在 FnGit Link 右上角查看 NAS 后面的数字。请核实 UID，授权后对方可读取整个仓库。</small><label>仓库权限<select name="Role"><option value="read">只读</option><option value="discuss" ${data.members?.[val]==='discuss'?'selected':''}>讨论 · Issue 与评论</option><option value="write" ${data.members?.[val]==='write'?'selected':''}>读写 · 包括推送与合并</option></select></label>${hidden('Confirm',data.members?.[val]||'none')}`,op);break
  case 'revoke':open('撤销访问权限','<p>将禁止 NAS '+h(val)+' 继续访问此仓库。已克隆的文件会保留。</p>'+hidden('User',val)+hidden('Role','remove')+hidden('Confirm',data.members[val]),'member','撤销权限',true);break
  case 'syncRefresh':refreshSync(true);break
  case 'syncPause':open('暂停同步',hidden('Confirm','yes')+'<p>取消正在运行的任务并暂停定时检查。保留已完成的改动、加密令牌和同步历史。</p>',op,'暂停同步');break
  case 'syncResume':open('恢复同步','<p>使用已保存的凭据立即同步 '+h(data.sync.Repo)+'，之后每 5 分钟检查一次。</p>',op,'恢复并同步');break
  case 'syncEnable':setupSync();break
  case 'syncNow':open('立即同步','<p>与 '+h(data.sync.Repo)+' 进行一次双向同步。</p>',op,'立即同步');break
  case 'syncDisable':open('停止同步',hidden('Confirm','yes')+'<p>取消当前同步，清除保存的令牌。两端已有数据和同步编号将保留。</p>',op,'确认停止',true);break
  case 'editRelease':{
   const r=data.releases[+val]
   open('编辑发布说明',hidden('Tag',r.Tag)+hidden('Confirm',data.releaseHashes[r.Tag])+`<label>版本标题<input name="Title" maxlength="120" value="${h(r.Title)}" required></label><label>发布说明<textarea name="Notes" rows="8" maxlength="4000">${h(r.Notes)}</textarea></label><small>保留标签、提交号与全部附件。</small>`,op)
   break
  }
  case 'upload':$('asset'+val).click();break
  case 'removeFile':{
   const [i,j]=val.split(',')
   open('移除附件',hidden('File',val)+'<p>从此版本移除 '+h(data.releases[i].Assets[j].Name)+'，已下载的副本和 GitHub 端文件将保留。</p>',op,'确认移除',true);break
  }

 case 'search':findRepo();break
 case 'menu':findRepo(true);break
 case 'stats':insights(seq);break
  case 'authors':open('Contributors',data.stats.Contributors.map(p=>'<div class="entry contributor">'+person(p)+'<div class="grow"></div><span>'+p.Commits+' 次提交</span></div>').join('')+'<small>按默认分支的作者统计，最多显示前 100 位。</small>');break
  case 'publish':releaseForm();break
  case 'star':{
   const starred=data.repo.Starred,name=data.repo.Name,id=seq
   saving=true
   api('repository',{Name:name,Action:starred?'unstar':'star'}).then(m=>{
    if(id!==seq)return
    data.repo=m;detail();toast(m.Starred?'已收藏仓库':'已取消收藏')
   }).catch(e=>toast(e.message)).finally(()=>{saving=false})
   break
  }
  case 'readme':$('readme')?.scrollIntoView({behavior:'smooth'});break
 case 'copy':copy(val);break
 case 'contents':copy(data.file.Text);break
 case 'reload':load();break
 case 'create':dialogCreate();break
 case 'close':modal.close();break
 case 'connect':connect();break
  case 'retryDownloads':helperDownloads();break
 case 'offer':{
  const port=$('offer-port')
  if(!port||!port.value||!port.validity.valid){$('err').textContent='请输入有效端口';break}
  try{
   const socket=new WebSocket('ws://127.0.0.1:'+Number(port.value)+'/device')
   socket.onopen=()=>{$('err').textContent='请回到桌面助手确认设备地址。'}
   socket.onerror=()=>{$('err').textContent='请在 Linux 助手中先启动登录，并允许浏览器连接本机。'}
  }catch{$('err').textContent='浏览器无法连接本机，请复制应用地址。'}
  break
 }
 case 'clone':clone();break
 case 'branch':open('新建分支',`<p>从 <b>${h(currentBranch)}</b> 的最新提交创建分支。</p><label>分支名<input name="Branch" maxlength="128" placeholder="feature/demo" required></label>`,'branch','创建分支');break
 case 'edit':open('修改仓库描述',`<label>描述<input name="Description" maxlength="280" value="${h(data.repo.Description)}"></label>`,'edit');break
 case 'archive':case 'restore':open(op==='archive'?'归档仓库':'恢复仓库',`<p>将「${h(val)}」${op==='archive'?'设为只读，阻止新的推送。':'恢复为可读写的私有仓库。'}</p><input type="hidden" name="Name" value="${h(val)}">`,op,'确认');break
 case 'trash':open('移入回收站',`<p>访问将被关闭，仓库内容会保留。</p><label>输入 <b>${h(q.name)}</b> 确认<input name="Confirm" required autocomplete="off"></label>`,'trash','移入回收站',true);break
 }
})
modal.addEventListener('submit',async e=>{
 e.preventDefault()
 const form=e.target,action=form.dataset.action;if(!action||saving)return;
 const values=Object.fromEntries(new FormData(form));if(action==='create'){values.Readme=!!values.Readme;values.Ignore=!!values.Ignore}
 const send=form.querySelector('[type=submit]');saving=send.disabled=true
 try{
  if(await submitExtra(action,values))return
  const result=await api(action==='create'?'repositories':'repository',{Action:action,Name:q.name,...values,...(action==='branch'?{Ref:currentBranch}:{})})
  modal.close();query='';toast(action==='create'?'仓库已创建':'操作已完成')
  go(action==='create'?{name:result.Name,owner:''}:['release','editRelease'].includes(action)?{name:result.Name,view:'releases'}:action==='trash'?{}:{name:result.Name,ref:action==='branch'?values.Branch:''})
 }catch(e){$('err').textContent=e.message}finally{saving=send.disabled=false}
})
window.addEventListener('hashchange',load); load()
})();
