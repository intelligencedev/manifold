// Lab build only. No listener for page messages, general URLs or model commands.
export const fixture = 'http://127.0.0.1:49321/'
const pause = ms => new Promise(resolve => setTimeout(resolve, ms))

export function handshake(runtime, id, timeout = 5000) {
  return new Promise((resolve, reject) => {
    const port = runtime.connectNative('dev.manifold.probe')
    let epoch, done = false
    const timer = setTimeout(() => finish(), timeout)
    function finish(receipt) {
      if (done) return
      done = true
      clearTimeout(timer)
      port.disconnect()
      if (receipt) resolve(receipt)
      else reject(new Error('needs_connection'))
    }
    port.onDisconnect.addListener(() => {
      void runtime.lastError
      finish()
    })
    const hello = { v: 1, type: 'hello', request_id: id }
    port.onMessage.addListener(m => {
      if (done) return
      if (m?.v !== 1 || m.request_id !== id || typeof m.epoch !== 'string' ||
          !/^[A-Za-z0-9_-]{20,64}$/.test(m.epoch)) return finish()
      if (!epoch && m.type === 'challenge') {
        epoch = m.epoch
        try { port.postMessage({ ...hello, type: 'confirm', epoch }) } catch { finish() }
      } else {
        finish(m.type === 'paired' && epoch === m.epoch ? epoch : undefined)
      }
    })
    try { port.postMessage(hello) } catch { finish() }
  })
}

async function verifyImage(data, color) {
  const bytes = Uint8Array.from(atob(data), c => c.charCodeAt(0))
  const image = await createImageBitmap(new Blob([bytes], { type: 'image/png' }))
  try {
    const ctx = new OffscreenCanvas(1, 1).getContext('2d')
    ctx.drawImage(image, -Math.floor(image.width / 2), -Math.floor(image.height / 2))
    const [r, g, b, a] = ctx.getImageData(0, 0, 1, 1).data
    return a === 255 && g < 10 && (color === 'red' ? r > 245 && b < 10 : b > 245 && r < 10)
  } finally { image.close() }
}

export async function probe(api, sentinel, check = verifyImage) {
  const unavailable = { status: 'needs_connection' }
  if (!api || !sentinel?.active || sentinel.incognito !== false ||
      sentinel.url !== fixture + 'green' || !Number.isInteger(sentinel.id)) return unavailable
  const { tabs, windows, runtime } = api
  const windowId = sentinel.windowId
  const owned = new Map()
  let changed = false, phase = 'needs_connection'
  const interrupt = () => { changed = true }
  const moved = id => { if (owned.has(id) || sentinel.id === id) interrupt() }
  const replaced = (_, old) => moved(old)
  const events = [[tabs.onActivated, interrupt], [windows.onFocusChanged, interrupt],
    [tabs.onDetached, moved], [tabs.onReplaced, replaced]]
  async function guard() {
    const t = await tabs.get(sentinel.id)
    if (changed || !t.active || t.windowId !== windowId || t.url !== sentinel.url ||
        t.pendingUrl || t.incognito) throw Error('focus')
  }
  async function verify(id) {
    const t = await tabs.get(id)
    if (!owned.has(id) || t.active || t.incognito || t.discarded || t.windowId !== windowId ||
        t.url !== owned.get(id) || t.pendingUrl) throw Error('target')
    return t
  }
  let result = unavailable
  try {
    for (const [event, fn] of events) event.addListener(fn)
    const win = await windows.get(windowId)
    if (win.type !== 'normal' || win.incognito || win.state === 'minimized') return unavailable
    await guard()
    const epoch = await handshake(runtime, crypto.randomUUID().replaceAll('-', ''))
    phase = 'inactive_target_unavailable'
    let groupId
    for (const color of ['red', 'blue']) {
      await guard()
      const t = await tabs.create({ windowId, active: false, url: 'about:blank' })
      if (t.active || t.windowId !== windowId || t.incognito) throw Error('target')
      owned.set(t.id, 'about:blank')
      await guard()
      groupId = await tabs.group({ tabIds: [t.id], ...(groupId === undefined ? {} : { groupId }) })
      await api.tabGroups.update(groupId, { title: 'Manifold probe' })
      await guard()
      // No tabs permission for about:blank. Navigate only this newly created ID.
      const blank = await tabs.get(t.id)
      if (blank.active || blank.windowId !== windowId || blank.pendingUrl ||
          (blank.url && blank.url !== 'about:blank')) throw Error('target')
      owned.set(t.id, fixture + color)
      await tabs.update(t.id, { url: fixture + color })
    }
    const captures = []
    for (const [tabId, url] of owned) {
      const color = url.slice(fixture.length)
      for (let i = 0; i < 50; i++) {
        const t = await tabs.get(tabId)
        if (t.status === 'complete' && t.url === url) break
        await pause(100)
      }
      await guard()
      const label = 'Manifold-' + color
      const t = await verify(tabId)
      if (t.title !== label || t.status !== 'complete' || t.groupId !== groupId) throw Error('label')
      const target = { tabId }
      await api.debugger.attach(target, '1.3')
      try {
        await guard()
        if ((await verify(tabId)).groupId !== groupId) throw Error('moved')
        const { data } = await api.debugger.sendCommand(target, 'Page.captureScreenshot', { format: 'png' })
        if (!await check(data, color) || (await verify(tabId)).title !== label) throw Error('pixels')
        captures.push({ color, label })
      } finally { await api.debugger.detach(target) }
    }
    await guard()
    result = { status: 'ok', epoch, captures }
  } catch { result = { status: phase } }
  finally {
    for (const id of owned.keys()) {
      try {
        await guard()
        await verify(id)
        await tabs.remove(id)
      } catch { result = { status: 'ownership_lost' } }
    }
    for (const [event, fn] of events) event.removeListener(fn)
  }
  return changed ? { status: 'focus_changed' } : result
}
