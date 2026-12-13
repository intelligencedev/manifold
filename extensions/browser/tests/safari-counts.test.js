import { test } from 'node:test'
import assert from 'node:assert/strict'
import vm from 'node:vm'
import fs from 'node:fs'

test('Only a native scoped operation can return aggregate normal counts', async () => {
 let wake, operation, queries=0
 const sent=[]
 const tabs=[{windowId:1,incognito:false,title:'hidden'},{windowId:1,incognito:false},{windowId:2,incognito:true}]
 const browser={extension:{inIncognitoContext:false},tabs:{query:async options=>{
  queries++;assert.equal(options.windowType,'normal');return tabs
 }},runtime:{
 onMessage:{addListener(){}},
 connectNative:()=>({onMessage:{addListener:f=>{wake=f}}}),
 sendNativeMessage:async (_,m)=>{
 if(m.type==='health')return {status:'command',operation}
 sent.push(JSON.parse(JSON.stringify(m)))
 }
 }}
 vm.runInNewContext(fs.readFileSync(new URL('../safari/worker.js',import.meta.url),'utf8'),{browser,crypto})
 for(const [action,count] of [['safari_count_tabs',2],['safari_count_windows',1]]){
 operation=action
 const id=crypto.randomUUID()
 await wake(id)
 assert.deepEqual(sent.pop(),{type:'count',id,private:false,count})
 }
 operation='navigate';await wake(crypto.randomUUID())
 assert.equal(queries,2)
 operation='safari_count_tabs'
 tabs.push({windowId:3});await wake(crypto.randomUUID())
 browser.extension.inIncognitoContext=true;await wake(crypto.randomUUID())
 assert.equal(queries,3);assert.equal(sent.length,0)
})
