import { api } from './api.js'
import { $, el, notify } from './dom.js'
import { canUsePasskeys, createPasskey } from './passkeys.js'
import { isInApp } from './phone-app.js'

export function securitySections(security, refresh) {
  const then = action => async () => {
    if (await action() !== false) await refresh()
  }
  return [
    el('h2', {}, 'Verification codes'),
    el('p', { className: 'hint' }, 'Ask for a code from your passwords app when you sign in.'),
    el('ul', {}, security.hasCodes
      ? row('On', `${security.recoveryCodesLeft} recovery codes left`,
        el('button', { onclick: then(turnOnCodes) }, 'Replace'),
        el('button', { className: 'danger', onclick: then(turnOffCodes) }, 'Turn off'))
      : row('Off', '', el('button', { onclick: then(turnOnCodes) }, 'Turn on'))),
    ...(canUsePasskeys() || !isInApp ? passkeySection(security.passkeys, then) : []),
    ...(security.linked.length ? [
      el('h2', {}, 'Linked accounts'),
      el('p', { className: 'hint' }, 'These open your PhotoTin without a password.'),
      el('ul', {}, ...security.linked.map(({ provider, name, email }) => row(name, email,
        el('button', { className: 'danger', onclick: then(() => unlink(provider, name)) }, 'Unlink')))),
    ] : []),
  ]
}

function passkeySection(passkeys, then) {
  return [
    el('h2', {}, 'Passkeys'),
    el('p', { className: 'hint' }, canUsePasskeys()
      ? 'Use Face ID or Touch ID to sign in.'
      : 'Passkeys need an https:// address with a domain name.'),
    el('ul', {}, ...passkeys.map(({ id, label, usedAt }) => row(label, lastUsed(usedAt),
      el('button', { className: 'danger', onclick: then(() => deletePasskey(id)) }, 'Delete')))),
    canUsePasskeys() ? el('button', { className: 'solid', onclick: then(addPasskey) }, 'Enable passkey') : '',
  ]
}

async function unlink(provider, name) {
  if (!confirm(`Unlink your ${name} account? You can still sign in with your password.`)) return false
  await api(`linked/${provider}`, 'DELETE')
}

export function row(name, note, ...buttons) {
  return el('li', {}, el('span', {}, name, el('small', {}, note)), ...buttons)
}

export function lastUsed(date) {
  return date ? `Last used ${new Date(date).toLocaleDateString(undefined, { dateStyle: 'medium' })}` : 'Never used'
}

// Returns the filled-in form, or null when cancelled. A limit in bytes, or null for
// none, adds the storage fields.
export async function askPassword(title, { name = false, current = false, fresh = true, limit, button = 'Save' } = {}) {
  $('password').querySelector('form').reset()
  $('password-title').textContent = title
  $('password-save').textContent = button
  showField('password-name', name)
  showField('password-current', current)
  showField('password-new', fresh)
  showLimit(limit)
  $('password-rule').hidden = !fresh
  if (await ask('password') !== 'save') return null
  return new URLSearchParams({
    name: $('password-name').value,
    current: $('password-current').value,
    password: $('password-new').value,
    limit: $('password-unlimited').checked ? '' : $('password-limit').value,
  })
}

async function turnOnCodes() {
  const answer = await askPassword('Confirm your password', { current: true, fresh: false })
  if (!answer) return false
  const { secret, link, qr } = await api('codes/start', 'POST', answer)
  $('codes-link').href = link
  $('codes-qr').src = qr
  $('codes-secret').textContent = secret.match(/.{4}/g).join(' ')

  const recoveryCodes = await confirmCode()
  if (!recoveryCodes) return false
  $('recovery-codes').textContent = recoveryCodes.join('\n')
  await ask('recovery')
}

async function confirmCode() {
  $('codes-code').value = ''
  if (await ask('codes') !== 'save') return null
  try {
    return await api('codes/confirm', 'POST', new URLSearchParams({ code: $('codes-code').value }))
  } catch (error) {
    notify(error.message)
    return confirmCode()
  }
}

async function turnOffCodes() {
  const answer = await askPassword('Turn off codes', { current: true, fresh: false })
  if (!answer) return false
  await api('codes/remove', 'POST', answer)
}

async function addPasskey() {
  const answer = await askPassword('Confirm your password', { current: true, fresh: false })
  if (!answer) return false
  await createPasskey(answer)
  notify('Passkey enabled.')
}

async function deletePasskey(id) {
  if (!confirm('Delete this passkey?')) return false
  await api(`passkeys/${id}`, 'DELETE')
}

function ask(dialog) {
  $(dialog).returnValue = 'cancel'
  $(dialog).showModal()
  return new Promise(resolve => { $(dialog).onclose = () => resolve($(dialog).returnValue) })
}

// Leaving limit out hides both fields.
function showLimit(limit) {
  const isShown = limit !== undefined
  showField('password-limit', isShown)
  showField('password-unlimited', isShown)
  if (!isShown) return
  $('password-limit').value = limit ? limit / 1e9 : ''
  $('password-unlimited').checked = limit === null
  $('password-limit').disabled = limit === null
}

function showField(id, isShown) {
  $(`${id}-label`).hidden = !isShown
  $(id).disabled = !isShown
}

$('password-unlimited').onchange = ({ target }) => {
  $('password-limit').disabled = target.checked
  if (!target.checked) $('password-limit').focus()
}

$('recovery-copy').onclick = async () => {
  getSelection().selectAllChildren($('recovery-codes'))
  if (navigator.clipboard) await navigator.clipboard.writeText($('recovery-codes').textContent)
  else document.execCommand('copy')
  $('recovery-copy').textContent = 'Copied'
}
