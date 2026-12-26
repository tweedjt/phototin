import { api } from './api.js'
import { $, el } from './dom.js'
import { canBuyPlans, isAndroid, tellApp, thisPhone } from './phone-app.js'
import { isOnPhone } from './session.js'
import { cloudBar } from './storage.js'

export async function showCloud() {
  const cloud = await api('cloud')
  if (location.hash !== '#cloud') return
  if (cloud.state === 'off') return $('page').replaceChildren(el('div', { className: 'settings' }, el('p', {}, 'There is no cloud copy.')))
  $('page').replaceChildren(el('div', { className: 'backup' }, cloudBar(cloud)), panel(cloud))
  if (cloud.state === 'on' && cloud.copied < cloud.total) setTimeout(() => location.hash === '#cloud' && showCloud(), 5000)
}

function panel({ state }) {
  if (isOnPhone()) {
    return el('div', { className: 'settings' },
      el('p', { className: 'hint about' }, `Photos are encrypted on ${thisPhone} before they are sent. Only you can open them.`),
      recovery(isAndroid ? 'If you lose this phone, only this file opens your photos. Nobody can replace it for you. Keep it somewhere else.' : 'Your key is in your iCloud Keychain, so a new iPhone opens your photos by itself. This file is for when you can’t use that. Nobody can replace it for you.'))
  }
  return el('div', { className: 'settings' },
    el('p', { className: 'hint about' }, 'Photos are encrypted on your server before they are sent. Only you can open them. Deleted photos stay in the cloud for 30 days.'),
    recovery('If your server is ever lost, this file brings everything back. Nobody can replace it for you. Keep it somewhere safe, away from your server.'),
    canBuyPlans() ? el('button', { className: 'wide', onclick: () => tellApp(state === 'refused' ? 'cloud-new' : 'cloud-plan') }, state === 'refused' ? 'Connect again' : 'Your plan') : '',
    el('button', { className: 'wide', onclick: stop }, 'Stop copying to the cloud'))
}

function recovery(text) {
  return el('div', { className: 'panel' },
    el('h2', {}, 'Recovery file'),
    el('p', {}, text),
    el('div', { className: 'choices' }, el('a', { className: 'solid', href: '/api/cloud/recovery', download: 'phototin-recovery.txt' }, 'Save recovery file')))
}

// The app calls this with the connection that came with a plan.
window.connectCloud = link => { connect(link) }

async function connect(link) {
  await api('cloud', 'POST', { link })
  if (location.hash === '#cloud') return showCloud()
  location.hash = '#cloud'
}

async function stop() {
  if (!confirm('Stop copying to PhotoTin Cloud? What is already there stays until your plan ends.')) return
  await api('cloud', 'DELETE')
  await showCloud()
}
