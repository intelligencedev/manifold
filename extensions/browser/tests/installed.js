// Used ONLY inside the offline container, in place of the action worker.
import { probe, fixture } from './probe.js'
const workerID = crypto.randomUUID()
chrome.alarms.onAlarm.addListener(() => {}) // wake a fresh worker after idle retirement
const delay = ms => new Promise(resolve => setTimeout(resolve, ms))
async function run() {
  for (let i = 0; i < 60; i++) {
    await delay(200)
    const [tab] = await chrome.tabs.query({ active: true, url: fixture + 'green' })
    if (!tab || tab.status !== 'complete') continue
    await delay(500)
    const result = await probe(chrome, tab)
    const response = await fetch(fixture + 'result', {method:'POST', body: JSON.stringify({...result, workerID})})
    if (await response.text() === 'restart') await chrome.alarms.create('resume', { when: Date.now() + 38000 })
    return
  }
}
run().catch(() => fetch(fixture + 'result', {method:'POST',body:'{"status":"error"}'}))
