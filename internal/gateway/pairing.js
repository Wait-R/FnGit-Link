let stopped=false,retries=0,stopNow=()=>{},preferHTTP=false,paired=false,retryTimer=null;
// 网络恢复只唤醒已经排队的重试，避免并行创建两条通道。
function resume(){
 if(stopped||retryTimer===null)return;
 clearTimeout(retryTimer);retryTimer=null;preferHTTP=false;bridge()
}
function stopBridge(){
 stopped=true;clearTimeout(retryTimer);retryTimer=null;stopNow()
}
const validID=/^[A-Z2-7]{26}$/;
function sendRequest(op,id,body,signal){
 const headers={'X-FnGit-Origin':origin};
 if(id)headers['X-FnGit-Channel']=id;
 return fetch(base+'/bridge/'+op,{method:'POST',credentials:'same-origin',mode:'same-origin',
    redirect:'error',cache:'no-store',headers,body,signal,keepalive:op==='close'})
}
async function issue(op,signal){
 const response=await sendRequest(op,'',undefined,signal);
 if(response.status===429)throw Error('连接数量已达上限，请关闭无用的连接页并稍后重试。');
 if(!response.ok||!response.headers.get('content-type')?.includes('application/json'))throw Error('飞牛未返回连接凭证，请检查登录状态后重新连接。');
 const info=await response.json();
 if(!validID.test(info.id))throw Error('飞牛连接凭证无效。');
 return info
}
function bridge(){
 if(stopped)return;
 const controller=new AbortController();
 let local,remote,httpID='',done=false,online=false,phase='飞牛网关',queue=[],size=0,sending=false,changed=false;
 $('state').className='state';$('state').textContent='正在连接';$('msg').textContent='正在验证飞牛网关。';
 const wait=setTimeout(()=>finish('等待'+phase+'超时。'),30000);
 function finish(reason,localFailure=false){
  if(done)return;done=true;clearTimeout(wait);controller.abort();
  if(local)local.close();if(remote)remote.close();
  if(httpID)sendRequest('close',httpID).catch(()=>{});
  $('state').className='state';$('state').textContent='已断开';
  $('msg').textContent=stopped?'已断开此电脑。':reason+' 恢复连接后将自动恢复已启用的链接。';
  if(!stopped&&retries<12){
   const delay=Math.min(60,3*2**retries++)
   $('msg').textContent+=' '+delay+' 秒后第 '+retries+' 次重试。'
   retryTimer=setTimeout(()=>{retryTimer=null;bridge()},delay*1000)
  }else if(!stopped&&paired&&!localFailure){
   // 只在曾经成功连接且助手没有主动退出时低频重试，不重新提交任何业务请求。
   $('msg').textContent+=' 每 5 分钟重试，网络恢复时提前重连。登录过期请在助手中重新登录。'
   retryTimer=setTimeout(resume,300000)
  }else if(!stopped){$('msg').textContent+=' 请在助手内断开并重新登录。'}
 }
 stopNow=()=>finish('已断开');
 function receive(data){
  if(done)return;
  if(local?.readyState!==1||local.bufferedAmount>16777216){finish('本机助手无法及时接收数据。');return}
  local.send(data);
  if(!online){
    online=true;paired=true;clearTimeout(wait);retries=0;
    $('title').textContent='连接已建立';$('state').textContent='助手已连接';$('state').className='state ok';
    $('intro').textContent='请保留此连接页，回到电脑端即可使用已发布的服务。';
    $('msg').textContent='本机助手已接入。当前使用 '+(httpID?'HTTP 备用通道':'WebSocket')+'。'+(changed?'已适配网关转发的主机名。':'')+'关闭本页会停止转发。'
  }
 }
 async function poll(){
  try{
    while(!done){
     const response=await sendRequest('recv',httpID,undefined,controller.signal);
     if(response.status===204)continue;
     if(!response.ok||!response.headers.get('content-type')?.includes('application/octet-stream'))throw Error();
     receive(await response.arrayBuffer())
    }
  }catch{finish('飞牛 HTTP 接收中断，请检查登录状态和网络。')}
 }
 async function flush(){
  if(sending||done)return;
  sending=true;
  try{
   while(queue.length&&!done){
    const batch=new Blob(queue);queue=[];size=0;
    for(let i=0;i<batch.size&&!done;i+=524288){
      const response=await sendRequest('send',httpID,batch.slice(i,i+524288),controller.signal);
      if(response.status!==204)throw Error()
    }
   }
  }catch{finish('飞牛 HTTP 发送中断，请检查登录状态和网络。')}
  finally{sending=false}
 }
 function attach(){
   if(done)return;
   phase='本机助手';$('msg').textContent='正在连接本机助手。请确认助手正在运行，并检查浏览器本地网络权限。';
   try{local=new WebSocket('ws://127.0.0.1:'+match[1]+'/pair')}catch{finish('浏览器无法连接本机助手。',true);return}
   local.binaryType='arraybuffer';
   local.onopen=()=>{
    if(done)return;
    local.send(match[2]);if(httpID)poll();
    $('state').textContent='正在连接助手';$('end').hidden=false
   };
   local.onmessage=e=>{
    if(done)return;
    if(httpID){
     size+=e.data.byteLength;
     if(size>16777216){finish('网关未能及时接收数据。');return}
     queue.push(e.data);flush()
    }else if(remote?.readyState===1&&remote.bufferedAmount<=16777216)remote.send(e.data);
    else finish('飞牛 WebSocket 连接已中断。')
   };
   local.onclose=local.onerror=()=>finish('本机助手已退出、配对已失效或浏览器拒绝本机连接。',true)
 }
 async function fallback(){
   if(done)return;
   preferHTTP=true;
   if(remote){remote.onopen=remote.onclose=remote.onerror=null;remote.close();remote=null}
   phase='飞牛 HTTP 通道';$('msg').textContent='正在通过同一个飞牛网关建立 HTTP 备用通道。';
   try{
     const info=await issue('open',controller.signal);if(done)return;
     changed=info.hostChanged;httpID=info.id;attach()
   }catch(e){finish(e.message||'飞牛 HTTP 通道不可用。')}
 }
 async function start(){
   if(preferHTTP){fallback();return}
   try{
     const ticket=await issue('ticket',controller.signal);if(done)return;
     changed=ticket.hostChanged;
     remote=new WebSocket((location.protocol==='https:'?'wss://':'ws://')+location.host+base+'/link',['fngit-v1',ticket.id]);
     remote.binaryType='arraybuffer';
     const timer=setTimeout(()=>{if(!done)fallback()},6000);
     remote.onopen=()=>{
       clearTimeout(timer);
       if(remote.protocol!=='fngit-v1'){fallback();return}
       remote.onmessage=e=>receive(e.data);
       remote.onclose=remote.onerror=()=>{if(!online)preferHTTP=true;finish('飞牛 WebSocket 连接已中断。')};
       attach()
     };
     remote.onclose=remote.onerror=()=>{clearTimeout(timer);fallback()}
   }catch{fallback()}
 }
 start()
}
$('end').onclick=()=>{stopBridge();$('end').hidden=true;$('msg').textContent='已断开此电脑。'};
addEventListener('online',resume);
addEventListener('pagehide',stopBridge);
if(match)bridge()
