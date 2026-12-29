// 用真实页面函数验证轮询不会反复折叠同步历史，也不能将旧响应写入新仓库。
import {readFileSync} from 'node:fs'
import {runInNewContext} from 'node:vm'
import assert from 'node:assert/strict'

const script=readFileSync(new URL('../../gateway/workspace.js',import.meta.url),'utf8')
const start=script.indexOf('function syncPanel()')
const end=script.indexOf('function scopeInputs()',start)
assert.ok(start>=0 && end>start)
const status={Enabled:true,Status:'running',Repo:'sample/demo',Detail:'正在准备同步',History:[]}
const data={repo:{State:'active',Name:'Demo'},backend:'Git Smart HTTP',sync:status}
let rows=[],html='保留已展开的历史'
const panel={
  get innerHTML(){return html},
  set innerHTML(value){
    html=value
    rows=Array.from(html.matchAll(/<details class="run" data-run="([^"]+)"([^>]*)>/g),
      m=>({dataset:{run:m[1]},open:m[2].includes('open')}))
  },
  querySelectorAll(selector){assert.equal(selector,'details.run');return rows}
}
const detail={textContent:status.Detail}
const stale={hidden:true}
let response,delay,expire
const ctx={data,seq:1,origin:'https://example.invalid',uid:'1000',URLSearchParams,AbortController,
  h:String,btn:(id,label,style)=>id+'-'+style,badge:()=>'',a:()=>'',toast(){},clearTimeout(){},
  setTimeout(fn,ms){if(ms===15000)expire=fn;else delay=ms},
  $:id=>({'sync-panel':panel,'sync-detail':detail,'sync-stale':stale})[id],api:async()=>response}
runInNewContext(script.slice(start,end),ctx)
assert.match(ctx.syncPanel(),/id="sync-detail"/)
assert.match(ctx.syncPanel(),/id="sync-stale"[^>]*hidden/)
response={...status,Detail:'正在读取 GitHub 分支和标签 · 本轮已运行 6 秒'}
await ctx.refreshSync()
assert.equal(detail.textContent,response.Detail)
assert.equal(panel.innerHTML,'保留已展开的历史')
assert.equal(delay,6000)
response={...status,Detail:'正在上传 GitHub LFS 对象 · 当前对象已读 50% · 本轮已运行 12 秒'}
await ctx.refreshSync()
assert.equal(detail.textContent,response.Detail)
assert.equal(panel.innerHTML,'保留已展开的历史')
// 连接无响应时应说明显示的是旧结果，并保留下一轮轮询。
const normal=ctx.api
ctx.api=(_,body,signal)=>new Promise((_,reject)=>signal.addEventListener('abort',()=>reject(Error('timeout'))))
delay=0
const hung=ctx.refreshSync()
expire()
await hung
assert.equal(stale.hidden,false)
assert.equal(data.sync,response)
assert.equal(delay,6000)
ctx.api=normal
await ctx.refreshSync()
assert.equal(stale.hidden,true)
// 即使状态请求已经完成、随后才解析，老的运行中结果也不能覆盖新的暂停。
let finishOld,oldSignal
ctx.api=(_,body,signal)=>new Promise(resolve=>{finishOld=resolve;oldSignal=signal})
const old=ctx.refreshSync()
ctx.api=normal
response={...status,Enabled:false,Paused:true,Status:'paused',History:[{Started:1,Finished:3,Status:'canceled'}]}
await ctx.refreshSync(true)
assert.ok(oldSignal.aborted)
finishOld(status)
await old
assert.equal(data.sync,response)
assert.match(panel.innerHTML,/已取消/)
assert.match(panel.innerHTML,/syncResume-primary/)
assert.doesNotMatch(panel.innerHTML,/syncNow/)
// 401 自动暂停时优先更换凭据，保留原记录和新告警的展开状态。
rows[0].open=true
response={...response,Status:'attention',Detail:'HTTP 401',History:[{Started:4,Finished:5,Status:'attention'},...response.History]}
await ctx.refreshSync()
assert.match(panel.innerHTML,/已暂停 · 需要处理/)
assert.match(panel.innerHTML,/syncEnable-primary/)
assert.doesNotMatch(panel.innerHTML,/syncResume-primary/)
assert.deepEqual(rows.map(r=>r.open),[true,true])
ctx.origin='http://localhost'
assert.match(ctx.syncPanel(),/HTTPS/)
assert.doesNotMatch(ctx.syncPanel(),/syncEnable/)
ctx.origin='https://example.invalid'
rows[0].open=false
response={...response,Detail:'待处理',Limited:true,Next:Date.now()/1000+900}
await ctx.refreshSync()
assert.deepEqual(rows.map(r=>r.open),[false,true])
assert.equal(delay,30000)
assert.doesNotMatch(panel.innerHTML,/syncResume/)
response={...response,Limited:false,Next:0}
delay=0
await ctx.refreshSync()
assert.match(panel.innerHTML,/syncResume/)
assert.equal(delay,0)
const last=data.sync
response=status
const pending=ctx.refreshSync()
ctx.seq++
await pending
assert.equal(data.sync,last)
