// Dependency-free script harness. Each endpoint is supplied by the loopback Go test.
// This does not launch a browser, provide fnOS credentials or test browser permissions.
import { runInNewContext } from 'node:vm'
import { setTimeout as sleep } from 'node:timers/promises'
import assert from 'node:assert/strict'

const [gateway, source, caller, providerPort, usePort] = process.argv.slice(2)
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
    location, document, addEventListener(){},
    history:{replaceState(){ cleared=true }},
    localStorage:{getItem(){return ''},setItem(){}},
    window: {open:()=>({location:{replace(url){popup=page(url,false)}}, close(){}})},
    fetch:(url,opts={})=>fetch(localURL(url,location),{...opts,redirect:'error',
      headers:{...opts.headers, Origin:location.origin}}),
    WebSocket: class extends WebSocket {
      constructor(url){super(localURL(url).href,{headers:{Origin:location.origin}});sockets.push(this)}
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
  await a('stop').onclick()
  assert.equal((await fetch(addr+'/v1/models',{redirect:'error'})).status,503)
  await b('stop').onclick()
  await Promise.all([a('disconnect').onclick(),b('disconnect').onclick()])
  assert.equal(a('state').textContent,'未连接')
  assert.equal(b('state').textContent,'未连接')
  console.log('Two UI scripts paired, ran 6 concurrent requests, revoked sharing and disconnected.')
} finally {
  for (const socket of sockets) socket.close()
}
