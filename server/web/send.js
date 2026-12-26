import { originalUrl } from './api.js'
import { $, notify, plural } from './dom.js'
import { isAndroid, isInApp, tellApp } from './phone-app.js'
import { isMine, isOnPhone } from './session.js'
import { shareAssets } from './shares.js'

const canSend = isAndroid || Boolean(navigator.canShare?.({ files: [new File([''], 'a.jpg', { type: 'image/jpeg' })] }))

// The iPhone app shows Apple's share sheet, with "Create link" in it. Elsewhere this asks first.
export async function share(assets) {
  if (!assets.length) return false
  const canLink = !isOnPhone() && assets.every(asset => isMine(asset) && !asset.hidden)
  if (isInApp && !isAndroid) {
    known = assets
    tellApp({ photos: assets.map(({ id, name }) => ({ id, name })), canLink })
    return false
  }
  if (!canSend) return canLink ? shareAssets(assets) : notify('Only your own photos can be shared by link, and not while they are hidden.')
  $('send-title').textContent = plural(assets.length, 'item')
  $('send-link').hidden = !canLink
  const choice = await ask()
  if (choice === 'link') return shareAssets(assets)
  if (choice === 'send' && isAndroid) tellApp({ photos: assets.map(({ id, name }) => ({ id, name })) })
  else if (choice === 'send') await send(assets)
  return false
}

let known = []
// The app calls this when "Create link" was chosen.
window.shareByLink = () => shareAssets(known)

function ask() {
  $('sender').returnValue = 'cancel'
  $('sender').showModal()
  return new Promise(resolve => { $('sender').onclose = () => resolve($('sender').returnValue) })
}

async function send(assets) {
  notify('Getting ready…')
  const files = await Promise.all(assets.map(async ({ id, name, mime }) => new File([await (await fetch(originalUrl(id))).blob()], name, { type: mime })))
  $('notice').hidePopover()
  try {
    await navigator.share({ files })
  } catch (error) {
    if (error.name !== 'NotAllowedError') return // called off
    // Loading took so long that the browser wants another tap.
    $('send-title').textContent = 'Ready to send'
    $('send-link').hidden = true
    if (await ask() === 'send') await navigator.share({ files }).catch(() => {})
  }
}
