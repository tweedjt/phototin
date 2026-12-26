import { api } from './api.js'
import { $, el, notify } from './dom.js'
import { currentUser, hasPublicAddress, loadSession } from './session.js'

const isOnlyHere = /^(localhost|127\.|\[::1\])/.test(location.hostname)

export function showAddPhone() {
  return showCode({
    path: 'phones',
    intro: 'Open the Camera on the phone and point it at this square.',
    note: 'Works once, for the next 10 minutes.',
    watch: waitForPhone,
  })
}

export function showInvite() {
  return showCode({
    path: 'invites',
    intro: 'Send this link to one person. They pick their own name and password.',
    note: 'Works once, for the next 7 days.',
    isInvite: true,
  })
}

export function showWelcome() {
  $('page').replaceChildren(el('div', { className: 'settings welcome' },
    el('h2', { className: 'headline' }, `You’re all set, ${currentUser().name}`),
    el('ol', {},
      el('li', {}, el('strong', {}, 'Keep PhotoTin handy'), 'In Safari, tap the Share button, then “Add to Home Screen”.'),
      el('li', {}, el('strong', {}, 'Add your photos'), 'Pick as many as you like. Anything already here is skipped.')),
    el('button', { className: 'solid', onclick: () => $('files').click() }, 'Choose photos'),
    el('a', { href: '#photos', className: 'later' }, 'Not now')))
}

// Where family finds PhotoTin when they are not on the same Wi-Fi.
export async function showAway() {
  const { address } = await api('address')
  if (location.hash !== '#away') return
  const input = el('input', { inputMode: 'url', autocapitalize: 'none', placeholder: 'photos.example.com', value: address })
  const form = el('form', { className: 'settings code' },
    el('p', { className: 'lead' }, 'What address opens PhotoTin from outside your home?'),
    el('p', { className: 'hint' }, 'Phones, links and invites use it when they are not on your Wi-Fi. Leave it empty if PhotoTin is only for home.'),
    el('label', {}, 'Address', input),
    el('button', { className: 'solid' }, 'Save'),
    el('p', { className: 'hint' }, 'Use an https:// address to keep passwords and photos private.'))
  form.onsubmit = async event => {
    event.preventDefault()
    await api('address', 'PUT', new URLSearchParams({ address: input.value }))
    await loadSession()
    notify(input.value.trim() ? 'Saved. Phones pick it up the next time they open PhotoTin.' : 'PhotoTin now only works at home.')
  }
  $('page').replaceChildren(form)
}

async function showCode(options) {
  const page = location.hash
  const address = localStorage.getItem('address') ?? ''
  if (isOnlyHere && !address && !hasPublicAddress()) return showAddressForm(options)

  const ticket = await api(options.path, 'POST', new URLSearchParams(address && { address }))
  if (location.hash !== page) return
  $('page').replaceChildren(el('div', { className: 'settings code' },
    el('p', { className: 'lead' }, options.intro),
    el('img', { src: ticket.qr, alt: 'Code to scan with a phone’s camera' }),
    el('button', { className: options.isInvite ? 'solid' : '', onclick: event => sendLink(ticket, options, event.target) }, 'Copy link'),
    el('p', { className: 'hint' }, options.note),
    el('button', { onclick: () => showAddressForm(options) }, 'Phone can’t open it?')))
  options.watch?.(ticket, page)
}

async function waitForPhone({ id }, page) {
  await new Promise(resolve => setTimeout(resolve, 2000))
  if (location.hash !== page) return
  const { added } = await api(`phones/${id}`)
  if (!added) return waitForPhone({ id }, page)
  $('page').replaceChildren(el('div', { className: 'settings code' },
    el('h2', { className: 'headline' }, 'Phone added'),
    el('p', { className: 'lead' }, 'Carry on there. Its photos will show up here.'),
    el('a', { href: '#photos', className: 'solid' }, 'Done')))
}

// "localhost" only works on the computer PhotoTin runs on, so a phone needs another way in.
function showAddressForm(options) {
  const input = el('input', {
    type: 'url',
    required: true,
    placeholder: 'http://192.168.1.20:8080',
    value: localStorage.getItem('address') ?? (isOnlyHere ? '' : location.origin),
  })
  const form = el('form', { className: 'settings code' },
    el('p', { className: 'lead' }, 'What address does the phone use to reach PhotoTin?'),
    el('p', { className: 'hint' }, 'Use this computer’s network address, such as http://192.168.1.20:8080. The phone needs to be on the same Wi-Fi.'),
    el('label', {}, 'Address', input),
    el('button', { className: 'solid' }, 'Continue'))
  form.onsubmit = event => {
    event.preventDefault()
    localStorage.setItem('address', input.value.trim())
    showCode(options).catch(error => {
      localStorage.removeItem('address')
      notify(error.message)
    })
  }
  $('page').replaceChildren(form)
  input.focus()
}

async function sendLink({ link }, { isInvite }, button) {
  if (isInvite && navigator.share) return navigator.share({ title: 'Join my PhotoTin', url: link }).catch(() => {})
  if (navigator.clipboard) await navigator.clipboard.writeText(link)
  else copyOldWay(link)
  button.textContent = 'Copied'
}

function copyOldWay(text) {
  const input = el('input', { value: text })
  document.body.append(input)
  input.select()
  document.execCommand('copy')
  input.remove()
}
