import { api } from './api.js'

const isAddress = /^[\d.]+$|^\[/

export const canUsePasskeys = () =>
  isSecureContext && 'PublicKeyCredential' in window && !isAddress.test(window.location.hostname)

export async function createPasskey(password) {
  const { ceremony, options } = await api('passkeys/start', 'POST', password)
  const { publicKey } = options
  publicKey.challenge = toBytes(publicKey.challenge)
  publicKey.user.id = toBytes(publicKey.user.id)
  publicKey.excludeCredentials = publicKey.excludeCredentials?.map(withBytes)
  const credential = await navigator.credentials.create({ publicKey })
  await api(`passkeys/finish?ceremony=${ceremony}`, 'POST', toJSON(credential, ['clientDataJSON', 'attestationObject']))
}

export async function signInWithPasskey() {
  const { ceremony, options } = await api('passkey-login/start', 'POST')
  const { publicKey } = options
  publicKey.challenge = toBytes(publicKey.challenge)
  const credential = await navigator.credentials.get({ publicKey })
  const fields = ['clientDataJSON', 'authenticatorData', 'signature', 'userHandle']
  await api(`passkey-login/finish?ceremony=${ceremony}`, 'POST', toJSON(credential, fields))
}

function toJSON({ id, rawId, type, response }, fields) {
  const values = fields.map(field => [field, toText(response[field])])
  return { id, rawId: toText(rawId), type, response: Object.fromEntries(values) }
}

const withBytes = credential => ({ ...credential, id: toBytes(credential.id) })

function toBytes(text) {
  const binary = atob(text.replaceAll('-', '+').replaceAll('_', '/'))
  return Uint8Array.from(binary, character => character.charCodeAt(0))
}

function toText(buffer) {
  const binary = Array.from(new Uint8Array(buffer), byte => String.fromCharCode(byte)).join('')
  return btoa(binary).replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '')
}
