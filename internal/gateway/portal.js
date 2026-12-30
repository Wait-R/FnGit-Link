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
 let tab='all',state,busy=false,timer,seq=0
 const results=new Map()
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
  const port=state.ClientPort,root='http://127.0.0.1:'+port+'/f/'+p.ID
  dialog(p.Name,el('p','在访问服务的电脑上打开 Fn统一网关，登录同一飞牛账号，再使用以下地址。'),
   copyField('网页 · 在浏览器打开','http://'+p.ID.toLowerCase()+'.localhost:'+port+'/'),
   copyField('API · 追加所需路径',root),copyField('大模型 · OpenAI 兼容地址',root+'/v1'),
   el('p','默认访问端口为 '+port+'。若改过端口，请用 Windows 客户端中显示的地址。暂停期间链接不可用，恢复后地址不变。'))
 }
 async function guide(){
  const files=el('div','正在读取安装包信息…','download')
  dialog('连接 Windows',el('p','1. 在要访问或提供服务的电脑上运行 Windows 版 Fn统一网关。'),files,
   el('p','2. 输入 FN Connect 入口并登录同一账号，或复制下方已经连接的应用地址。外网请使用 HTTPS。'),
   copyField('当前应用地址',origin+base+'/'),
   el('p','3. 打开「端口共享」。直接使用已有链接，或填写电脑本机端口并发布。提供服务的电脑需在线，飞牛本机服务无需保持此页面打开。'))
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
  dialog('网关共享限速',el('p','此应用所有账号的普通 HTTP 大响应共用上限。每次响应的前 32 KiB 和模型事件流优先传输。'),
   el('p','例如，上行带宽为 2 Mbps 时可先试 160 KiB/s。填 0 表示不限速。不会改变其他飞牛应用的设置。'),form,error)
 }
 function row(p,nas){
  const card=el('article',null,'row'+(nas?'':' computer')),glyph=el('span',null,'glyph')
  glyph.append(icon(nas?'server':'pc'))
  const summary=el('div',null,'summary'),line=el('div',p.Name,'name')
  line.append(el('span',p.Enabled?'已发布':'已暂停','pill'+(p.Enabled?' ok':'')))
  summary.append(line,el('p',nas?'飞牛 · 127.0.0.1:'+p.Port+'　'+p.Requests+' 次请求 · '+p.Active+' 处理中':'电脑 · '+(p.Device||'在线设备')))
  const ops=el('div',null,'actions')
  ops.append(button('复制链接',()=>links(p),'links'))
  if(nas){
   if(p.Enabled)ops.append(button('检测',async e=>{
    const b=e.currentTarget;b.disabled=true;b.textContent='检测中'
    let label
    try{const v=await api('ports',{Action:'probe',ID:p.ID});label='收到 HTTP '+v.Status+' 响应 · '+v.Millis+' ms'}
    catch(e){label=e.message}
    results.set(p.ID,label);render()
   }))
   ops.append(button(p.Enabled?'暂停':'恢复',()=>change({Action:'toggle',ID:p.ID,Enabled:!p.Enabled},p.Enabled?'已暂停，保留原链接':'已恢复原链接')))
   ops.append(button('移除',()=>dialog('移除端口共享',el('p','移除「'+p.Name+'」后，原链接失效。本机服务本身不会停止。'),
    button('确认移除',()=>{$('modal').close();change({Action:'remove',ID:p.ID},'已移除端口规则')},'danger')),'danger'))
  }
  card.append(glyph,summary,ops)
  if(p.Enabled&&results.has(p.ID))card.append(el('div',results.get(p.ID),'result'))
  return card
 }
 function render(){
  if(!state)return
  const nas=state.Ports,pc=state.Computers,items=[]
  $('bandwidth').hidden=$('publish').hidden=!state.Admin
  $('bandwidth').textContent='共享限速 · '+(state.Rate?state.Rate+' KiB/s':'未开启')
  $('devices').textContent=state.Devices+' 个电脑连接 · '+(state.Version||'0.1.0')
  for(const btn of $('tabs').children){
   const k=btn.dataset.tab
   btn.setAttribute('aria-pressed',String(k===tab))
   btn.querySelector('span').textContent=String(k==='nas'?nas.length:k==='pc'?pc.length:nas.length+pc.length)
  }
  if(tab!=='pc')nas.forEach(p=>items.push(row(p,true)))
  if(tab!=='nas')pc.forEach(p=>items.push(row({...p,Enabled:true},false)))
  $('list').replaceChildren(...items)
  $('empty').hidden=items.length>0
  $('emptyTitle').textContent=tab==='pc'?'还没有在线的电脑服务':'还没有共享的服务'
  $('emptyText').textContent=tab==='pc'?'在 Windows 端登录并发布端口后，服务会出现在这里。':state.Admin?'填写上方端口，发布第一项服务。':'飞牛本机端口仅管理员可用。你可以在 Windows 端发布电脑服务。'
 }
 function apply(data){
  $('connection').textContent='已连接飞牛';$('connection').className='ok'
  data.Computers.sort((a,b)=>a.ID.localeCompare(b.ID))
  const changed=JSON.stringify(data)!==JSON.stringify(state)
  state=data
  if(changed)render()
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
   results.delete(body.ID);apply(data);note('');toast(message)
   if(body.Action==='add'){$('form').reset();tab='all';render();links(data.Ports.find(p=>p.Port===body.Port))}
  }catch(e){note(e.message)}
  finally{busy=false;$('create').disabled=false}
 }
 $('form').onsubmit=e=>{
  e.preventDefault()
  const port=Number($('port').value)
  if(!Number.isInteger(port)||port<1||port>65535){note('请输入 1 至 65535 之间的本机端口。');return}
  change({Action:'add',Port:port,Name:$('name').value.trim()},'端口已发布')
 }
 for(const b of $('tabs').children)b.onclick=()=>{tab=b.dataset.tab;render()}
 $('reload').onclick=()=>refresh(true)
 setInterval(()=>{if(!document.hidden&&!$('modal').open)refresh()},15000)
 document.addEventListener('visibilitychange',()=>{if(!document.hidden)refresh()})
 refresh()
}
