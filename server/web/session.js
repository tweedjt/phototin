import { $ } from './dom.js'
import { canUsePasskeys, signInWithPasskey } from './passkeys.js'

let user = null
let needsSetup = false
let version = ''
let publicAddress = ''
let hasDrive = false
let plan = null
let onPhone = false
let knowsPassword = true
let ticket = null
let trashDays = 0

export const currentUser = () => user
export const addressForOthers = () => publicAddress || location.origin
// Only homelabbers who set PHOTOTIN_COPY see the server's own second copy.
export const hasCopyDrive = () => hasDrive
// How long things stay in the trash, or 0 for as long as people like.
export const daysInTrash = () => trashDays
export const hasPassword = () => knowsPassword
export const currentPlan = () => plan
// PhotoTin runs inside the app, for someone without a server.
export const isOnPhone = () => onPhone
export const hasPublicAddress = () => publicAddress !== ''
export const appVersion = () => version
export const initial = name => [...name][0].toUpperCase()
export const isAdmin = () => user.isAdmin
export const isMine = asset => asset.ownerId === user.id

// Returns whether someone is signed in, and otherwise asks them to.
export async function loadSession() {
  const response = await fetch('/api/session')
  const session = await response.json()
  user = session.user
  needsSetup = session.needsSetup
  version = session.version
  publicAddress = session.address
  hasDrive = session.hasCopyDrive
  plan = session.plan
  onPhone = session.isOnPhone
  knowsPassword = session.hasPassword
  trashDays = session.trashDays
  if (user) {
    showWhoIsSignedIn()
    return true
  }
  if (!$('login').open) askToSignIn()
  return false
}

// Someone arrived by scanning a phone's code or opening an invite.
export async function openTicket(kind, code) {
  const response = await fetch('/api/tickets/look', { method: 'POST', body: new URLSearchParams({ code }) })
  if (!response.ok) {
    history.replaceState(null, '', '/')
    const isSignedIn = await loadSession()
    if (!isSignedIn) $('login-error').textContent = await response.text()
    return isSignedIn
  }
  const { from } = await response.json()
  ticket = { kind, code, from }
  askToSignIn()
  return false
}

// Returns false when the form needs another try, or a code.
export async function signIn(form) {
  const body = new URLSearchParams(new FormData(form))
  if (ticket) body.set('code', ticket.code)
  const response = await fetch(signInPath(), { method: 'POST', body })
  $('login-error').textContent = response.ok ? '' : await response.text()
  if (response.status === 202) {
    showCodeStep(true)
    return false
  }
  if (!response.ok) return false
  if (ticket) history.replaceState(null, '', '/#welcome')
  ticket = null
  $('login').close()
  return true
}

function signInPath() {
  if (ticket) return `/api/tickets/${ticket.kind}`
  return needsSetup ? '/api/setup' : '/api/login'
}

export async function passkeySignIn() {
  $('login-error').textContent = ''
  try {
    await signInWithPasskey()
  } catch (error) {
    const isCancelled = error.name === 'NotAllowedError'
    $('login-error').textContent = isCancelled ? 'No passkey was used.' : error.message
    return false
  }
  $('login').close()
  return true
}

function showWhoIsSignedIn() {
  $('my-initial').textContent = initial(user.name)
  $('my-name').textContent = user.name
  $('me').ariaLabel = `Settings, signed in as ${user.name}`
}

function askToSignIn() {
  const isNewAccount = needsSetup || ticket?.kind === 'invite'
  $('login').querySelector('form').reset()
  $('login-error').textContent = ''
  field('password').autocomplete = isNewAccount ? 'new-password' : 'current-password'
  field('password').minLength = isNewAccount ? 12 : 0
  const isInvitedPhone = ticket?.kind === 'invite' && /iPhone|Android/.test(navigator.userAgent)
  $('login-open-app').hidden = !isInvitedPhone
  $('login-open-app').href = `phototin://invite?link=${encodeURIComponent(location.href)}`
  showCodeStep(false)
  if (!$('login').open) $('login').showModal()
}

function showCodeStep(isCodeStep) {
  const isPhone = ticket?.kind === 'phone'
  $('login-first').hidden = isCodeStep || isPhone
  field('name').disabled = isPhone
  field('password').disabled = isPhone
  const needsCode = isCodeStep || needsSetup
  $('login-code').hidden = !needsCode
  $('login-code-name').textContent = needsSetup ? 'Setup code' : 'Code'
  field('code').required = needsCode
  $('login-passkey').hidden = isCodeStep || needsSetup || ticket !== null || !canUsePasskeys()
  $('login-submit').textContent = submitText()
  $('login-hint').textContent = hint(isCodeStep)
  if (isCodeStep) field('code').focus()
}

function submitText() {
  if (ticket?.kind === 'phone') return 'Connect this phone'
  return needsSetup || ticket ? 'Create my account' : 'Sign in'
}

function hint(isCodeStep) {
  if (isCodeStep) return 'Enter the code from your passwords app, or a recovery code.'
  if (ticket?.kind === 'phone') return `Use ${ticket.from}’s photos on this phone?`
  if (ticket) return `${ticket.from} invited you. Pick a name and a password of at least 12 characters.`
  return needsSetup ? 'Welcome! Your setup code is in PhotoTin’s log: docker compose logs phototin. Pick a name and a password of at least 12 characters.' : ''
}

function field(name) {
  return $('login').querySelector(`[name=${name}]`)
}
