// Used ONLY inside the offline container, in place of the action worker.
import { probe, fixture } from './probe.js'
import { leases } from './leases.js'
const workerID = crypto.randomUUID()
chrome.alarms.onAlarm.addListener(() => {}) // wake a fresh worker after idle retirement
const delay = ms => new Promise(resolve => setTimeout(resolve, ms))
async function checkLease(sentinel, epoch) {
  const profile = crypto.randomUUID(), chat = crypto.randomUUID(), lease = crypto.randomUUID()
  const origin = new URL(fixture).origin
  const api = leases(chrome, { platform:'chrome', profile, epoch, allowed:async (p, o) =>
    p === profile && o === origin && await chrome.permissions.contains({ origins:[fixture+'*'] }) })
  const target = await chrome.tabs.create({ active:false, windowId:sentinel.windowId, url:fixture+'red' })
  try {
    for (let i=0;i<50;i++) {
      const t = await chrome.tabs.get(target.id)
      if (t.status==='complete' && t.url===fixture+'red') break
      await delay(100)
    }
    const tab=await chrome.tabs.get(target.id)
    const { documentId } = await chrome.webNavigation.getFrame({tabId:tab.id,frameId:0})
    await api.bind({ id:lease, chat, origin, tab, documentId })
    const req = {v:1,lease,chat,epoch,profile,seq:1,action:'observe',operation:crypto.randomUUID()}
    const result = await api.execute(req)
    if (result.text !== 'h1 Manifold-red') throw Error('wrong document')
    if (await api.execute(req).then(()=>true,()=>false)) throw Error('replay')
    if (!(await chrome.tabs.get(sentinel.id)).active) throw Error('selection')
    return true
  } finally {
    api.close()
    const t = await chrome.tabs.get(target.id)
    if (t.url===fixture+'red' && !t.active && t.windowId===sentinel.windowId) await chrome.tabs.remove(t.id)
  }
}
async function run() {
  for (let i = 0; i < 60; i++) {
    await delay(200)
    const [tab] = await chrome.tabs.query({ active: true, url: fixture + 'green' })
    if (!tab || tab.status !== 'complete') continue
    await delay(500)
    const result = await probe(chrome, tab)
    if (result.status==='ok') result.semantic=await checkLease(tab,result.epoch)
    const response = await fetch(fixture + 'result', {method:'POST', body: JSON.stringify({...result, workerID})})
    if (await response.text() === 'restart') await chrome.alarms.create('resume', { when: Date.now() + 38000 })
    return
  }
}
run().catch(error => fetch(fixture + 'result', {method:'POST',body:JSON.stringify({status:'error',detail:error.message})}))
