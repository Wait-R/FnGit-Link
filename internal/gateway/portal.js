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
 async function api(path,body){
  const controller=new AbortController(),timeout=setTimeout(()=>controller.abort(),12000)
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
  const submit=el('button','确认分享','primary')
  form.append(input,submit)
  form.onsubmit=async e=>{
   e.preventDefault()
   if(!input.value.trim())return
   submit.disabled=true
   try{
    await api('share',{Action:'share',ID:p.ID,Recipient:input.value.trim()})
    if(form.isConnected)$('modal').close()
    await refresh()
    toast('已分享，可在「我分享的」中撤销')
   }catch(e){error.textContent=e.message}
   finally{submit.disabled=false}
  }
  dialog('分享「'+p.Name+'」',el('p','接收人可以使用整个端口，不能修改、删除或再次分享这条规则。服务内部的操作权限由服务本身决定。'),
   el('strong','接收账号'),form,el('p','请对方先打开一次网关。在右上角点击账号可以查看收件号。'),error)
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
 async function guide(){
  const files=el('div','正在读取安装包信息…','download')
  dialog('连接 Windows',el('p','1. 在要访问或提供服务的电脑上运行 Windows 版 Fn统一网关。'),files,
   el('p','2. 输入 FN Connect 入口并登录同一账号，或复制下方已经连接的应用地址。外网请使用 HTTPS。'),
   copyField('当前应用地址',origin+base+'/'),
   el('p','3. 打开「端口转发」，使用已收到的连接，或发布这台电脑上的端口。提供服务的电脑需在线，飞牛本机服务无需保持此页面打开。'))
  try{
   const info=await api('helpers'),pkg=info.Packages.find(v=>v.Platform==='windows-x64')
   if(!pkg||!/^FnGateway-[.0-9-]+-windows-x64\.exe$/.test(pkg.Name))throw Error('未找到 Windows 版客户端')
   const a=el('a','下载 Windows x64 · '+info.Version,'primary')
   a.href=base+'/v1/helpers/'+encodeURIComponent(pkg.Name);a.download=pkg.Name
   files.replaceChildren(a,el('p','SHA-256  '+pkg.SHA256))
  }catch(e){files.textContent=e.message}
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
  dialog('网关共享限速',el('p','此应用所有账号的普通 HTTP 大响应共用上限。每次响应的前 32 KiB 和事件流优先传输。'),
   el('p','例如，上行带宽为 2 Mbps 时可先试 160 KiB/s。填 0 表示不限速。不会改变其他飞牛应用的设置。'),form,error)
 }
 function row(p){
  const sent=tab==='sent',mine=tab==='mine',nas=!!p.NAS
  const card=el('article',null,'row'+(nas||sent?'':' computer')),glyph=el('span',null,'glyph')
  glyph.append(icon(sent?'send':nas?'server':'pc'))
  const summary=el('div',null,'summary'),line=el('div',p.Name,'name')
  let info
  if(sent)info='接收人  '+p.Recipient+'  ·  #'+p.User+'   ·   仅使用'
  else{
   const enabled=p.Enabled!==false
   line.append(el('span',!mine?'仅使用':enabled?'已发布':'已暂停','pill'+(enabled?' ok':'')))
   const source=nas?'飞牛':'电脑'
   const from=mine?(nas?'127.0.0.1:'+p.Port:p.Device||'在线设备'):'来自 '+p.SharedBy
   info=(p.TCP?'TCP':'HTTP')+'  ·  '+source+'  ·  '+from
   if(mine){
    const shared=state.Outgoing.filter(x=>x.Source===p.ID).length
    if(shared)info+='  ·  已分享给 '+shared+' 人'
   }
  }
  summary.append(line,el('p',info))
  const ops=el('div',null,'actions')
  if(sent)ops.append(button('撤销分享',()=>revoke(p),'danger'))
  else{
   ops.append(button(p.TCP?'如何访问':'查看地址',()=>links(p),'links'))
   if(mine){
    const send=button('分享',()=>share(p));send.prepend(icon('send'));ops.append(send)
    if(nas){
     ops.append(button(p.Enabled?'暂停':'恢复',()=>change({Action:'toggle',ID:p.ID,Enabled:!p.Enabled},p.Enabled?'已暂停，保留原连接':'已恢复原连接')))
     const more=button('···',()=>dialog('管理「'+p.Name+'」',
      el('p','飞牛本机端口 '+p.Port+'  ·  '+p.Requests+' 次连接  ·  '+p.Active+' 个处理中'),
      el('p','移除会使原地址和所有分享失效，不会停止本机服务。'),
      button('确认移除',()=>{$('modal').close();change({Action:'remove',ID:p.ID},'已移除转发')},'danger')),'more')
     more.title='管理或移除';more.setAttribute('aria-label',more.title);ops.append(more)
    }
   }
  }
  card.append(glyph,summary,ops)
  return card
 }
 function render(){
  if(!state)return
  const lists={mine:[...state.Ports.map(p=>({...p,NAS:true})),...state.Computers],received:state.Received,sent:state.Outgoing}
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
  $('list').replaceChildren(...lists[tab].map(row))
  $('empty').hidden=lists[tab].length>0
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
  try{const data=await api('ports');if(id!==seq)return;apply(data);note('');if(manual)toast('服务列表已刷新')}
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
  finally{busy=false;$('create').disabled=false}
 }
 function preview(){
  const raw=$('port').value.trim().replaceAll('：',':')
  const m=raw.match(/^([0-9]{1,5})(?:\s*:\s*([0-9]{1,5}))?$/)
  const valid=m&&m.slice(1).every(n=>n===undefined||(+n>0&&+n<=65535))
  const tcp=$('type').value==='tcp'
  $('hint').className=raw&&valid?'hint active':'hint'
  $('hint').textContent=!raw?'Docker 端口填左边的数字，例如 8080:80 填 8080，也可直接粘贴。':
   valid?'将转发 127.0.0.1:'+Number(m[1])+(m[2]?'，采用左侧宿主机端口。':'。')+(tcp?'访问电脑需要映射本机端口。':'访问电脑可以直接打开网页。'):'请填写有效的端口或 Docker 映射。'
  return valid?Number(m[1]):0
 }
 $('type').onchange=$('port').oninput=preview
 preview()
 $('form').onsubmit=e=>{
  e.preventDefault()
  const port=preview()
  if(!port){$('port').focus();return}
  change({Action:'add',Port:port,Name:$('name').value.trim(),TCP:$('type').value==='tcp'},'已添加转发')
 }
 for(const b of $('tabs').children)b.onclick=()=>{tab=b.dataset.tab;render()}
 $('reload').onclick=()=>refresh(true)
 setInterval(()=>{if(!document.hidden&&!$('modal').open)refresh()},15000)
 document.addEventListener('visibilitychange',()=>{if(!document.hidden)refresh()})
 refresh()
}
