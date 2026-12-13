// No website permissions. Unknown and private contexts stay inert.
const host = 'dev.manifold.browserprobe'
const validID = id => typeof id === 'string' &&
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(id)
const normal = () => browser.extension?.inIncognitoContext === false

async function health(id, type = 'health') {
  if (!normal() || !validID(id)) return
  try {
    const reply = await browser.runtime.sendNativeMessage(host, { type, id, private: false })
    if (reply?.status !== 'command') return reply
    if (!normal() || !['safari_count_tabs', 'safari_count_windows'].includes(reply.operation)) return
    const tabs = await browser.tabs.query({windowType: 'normal'})
    if (!normal() || !Array.isArray(tabs)) return
    const visible = tabs.filter(t => t.incognito === false && Number.isInteger(t.windowId) && t.windowId >= 0)
    if (tabs.some(t => typeof t.incognito !== 'boolean')) return
    const count = reply.operation === 'safari_count_tabs' ? visible.length : new Set(visible.map(t => t.windowId)).size
    return await browser.runtime.sendNativeMessage(host, {type:'count', id, private:false, count})
  } catch { /* Treat a missing handler as disconnected. */ }
}

// A bounded check after an explicit popup interaction covers Safari versions
// that do not deliver the native port wake to the selected profile.
let epoch = 0
function listenBriefly() {
  const current = ++epoch
  const expires = Date.now() + 25000
  async function check() {
    if (current !== epoch || !normal() || Date.now() >= expires) return
    try {
      const reply = await browser.runtime.sendNativeMessage(host, {
        type: 'pending', id: crypto.randomUUID(), private: false
      })
      if (reply?.status !== 'paired' || !normal() || current !== epoch) return
      if (validID(reply.challenge)) {
        await health(reply.challenge, 'pulled')
      }
      setTimeout(check, 900)
    } catch { /* Stop on disconnect. */ }
  }
  setTimeout(check, 500)
}

if (normal()) {
  browser.runtime.onMessage.addListener(async (message, sender) => {
    if (sender.id !== browser.runtime.id || sender.url !== browser.runtime.getURL('health.html') ||
        !normal() || !validID(message?.id)) return
    if (message.type === 'pair' || message.type === 'profile') {
      if (sender.tab?.incognito === true || message.private !== false) return
      if (!globalThis.manifoldPort) connect()
      const request = { type: message.type, id: message.id, private: false }
      if (message.type === 'pair') {
        if (typeof message.code !== 'string' || !/^[0-9]{8}$/.test(message.code)) return
        request.code = message.code
      }
      const answer = await browser.runtime.sendNativeMessage(host, request)
      if (answer?.status === 'paired') listenBriefly()
      return { id: message.id, status: answer?.status }
    }
    if (message.type !== 'probe') return
    const result = await health(message.id)
    return { id: message.id, refused: result?.status === 'needs_connection' }
  })
  function connect() {
    try {
      const port = browser.runtime.connectNative(host)
      globalThis.manifoldPort = port
      port.onMessage.addListener(message => health(message?.userInfo?.id ?? message?.id ?? message))
      port.onDisconnect?.addListener(() => { globalThis.manifoldPort = null })
    } catch { globalThis.manifoldPort = null }
  }
  connect()
}
