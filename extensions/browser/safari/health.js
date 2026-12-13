const statusLine = document.querySelector('#status')
const form = document.querySelector('form')
const input = document.querySelector('input')
const labels = {
  missing_profile: 'No profile ID. Open a named Safari profile and retry.',
  group_unavailable: 'Signed App Group unavailable.',
  paired: 'This profile is paired. Click Test connection in ManifoldProbe within 25 seconds.',
  other_profile: 'Different profile. Access denied.',
  unpaired: 'Unpaired. Enter the code from ManifoldProbe.',
  refused: 'Code rejected. Check the code or request a new one.'
}

async function send(type, code) {
  if (browser.extension?.inIncognitoContext !== false) throw Error()
  const id = crypto.randomUUID()
  const response = await Promise.race([
    browser.runtime.sendMessage({ type, id, private: false, code }),
    new Promise((_, reject) => setTimeout(reject, 7000))
  ])
  if (response?.id !== id) throw Error()
  return response
}
async function show(type, code) {
  form.hidden = true
  input.value = ''
  try {
    const result = await send(type, code)
    if (result.status === 'group_unavailable' || result.status === 'missing_profile') {
      const probe = await send('probe')
      if (probe.refused) {
        statusLine.textContent = labels[result.status] + ' Unpaired request rejected.'
        return
      }
    }
    statusLine.textContent = labels[result.status] || 'Native handler unavailable.'
    form.hidden = !['unpaired', 'refused'].includes(result.status)
  } catch { statusLine.textContent = 'Unavailable in this context.' }
}
form.addEventListener('submit', event => {
  event.preventDefault()
  show('pair', input.value)
})
show('profile')
