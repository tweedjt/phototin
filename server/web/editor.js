import { api } from './api.js'
import { $, el, plural } from './dom.js'

const coordinates = /^\s*(-?\d+(?:\.\d+)?)\s*,\s*(-?\d+(?:\.\d+)?)\s*$/
let location = null
let searchTimer

// Returns false when nothing was changed.
export async function editAssets(assets) {
  const [first] = assets.map(({ takenAt }) => takenAt).sort()
  const isBatch = assets.length > 1
  const places = new Set(assets.map(({ place }) => place))

  location = null
  $('edit-summary').textContent = isBatch ? `${plural(assets.length, 'item')}, starting with the earliest` : assets[0].name
  $('edit-date').value = first
  $('edit-spacing').checked = true
  $('edit-spacing-label').hidden = !isBatch
  $('edit-place').value = places.size === 1 ? assets[0].place : ''
  $('edit-place').placeholder = places.size > 1 ? 'Several places' : 'Town, or latitude, longitude'
  $('edit-places').replaceChildren()
  requireChoice(false)
  $('edit-clear').hidden = assets.every(({ latitude }) => latitude === null)
  $('edit-revert').hidden = !assets.some(({ edited }) => edited)

  const choice = await openEditor()
  const ids = assets.map(({ id }) => id)
  if (choice === 'revert') return api('edit', 'POST', { ids, revert: true })
  if (choice !== 'save') return false

  const takenAt = $('edit-date').value.padEnd(19, ':00')
  const isSameDate = assets.every(asset => asset.takenAt === takenAt)
  const keepSpacing = isBatch && $('edit-spacing').checked
  const isDateChanged = !isSameDate && (takenAt !== first || !keepSpacing)
  if (!isDateChanged && !location) return false
  return api('edit', 'POST', { ids, ...(isDateChanged && { takenAt, keepSpacing }), ...location })
}

function openEditor() {
  $('editor').returnValue = 'cancel'
  $('editor').showModal()
  return new Promise(resolve => { $('editor').onclose = () => resolve($('editor').returnValue) })
}

async function suggestPlaces() {
  const text = $('edit-place').value
  const typed = text.match(coordinates)
  location = typed && { latitude: Number(typed[1]), longitude: Number(typed[2]) }
  requireChoice(text.trim() && !typed)
  const places = typed || !text.trim() ? [] : await api(`places?${new URLSearchParams({ search: text })}`)
  if ($('edit-place').value === text) $('edit-places').replaceChildren(...places.map(suggestion))
}

function requireChoice(isUnclear) {
  $('edit-place').setCustomValidity(isUnclear ? 'Choose a place from the list, or enter latitude, longitude.' : '')
}

function suggestion({ label, latitude, longitude }) {
  return el('button', { type: 'button', onclick: () => choose(label, { latitude, longitude }) }, label)
}

function choose(label, chosen) {
  location = chosen
  $('edit-place').value = label
  requireChoice(false)
  $('edit-places').replaceChildren()
}

$('edit-place').oninput = () => {
  location = null
  requireChoice($('edit-place').value.trim())
  clearTimeout(searchTimer)
  searchTimer = setTimeout(suggestPlaces, 200)
}
$('edit-place').onkeydown = event => event.key === 'Enter' && event.preventDefault()
$('edit-clear').onclick = () => {
  choose('', { clearLocation: true })
  $('edit-place').placeholder = 'Location will be removed'
}
