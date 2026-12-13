import { test } from 'node:test'
import assert from 'node:assert/strict'
import vm from 'node:vm'
import fs from 'node:fs'

test('Only a normal popup can submit an eight-digit code and cannot supply a profile', async () => {
  const sent = [], timers = []
  const challenge = crypto.randomUUID()
  let handle
  const runtime = {
    id:'test',getURL:s=>'safari-web-extension://test/'+s,
    onMessage:{addListener:f=>{handle=f}},
    connectNative:()=>({onMessage:{addListener(){}}}),
    sendNativeMessage:async (_,m)=>{sent.push(m);return {status:'paired',challenge}}
  }
  const browser={runtime,extension:{inIncognitoContext:false}}
  vm.runInNewContext(fs.readFileSync(new URL('../safari/worker.js', import.meta.url),'utf8'),{browser,crypto,setTimeout:fn=>timers.push(fn)})
  const sender={id:'test',url:runtime.getURL('health.html')}
  const msg={type:'pair',id:crypto.randomUUID(),code:'12345678',private:false}
  await handle(msg,{...sender,tab:{incognito:true}})
  await handle({...msg,private:true},sender)
  await handle({...msg,code:'123'},sender)
  await handle(msg,{...sender,url:'https://invalid.example/'})
  assert.equal(sent.length,0)
  assert.equal((await handle({...msg,profile:'fake'},sender)).status,'paired')
  assert.deepEqual(JSON.parse(JSON.stringify(sent)),[msg])
  await timers.shift()()
  assert.equal(sent[1].type,'pending')
  assert.equal(sent[2].type,'pulled')
  assert.equal(sent[2].id,challenge)
  browser.extension.inIncognitoContext=true
  await timers.shift()()
  assert.equal(sent.length,3)
})
