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
const panel={innerHTML:'保留已展开的历史'}
const detail={textContent:status.Detail}
let response,delay
const ctx={data,seq:1,origin:'https://example.invalid',uid:'1000',URLSearchParams,
  h:String,btn:id=>id,badge:()=>'',a:()=>'',clearTimeout(){},setTimeout(_,ms){delay=ms},
  $:id=>({'sync-panel':panel,'sync-detail':detail})[id],api:async()=>response}
runInNewContext(script.slice(start,end),ctx)
assert.match(ctx.syncPanel(),/id="sync-detail"/)
response={...status,Detail:'正在读取 GitHub 分支和标签 · 本轮已运行 6 秒'}
await ctx.refreshSync()
assert.equal(detail.textContent,response.Detail)
assert.equal(panel.innerHTML,'保留已展开的历史')
assert.equal(delay,6000)
response={...status,Enabled:false,Paused:true,Status:'paused',History:[{Started:1,Finished:3,Status:'canceled'}]}
await ctx.refreshSync()
assert.match(panel.innerHTML,/已取消/)
assert.match(panel.innerHTML,/syncResume/)
assert.doesNotMatch(panel.innerHTML,/syncNow/)
const last=data.sync
response=status
const pending=ctx.refreshSync()
ctx.seq++
await pending
assert.equal(data.sync,last)
