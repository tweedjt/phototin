import { api, previewUrl, showQuickly } from './api.js'
import { $, el, icon, notify, plural } from './dom.js'
import { currentUser } from './session.js'

const collections = [
  ['faces', 'people', 'People'],
  ['recaps', 'recap', 'Your years'],
  ['videos', 'video', 'Videos'],
  ['favorites', 'heart', 'Favorites'],
  ['similar', 'similar', 'Similar photos'],
  ['shares', 'share', 'Shared links'],
  ['hidden', 'hidden', 'Hidden'],
  ['trash', 'trash', 'Trash'],
]

export const showAlbums = () => showQuickly('albums', drawAlbums)

function drawAlbums(albums) {
  if (location.hash !== '#albums') return
  $('page').replaceChildren(
    el('div', { className: 'albums' }, ...albums.map(card)),
    el('div', { className: 'collections' }, ...collections.map(collection)),
  )
}

export async function createAlbum() {
  const name = await askName()
  return name && api('albums', 'POST', { name })
}

export async function renameAlbum(album) {
  const name = await askName(album.name)
  if (name) await api(`albums/${album.id}`, 'PATCH', { name })
}

export async function pickAlbum(assets) {
  const album = await chooseAlbum()
  if (!album) return false
  await addToAlbum(album.id, assets)
  notify(`Added to ${album.name}`)
  return true
}

// Returns false when nothing was changed.
export async function chooseMembers(album) {
  const people = (await api('people')).filter(({ id }) => id !== currentUser().id)
  if (!people.length) {
    notify('There is nobody else yet. An admin can add people under Settings.')
    return false
  }
  const boxes = people.map(({ id, name }) => el('input', { type: 'checkbox', value: id, checked: album.members.includes(id), ariaLabel: name }))
  $('member-list').replaceChildren(...people.map(({ name }, index) => el('label', { className: 'check' }, boxes[index], name)))
  $('members').returnValue = 'cancel'
  $('members').showModal()
  await new Promise(resolve => { $('members').onclose = resolve })
  if ($('members').returnValue !== 'save') return false

  const ids = boxes.filter(box => box.checked).map(box => Number(box.value))
  await api(`albums/${album.id}/people`, 'PUT', { ids })
}

export function addToAlbum(id, assets) {
  return Promise.all(assets.map(asset => api(`albums/${id}/assets/${asset.id}`, 'PUT')))
}

async function chooseAlbum() {
  const albums = await api('albums')
  if (!albums.length) return createAlbum()

  return new Promise(resolve => {
    const choose = choice => {
      resolve(choice)
      $('picker').close()
    }
    $('picker-list').replaceChildren(...albums.map(album => el('button', { onclick: () => choose(album) }, album.name)))
    $('picker-new').onclick = () => choose(createAlbum())
    $('picker-cancel').onclick = () => $('picker').close()
    $('picker').onclose = () => resolve(null)
    $('picker').showModal()
  })
}

export function askName(current = '', label = 'Album name') {
  $('namer-label').textContent = label
  $('album-name').value = current
  $('namer').returnValue = 'cancel'
  $('namer').showModal()
  $('album-name').select()
  return new Promise(resolve => {
    $('namer').onclose = () => resolve($('namer').returnValue === 'save' && $('album-name').value.trim())
  })
}

function card(album) {
  const cover = album.cover ? el('img', { alt: '', loading: 'lazy', src: previewUrl(album.cover, 'thumb') }) : icon('albums')
  return el('a', { href: `#album/${album.id}` },
    el('span', { className: 'cover' }, cover),
    el('strong', {}, album.name),
    el('small', {}, albumNote(album)))
}

function albumNote({ count, owner, isMine, members }) {
  if (!isMine) return `${plural(count, 'item')}, from ${owner}`
  return members.length ? `${plural(count, 'item')}, shared` : plural(count, 'item')
}

function collection([view, symbol, name]) {
  return el('a', { href: `#${view}` }, icon(symbol), name)
}
