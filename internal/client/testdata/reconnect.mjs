// 运行内嵌连接页，使用可控的虚拟计时器模拟超过十二次失败的长断网。
import { runInNewContext } from 'node:vm'
import { readFileSync } from 'node:fs'
import { setImmediate } from 'node:timers/promises'
import assert from 'node:assert/strict'

const html=readFileSync(new URL('../../gateway/gateway.html',import.meta.url),'utf8')
const script=html.replace('/*__PAIRING__*/',readFileSync(new URL('../../gateway/pairing.js',import.meta.url),'utf8')).match(/<script>([\s\S]+?)<\/script>/)[1]
const key='A'.repeat(26)
for(const scenario of ['timer','online','stop','pagehide','initial']){
  let offline=scenario==='initial', count=0, timer=0
  const timers=new Map(), handlers={}, fields={}
  const element=id=>fields[id]??={replaceChildren(){}}
  const sockets=[]
  const ctx={
    document:{getElementById:element},location:{protocol:'https:',host:'example.invalid',origin:'https://example.invalid',hash:'#pair=19540.'+key},
    history:{replaceState(){}},AbortController,
    addEventListener:(event,listener)=>{handlers[event]=listener},
    setTimeout(fn,delay){timers.set(++timer,{fn,delay});return timer},
    clearTimeout(id){timers.delete(id)},
    async fetch(url){
      if(url.endsWith('/repositories'))return {ok:true,json:async()=>({repositories:[]})}
      assert.match(url,/\/bridge\/(ticket|open)$/)
      count++
      if(offline)throw Error('断网')
      return {ok:true,headers:{get:()=>'application/json'},json:async()=>({id:key})}
    },
    WebSocket:class {
      constructor(url,proto){
        this.protocol=proto?.[0];this.readyState=1;this.bufferedAmount=0
        sockets.push(this);queueMicrotask(()=>this.onopen())
      }
      close(){this.readyState=3}
      send(){}
    }
  }
  const advance=async ms=>{
    assert.equal(timers.size,1)
    const [id,event]=[...timers][0]
    assert.equal(event.delay,ms)
    timers.delete(id)
    event.fn()
    await setImmediate()
  }
  runInNewContext(script,ctx)
  await setImmediate()
  if(!offline){
    sockets[0].onmessage({data:new Uint8Array(1)})
    assert.equal(fields.state.textContent,'助手已连接')
    offline=true
    sockets[0].onclose()
  }
  for(let i=0;i<12;i++)await advance(Math.min(60000,3000*2**i))
  if(scenario==='initial'){
    assert.equal(timers.size,0)
    continue
  }
  const before=count
  assert.match(fields.msg.textContent,/5 分钟/)
  offline=false
  if(scenario==='stop'||scenario==='pagehide'){
    if(scenario==='stop')fields.end.onclick()
    else handlers.pagehide()
    handlers.online()
    await setImmediate()
    assert.equal(timers.size,0)
    assert.equal(count,before)
    continue
  }
  if(scenario==='timer')await advance(300000)
  else {handlers.online();handlers.online();await setImmediate()}
  assert.equal(count,before+1)
  assert.equal(sockets.length,4)
  sockets[2].onmessage({data:new Uint8Array(1)})
  assert.equal(fields.state.textContent,'助手已连接')
  assert.equal(timers.size,0)
  sockets[2].onclose()
  assert.equal([...timers.values()][0].delay,3000)
}
