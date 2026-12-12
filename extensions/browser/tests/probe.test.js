import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createHash } from 'node:crypto'
import vm from 'node:vm'
import { fixture, handshake, probe } from '../chrome/probe.js'

const read = path => readFileSync(new URL('../' + path, import.meta.url), 'utf8')
const id = 'a'.repeat(32)
const epoch = 'b'.repeat(26)

test('manifest key binds one isolated dev caller and no arbitrary site access', () => {
  const manifest = JSON.parse(read('chrome/manifest.json'))
  const digest = createHash('sha256').update(Buffer.from(manifest.key, 'base64')).digest('hex')
  const ext = [...digest.slice(0, 32)].map(n => 'abcdefghijklmnop'[parseInt(n,16)]).join('')
  const host = JSON.parse(read('chrome/host.json.in'))
  assert.deepEqual(host.allowed_origins, ['chrome-extension://' + ext + '/'])
  assert.deepEqual(manifest.host_permissions, ['http://127.0.0.1/*'])
  assert.equal(manifest.incognito, 'not_allowed')
  assert.equal(manifest.externally_connectable, undefined)
})

function event() {
  const listeners = new Set()
  return {
    addListener: f => listeners.add(f), removeListener: f => listeners.delete(f),
    emit: (...args) => listeners.forEach(f => f(...args)), listeners
  }
}

function runtime(mode) {
  return {
    connectNative(name) {
      assert.equal(name, 'dev.manifold.probe')
      const port = {
        onDisconnect: event(), onMessage: event(), disconnect() {},
        postMessage(m) {
          if (mode === 'dead') return port.onDisconnect.emit()
          if (mode === 'silent') return
          if (m.type === 'hello') {
            port.onMessage.emit({ ...m, type: 'challenge', epoch })
          } else {
            assert.equal(m.type, 'confirm')
            assert.equal(m.epoch, epoch)
            port.onMessage.emit({ ...m, type: 'paired',
              request_id: mode === 'cross' ? 'other' : m.request_id,
              epoch: mode === 'replay' ? 'c'.repeat(26) : epoch })
          }
        }
      }
      return port
    }
  }
}

test('host exit, deadline, replay and misdirected reply fail closed', async () => {
  for (const mode of ['dead', 'silent', 'replay', 'cross']) {
    await assert.rejects(handshake(runtime(mode), id, 20), /needs_connection/)
  }
  assert.equal(await handshake(runtime(), id), epoch)
})

const green = { windowId: 5, id: 1, active: true, incognito: false, url: fixture + 'green' }
test('missing browser, private tab and arbitrary URLs do no work', async () => {
  const trap = new Proxy({}, { get() { throw Error('unexpected call') } })
  for (const tab of [undefined, { ...green, incognito: true }, { ...green, active: false },
                     { ...green, url: 'https://example.com/' }]) {
    assert.equal((await probe(trap, tab)).status, 'needs_connection')
  }
  assert.equal((await probe(null, green)).status, 'needs_connection')
})

test('focus change is latched even when the active selection immediately returns', async () => {
  const tabs = { onActivated: event(), onDetached: event(), onReplaced: event(), get: () => green }
  let created = 0
  tabs.create = () => {
    created++
    tabs.onActivated.emit({ tabId: 2 })
    tabs.onActivated.emit({ tabId: 1 })
    return { ...green, id: 2, active: false, url: 'about:blank' }
  }
  const windows = { onFocusChanged: event(), get: () => ({ type: 'normal' }) }
  const api = { tabs, windows, runtime: runtime() }
  assert.equal((await probe(api, green)).status, 'focus_changed')
  assert.equal(created, 1)
  assert.equal(tabs.onActivated.listeners.size, 0)
  assert.equal(windows.onFocusChanged.listeners.size, 0)
})

test('Safari worker refuses private and ambiguous contexts and sends only opaque wake ID', async () => {
  for (const flag of [true, undefined, false]) {
    let receive
    const sent = []
    const browser = { extension: { inIncognitoContext: flag }, runtime: {
      onMessage: event(),
      connectNative: () => ({ onMessage: { addListener: f => { receive = f } } }),
      sendNativeMessage: async (_, m) => sent.push(m)
    } }
    vm.runInNewContext(read('safari/worker.js'), { browser })
    if (flag !== false) { assert.equal(receive, undefined); continue }
    await receive({ id: '../unexpected' })
    const id = crypto.randomUUID()
    await receive({ userInfo: { id, data: 'ignore' } })
    assert.deepEqual(JSON.parse(JSON.stringify(sent)), [{ id, type: 'health', private: false }])
  }
})

test('Safari action restricts senders and never treats a denial as pairing', async () => {
  const manifest = JSON.parse(read('safari/manifest.json'))
  assert.deepEqual(manifest.permissions, ['nativeMessaging'])
  assert.equal(manifest.host_permissions, undefined)
  const sent = []
  let handle, receive
  const runtime = {
    id: 'probe',
    getURL: path => 'safari-web-extension://probe/' + path,
    onMessage: {addListener: f => { handle = f }},
    connectNative: () => ({onMessage: {addListener: f => { receive = f }}}),
    async sendNativeMessage(_, message) {
      sent.push(message)
      return {status:'needs_connection'}
    }
  }
  const browser = {runtime, extension:{inIncognitoContext:false}}
  vm.runInNewContext(read('safari/worker.js'), {browser})
  const sender = {id: runtime.id, url: runtime.getURL(manifest.action.default_popup)}
  const request = {id:crypto.randomUUID(),type:'probe'}
  await handle(request, {...sender, id:'another'})
  await handle(request, {...sender, url:'https://example.invalid/'})
  await receive({id:'-'.repeat(36)})
  assert.equal(sent.length, 0)
  const reply = await handle(request, sender)
  assert.equal(reply.id, request.id)
  assert.equal(reply.refused, true)
  assert.equal(sent.length, 1)
  browser.extension.inIncognitoContext = true
  await handle(request, sender)
  await receive(request)
  assert.equal(sent.length, 1)
})
