// Only run in a disposable Linux container with --network none. No browser launcher.
const http = require('node:http')
const assert = require('node:assert/strict')
let first, lostFocus = false, armed = false
const timer = setTimeout(() => process.exit(2), 70000)
http.createServer((req, res) => {
  if (req.url === '/armed') armed = true
  if (req.url === '/focus') lostFocus = true
  if (req.url === '/result' && req.method === 'POST') {
    let body = ''
    req.on('data', chunk => { body += chunk })
    req.on('end', () => {
      const result = JSON.parse(body)
      console.log(result.status, result.captures, result.detail || 'semantic '+result.semantic)
      assert.equal(result.semantic, true)
      assert.equal(result.status, 'ok')
      assert.deepEqual(result.captures, ['red','blue'].map(color => ({color, label:'Manifold-' + color})))
      assert.ok(result.epoch)
      if (!first) {
        first = result
        res.end('restart')
      } else {
        assert.notEqual(first.workerID, result.workerID)
        assert.notEqual(first.epoch, result.epoch)
        res.end('done')
        setTimeout(() => {
          assert.equal(armed, true)
          assert.equal(lostFocus, false)
          console.log('PASS fresh worker, fresh epoch, sentinel unchanged')
          clearTimeout(timer)
          process.exit(0)
        }, 500)
      }
    })
    return
  }
  const color = req.url.slice(1)
  if (!['red','green','blue'].includes(color)) { res.writeHead(404).end(); return }
  res.setHeader('Content-Type', 'text/html')
  res.end('<!doctype html><title>Manifold-' + color + '</title><body style="background:' +
    color + '"><h1>Manifold-' + color + '</h1>' + (color === 'green' ?
    '<script>onblur = document.onvisibilitychange = () => navigator.sendBeacon("/focus","lost"); if (!document.hidden && document.hasFocus()) navigator.sendBeacon("/armed","ready")</script>' : ''))
}).listen(49321,'127.0.0.1', () => require('node:fs').writeFileSync('/tmp/ready',''))
