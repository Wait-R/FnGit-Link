// Dependency-free script harness. Each endpoint is supplied by the loopback Go test.
// This does not launch a browser, provide fnOS credentials or test browser permissions.
import { runInNewContext } from 'node:vm'
import { randomBytes } from 'node:crypto'
import { setTimeout as sleep } from 'node:timers/promises'
import assert from 'node:assert/strict'

const [gateway, source, caller, providerPort, usePort, mode] = process.argv.slice(2)
const localOrigins = new Set([gateway, source, caller].map(x=>new URL(x).origin))
const sockets = []
function localURL(input, base) {
  const u = new URL(input,base)
  if (u.hostname !== '127.0.0.1' || !localOrigins.has('http://' + u.host) ||
      !['http:', 'ws:'].includes(u.protocol)) throw Error('non-fixture origin')
  return u
}

async function page(address, api) {
  const location = localURL(address)
  const response = await fetch(location.origin + location.pathname, {redirect:'error'})
  assert.equal(response.status,200)
  const html = await response.text()
  const controls = new Map([...html.matchAll(/id="([^"]+)"/g)].map(([,id]) =>
    [id, {value:'',textContent:'',replaceChildren(){},append(){}}]))
  function element(id) {
    if(!controls.has(id)) throw Error('unknown control ' + id)
    return controls.get(id)
  }
  const document = {getElementById: element, createElement:()=>({append(){}})}
  let popup, cleared = false
  const ctx = {
    location, document, AbortController, Blob, addEventListener(){},
    history:{replaceState(){ cleared=true }},
    localStorage:{getItem(){return ''},setItem(){}},
    window: {open:()=>({location:{replace(url){popup=page(url,false)}}, close(){}})},
    fetch:(url,opts={})=>fetch(localURL(url,location),{...opts,redirect:'error',
      headers:{...opts.headers, Origin:location.origin}}),
    WebSocket: class extends WebSocket {
      constructor(url,protocols=[]){super(localURL(url).href,{protocols,headers:{Origin:location.origin}});sockets.push(this)}
    },
    setTimeout(fn,ms){return setTimeout(fn,ms===2500?50:ms).unref()},
    clearTimeout
  }
  const code = html.match(/<script>([\s\S]+?)<\/script>/)[1]
  runInNewContext(code,ctx, {filename:api?'console.html':'gateway.html'})
  if(!api) assert.ok(cleared,'pairing fragment stayed in URL')
  return {element, popup:()=>popup}
}
async function until(check, message) {
  for(let i=0; i<200; i++){
    if(check())return
    await sleep(25)
  }
  throw Error(message)
}
async function connect(addr){
  const {element:e, popup} = await page(addr,true)
  e('url').value=gateway
  await e('connect').onclick()
  assert.ok(popup(),'missing pairing page')
  const {element:g} = await popup()
  await until(()=>e('state').textContent==='已连接飞牛','helper did not connect')
  assert.ok(g('msg').textContent.includes(mode==='poll'?'HTTP 备用通道':'WebSocket'),g('msg').textContent)
  assert.equal(g('msg').textContent.includes('已适配'),mode!=='direct')
  assert.equal(g('address').textContent,gateway)
  assert.ok(e('git').textContent.includes(gateway+'git/probe.git'))
  assert.ok(e('git').textContent.includes('url.'+addr+'/git/probe.git.insteadOf='))
  return e
}

try {
  const a=await connect(source)
  const b=await connect(caller)
  a('publish').onclick()
  a('port').value=providerPort
  await a('start').onclick()
  const key=a('link').textContent
  assert.ok(/^[A-Z2-7]{26}$/.test(key),'missing pairing key')
  b('use').onclick()
  b('key').value=key
  b('port').value=usePort
  await b('start').onclick()
  assert.ok(!b('key').value,'key not cleared')
  const addr='http://127.0.0.1:'+usePort
  assert.equal(b('link').textContent,addr)
  await Promise.all(Array.from({length:6},async()=>{
    const res=await fetch(addr+'/v1/models',{redirect:'error'})
    assert.equal(await res.text(),'mock-http-service')
  }))
  await until(()=>a('count').textContent.includes('6 次') && b('count').textContent.includes('6 次'),'request counter did not update')
  const large=await fetch(addr+'/echo',{redirect:'error'})
  assert.ok(await large.text()==='z'.repeat(2<<20),'large response truncated')
  const raw=randomBytes(2<<20)
  const echo=await fetch(addr+'/duplex',{method:'POST',body:raw,redirect:'error',signal:AbortSignal.timeout(20000)})
  assert.equal(echo.status,200)
  assert.ok(raw.equals(Buffer.from(await echo.arrayBuffer())),'duplex response truncated')
  const stream=await fetch(addr+'/stream',{redirect:'error'})
  const reader=stream.body.getReader()
  let text=''
  while(!text.includes('\n\n')){
    const event=await reader.read()
    assert.equal(event.done,false)
    text+=Buffer.from(event.value).toString()
  }
  assert.equal(text,'data: ready\n\n')
  assert.equal((await fetch(addr+'/ack',{redirect:'error'})).status,204)
  while(true){
    const event=await reader.read()
    if(event.done)break
    text+=Buffer.from(event.value).toString()
  }
  assert.equal(text,'data: ready\n\ndata: [DONE]\n\n')
  await a('stop').onclick()
  assert.equal((await fetch(addr+'/v1/models',{redirect:'error'})).status,503)
  await b('stop').onclick()
  // Version 0.3 persistent list, including the HTTP fallback behind fnOS.
  a('target').value='127.0.0.1：'+providerPort
  a('alias').value='Local model'
  await a('add').onclick()
  const action=async(origin,params)=>{
    const res=await fetch(origin+'/api',{method:'POST',redirect:'error',headers:{
      'Origin':origin,'Content-Type':'application/json','X-FnGit-UI':'1'
    },body:JSON.stringify(params)})
    assert.equal(res.status,200)
    return res.json()
  }
  const before=(await action(source,{action:'status'})).Forwards[0]
  const other=(await action(caller,{action:'forward-list'})).Forwards[0]
  assert.ok(before.Local && !other.Local && other.ID===before.ID)
  assert.equal(other.URL,caller+'/f/'+before.ID)
  assert.equal(await (await fetch(other.URL+'/v1/models',{redirect:'error'})).text(),'mock-http-service')
  const viaLink=await fetch(other.URL+'/duplex',{method:'POST',body:raw,redirect:'error',signal:AbortSignal.timeout(20000)})
  assert.equal(viaLink.status,200)
  assert.ok(raw.equals(Buffer.from(await viaLink.arrayBuffer())),'fixed link changed duplex upload')
  await action(source,{action:'forward-toggle',id:before.ID,enabled:false})
  assert.equal((await fetch(other.URL+'/v1/models',{redirect:'error'})).status,503)
  await action(source,{action:'forward-toggle',id:before.ID,enabled:true})
  assert.equal((await fetch(other.URL+'/v1/models',{redirect:'error'})).status,200)
  await action(source,{action:'forward-delete',id:before.ID})
  assert.equal((await fetch(other.URL+'/v1/models',{redirect:'error'})).status,503)
  console.log('Fixed URL discovery, 2 MiB duplex, pause, resume, delete verified.')
  console.log('READY')
  for await(const _ of process.stdin){} // Go closes stdin once the Git checks are done.
  await Promise.all([a('disconnect').onclick(),b('disconnect').onclick()])
  assert.equal(a('state').textContent,'未连接')
  assert.equal(b('state').textContent,'未连接')
  console.log('Two UI scripts paired, ran 6 concurrent requests, revoked sharing and disconnected.')
} finally {
  for (const socket of sockets) socket.close()
}
