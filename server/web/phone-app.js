import { $, el } from './dom.js'

// The iPhone and Android apps show these pages, and look after backing up the phone itself.
// It calls window.showPhone with what to say, and listens for button presses.
const android = window.PhotoTinAndroid
const app = android
  ? { postMessage: message => android.post(JSON.stringify(typeof message === 'string' ? { say: message } : message)) }
  : window.webkit?.messageHandlers?.phototin
const card = el('section', { className: 'phone', hidden: true })
const strip = el('a', { id: 'sending', href: '#backup', hidden: true })
let wasSending = false
let hiding = 0

export const isInApp = Boolean(app)
export const isAndroid = Boolean(android)
export const thisPhone = isAndroid ? 'this phone' : 'this iPhone'

// Only an app that sells plans says so.
let sellsPlans = false
window.sellPlans = () => { sellsPlans = true }
// So does one that has PhotoTin accounts.
let offersAccount = false
window.offerAccount = () => { offersAccount = true }
export const hasAccounts = () => offersAccount
export const canBuyPlans = () => sellsPlans

// Whether the phone may back up without Wi-Fi. Apps from before this setting don't say.
let usesCellular
const cellular = isAndroid ? 'mobile data' : 'cellular data'

export function cellularSetting() {
  if (usesCellular === undefined) return []
  const text = usesCellular ? 'On. Your plan’s data may be used.' : 'Off. New photos wait for Wi-Fi.'
  return [
    el('h2', {}, `Backup from ${thisPhone}`),
    el('ul', {}, el('li', {}, el('span', {}, `Use ${cellular}`, el('small', {}, text)),
      el('button', { onclick: () => tellApp(usesCellular ? 'wifi-only' : 'any-connection') }, usesCellular ? 'Turn off' : 'Turn on'))),
  ]
}

// Apps that can keep a key with someone's passwords say so. Everyone else saves a file.
let keepsKeys = false
window.keepKeys = () => { keepsKeys = true }
export const canKeepKey = () => keepsKeys

// Apps that can ask for Face ID, or how else the phone is unlocked, say so.
let asksPhone = false
window.askPhone = () => { asksPhone = true }
export const canAskPhone = () => asksPhone

export const tellApp = message => app?.postMessage(message)

// A small tap that can be felt: 'tick' while choosing, 'press' for something that happened.
export function haptic(kind) {
  if (isInApp) tellApp(`haptic-${kind}`)
  else navigator.vibrate?.(kind === 'tick' ? 5 : 12)
}

export function phoneCard() {
  return isInApp ? card : ''
}

// Every tab shows a running backup, how it ended, and why it stopped.
function showStrip({ headline, advice, detail, progress, action }) {
  const isSending = action === 'pause'
  clearTimeout(hiding)
  if (isSending || wasSending) {
    strip.hidden = false
    strip.replaceChildren(
      el('strong', {}, headline),
      isSending ? '' : el('small', {}, advice),
      detail ? el('small', {}, detail) : '',
      isSending ? el('progress', { max: 1, value: progress, ariaLabel: 'Backup' }) : '')
  }
  if (!isSending) hiding = setTimeout(() => { strip.hidden = true }, 6000)
  wasSending = isSending
}

window.showPhone = status => {
  const { headline, advice, detail, progress, action, button, done } = status
  showStrip(status)
  if (status.usesCellular !== usesCellular) {
    usesCellular = status.usesCellular
    window.dispatchEvent(new CustomEvent('phone-setting'))
  }
  card.hidden = false
  card.replaceChildren(
    el('small', {}, isAndroid ? 'This phone' : 'This iPhone'),
    el('h2', {}, headline),
    detail ? el('p', { className: 'detail' }, detail) : '',
    el('p', {}, advice),
    progress === null ? '' : el('progress', { max: 1, value: progress }),
    el('div', { className: 'choices' },
      action ? el('button', { className: 'solid', onclick: () => app.postMessage(action) }, button) : '',
      el('button', { onclick: () => app.postMessage('disconnect') }, 'Disconnect')))
  window.dispatchEvent(new CustomEvent('phone-progress', { detail: done }))
}

// With the Glass theme, the app draws the tab bar itself. It hides when something covers the page.
let tab = ''

export function watchPages(currentTab) {
  tab = currentTab
  describePage()
}

function describePage() {
  const isCovered = document.querySelector('dialog[open], #hold:popover-open, #selection:not([hidden]), #progress:not([hidden])')
  const needsAttention = document.querySelector('#backup-tab.attention') !== null
  const isGlass = document.documentElement.dataset.theme === 'glass'
  app?.postMessage({ tab, needsAttention, showsBar: isGlass && !isCovered && tab !== '' })
}

window.useNativeBar = () => document.body.classList.add('native-bar')

// Choosing the tab that is open goes back to the top, where the newest photos are.
window.openTab = name => {
  if (location.hash === `#${name}`) window.scrollTo({ top: 0, behavior: 'smooth' })
  else location.hash = `#${name}`
}

// The back button of an Android phone closes what is on top, and then goes back a page.
window.goBackInApp = () => {
  const top = [...document.querySelectorAll('dialog[open]:not(#login), [popover]:popover-open:not(#notice)')].at(-1)
  if (top) {
    if (top.id === 'viewer') $('close').click()
    else if (top.id === 'hold') top.querySelector('.hold-shade')?.click()
    else if (top.close) top.close('cancel')
    else top.hidePopover()
    return true
  }
  const isHome = location.hash === '#photos' || $('login').open
  if (!isHome) $('back').click()
  return !isHome
}

if (isInApp) {
  document.body.classList.add('in-app')
  document.body.append(strip)
  const watcher = new MutationObserver(describePage)
  watcher.observe(document.documentElement, { attributes: true, subtree: true, attributeFilter: ['open', 'hidden', 'data-theme', 'class'] })
  $('hold').addEventListener('toggle', describePage) // opening it changes no attribute
  app.postMessage('ready')
}
