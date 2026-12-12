// No website permissions. Unknown and private contexts stay inert.
const host = 'dev.manifold.browserprobe'
const validID = id => typeof id === 'string' &&
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(id)
const normal = () => browser.extension?.inIncognitoContext === false

async function health(id) {
  if (!normal() || !validID(id)) return
  try {
    return await browser.runtime.sendNativeMessage(host, { type: 'health', id, private: false })
  } catch { /* Treat a missing handler as disconnected. */ }
}

if (normal()) {
  browser.runtime.onMessage.addListener(async (message, sender) => {
    if (sender.id !== browser.runtime.id || sender.url !== browser.runtime.getURL('health.html') ||
        !normal() || message?.type !== 'probe' || !validID(message.id)) return
    const result = await health(message.id)
    return { id: message.id, refused: result?.status === 'needs_connection' }
  })
  const port = browser.runtime.connectNative(host)
  port.onMessage.addListener(message => health(message?.userInfo?.id ?? message?.id))
}
