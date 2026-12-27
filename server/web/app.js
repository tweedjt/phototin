import { addToAlbum, chooseMembers, createAlbum, pickAlbum, renameAlbum, showAlbums } from './albums.js'
import { api, prepare, recall, remember, update } from './api.js'
import { editAssets } from './editor.js'
import { refreshStatus, showBackup } from './backup.js'
import { $, el, notify } from './dom.js'
import { leaveGrid, showGrid } from './grid.js'
import { areaTitle, prepareMap, showMap } from './map.js'
import { dayTitle, memoriesStrip } from './memories.js'
import { haptic, isInApp, tellApp, watchPages } from './phone-app.js'
import { showAddPhone, showAway, showInvite, showWelcome } from './phones.js'
import { searchText, setSearch, showSuggestions } from './search.js'
import { showAccount, showPeople, showSettings } from './people.js'
import { showSetupCheck } from './setup.js'
import { leaveHidden, showHidden } from './hidden.js'
import { hidePerson, namePerson, notThisPerson, showFaces } from './faces.js'
import { recapInvite, showRecap, showRecaps } from './recap.js'
import { watchHolding } from './hold.js'
import { watchScrolling } from './scrubber.js'
import { share } from './send.js'
import { watchDragging } from './select.js'
import { showExport } from './export.js'
import { confirmTrash, trashNote } from './trash.js'
import { showImport } from './import.js'
import { showCloud } from './cloud.js'
import { showSecondCopy } from './copy.js'
import { isMine, loadSession, openTicket, passkeySignIn, signIn } from './session.js'
import { isSelecting, selectedAssets, setSelecting, toggleSelected } from './select.js'
import { downloadAssets, shareAssets, showShares } from './shares.js'
import { showSimilar } from './similar.js'
import { uploadFiles } from './upload.js'
import { openViewer } from './viewer.js'

const grids = {
  photos: { title: 'Photos', query: 'view=library', empty: 'Tap + to add photos and videos.' },
  videos: { title: 'Videos', query: 'view=videos', empty: 'No videos yet.' },
  favorites: { title: 'Favorites', query: 'view=favorites', empty: 'No favorites yet.' },
  hidden: { title: 'Hidden', query: 'view=hidden', empty: 'Nothing is hidden.' },
  trash: { title: 'Trash', query: 'view=trash', empty: 'Trash is empty.' },
}
const titles = { albums: 'Albums', backup: 'Backup', map: 'Map', search: 'Search', shares: 'Shared links', similar: 'Similar photos', account: 'Password and security', people: 'Family and friends', faces: 'People', recaps: 'Your years', recap: 'Your year', settings: 'Settings', 'add-phone': 'Add a phone', 'add-person': 'Invite someone', welcome: 'Welcome', away: 'Away from home', import: 'Import photos', export: 'Download everything', 'setup-check': 'Setup check', 'second-copy': 'Second copy', cloud: 'PhotoTin Cloud' }
const pages = { albums: showAlbums, backup: showBackup, map: showMap, search: showSuggestions, shares: showShares, similar: showSimilar, account: showAccount, people: showPeople, faces: showFaces, recaps: showRecaps, recap: () => showRecap(pageId), settings: showSettings, 'add-phone': showAddPhone, 'add-person': showInvite, welcome: showWelcome, away: showAway, import: showImport, export: showExport, 'setup-check': showSetupCheck, 'second-copy': showSecondCopy, cloud: showCloud }
const tabs = ['photos', 'albums', 'search', 'map', 'backup']
const parentTab = { recaps: 'albums', recap: 'recaps', faces: 'albums', person: 'faces', area: 'map', day: 'photos', settings: 'photos', account: 'settings', people: 'settings', 'add-phone': 'settings', away: 'settings', import: 'settings', export: 'settings', 'setup-check': 'settings', 'second-copy': 'settings', cloud: 'backup', 'add-person': 'people', shares: 'settings', welcome: 'photos' }
const ticketPages = ['phone', 'invite']
let album = null
let person = null
let pageId = ''
let place = -1
let searchTimer
let arrived = 0
let arrivalTimer = null

async function navigate() {
  if (ticketPages.some(page => location.hash.startsWith(`#${page}/`))) return start()
  if (!location.hash) return location.replace('#photos')
  const [page, id = ''] = location.hash.slice(1).split('/').map(decodeURIComponent)
  if (!grids[page] && !titles[page] && !['album', 'area', 'day', 'person'].includes(page)) return location.replace('#photos')
  pageId = id
  setSelecting(false)
  album = page === 'album' ? await findAlbum(id) : null
  if (page === 'album' && !album) return location.replace('#albums')
  person = page === 'person' ? (await api('faces/people')).find(someone => someone.id === Number(id)) : null
  if (page === 'person' && !person) return location.replace('#faces')
  $('name-person').textContent = person?.name ? 'Change name' : 'Add a name'
  $('hide-person').textContent = person?.hidden ? 'Show person' : 'Hide person'

  const tab = tabs.includes(page) ? page : parentTab[page] ?? 'albums'
  $('back').hash = tab
  rememberPlace()
  setSearch(page === 'search' ? id : '')
  document.body.dataset.page = page
  document.body.classList.remove('is-locked')
  leaveHidden(page)
  document.body.classList.toggle('borrowed-album', Boolean(album && !album.isMine))
  const highlighted = page === 'settings' ? page : tab === 'faces' || tab === 'recaps' ? 'albums' : tab // Settings is not part of any tab
  document.querySelectorAll('nav a').forEach(link => { link.ariaCurrent = link.hash === `#${highlighted}` ? 'page' : null })
  watchPages(page === 'recap' ? '' : highlighted) // a recap fills the screen
  window.scrollTo(0, 0)
  await render()
}

// Numbers each page visited, so that Back knows whether there is one to return to.
function rememberPlace() {
  place = history.state?.place ?? place + 1
  history.replaceState({ place }, '')
}

// The link's own address is for when someone opens a page directly.
function goBack(event) {
  if (place === 0) return
  event.preventDefault()
  history.back()
}

async function findAlbum(id) {
  const albums = await api('albums')
  return albums.find(album => String(album.id) === id)
}

async function render() {
  const page = document.body.dataset.page
  const grid = gridFor(page)
  $('title').textContent = grid?.title ?? titles[page]
  if (page === 'photos') return showPhotos(grid)
  if (page === 'hidden') return showHidden(() => showGrid(grid.query, grid.empty))
  if (page === 'trash') return showTrash(grid)
  if (grid) return showGrid(grid.query, grid.empty)
  leaveGrid()
  $('jump-label').hidden = true
  await pages[page]()
}

async function showPhotos(grid) {
  const showing = showGrid(grid.query, grid.empty)
  const last = recall('above the photos')
  if (last) $('page').prepend(...last)
  const [strip, invite] = await Promise.all([memoriesStrip(), recapInvite(), showing])
  if (document.body.dataset.page !== 'photos') return
  if (!document.querySelector('.memories')) $('page').prepend(strip)
  if (!document.querySelector('.recap-invite')) $('page').prepend(invite)
  remember('above the photos', [...document.querySelectorAll('.recap-invite, .memories')])
  if (!isInApp) document.querySelector('.empty')?.append(el('a', { className: 'solid', href: '#add-phone' }, 'Add a phone'))
}

async function showTrash(grid) {
  await showGrid(grid.query, grid.empty)
  if (document.body.dataset.page === 'trash' && document.querySelector('.month')) $('page').prepend(trashNote())
}

function gridFor(page) {
  if (page === 'album') {
    return { title: album.name, query: `album=${album.id}`, empty: 'Tap + to add photos and videos to this album.' }
  }
  if (page === 'person') return { title: person.name || 'Who is this?', query: `person=${person.id}`, empty: 'Nothing here.' }
  if (page === 'day') return { title: dayTitle(pageId), query: `day=${pageId}`, empty: 'Nothing here.' }
  if (page === 'area') return { title: areaTitle(), query: `box=${pageId}`, empty: 'Nothing here.' }
  if (page === 'search' && searchText()) {
    return { title: 'Search', query: new URLSearchParams({ search: searchText() }), empty: 'Nothing matches.' }
  }
  return grids[page]
}

function applySearch() {
  if (document.body.dataset.page !== 'search') return
  history.replaceState(history.state, '', `#search/${encodeURIComponent(searchText())}`)
  return render()
}

async function addFiles({ target }) {
  const targetAlbum = album
  const assets = await uploadFiles(target.files)
  target.value = ''
  if (targetAlbum) await addToAlbum(targetAlbum.id, assets)
  await Promise.all([render(), refreshStatus()])
}

// Shows photos as the iPhone app sends them, but only while looking at the newest ones.
function showArrivals({ detail: done }) {
  const isWatching = document.body.dataset.page === 'photos' && window.scrollY < 100
  if (done === arrived || !isWatching || isSelecting() || document.querySelector('dialog[open]')) return
  arrived = done
  arrivalTimer ??= setTimeout(() => {
    arrivalTimer = null
    render()
  }, 1500)
}

const actions = {
  favorite: assets => updateAll(assets, { favorite: true }),
  trash: assets => confirmTrash(assets) && updateAll(assets, { trashed: true }),
  restore: assets => updateAll(assets, { trashed: false }),
  hide: assets => setHidden(assets, true),
  unhide: assets => setHidden(assets, false),
  remove: assets => Promise.all(assets.map(({ id }) => api(`albums/${album.id}/assets/${id}`, 'DELETE'))),
  album: pickAlbum,
  'not-person': assets => notThisPerson(person, assets),
  share,
  edit: editAssets,
  download: downloadAssets,
}

const worksOnAnyone = [actions.download, actions.remove, actions.share]

const updateAll = (assets, changes) => Promise.all(assets.map(asset => update(asset, changes)))

async function setHidden(assets, hidden) {
  await updateAll(assets, { hidden })
  if (hidden) notify('Hidden. Find it in Albums, under Hidden.')
}

async function applyToSelected({ target }) {
  const action = actions[target.closest('[data-action]')?.dataset.action]
  if (!action) return
  const chosen = selectedAssets()
  const allowed = worksOnAnyone.includes(action) ? chosen : chosen.filter(isMine)
  if (allowed.length < chosen.length) notify('Only your own photos can be changed.')
  if (!allowed.length) return
  const result = await action(allowed)
  if (result === false) return
  setSelecting(false)
  await render()
}

async function emptyTrash() {
  if (!confirm('Permanently delete everything in the trash? This can’t be undone.')) return
  await api('trash', 'DELETE')
  await render()
}

async function deleteAlbum() {
  $('album-options').hidePopover()
  if (!confirm(`Delete the album “${album.name}”? Its photos stay in your library.`)) return
  await api(`albums/${album.id}`, 'DELETE')
  location.hash = '#albums'
}

async function start() {
  const [page, code] = location.hash.slice(1).split('/')
  const isTicket = ticketPages.includes(page)
  if (!await (isTicket ? openTicket(page, code) : loadSession())) return
  await Promise.all([navigate(), refreshStatus()])
  setTimeout(() => prepareTabs().catch(() => {}), 1000) // opening the tab says what is wrong
}

// So that the first look at each tab is quick too.
async function prepareTabs() {
  await prepare('albums', 'suggestions', 'map')
  await prepareMap()
}

$('files').onchange = addFiles
$('back').onclick = goBack
$('selection').onclick = applyToSelected
$('empty-trash').onclick = emptyTrash
$('delete-album').onclick = deleteAlbum
const albumAssets = () => api(`assets?album=${album.id}`)
$('share-album').onclick = async () => {
  $('album-options').hidePopover()
  await shareAssets((await albumAssets()).filter(isMine), album.name)
}
$('download-album').onclick = async () => {
  $('album-options').hidePopover()
  downloadAssets(await albumAssets())
}
$('album-people').onclick = async () => {
  $('album-options').hidePopover()
  if (await chooseMembers(album) !== false) await navigate()
}
$('leave-album').onclick = async () => {
  $('album-options').hidePopover()
  if (!confirm(`Leave “${album.name}”? Your photos will be taken out of it.`)) return
  await api(`albums/${album.id}/people/me`, 'DELETE')
  location.hash = '#albums'
}
$('rename-album').onclick = async () => {
  $('album-options').hidePopover()
  await renameAlbum(album)
  await navigate()
}
$('title').onclick = () => person && $('name-person').click()
$('name-person').onclick = async () => {
  $('person-options').hidePopover()
  const id = await namePerson(person)
  if (id === person.id) return navigate()
  if (id) location.replace(`#person/${id}`)
}
$('hide-person').onclick = async () => {
  $('person-options').hidePopover()
  await hidePerson(person)
  location.hash = '#faces'
}
$('new-album').onclick = async () => {
  const created = await createAlbum()
  if (created) location.hash = `#album/${created.id}`
}
$('page').onclick = ({ target }) => {
  const cell = target.closest('.cells button')
  if (!cell) return
  if (isSelecting()) return toggleSelected(cell)
  openViewer(cell.asset, render, cell)
}
$('login').querySelector('form').onsubmit = async event => {
  event.preventDefault()
  if (await signIn(event.target)) await start()
}
$('login-passkey').onclick = async () => {
  if (await passkeySignIn()) await start()
}
$('login').oncancel = event => event.preventDefault()

$('search').addEventListener('input', () => {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(applySearch, 250)
})
// How much of the page the keyboard covers, for the small windows at the bottom.
visualViewport.addEventListener('resize', () => {
  const covered = visualViewport.scale === 1 ? innerHeight - visualViewport.height : 0
  document.documentElement.style.setProperty('--keyboard', `${Math.max(0, covered)}px`)
})
window.addEventListener('phone-progress', showArrivals)
window.addEventListener('hashchange', navigate)
window.addEventListener('signed-out', () => {
  tellApp('signed-out')
  loadSession()
})
window.addEventListener('unhandledrejection', ({ reason }) => $('login').open || notify(reason.message))
// What holding a photo in the grid offers.
async function act(action, asset) {
  if (await action([asset]) === false) return
  haptic('press')
  await render()
}
watchHolding({
  favorite: asset => act(assets => updateAll(assets, { favorite: !asset.favorite }), asset),
  share: asset => share([asset]),
  album: asset => pickAlbum([asset]),
  select: asset => {
    setSelecting(true)
    toggleSelected([...document.querySelectorAll('.cells button')].find(cell => cell.asset?.id === asset.id))
  },
  trash: asset => act(actions.trash, asset),
  restore: asset => act(actions.restore, asset),
  hide: asset => act(actions.hide, asset),
  unhide: asset => act(actions.unhide, asset),
})
watchDragging()
watchScrolling()
document.querySelector('nav').addEventListener('click', event => {
  const link = event.target.closest('a')
  if (!link || link.hash !== location.hash) return
  event.preventDefault()
  window.openTab(link.hash.slice(1))
})
start()
