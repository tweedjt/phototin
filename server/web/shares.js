import { api } from './api.js'
import { $, el, icon, notify, plural } from './dom.js'
import { addressForOthers } from './session.js'

const linkFor = token => `${addressForOthers()}/s/${token}`

export async function shareAssets(assets, name = '') {
  if (!assets.length) return notify('There is nothing to share yet.')
  $('share-name').value = name
  $('share-summary').textContent = plural(assets.length, 'item')
  $('sharer').returnValue = 'cancel'
  $('sharer').showModal()
  await new Promise(resolve => { $('sharer').onclose = resolve })
  if ($('sharer').returnValue !== 'create') return false

  const share = await api('shares', 'POST', {
    name: $('share-name').value,
    days: Number($('share-days').value),
    ids: assets.map(({ id }) => id),
  })
  showLink(share.token)
}

// Returns false so the page is not reloaded, which would interrupt it as the download starts.
export function downloadAssets(assets) {
  if (!assets.length) return notify('There is nothing to download yet.')
  $('download-form').elements.ids.value = assets.map(({ id }) => id).join()
  $('download-form').submit()
  return false
}

export async function showShares() {
  const shares = await api('shares')
  if (location.hash !== '#shares') return
  $('page').replaceChildren(shares.length
    ? el('div', { className: 'shares' }, el('ul', {}, ...shares.map(row)))
    : el('p', { className: 'empty' }, 'No active links. Select photos, then tap Share and choose Create link.'))
}

function row({ token, name, expiresAt, count }) {
  const expires = new Date(expiresAt).toLocaleDateString(undefined, { dateStyle: 'medium' })
  return el('li', {},
    el('a', { href: linkFor(token), target: '_blank' }, name || 'Untitled', el('small', {}, `${plural(count, 'item')}, until ${expires}`)),
    el('button', { className: 'tool', ariaLabel: 'Show link', onclick: () => showLink(token) }, icon('share')),
    el('button', { className: 'danger', onclick: () => stopSharing(token) }, 'Stop'))
}

async function stopSharing(token) {
  if (!confirm('Stop sharing? The link will no longer work.')) return
  await api(`shares/${token}`, 'DELETE')
  await showShares()
}

function showLink(token) {
  $('link-url').value = linkFor(token)
  $('link').showModal()
  $('link-url').select()
}

// The clipboard API only exists over HTTPS, so plain HTTP uses the older command.
async function copyLink() {
  $('link-url').select()
  if (navigator.clipboard) await navigator.clipboard.writeText($('link-url').value)
  else document.execCommand('copy')
  $('copy-link').textContent = 'Copied'
  setTimeout(() => { $('copy-link').textContent = 'Copy link' }, 2000)
}

$('copy-link').onclick = copyLink
