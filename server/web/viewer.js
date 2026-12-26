import { hideSheet, isSheetOpen, showSheet } from './details.js'
import { cellOf, flyClose, flyOpen } from './fly.js'
import { haptic } from './phone-app.js'
import { share } from './send.js'
import { followFingers, isZoomed, resetZoom } from './zoom.js'
import { confirmTrash } from './trash.js'
import { api, isVideo, originalUrl, previewUrl, update } from './api.js'
import { pickAlbum } from './albums.js'
import { $, el, notify } from './dom.js'
import { editAssets } from './editor.js'
import { neighbour } from './grid.js'
import { isMine } from './session.js'
import { followFinger, setBeside, slideTo, takeBeside } from './slide.js'

const viewer = $('viewer')
let current
let beside = {} // the photos before (-1) and after (1) this one
let changed = false
let holdTimer
let refresh

export function openViewer(asset, onChange, cell = null) {
  refresh = onChange
  viewer.classList.remove('bare')
  hideSheet()
  show(asset)
  viewer.showModal()
  flyOpen(cell)
}

// Goes back into the grid. `after` is called once nothing can be seen moving.
function leave(after) {
  flyClose(isZoomed() ? null : cellOf(current), () => {
    viewer.close()
    after?.()
  })
}

// The picture may be on the screen already, when it slid in.
function show(asset, picture = null) {
  current = asset
  resetZoom()
  $('notice').hidePopover()
  $('stage').replaceChildren(isVideo(asset) ? video(asset) : picture ?? photo(asset))
  prepare(asset)
  $('caption').textContent = new Date(asset.takenAt).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
  $('place').textContent = asset.place.split(', ').slice(0, 2).join(', ')
  $('live').hidden = !asset.motion
  $('favorite').ariaPressed = asset.favorite
  const mine = isMine(asset)
  $('trash').hidden = asset.trashed || !mine
  $('share').hidden = asset.trashed
  $('favorite').hidden = !mine
  $('add-to-album').hidden = !mine || asset.hidden
  $('hide').hidden = !mine || asset.trashed
  $('hide').textContent = asset.hidden ? 'Unhide' : 'Hide'
  $('edit').hidden = !mine
  $('restore').hidden = !asset.trashed
  $('download').href = `${originalUrl(asset.id)}?download=1`
  describe(asset)
  if (isSheetOpen()) {
    showMore(asset)
    showSheet(true)
  }
}

// Loads the photos on both sides, so that they are there when someone swipes.
async function prepare(asset) {
  beside = {}
  await Promise.all([-1, 1].map(async direction => {
    const next = await neighbour(asset, direction)
    if (current !== asset || !next) return
    beside[direction] = next
    setBeside(direction, photo(next))
  }))
}

function photo(asset) {
  const image = el('img', { alt: asset.name, src: previewUrl(asset.id, 'thumb') })
  const full = el('img', { src: previewUrl(asset.id, 'view') })
  full.onload = () => { image.src = full.src }
  return image
}

function video(asset) {
  const player = el('video', { src: originalUrl(asset.id), poster: previewUrl(asset.id, 'view'), controls: true, playsInline: true })
  player.onerror = () => {
    player.replaceWith(el('img', { alt: asset.name, src: player.poster }))
    notify('This browser can’t play this video. The original is safe, and you can download it.')
  }
  return player
}

function playLive(muted) {
  if (!current.motion || $('stage').querySelector('video')) return
  const player = el('video', { src: originalUrl(current.motion), playsInline: true, muted, className: 'motion' })
  player.onended = stopLive
  player.onerror = () => {
    stopLive()
    notify('This browser can’t play the video in this Live Photo.')
  }
  $('stage').append(player)
  player.play().catch(() => {})
}

function stopLive() {
  $('stage').querySelector('.motion')?.remove()
}

function describe(asset) {
  const taken = new Date(asset.takenAt)
  $('when').textContent = taken.toLocaleDateString(undefined, { weekday: 'long', year: 'numeric', month: 'long', day: 'numeric' })
  $('where').textContent = [taken.toLocaleTimeString(undefined, { timeStyle: 'short' }), asset.place].filter(Boolean).join(' · ')
  $('who').hidden = true
  $('facts').replaceChildren(...[
    ['File', asset.name],
    ['Size', `${(asset.size / 1e6).toFixed(1)} MB`],
    ['Camera', asset.camera],
    ['Location', asset.latitude !== null && mapLink(asset)],
    ['Live Photo', asset.motion && el('a', { href: `${originalUrl(asset.motion)}?download=1` }, 'Download video')],
    ['From', !isMine(asset) && asset.owner],
  ].filter(([, value]) => value).flatMap(fact))
}

const fact = ([term, value]) => [el('dt', {}, term), el('dd', {}, value)]

// Who is in the photo, and what is written in it, to read or copy.
async function showMore(asset) {
  const { text, people } = await api(`assets/${asset.id}/text`)
  if (current !== asset || $('text-in')) return
  if (people.length) {
    $('who').hidden = false
    $('who').replaceChildren(...people.map(({ id, name }) => el('a', { href: `#person/${id}`, onclick: () => viewer.close() },
      el('img', { alt: '', src: `/api/faces/people/${id}/picture` }), name)))
  }
  if (text) $('facts').append(el('dt', {}, 'Text'), el('dd', { id: 'text-in' }, text))
  if (isSheetOpen()) showSheet(true)
}

function mapLink({ latitude, longitude }) {
  return el('a', { href: `https://maps.apple.com/?q=${latitude},${longitude}`, target: '_blank', rel: 'noreferrer' }, 'Show in Maps')
}

function step(direction) {
  if (beside[direction] && !isZoomed()) slideTo(direction, () => go(direction))
}

function go(direction) {
  show(beside[direction], takeBeside(direction))
}

async function toggleFavorite() {
  const { favorite } = await update(current, { favorite: !current.favorite })
  current.favorite = favorite
  $('favorite').ariaPressed = favorite
  haptic('press')
  changed = true
}

async function toggleTrash() {
  if (!current.trashed && !confirmTrash([current])) return
  await takeAway({ trashed: !current.trashed })
}

async function toggleHidden() {
  const hidden = !current.hidden
  await takeAway({ hidden })
  if (hidden) notify('Hidden. Find it in Albums, under Hidden.')
}

// After this change the photo is no longer in the grid it was opened from, so the next one is shown.
async function takeAway(changes) {
  const next = await neighbour(current, 1) ?? await neighbour(current, -1)
  await update(current, changes)
  haptic('press')
  await refresh()
  if (next) return show(next)
  viewer.close()
}

async function editCurrent() {
  if (await editAssets([current]) === false) return
  await refresh()
  show(await api(`assets/${current.id}`))
}

$('close').onclick = () => leave()
$('previous').onclick = () => step(-1)
$('next').onclick = () => step(1)
$('favorite').onclick = toggleFavorite
$('add-to-album').onclick = () => pickAlbum([current])
$('share').onclick = () => share([current])
$('trash').onclick = toggleTrash
$('restore').onclick = toggleTrash
$('info').onclick = () => showSheet(!isSheetOpen())
$('details').addEventListener('opening', () => showMore(current))
$('edit').onclick = editCurrent
$('hide').onclick = toggleHidden
$('live').onclick = () => playLive(false)

// Hold to play. Muted, because browsers only allow sound after a tap.
$('stage').addEventListener('pointerdown', () => { holdTimer = setTimeout(playLive, 300, true) })
$('stage').addEventListener('pointermove', ({ movementX, movementY }) => {
  if (Math.hypot(movementX, movementY) > 4) clearTimeout(holdTimer)
})
const endHold = () => {
  clearTimeout(holdTimer)
  if ($('stage').querySelector('.motion')?.muted) stopLive()
}
$('stage').addEventListener('pointerup', endHold)
$('stage').addEventListener('pointercancel', endHold)
$('stage').addEventListener('contextmenu', event => current.motion && event.preventDefault())

followFinger({ neighbours: direction => Boolean(beside[direction]), go, close: leave })
followFingers({
  onTap() {
    if (isSheetOpen()) showSheet(false)
    else if (viewer.open) viewer.classList.toggle('bare')
  },
})

document.addEventListener('keydown', ({ key }) => {
  if (!viewer.open || document.querySelector('.sheet[open]')) return
  if (key === 'ArrowLeft') step(-1)
  if (key === 'ArrowRight') step(1)
})
viewer.addEventListener('close', () => {
  slideTo(0)
  hideSheet()
  $('stage').replaceChildren()
  if (changed) refresh()
  changed = false
})
