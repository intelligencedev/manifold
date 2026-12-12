import { probe } from './probe.js'

let busy = false
chrome.action.onClicked.addListener(async tab => {
  if (busy) return
  busy = true
  try {
    const result = await probe(chrome, tab)
    await chrome.action.setBadgeText({ text: result.status === 'ok' ? 'OK' : 'OFF' })
    await chrome.action.setTitle({ title: 'Manifold probe · ' + result.status })
  } finally {
    busy = false
  }
})
