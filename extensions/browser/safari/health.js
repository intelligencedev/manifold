// The action tests one refused request. It never reads tabs or creates grants.
const status = document.getElementById('status')
async function check() {
  if (browser.extension?.inIncognitoContext !== false) return 'Unavailable in this context.'
  const id = crypto.randomUUID()
  const reply = await browser.runtime.sendMessage({type: 'probe', id})
  if (reply?.id !== id) return 'No matching worker response.'
  if (!reply.refused) return 'Worker responded. Native rejection was not verified.'
  return 'Worker and native handler responded. Unpaired request rejected.'
}
const deadline = new Promise(resolve => setTimeout(() => resolve('Probe timed out.'), 7000))
Promise.race([check(), deadline]).then(
  message => { status.textContent = message },
  () => { status.textContent = 'Worker unavailable.' }
)
