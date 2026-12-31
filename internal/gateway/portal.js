'use strict'
const $=id=>document.getElementById(id),base='/app/fngateway',origin=location.origin
const match=location.hash.match(/^#pair=([0-9]{1,5})\.([A-Z2-7]{26})$/)
if(match){
 history.replaceState(null,'',location.pathname)
 $('main').hidden=$('guide').hidden=$('connection').hidden=true
 $('pair').hidden=false
 const script=document.createElement('script')
 script.src=base+'/pairing.js'
 script.onerror=()=>{$('msg').textContent='加载连接组件失败，请重新连接。'}
 document.body.append(script)
}else{
 let tab='mine',state,busy=false,timer,seq=0
 let pending=location.hash.match(/^#share=([A-Z2-7]{26})$/)
 if(pending)history.replaceState(null,'',location.pathname)
 const el=(tag,text,cls)=>{const v=document.createElement(tag);if(text!=null)v.textContent=text;if(cls)v.className=cls;return v}
 function icon(name){
  const ns='http://www.w3.org/2000/svg',svg=document.createElementNS(ns,'svg'),use=document.createElementNS(ns,'use')
  use.setAttribute('href','#'+name);svg.append(use);return svg
 }
 function button(label,action,cls){const b=el('button',label,cls);b.type='button';b.onclick=action;return b}
 function note(message){$('notice').hidden=!message;$('notice').textContent=message}
 function toast(message){$('toast').textContent=message;$('toast').hidden=false;clearTimeout(timer);timer=setTimeout(()=>$('toast').hidden=true,3000)}
 async function api(path,body,timeoutMs){
  const controller=new AbortController(),timeout=setTimeout(()=>controller.abort(),timeoutMs||12000)
  try{
   const res=await fetch(base+'/v1/'+path,{method:body?'POST':'GET',body:body?JSON.stringify(body):undefined,headers:body?{'Content-Type':'application/json','X-FnGit-Origin':origin}:{},credentials:'same-origin',mode:'same-origin',cache:'no-store',redirect:'error',signal:controller.signal})
   const json=await res.json().catch(()=>null)
   if(!res.ok||!json)throw Error(json?.error||'登录可能已失效，请从飞牛桌面重新打开应用。')
   return json
  }catch(e){throw Error(e.name==='AbortError'?'请求超时，请刷新并核对操作结果。':e instanceof TypeError?'无法连接飞牛，请稍后刷新。':e.message)}
  finally{clearTimeout(timeout)}
 }
 function dialog(title,...children){
  $('caption').textContent=title
  $('body').replaceChildren(...children)
  if(!$('modal').open)$('modal').showModal()
 }
 $('close').onclick=()=>$('modal').close()
 function copyField(name,value){
  const block=el('div'),wrap=el('div',null,'link'),input=el('input')
  input.readOnly=true;input.value=value;input.setAttribute('aria-label',name);input.onclick=()=>input.select()
  const btn=button('复制',async()=>{
   try{await navigator.clipboard.writeText(value)}
   catch{input.focus();input.select();if(!document.execCommand('copy')){btn.textContent='请手动复制';return}}
   btn.textContent='已复制';setTimeout(()=>{btn.textContent='复制';btn.prepend(icon('copy'))},1600)
  })
  btn.prepend(icon('copy'));wrap.append(input,btn);block.append(el('strong',name),wrap)
  return block
 }
 function links(p){
  if(p.TCP){
   dialog(p.Name,el('p','在访问电脑上登录 Windows 版 Fn统一网关，找到这条连接后点「映射端口」。'),
    el('p','例如填入空闲端口 13000，再用对应的程序连接 127.0.0.1:13000。只有这台电脑可以访问该本机地址。'),
    button('连接 Windows',guide,'primary'))
   return
  }
  const port=state.ClientPort,root='http://127.0.0.1:'+port+'/f/'+p.ID
  dialog(p.Name,el('p','在访问电脑上登录 Windows 版 Fn统一网关，然后在浏览器打开以下地址。'),
   copyField('网页地址','http://'+p.ID.toLowerCase()+'.localhost:'+port+'/'),
   copyField('程序调用地址',root),
   el('p','使用自定义网关端口时，请以 Windows 端显示的地址为准。要分享给其他账号，请使用「分享」功能。'))
 }
 $('account').onclick=()=>{
  if(!state)return
  dialog('当前飞牛账号',el('p',state.Username+' · 只显示你创建或收到的连接。'),copyField('分享收件号','#'+state.UID),
   el('p','让对方在分享时填入你的飞牛账号名或收件号。此号码不能用于登录。'))
 }
 function share(p){
  const form=el('form',null,'link'),input=el('input'),error=el('div','','rate-error')
  input.id='recipient';input.placeholder='飞牛登录名或 #UID';input.maxLength=100;input.required=true
  input.setAttribute('aria-label','接收账号')
  const ttl=el('select'),hours=el('input'),duration=el('label','有效期')
  ttl.id='ttl'
  for(const [label,value] of [['长期有效',0],['1 小时',3600],['1 天',86400],['7 天',604800],['自定义小时数',-1]])ttl.add(new Option(label,value))
  hours.type='number';hours.min=1;hours.max=8760;hours.value=24;hours.hidden=true;hours.setAttribute('aria-label','有效小时数')
  ttl.onchange=()=>{hours.hidden=ttl.value!=='-1'}
  duration.append(ttl,hours)
  const submit=el('button','确认分享','primary')
  form.append(input,submit)
  form.onsubmit=async e=>{
   e.preventDefault()
   if(!input.value.trim())return
   submit.disabled=true
   try{
    const seconds=ttl.value==='-1'?Number(hours.value)*3600:Number(ttl.value)
    if(ttl.value==='-1'&&(!hours.checkValidity()||seconds<3600))throw Error('请填写 1 至 8760 之间的整小时数')
    await api('share',{Action:'share',ID:p.ID,Recipient:input.value.trim(),TTL:seconds})
    if(form.isConnected)$('modal').close()
    await refresh()
    toast('已分享，可在「我分享的」中撤销')
   }catch(e){error.textContent=e.message}
   finally{submit.disabled=false}
  }
  dialog('分享「'+p.Name+'」',el('p','接收人可以使用整个端口，不能修改、删除或再次分享这条规则。服务内部的操作权限由服务本身决定。'),
   duration,el('strong','接收账号'),form,el('p','请对方先打开一次网关。在右上角点击账号可以查看收件号。'),error)
  input.focus()
 }
 function revoke(v){
  const error=el('div','','rate-error')
  const confirm=button('确认撤销',async()=>{
   confirm.disabled=true
   try{
    await api('share',{Action:'revoke',ID:v.ID})
    if(error.isConnected)$('modal').close()
    await refresh()
    toast('已撤销分享')
   }catch(e){error.textContent=e.message}
   finally{confirm.disabled=false}
  },'danger')
  dialog('撤销分享',el('p','撤销「'+v.Name+'」对 '+v.Recipient+' 的授权？此账号通过该分享建立的连接会立即断开。'),confirm,error)
 }
 function guide(){
  const content=el('div','正在读取客户端更新信息…','client-download')
  dialog('Windows 客户端',content)
  let st=null,refs=null,timer=null,pollBusy=false,lastHistory=''
  function stop(){if(timer){clearInterval(timer);timer=null}}
  function fail(message){if(refs){refs.err.hidden=false;refs.err.textContent=message}else content.textContent=message}
  function amount2(n){return amount(Number(n)||0)}
  function ago(unix){
   if(!unix)return '尚未检查'
   const s=Math.max(0,Math.floor(Date.now()/1000-unix))
   return s<45?'刚刚':s<3600?Math.floor(s/60)+' 分钟前':s<86400?Math.floor(s/3600)+' 小时前':new Date(unix*1000).toLocaleString('zh-CN',{hour12:false})
  }
  function link(label,href,cls){
   const a=el('a',label,cls);a.href=href;a.target='_blank';a.rel='noopener noreferrer';return a
  }
  function kv(name,value,mono){
   const row=el('div',null,'dl-kv')
   row.append(el('span',name),mono?el('code',value):el('span',value))
   return row
  }
  function build(){
   refs={}
   content.className='client-download';content.replaceChildren()
   const card=el('section',null,'dl-card')
   const top=el('div',null,'dl-top')
   const info=el('div',null,'dl-info')
   info.append(el('strong','Fn统一网关'),el('small','Windows 10 / 11 · 64 位'))
   refs.badge=el('span','最新稳定版','dl-badge')
   top.append(info,refs.badge)
   refs.version=el('strong','V—','dl-version')
   refs.meta=el('span','','dl-meta')
   const ver=el('div',null,'dl-ver');ver.append(refs.version,refs.meta)
   const acts=el('div',null,'dl-actions')
   refs.gh=link('GitHub 直连下载 ↗','','primary');refs.gh.hidden=true
   refs.nas=link('飞牛备用下载','','');refs.nas.hidden=true
   acts.append(refs.gh,refs.nas)
   card.append(top,ver,acts,el('p','外网优先使用 GitHub 直连，不占用 NAS 上行带宽；无法访问 GitHub 时，可改用飞牛备用下载。','dl-hint'))
   content.append(card)
   refs.pending=el('section',null,'dl-notice');refs.pending.hidden=true
   refs.pendingTitle=el('strong',null,'dl-notice-title')
   refs.pendingText=el('p','','dl-notice-text')
   refs.pendingBtns=el('div',null,'dl-actions')
   refs.pending.append(refs.pendingTitle,refs.pendingText,refs.pendingBtns)
   content.append(refs.pending)
   refs.blocked=el('p','','dl-warn');refs.blocked.hidden=true;content.append(refs.blocked)
   refs.err=el('p','','dl-error');refs.err.hidden=true;content.append(refs.err)
   refs.notes=el('section',null,'dl-notes')
   refs.notes.append(el('h2','本次更新'))
   refs.notesList=el('ul',null,'dl-list');refs.notes.append(refs.notesList)
   content.append(refs.notes)
   refs.histNode=document.createElement('details');refs.histNode.className='dl-details'
   refs.histNode.append(el('summary','历史版本'))
   refs.histBody=el('div',null,'dl-history');refs.histNode.append(refs.histBody)
   content.append(refs.histNode)
   const sig=document.createElement('details');sig.className='dl-details';sig.append(el('summary','文件校验信息'))
   refs.sigBody=el('div',null,'dl-hash');sig.append(refs.sigBody);content.append(sig)
   refs.last=el('span','','dl-last')
   refs.check=button('↻ 检查更新',()=>doCheck())
   const foot=el('div',null,'dl-foot');foot.append(refs.last,refs.check)
   content.append(foot)
   refs.admin=document.createElement('details');refs.admin.className='dl-details';refs.admin.hidden=true
   refs.admin.append(el('summary','订阅设置（仅安装账号）'))
   const setBody=el('div',null,'dl-settings')
   const opt=(label,key)=>{
    const l=el('label',null,'dl-opt'),c=document.createElement('input');c.type='checkbox'
    c.onchange=async()=>{
     c.disabled=true
     try{st=await api('desktop/settings',{[key]:c.checked});lastHistory='';paint();toast('更新设置已保存')}
     catch(e){fail(e.message);await load()}
     finally{c.disabled=false}
    }
    l.append(c,el('span',label))
    if(key==='AutoCheck')refs.autoCheck=c;else refs.autoDownload=c
    return l
   }
   setBody.append(opt('自动检查更新（约每 30 分钟）','AutoCheck'),opt('发现兼容新版后自动缓存到飞牛','AutoDownload'))
   refs.admin.append(setBody);content.append(refs.admin)
   $('modal').addEventListener('close',()=>stop(),{once:true})
   timer=setInterval(async()=>{
    if(!$('modal').open){stop();return}
    if(pollBusy||document.hidden||!st)return
    pollBusy=true
    try{const d=await api('desktop',null,20000);st=d;paint()}catch(e){}finally{pollBusy=false}
   },4000)
  }
  function paint(){
   if(!st||!refs)return
   const rec=st.Recommended||{},hasRec=!!rec.Version
   refs.version.textContent='V'+(rec.Version||'—')
   refs.meta.textContent=hasRec?(amount2(rec.Size)+'  ·  '+(rec.Source==='cache'?'飞牛已缓存并校验':'内置于飞牛安装包')):''
   if(st.UpdateAvailable&&st.LatestCompatible){refs.badge.textContent='当前可用版本';refs.badge.className='dl-badge new'}
   else if(st.LatestVersion&&st.LatestCompatible===false){refs.badge.textContent='兼容版本';refs.badge.className='dl-badge'}
   else if(rec.Source==='builtin'&&!st.UpdateAvailable){refs.badge.textContent='内置基础版';refs.badge.className='dl-badge'}
   else if(!st.UpdateAvailable){refs.badge.textContent='最新稳定版';refs.badge.className='dl-badge'}
   else{refs.badge.textContent='当前可用版本';refs.badge.className='dl-badge'}
   const gh=rec.GitHubURL||''
   refs.gh.hidden=!gh;if(gh)refs.gh.href=gh
   refs.nas.hidden=!rec.Name
   if(rec.Name){refs.nas.href=base+'/v1/helpers/'+encodeURIComponent(rec.Name);refs.nas.download=rec.Name}
   refs.nas.className=gh?'':'primary'
   if(gh)refs.gh.className='primary'
   const pending=st.UpdateAvailable&&st.PendingVersion?st.PendingVersion:''
   if(pending){
    refs.pending.hidden=false
    const busyDown=st.Downloading&&st.DownloadVersion===pending
    refs.pendingTitle.textContent=busyDown?('正在缓存新版本 V'+pending+'…'):('发现新版本 V'+pending+(st.AutoDownload?'，等待自动缓存':'，尚未缓存到飞牛'))
    let text=''
    if(busyDown)text='已下载 '+amount2(st.Downloaded)+' / '+amount2(st.DownloadSize||st.LatestSize)
    else if(st.Checking)text='正在检查更新…'
    else if(st.AutoDownload)text='缓存并校验完成后，本页面会自动切换到新版本。'
    else text='已关闭自动缓存。可先使用 GitHub 直连下载；安装管理账号可缓存到飞牛后提供本地备用。'
    refs.pendingText.textContent=text
    refs.pendingBtns.replaceChildren()
    if(st.LatestGitHubURL)refs.pendingBtns.append(link('GitHub 直连下载 V'+st.LatestVersion+' ↗',st.LatestGitHubURL,''))
    if(st.Admin&&!st.AutoDownload&&!busyDown){
     const b=button('缓存到飞牛',async()=>{
      b.disabled=true
      try{st=await api('desktop/download',{Version:pending},20000);lastHistory='';paint();await load()}
      catch(e){fail(e.message)}
      finally{b.disabled=false}
     },st.Checking?'':'primary')
     refs.pendingBtns.append(b)
    }
   }else refs.pending.hidden=true
   let warn=''
   if(st.LatestVersion&&st.LatestCompatible===false)warn='最新版 V'+st.LatestVersion+(st.Requirement?'：'+st.Requirement:'')+'。已提供兼容版本 V'+(rec.Version||'—')+'。'
   else if(!hasRec)warn=st.Requirement||'暂时没有可用的 Windows 客户端安装包。'
   refs.blocked.hidden=!warn;refs.blocked.textContent=warn
   refs.err.hidden=!st.LastError;refs.err.textContent=st.LastError?'更新检查：'+st.LastError:''
   const noteText=(pending&&st.LatestNotes)?st.LatestNotes:(rec.Notes||'')
   const lines=noteText.split(/\r?\n/).map(s=>s.trim()).filter(Boolean)
   refs.notes.hidden=!lines.length
   if(lines.length)refs.notesList.replaceChildren(...lines.map(t=>el('li',t)))
   const hs=JSON.stringify((st.History||[]).map(v=>[v.Version,v.Source,v.Size,v.Name,v.GitHubURL,v.Builtin,v.Compatible]))
   if(hs!==lastHistory){lastHistory=hs;rebuildHistory()}
   refs.sigBody.replaceChildren()
   if(hasRec){
    refs.sigBody.append(kv('推荐版本','V'+rec.Version+' · '+(rec.Source==='cache'?'飞牛缓存':'内置基础包')),kv('文件名',rec.Name||'—'),kv('大小',amount2(rec.Size)),kv('SHA-256',rec.SHA256||'—',true),kv('签名校验',st.SignatureNote||'—'))
   }
   refs.last.textContent=st.Checking?'正在检查更新…':(st.LastCheck?'上次检查 '+ago(st.LastCheck):'尚未检查')
   refs.check.hidden=!st.Admin;refs.check.disabled=!!st.Checking
   refs.admin.hidden=!st.Admin
   if(st.Admin){refs.autoCheck.checked=!!st.AutoCheck;refs.autoDownload.checked=!!st.AutoDownload}
  }
  function rebuildHistory(){
   if(!refs)return
   refs.histBody.replaceChildren()
   const list=st.History||[]
   if(!list.length){refs.histBody.append(el('p','暂无历史版本'));return}
   for(const v of list){
    const row=el('div',null,'dl-history-row')
    const name=el('div',null,'dl-history-name')
    name.append(el('strong','V'+v.Version),el('span',v.Builtin?'内置基础包':'飞牛缓存版','dl-tag'),el('small',amount2(v.Size)))
    const links=el('div',null,'dl-history-links')
    if(v.Compatible!==false&&v.Name){const a=link('飞牛下载',base+'/v1/helpers/'+encodeURIComponent(v.Name),'');a.download=v.Name;a.target='';links.append(a)}
    if(v.GitHubURL)links.append(link('GitHub ↗',v.GitHubURL,''))
    row.append(name,links);refs.histBody.append(row)
   }
   refs.histBody.append(el('small','保留最近两个已验证的飞牛缓存版本与内置基础包。仅展示与当前飞牛端兼容的版本。'))
  }
  async function load(){
   try{
    const d=await api('desktop',null,20000)
    st=d;refs.err.hidden=true
    if(!st.Recommended||!st.Recommended.Version){
     if(st.LatestCompatible&&st.LatestVersion&&st.LatestGitHubURL){
      st.UpdateAvailable=true;st.PendingVersion=st.LatestVersion
     }
    }
    paint()
   }catch(e){fail(e.message||'无法读取客户端更新信息')}
  }
  async function doCheck(){
   if(!refs||refs.check.disabled)return
   refs.check.disabled=true;refs.last.textContent='正在检查更新…'
   try{st=await api('desktop/check',{},25000);lastHistory='';paint();await load();toast('已检查更新')}
   catch(e){fail(e.message||'检查更新失败')}
   finally{if(refs)refs.check.disabled=false}
  }
  build();load()
 }
 $('help').onclick=$('guide').onclick=guide
 $('bandwidth').onclick=()=>{
  const input=el('input'),form=el('div',null,'rate-form'),error=el('div','','rate-error')
  input.value=String(state.Rate);input.inputMode='numeric';input.maxLength=7
  input.id='rate';input.setAttribute('aria-label','每秒千字节上限')
  const save=button('保存',async()=>{
   const rate=Number(input.value)
   if(!/^[0-9]+$/.test(input.value)||rate!==0&&(rate<16||rate>1048576)){
    error.textContent='请输入 0 或 16 至 1048576 之间的整数。';return
   }
   save.disabled=true
   try{
    const data=await api('bandwidth',{Rate:rate})
    if(form.isConnected)$('modal').close()
    apply({...state,Rate:data.rate})
    toast(data.rate?'已更新网关共享限速':'已取消网关共享限速')
    refresh()
   }catch(e){error.textContent=e.message}
   finally{save.disabled=false}
  },'primary')
  save.id='saveRate'
  const preset=button('2 Mbps 建议值',()=>{input.value='160';input.focus()})
  preset.id='presetRate'
  form.append(input,el('span','KiB/s'),preset,button('不限速',()=>{input.value='0'}),save)
  dialog('网关共享限速',el('p','所有账号的普通 HTTP 大响应、TCP 与 WebSocket 上行共用上限。每次响应的前 32 KiB 和事件流优先传输。'),
   el('p','例如，上行带宽为 2 Mbps 时可先试 160 KiB/s。填 0 表示不限速。不会改变其他飞牛应用的设置。'),form,error)
 }
 const expires=v=>v?'至 '+new Date(v*1000).toLocaleString('zh-CN',{hour12:false}):'长期有效'
 function amount(n){
  let u=0
  while(n>=1024&&u<4){n/=1024;u++}
  return Number(n.toFixed(1))+' '+['B','KiB','MiB','GiB','TiB'][u]
 }
 function health(p){
  if(p.Enabled===false||p.Info?.Reach==='paused')return ['已暂停','']
  if(p.Info?.Reach==='offline')return ['电脑离线或已暂停','']
  const v=p.Info?.Reach
  if(v==='tcp')return ['端口可达','ok']
  if(v?.startsWith('HTTP '))return [v,Number(v.slice(5))>=500?'warn':'ok']
  if(v==='down')return ['未响应','warn']
  return [v==='checking'?'检查中':v==='unknown'?'状态未知':'已发布','']
 }
 function metrics(p){
  const stats=el('div',null,'stats'),u=p.Info?.Usage
  if(u){
   for(const [label,val] of [['发出 / 秒',amount(u.SendSpeed)],['收到 / 秒',amount(u.ReceiveSpeed)],['当前连接',u.Active],['今日发出',amount(u.Sent)],['今日收到',amount(u.Received)],['今日访问',u.Requests]]){
    const cell=el('div',label);cell.append(el('strong',val));stats.append(cell)
   }
   stats.append(el('small',u.Last?'最近访问  '+new Date(u.Last*1000).toLocaleString():'尚无访问记录'))
  }
  const stamp=p.Info?.Checked
  stats.append(el('small',health(p)[0]+(stamp&&p.Enabled!==false?'  ·  检查于 '+new Date(stamp*1000).toLocaleTimeString():'')))
  return stats
 }
 function details(p,mine){
  const form=el('form',null,'rule-edit'),error=el('div','','rate-error'),info=p.Info||{}
  const name=el('input'),rate=el('input'),pin=el('input'),submit=el('button','保存设置','primary')
  if(mine){
   const title=el('label','连接名称'),cap=el('label','独立限速（KiB/s）')
   name.value=p.Name;name.id='ruleName';name.required=true;name.maxLength=48
   rate.id='ruleRate';rate.type='number';rate.min=0;rate.max=1048576;rate.value=info.Limit||0;rate.required=true
   title.append(name);cap.append(rate)
   form.append(title,cap,el('small','填 0 取消独立限速，最小 16。所有访问者共用额度，收发方向单独计算。'))
  }else form.append(el('small','由 '+p.SharedBy+' 分享，'+expires(info.Expires)+'。仅可调整自己的置顶偏好。'))
  const prefer=el('label','在我的列表中置顶','prefer')
  pin.type='checkbox';pin.id='pinRule';pin.checked=!!info.Pinned;prefer.prepend(pin)
  form.append(prefer,submit)
  form.onsubmit=async e=>{
   e.preventDefault()
   const data={Action:'settings',ID:p.ID}
   if(pin.checked!==!!info.Pinned)data.Pin=pin.checked
   if(mine){
    if(!name.value.trim()){error.textContent='请填写连接名称';return}
    if(name.value.trim()!==p.Name)data.Name=name.value.trim()
    if(+rate.value!==0&&+rate.value<16){error.textContent='请填写 0 或不小于 16 的整数';return}
    if(+rate.value!==(info.Limit||0))data.Limit=+rate.value
   }
   if(Object.keys(data).length===2){$('modal').close();return}
   submit.disabled=true
   try{await api('share',data);if(form.isConnected)$('modal').close();await refresh();toast('连接设置已更新')}
   catch(e){error.textContent=e.message}
   finally{submit.disabled=false}
  }
  const stats=metrics(p)
  dialog(p.Name,stats,form,error)
  if(mine&&p.NAS){
   const count=state.Outgoing.filter(v=>v.Source===p.ID).length
   const remove=button('移除连接',()=>{
    dialog('移除「'+p.Name+'」',el('p','原地址和 '+count+' 条分享将失效，正在使用的连接会断开。本机服务将继续运行。'),
     button('确认移除',()=>{$('modal').close();change({Action:'remove',ID:p.ID},'已移除转发')},'danger'))
   },'danger')
   $('body').append(remove)
  }
  let reading=false
  const poll=setInterval(async()=>{
   if(!$('modal').open||!stats.isConnected){clearInterval(poll);return}
   if(reading||document.hidden)return
   reading=true
   try{
    const data=await api('ports?inspect=1')
    const current=[...data.Ports,...data.Computers,...data.Received,...(data.Inactive||[])].find(v=>v.ID===p.ID)
    if(!current||data.UID!==state.UID){clearInterval(poll);submit.disabled=true;error.textContent='连接已变化，请关闭后刷新';return}
    stats.replaceChildren(...metrics(current).childNodes)
   }catch{stats.textContent='暂时无法刷新统计'}
   finally{reading=false}
  },4000)
 }
 function row(p){
  const sent=tab==='sent',mine=tab==='mine',nas=!!p.NAS
  const card=el('article',null,'row'+(nas||sent?'':' computer')),glyph=el('span',null,'glyph')
  glyph.append(icon(sent?'send':nas?'server':'pc'))
  const summary=el('div',null,'summary'),line=el('div',p.Name,'name')
  let info
  if(sent)info='接收人  '+p.Recipient+'  ·  #'+p.User+'   ·   仅使用   ·   '+expires(p.Expires)
  else{
   const [status,tone]=health(p)
   if(p.Info?.Pinned)line.prepend(el('span','★','pinned'))
   line.append(el('span',status,'pill '+tone))
   const source=nas?'飞牛':'电脑'
   const from=mine?(nas?'127.0.0.1:'+p.Port:p.Device||'在线设备'):'来自 '+p.SharedBy
   info=(p.TCP?'TCP':'HTTP')+'  ·  '+source+'  ·  '+from
   if(!mine)info+='  ·  仅使用  ·  '+expires(p.Info?.Expires)
   if(mine){
    if(p.Info?.Limit)info+='  ·  '+p.Info.Limit+' KiB/s'
    const shared=state.Outgoing.filter(x=>x.Source===p.ID).length
    if(shared)info+='  ·  已分享给 '+shared+' 人'
   }
  }
  summary.append(line,el('p',info))
  const ops=el('div',null,'actions')
  if(sent)ops.append(button('撤销分享',()=>revoke(p),'danger'))
  else{
   if(!['offline','paused'].includes(p.Info?.Reach)||mine)ops.append(button(p.TCP?'如何访问':'查看地址',()=>links(p),'links'))
   if(mine){
    const send=button('分享',()=>share(p));send.prepend(icon('send'));ops.append(send)
    if(nas){
     ops.append(button(p.Enabled?'暂停':'恢复',()=>change({Action:'toggle',ID:p.ID,Enabled:!p.Enabled},p.Enabled?'已暂停，保留原连接':'已恢复原连接')))
    }
   }
   const more=button('···',()=>details(p,mine),'more')
   more.title='连接详情与设置';more.setAttribute('aria-label',more.title);ops.append(more)
  }
  card.append(glyph,summary,ops)
  return card
 }
 function render(){
  if(!state)return
  const lists={mine:[...state.Ports.map(p=>({...p,NAS:true})),...state.Computers],received:[...state.Received,...(state.Inactive||[])],sent:state.Outgoing}
  $('publish').hidden=tab!=='mine'
  $('bandwidth').hidden=!state.Admin
  $('bandwidth').title='共享限速 · '+(state.Rate?state.Rate+' KiB/s':'未开启')
  $('username').textContent=state.Username
  $('avatar').textContent=Array.from(state.Username)[0].toUpperCase()
  $('account').title=state.Username+' · #'+state.UID
  $('devices').textContent=state.Devices+' 台电脑已连接 · '+(state.Version||'0.2.0')
  for(const btn of $('tabs').children){
   const k=btn.dataset.tab
   btn.setAttribute('aria-pressed',String(k===tab))
   btn.querySelector('span').textContent=String(lists[k].length)
  }
  const q=$('search').value.trim().toLowerCase()
  const items=lists[tab].filter(v=>[v.Name,v.Device,v.Port,v.Recipient,v.SharedBy,v.TCP?'TCP':'HTTP'].join(' ').toLowerCase().includes(q))
  items.sort((a,b)=>Number(!!b.Info?.Pinned)-Number(!!a.Info?.Pinned))
  $('list').replaceChildren(...items.map(row))
  $('empty').hidden=items.length>0
  if(q){$('emptyTitle').textContent='没有匹配的连接';$('emptyText').textContent='换个关键词，或清空搜索。';return}
  $('emptyTitle').textContent={mine:'还没有连接',sent:'还没有分享记录',received:'暂时没有可用的分享'}[tab]
  $('emptyText').textContent={mine:'填写飞牛本机端口，或在 Windows 客户端添加电脑端口。',sent:'在「我的连接」里点分享，即可授权给指定的飞牛账号。',received:'对方需要先分享并保持服务在线。点击右上角账号查看收件号。'}[tab]
 }
 function apply(data){
  $('connection').textContent='已连接飞牛';$('connection').className='ok'
  data.Computers.sort((a,b)=>a.ID.localeCompare(b.ID))
  const changed=JSON.stringify(data)!==JSON.stringify(state)
  state=data
  if(changed)render()
  if(pending){
   const p=[...data.Ports,...data.Computers].find(p=>p.ID===pending[1])
   pending=null
   if(p)share(p);else toast('该连接不在当前账号中，或提供端未上线')
  }
 }
 async function refresh(manual=false){
  if(busy)return
  const id=++seq
  try{const data=await api('ports?inspect=1');if(id!==seq)return;apply(data);note('');if(manual)toast('服务列表已刷新')}
  catch(e){if(id!==seq)return;$('connection').textContent='连接中断';$('connection').className='';note(e.message)}
 }
 async function change(body,message){
  if(busy)return
  busy=true;seq++;$('create').disabled=true
  try{
   const data=await api('ports',body)
   apply(data);note('');if(body.Action!=='add')toast(message)
   if(body.Action==='add'){$('form').reset();tab='mine';preview();render();links(data.Ports.find(p=>p.Port===body.Port))}
  }catch(e){note(e.message)}
  finally{busy=false;preview()}
 }
 function preview(){
  const raw=$('port').value.trim().replaceAll('：',':')
  const m=raw.match(/^([0-9]{1,5})(?:\s*:\s*([0-9]{1,5}))?$/)||raw.match(/^(?:http:\/\/)?(?:127\.0\.0\.1|localhost):([0-9]{1,5})(?:\/v1)?\/?$/i)
  const port=Number(m?.[1]),tcp=$('type').value==='tcp'
  let error=''
  if(!m)error='请填写端口、Docker 映射或本机地址。'
  else if(!port||port>65535)error=(m[2]?'左侧宿主机':'本机')+'端口应在 1 至 65535 之间。'
  else if(m[2]&&(!+m[2]||+m[2]>65535))error='右侧容器端口应在 1 至 65535 之间。'
  else if([5666,5667,19560].includes(port))error='请避开飞牛管理和网关端口。'
  $('hint').className='hint'+(!raw?'':error?' danger':' active')
  $('hint').textContent=!raw?'Docker 映射 8080:80 使用左侧端口 8080，也可直接粘贴。':error||
   '将转发 127.0.0.1:'+port+(m[2]?'，采用左侧宿主机端口。':'。')+(tcp?'访问电脑需要映射本机端口。':'访问电脑可以直接打开网页。')
  $('create').disabled=busy||!!error
  return error?0:port
 }
 $('type').onchange=$('port').oninput=preview
 preview()
 $('form').onsubmit=e=>{
  e.preventDefault()
  const port=preview()
  if(!port){$('port').focus();return}
  change({Action:'add',Port:port,Name:$('name').value.trim(),TCP:$('type').value==='tcp'},'已添加转发')
 }
 $('search').oninput=render
 for(const b of $('tabs').children)b.onclick=()=>{tab=b.dataset.tab;render()}
 $('reload').onclick=()=>refresh(true)
 setInterval(()=>{if(!document.hidden&&!$('modal').open)refresh()},8000)
 document.addEventListener('visibilitychange',()=>{if(!document.hidden)refresh()})
 refresh()
}