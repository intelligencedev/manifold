// Test the built native executable over pipes. No browser registration.
const { spawn } = require('node:child_process')
const { once } = require('node:events')
const { endianness } = require('node:os')
const assert = require('node:assert/strict')
const { randomUUID } = require('node:crypto')
const template = require('node:fs').readFileSync(__dirname + '/../chrome/host.json.in', 'utf8')
const origin = JSON.parse(template).allowed_origins[0]
const hello = {v:1, type:'hello', request_id:randomUUID().replaceAll('-', '')}

function connect() {
  const child = spawn(process.argv[2], [origin], { stdio:['pipe','pipe','ignore'], timeout:5000 })
  const closed = once(child, 'close')
  let bytes = Buffer.alloc(0)
  const chunks = child.stdout[Symbol.asyncIterator]()
  async function fill(n) {
    while (bytes.length < n) {
      const { done, value } = await chunks.next()
      assert.equal(done, false)
      bytes = Buffer.concat([bytes, value])
    }
  }
  return {
    child, closed,
    send(m) {
      const b = Buffer.from(JSON.stringify(m))
      const header = Buffer.alloc(4)
      header['writeUInt32' + endianness()](b.length)
      child.stdin.write(Buffer.concat([header, b]))
    },
    async next() {
      await fill(4)
      const n = bytes['readUInt32' + endianness()](0)
      assert.ok(n > 0 && n <= 262144)
      await fill(n + 4)
      const message = JSON.parse(bytes.subarray(4, n + 4))
      bytes = bytes.subarray(n + 4)
      return message
    }
  }
}

async function test() {
  const first = connect()
  first.send(hello)
  const challenge = await first.next()
  assert.equal(challenge.type,'challenge')
  first.child.kill()
  assert.equal((await first.closed)[1], 'SIGTERM')
  const second = connect()
  second.send(hello)
  assert.notEqual((await second.next()).epoch, challenge.epoch)
  second.send({...challenge, type:'confirm'})
  assert.equal((await second.closed)[0], 1)
  const last = connect()
  last.send(hello)
  const fresh = await last.next()
  last.send({...fresh, type:'confirm'})
  assert.deepEqual(await last.next(), {...fresh, type:'paired'})
  assert.equal((await last.closed)[0], 0)
  console.log('PASS interrupted host, stale confirmation rejected, fresh round trip')
}
test().catch(e => { console.error(e); process.exitCode = 1 })
