// Caller supplies a trusted native profile and epoch after authentication.
// No page message listener, implicit active tab, UI command or dynamic code.
const token = x => typeof x === 'string' && /^[a-zA-Z0-9_-]{16,128}$/.test(x)
const fail = reason => { throw new Error(reason) }

function observePage() {
  const lines = []
  for (const el of document.querySelectorAll('h1,h2,h3,p,li,th,td,button,a')) {
    if (lines.length === 48) break
    if (!el.getClientRects().length || el.closest('[hidden],[inert],[aria-hidden=true]')) continue
    const text = (el.innerText || '').trim().slice(0, 160)
    if (text) lines.push(el.localName + ' ' + text)
  }
  return { origin: location.origin, text: lines.join('\n').slice(0, 8192) }
}

export function leases(api, {profile, epoch, platform, allowed, now = Date.now}) {
  if (!token(profile) || !token(epoch) || !['chrome', 'safari'].includes(platform) ||
      api.extension?.inIncognitoContext !== false || typeof allowed !== 'function') fail('needs_connection')
  const byTab = new Map(), byID = new Map(), listeners = []
  let closed = false
  function revoke(tab) {
    const l = byTab.get(tab)
    if (l) {
      byID.delete(l.id)
      byTab.delete(tab)
    }
  }
  function clear() { byTab.clear(); byID.clear() }
  function listen(event, callback) {
    if (!event?.addListener || !event.removeListener) fail('unsupported')
    event.addListener(callback)
    listeners.push(() => event.removeListener(callback))
  }
  try {
    listen(api.tabs.onRemoved, revoke)
    listen(api.tabs.onAttached, revoke)
    listen(api.tabs.onDetached, revoke)
    listen(api.tabs.onActivated, ({tabId}) => revoke(tabId))
    listen(api.tabs.onReplaced, (_, oldID) => revoke(oldID))
    listen(api.tabs.onUpdated, (id, info) => {
      if (info.url !== undefined || info.status === 'loading' || info.groupId !== undefined) revoke(id)
    })
    listen(api.permissions.onRemoved, clear)
    if (platform === 'chrome' && api.debugger) listen(api.debugger.onDetach, target => revoke(target.tabId))
  } catch (err) {
    listeners.forEach(remove => remove())
    throw err
  }
  async function guard(l) {
    if (closed || byID.get(l.id) !== l) fail('stale_lease')
    try {
      const tab = await api.tabs.get(l.tab)
      if (tab.id !== l.tab || tab.active !== false || tab.incognito !== false ||
          tab.windowId !== l.window || tab.groupId !== l.group || tab.discarded ||
          tab.pendingUrl || tab.status !== 'complete' || new URL(tab.url).origin !== l.origin ||
          api.extension.inIncognitoContext !== false || !(await allowed(profile, l.origin, l.tab)) ||
          now() >= l.expires || byID.get(l.id) !== l) fail('stale_lease')
    } catch {
      if (byID.get(l.id) === l) revoke(l.tab)
      fail('stale_lease')
    }
  }
  return {
    // Created by the trusted handoff UI from an explicit tab, never model input.
    async bind({id, chat, tab, origin, documentId}) {
      if (closed || !token(id) || !token(chat) || !token(documentId) ||
          !Number.isSafeInteger(tab?.id) || tab.id < 0 || !Number.isSafeInteger(tab.windowId) ||
          byID.has(id) || byTab.has(tab.id) || byID.size >= 16 ||
          !origin.startsWith('https://') || new URL(origin).origin !== origin) fail('denied')
      const l = {id, chat, tab:tab.id, window:tab.windowId, group:tab.groupId,
        origin, documentId, seq:0, busy:false, expires:now()+600000}
      byTab.set(tab.id, l)
      byID.set(id, l)
      await guard(l)
    },
    async execute(req) {
      const l = byID.get(req.lease)
      if (!l || l.busy || req.v !== 1 || req.profile !== profile || req.epoch !== epoch ||
          req.chat !== l.chat || req.seq !== l.seq + 1 || !token(req.operation)) fail('denied')
      l.seq++
      l.busy = true
      try {
        await guard(l)
        if (req.action !== 'observe') fail(req.action === 'capture' ? 'unsupported' : 'needs_user')
        const results = await api.scripting.executeScript({
          target: {tabId:l.tab, documentIds:[l.documentId]}, func:observePage, world:'ISOLATED'
        })
        await guard(l)
        const r = results?.[0]
        if (results?.length !== 1 || r.frameId !== 0 || r.documentId !== l.documentId ||
            r.result?.origin !== l.origin || typeof r.result.text !== 'string' ||
            r.result.text.length > 8192) fail('stale_document')
        return {operation:req.operation, epoch, seq:l.seq, text:r.result.text, untrusted:true}
      } finally { l.busy = false }
    },
    revoke,
    close() { closed = true; clear(); listeners.splice(0).forEach(remove => remove()) }
  }
}
