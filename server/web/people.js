import { askName } from './albums.js'
import { api } from './api.js'
import { $, el, fileSize, icon, notify } from './dom.js'
import { cellularSetting, hasAccounts, isAndroid, isInApp, tellApp } from './phone-app.js'
import { askPassword, row, securitySections } from './security.js'
import { appVersion, currentPlan, currentUser, hasPassword, hasCopyDrive, initial, isOnPhone, loadSession } from './session.js'

export function showSettings() {
  const { name, isAdmin } = currentUser()
  $('page').replaceChildren(el('div', { className: 'settings' },
    el('div', { className: 'profile' },
      el('span', { className: 'initial', ariaHidden: true }, initial(name)),
      el('span', {}, el('strong', {}, name), el('small', {}, isOnPhone() ? 'With PhotoTin Cloud' : isAdmin ? 'Signed in as admin' : 'Signed in'))),
    el('div', { className: 'collections' },
      isInApp ? '' : link('#add-phone', 'phone', 'Add a phone', 'Scan a code to connect it'),
      hasAccounts() ? appLink('account', 'people', 'PhotoTin account', 'Finds your server and plan on your next phone') : '',
      isOnPhone() ? link('#cloud', 'lock', 'Extra copy of your key', 'In case you can’t get to your passwords') : link('#account', 'lock', 'Password and security', 'Password, Face ID and signed-in devices'),
      isAdmin && !isOnPhone() ? link('#people', 'people', 'Family and friends', 'Invite people and set limits') : '',
      isAdmin && !currentPlan() ? link('#away', 'map', 'Away from home', 'Let phones connect from anywhere') : '',
      link('#import', 'import', 'Import photos', isInApp && !isAndroid ? 'From Google Photos or a zip' : 'From Google Photos, iCloud or a zip'),
      isInApp && currentPlan() && isAdmin ? appLink('plan', 'drive', 'Your plan', currentPlan().keptUntil ? 'Ended' : `${fileSize(currentPlan().limit).replace('.0', '')} of cloud storage`) : '',
      isInApp && !isAndroid ? driveLink() : link('#export', 'download', 'Download everything', 'Your whole library as a zip'),
      isAdmin && hasCopyDrive() ? link('#second-copy', 'drive', 'Second copy', 'Keep every photo on another drive too') : '',
      isAdmin && !currentPlan() ? link('#setup-check', 'check', 'Setup check', 'See if your server is set up well') : '',
      isOnPhone() ? '' : link('#shares', 'share', 'Shared links', 'See or stop links you made'),
      link('#backup', 'backup', 'Backup', 'Check on your photos and free space')),
    ...cellularSetting(),
    el('h2', {}, 'Theme'),
    el('div', { className: 'themes' }, ...themes.map(themeButton)),
    el('button', { className: 'wide', onclick: changeName }, 'Change name'),
    isOnPhone() ? '' : el('button', { className: 'wide danger', onclick: signOut }, 'Sign out'),
    el('p', { className: 'hint about' }, `PhotoTin ${appVersion()} is free software. `,
      el('a', { href: '/license', target: '_blank' }, 'AGPL-3.0 license'))))
}

window.addEventListener('phone-setting', () => location.hash === '#settings' && showSettings())

export async function showAccount() {
  const [devices, security] = await Promise.all([api('devices'), api('security')])
  if (location.hash !== '#account') return
  $('page').replaceChildren(el('div', { className: 'settings' },
    el('h2', {}, 'Password'),
    ...(hasPassword() ? [
      el('ul', {}, row(currentUser().name, '', el('button', { onclick: changePassword }, 'Change password'))),
      ...securitySections(security, showAccount),
    ] : firstPassword()),
    el('h2', {}, 'Signed-in devices'),
    el('p', { className: 'hint' }, 'If you don’t recognize one, sign it out and change your password.'),
    el('ul', {}, ...devices.map(deviceRow)),
    el('div', { className: 'choices' },
      devices.length > 1 ? el('button', { className: 'solid', onclick: signOutOthers }, 'Sign out all others') : '',
      isInApp ? '' : el('button', { onclick: createKey }, 'Connect a Shortcut'))))
}

export async function showPeople() {
  const [people, invites, { limit }] = await Promise.all([api('people'), api('invites'), api('default-limit')])
  if (location.hash !== '#people') return
  $('page').replaceChildren(el('div', { className: 'settings' },
    el('h2', {}, 'People'),
    el('p', { className: 'hint' }, 'Everyone’s photos are private. To share some, open an album’s menu.'),
    el('ul', {}, ...people.map(personRow), ...invites.map(inviteRow)),
    el('div', { className: 'choices' },
      el('a', { className: 'solid', href: '#add-person' }, 'Invite someone'),
      el('button', { onclick: () => addPerson(limit) }, 'Set up an account for them')),
    el('h2', {}, 'New people'),
    el('ul', {}, row('Storage limit to start with', limit ? fileSize(limit) : 'No limit',
      el('button', { onclick: () => changeDefaultLimit(limit) }, 'Change')))))
}

const themes = [
  ['dark', 'Dark'],
  ['light', 'Light'],
  ['device', 'Match device'],
  ['terminal', 'Terminal'],
  ['glass', 'Glass'],
]

function themeButton([theme, name]) {
  const preview = el('span', { className: theme === 'device' ? 'preview split' : 'preview' })
  preview.dataset.theme = theme
  const onclick = () => {
    window.theme.choose(theme)
    showSettings()
  }
  return el('button', { onclick, ariaPressed: window.theme.chosen() === theme }, preview, name)
}

function driveLink() {
  return appLink('drive', 'drive', 'Copy to a drive', 'Plug a drive into this iPhone')
}

// Opens a screen of the iPhone app instead of a page.
function appLink(message, icon, title, text) {
  const button = link('#settings', icon, title, text)
  button.onclick = event => {
    event.preventDefault()
    tellApp(message)
  }
  return button
}

function link(href, symbol, title, note) {
  return el('a', { href }, icon(symbol), el('span', {}, title, el('small', {}, note)))
}

const deviceKinds = { app: 'PhotoTin app', browser: '', shortcut: 'Shortcut' }

function deviceRow({ id, name, kind, usedAt, isThis }) {
  const note = [deviceKinds[kind], isThis ? 'This device' : lastActive(usedAt)].filter(Boolean).join(' · ')
  const button = el('button', { className: 'danger', onclick: () => signOutDevice(id, name) }, 'Sign out')
  return row(name || 'Unknown browser', note, isThis ? '' : button)
}

function personRow(person) {
  const isMe = person.id === currentUser().id
  const notes = [isMe && 'You', person.isAdmin && 'Admin', storage(person)]
  const buttons = isMe ? [] : [
    el('button', { onclick: () => resetPassword(person) }, 'Reset password'),
    person.isAdmin ? '' : el('button', { onclick: () => changeLimit(person) }, 'Storage limit'),
    el('button', { className: 'danger', onclick: () => deletePerson(person) }, 'Delete'),
  ]
  const item = row(person.name, notes.filter(Boolean).join(' · '), ...buttons)
  item.className = 'person'
  return item
}

function inviteRow({ id, expiresAt }) {
  const until = new Date(expiresAt).toLocaleDateString(undefined, { dateStyle: 'medium' })
  return row('Invite not used yet', `Works until ${until}`, el('button', { className: 'danger', onclick: () => cancelInvite(id) }, 'Cancel'))
}

async function cancelInvite(id) {
  await api(`invites/${id}`, 'DELETE')
  await showPeople()
}

function storage({ used, limit }) {
  return limit ? `${fileSize(used)} of ${fileSize(limit)} used` : `${fileSize(used)} used`
}

async function changeDefaultLimit(limit) {
  const answer = await askPassword('Storage limit for new people', { fresh: false, limit })
  if (!answer) return
  await api('default-limit', 'PUT', answer)
  await showPeople()
}

async function changeLimit(person) {
  const answer = await askPassword(`Storage limit for ${person.name}`, {
    fresh: false,
    limit: person.limit,
  })
  if (!answer) return
  await api(`people/${person.id}/limit`, 'PUT', answer)
  await showPeople()
}

async function createKey() {
  const { key } = await api('keys', 'POST', { label: `Added ${new Date().toLocaleDateString(undefined, { dateStyle: 'medium' })}` })
  $('key-value').value = key
  $('key').showModal()
  $('key-value').select()
  await showAccount()
}

function lastActive(date) {
  const midnight = day => new Date(day).setHours(0, 0, 0, 0)
  const days = Math.round((midnight(date) - midnight(Date.now())) / 86400000)
  return `Active ${new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' }).format(days, 'day')}`
}

async function signOutDevice(id, name) {
  if (!confirm(`Sign out ${name || 'this browser'}? It will need your password to get back in.`)) return
  await api(`devices/${id}`, 'DELETE')
  notify('Signed out.')
  await showAccount()
}

async function signOutOthers() {
  if (!confirm('Sign out everywhere except here? Your other phones stop backing up until you sign in on them again.')) return
  await api('other-devices', 'DELETE')
  notify('Everything else is signed out.')
  await showAccount()
}

async function changeName() {
  const name = await askName(currentUser().name, 'Your name, also used to sign in')
  if (!name || name === currentUser().name) return
  await api('name', 'PUT', new URLSearchParams({ name }))
  await loadSession()
  showSettings()
}

// A cloud account starts with only a phone.
function firstPassword() {
  return [
    el('p', { className: 'hint' }, `To sign in from a computer or another phone, choose a name and password. Then go to ${location.origin}`),
    el('div', { className: 'choices' }, el('button', { className: 'solid', onclick: chooseFirstPassword }, 'Set a password')),
  ]
}

async function chooseFirstPassword() {
  const answer = await askPassword('Set a password', { name: true })
  if (!answer) return
  await api('first-password', 'POST', answer)
  await loadSession()
  notify('Password set.')
  await showAccount()
}

async function changePassword() {
  const answer = await askPassword('Change password', { current: true })
  if (!answer) return
  await api('password', 'PUT', answer)
  notify('Password changed. Your other devices were signed out.')
}

async function signOut() {
  await api('logout', 'POST')
  window.location.replace('/')
}

async function addPerson(limit) {
  const answer = await askPassword('New account', { name: true, limit })
  if (!answer) return
  await api('people', 'POST', answer)
  await showPeople()
}

async function resetPassword(person) {
  const answer = await askPassword(`New password for ${person.name}`)
  if (!answer) return
  await api(`people/${person.id}/password`, 'PUT', answer)
  notify(`${person.name} can sign in with the new password. Their verification codes and passkeys were turned off.`)
}

async function deletePerson(person) {
  if (!confirm(`Delete ${person.name}’s account? Their photos disappear from PhotoTin, but the files stay on the server.`)) return
  await api(`people/${person.id}`, 'DELETE')
  await showPeople()
}
