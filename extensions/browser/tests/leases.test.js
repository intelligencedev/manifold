import test from 'node:test'
import assert from 'node:assert/strict'
import { leases } from '../shared/leases.js'

function event() {
  const set = new Set()
  return {addListener:f=>set.add(f),removeListener:f=>set.delete(f),emit:(...args)=>set.forEach(f=>f(...args))}
}
const profile='p'.repeat(24), epoch='e'.repeat(24), origin='https://fixture.invalid'
function fixture(platform) {
  const tabs = new Map(), seen=[]
  let hook=()=>{}
  const api={extension:{inIncognitoContext:false},permissions:{onRemoved:event()},debugger:{onDetach:event()},
    tabs:{onRemoved:event(),onActivated:event(),onReplaced:event(),onAttached:event(),onDetached:event(),
      onUpdated:event(),get:async id=>tabs.get(id)},
    scripting:{executeScript:async ({target,world})=>{
      assert.equal(world,'ISOLATED')
      seen.push(target.tabId)
      hook()
      return [{frameId:0,documentId:target.documentIds[0],result:{origin,text:'fixture'}}]
    }}}
  const driver=leases(api,{platform,profile,epoch,allowed:async()=>true})
  async function bind(id) {
    const tab={id,windowId:4,groupId:id,incognito:false,active:false,status:'complete',url:origin}
    tabs.set(id,tab)
    const lease='lease'.repeat(4)+id,chat='chat'.repeat(5)+id
    await driver.bind({id:lease,chat,tab,origin,documentId:'d'.repeat(24)+id})
    return {v:1,profile,epoch,lease,chat,seq:1,operation:'op'.repeat(12),action:'observe'}
  }
  return {driver,api,bind,seen,hook:f=>{hook=f}}
}
for(const platform of ['chrome','safari']){
 test(platform+' chat-groups and native-replay',async()=>{
  const {driver,api,bind,seen}=fixture(platform)
  const a=await bind(1),b=await bind(2)
  for(const bad of [{chat:b.chat},{epoch:'old'},{profile:'other'}])await assert.rejects(driver.execute({...a,...bad}))
  assert.equal((await driver.execute(a)).text,'fixture')
  await assert.rejects(driver.execute(a))
  api.tabs.onUpdated.emit(1,{groupId:5})
  await assert.rejects(driver.execute({...a,seq:2}))
  await driver.execute(b)
  assert.deepEqual(seen,[1,2])
  driver.close()
 })
 test(platform+' user-takeover and permission-revoked',async()=>{
  const {driver,api,bind,hook,seen}=fixture(platform)
  const a=await bind(1),b=await bind(2)
  api.tabs.onActivated.emit({tabId:1})
  await assert.rejects(driver.execute(a))
  hook(()=>api.permissions.onRemoved.emit({}))
  await assert.rejects(driver.execute(b))
  assert.deepEqual(seen,[2])
  driver.close()
 })
 test(platform+' hidden-render and event-trust',async()=>{
  const {driver,bind,seen}=fixture(platform)
  const a=await bind(3)
  await assert.rejects(driver.execute({...a,action:'capture'}),/unsupported/)
  await assert.rejects(driver.execute({...a,seq:2,action:'click'}),/needs_user/)
  assert.deepEqual(seen,[])
  driver.close()
 })
}
test('debugger-detached',async()=>{
 const {driver,api,bind,seen}=fixture('chrome')
 const a=await bind(4)
 api.debugger.onDetach.emit({tabId:4})
 await assert.rejects(driver.execute(a))
 assert.deepEqual(seen,[])
 driver.close()
})
