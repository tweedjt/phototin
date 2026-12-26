import { api } from './api.js'
import { $, el, icon, notify } from './dom.js'
import { canAskPhone, tellApp } from './phone-app.js'
import { askPassword } from './security.js'
import { hasPassword } from './session.js'

const isShown = () => document.body.dataset.page === 'hidden'
let isOpen = false
let showPhotos

// Hidden photos need Face ID in the app, or a password. The server doesn't list them before that.
export async function showHidden(show) {
  showPhotos = show
  isOpen &&= (await api('hidden')).isOpen // it may have been too long
  if (isOpen) return showOpen()
  showLocked()
  unlock()
}

// The trash has the hidden photos that were deleted, but only while Hidden is open.
export function leaveHidden(page) {
  if (isOpen && !['hidden', 'trash'].includes(page)) lock()
}

async function showOpen() {
  await showPhotos()
  if (isShown()) $('page').append(el('a', { className: 'to-trash', href: '#trash' }, 'Deleted items'))
}

function showLocked() {
  $('jump-label').hidden = true
  document.body.classList.add('is-locked')
  $('page').replaceChildren(el('div', { className: 'locked' }, icon('lock'),
    el('h2', {}, 'Hidden is locked'),
    el('button', { className: 'solid', onclick: unlock }, 'Open')))
}

function unlock() {
  if (canAskPhone()) return tellApp('open-hidden')
  return unlockWithPassword()
}

async function unlockWithPassword() {
  if (!hasPassword()) return notify('Choose a password in Settings first, under Password and security.')
  const answer = await askPassword('Open Hidden', { current: true, fresh: false, button: 'Open' })
  if (!answer) return
  await api('hidden', 'POST', answer)
  await opened()
}

async function opened() {
  isOpen = true
  document.body.classList.remove('is-locked')
  if (isShown()) await showOpen()
  else lock()
}

function lock() {
  isOpen = false
  return fetch('/api/hidden', { method: 'DELETE', keepalive: true }) // also when the page is being closed
}

// The app answers with 'open', 'closed', or 'password' when the phone has no lock of its own.
window.answerHidden = answer => {
  if (answer === 'open') opened()
  if (answer === 'password') unlockWithPassword()
}

document.addEventListener('visibilitychange', () => document.hidden && window.leaveApp())

// Android doesn't always tell a page that its app was left, so the app calls this too.
window.leaveApp = () => {
  if (!isOpen) return
  lock()
  if (!isShown() && document.body.dataset.page !== 'trash') return
  document.querySelectorAll('dialog[open]').forEach(dialog => dialog.close('cancel'))
  if (isShown()) showLocked()
  else location.hash = '#albums'
}
