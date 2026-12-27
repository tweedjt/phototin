import { api, isVideo, previewUrl, recall, remember } from './api.js'
import { $, el, icon, plural } from './dom.js'

const columnSteps = [2, 3, 4, 5, 7, 10, 14]
const observer = new IntersectionObserver(loadVisible, { rootMargin: '100% 0px' })
let months = []
let query = ''

export async function showGrid(nextQuery, emptyText) {
  const last = recall(`grid ${nextQuery}`)
  if (last && query !== nextQuery) put(last, emptyText)
  query = nextQuery
  const nextMonths = await api(`months?${nextQuery}`)
  if (query !== nextQuery) return
  const counts = JSON.stringify(nextMonths)
  if (last?.counts === counts) return

  let before = 0
  const sections = nextMonths.map(entry => {
    const section = monthSection(entry, before)
    before += entry.count
    return section
  })
  const grid = { counts, months: nextMonths, sections }
  if (nextQuery === 'view=library') remember(`grid ${nextQuery}`, grid) // the others are opened less, and Hidden should not stay
  put(grid, emptyText)
}

function put(grid, emptyText) {
  months = grid.months
  observer.disconnect()
  $('page').replaceChildren(...grid.sections)
  grid.sections.filter(({ isFilled }) => !isFilled).forEach(section => observer.observe(section))
  $('jump').replaceChildren(...months.map(({ month }) => new Option(monthName(month), month)))
  $('jump-label').hidden = months.length < 2
  if (!months.length) $('page').append(el('p', { className: 'empty' }, emptyText))
}

export function leaveGrid() {
  query = null
  observer.disconnect()
}

export async function neighbour(asset, step) {
  const index = months.findIndex(entry => asset.takenAt.startsWith(entry.month))
  if (index < 0) return
  const assets = await loadMonth(months[index])
  const next = assets[assets.findIndex(({ id }) => id === asset.id) + step]
  if (next || !months[index + step]) return next

  const nextMonth = await loadMonth(months[index + step])
  return nextMonth.at(step > 0 ? 0 : -1)
}

function loadMonth(entry) {
  entry.assets ??= api(`assets?${query}&month=${entry.month}`)
  entry.assets.catch(() => { entry.assets = null })
  return entry.assets
}

// A month goes on in the row where the one before it ends. How many photos came before says where that is.
function monthSection(entry, before) {
  const cells = el('div', { className: 'cells' })
  const section = el('section', { id: entry.month, className: 'month' }, el('h2', {}, monthName(entry.month, entry.count > 1 ? 'long' : 'short')), cells)
  section.style.setProperty('--count', entry.count)
  section.style.setProperty('--before', before)
  section.entry = entry
  return section
}

function loadVisible(changes) {
  changes.filter(change => change.isIntersecting).forEach(({ target }) => fill(target))
}

async function fill(section) {
  observer.unobserve(section)
  const assets = await loadMonth(section.entry)
  section.isFilled = true
  section.querySelector('.cells').replaceChildren(...assets.map(cell))
}

function cell(asset) {
  const label = [isVideo(asset) ? 'Video' : 'Photo', new Date(asset.takenAt).toLocaleString(), asset.place, asset.daysLeft && `deleted in ${plural(asset.daysLeft, 'day')}`].filter(Boolean).join(', ')
  const button = el('button', { ariaLabel: label }, el('img', { loading: 'lazy', alt: '', src: previewUrl(asset.id, 'thumb') }))
  if (isVideo(asset)) button.append(el('span', { className: 'duration' }, clock(asset.duration)))
  if (asset.motion) button.append(el('span', { className: 'live-badge' }, icon('live')))
  if (asset.daysLeft) button.append(el('span', { className: 'days-left' }, plural(asset.daysLeft, 'day')))
  else if (asset.favorite) button.append(el('span', { className: 'favorited' }, icon('heart')))
  button.asset = asset
  return button
}

function monthName(month, length = 'long') {
  return new Date(`${month}-01T00:00`).toLocaleDateString(undefined, { month: length, year: 'numeric' })
}

function clock(seconds) {
  const total = Math.round(seconds)
  return `${Math.floor(total / 60)}:${String(total % 60).padStart(2, '0')}`
}

function columns() {
  return Number(getComputedStyle(document.documentElement).getPropertyValue('--columns'))
}

function changeColumns(step) {
  const next = columnSteps[columnSteps.indexOf(columns()) + step]
  if (!next) return
  const centre = document.elementFromPoint(innerWidth / 2, innerHeight / 2)?.closest('.cells button')
  document.documentElement.style.setProperty('--columns', next)
  localStorage.setItem('columns', next)
  centre?.scrollIntoView({ block: 'center' })
}

function fingerDistance([a, b]) {
  return Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY)
}

let pinchStart
$('page').addEventListener('touchstart', ({ touches }) => {
  if (touches.length === 2) pinchStart = fingerDistance(touches)
}, { passive: true })
$('page').addEventListener('touchmove', ({ touches }) => {
  if (touches.length !== 2) return
  const ratio = fingerDistance(touches) / pinchStart
  if (ratio > 0.75 && ratio < 1.33) return
  changeColumns(ratio > 1 ? -1 : 1)
  pinchStart = fingerDistance(touches)
}, { passive: true })

document.addEventListener('keydown', ({ key, target }) => {
  if (target.matches('input') || document.querySelector('dialog[open]')) return
  if (key === '+' || key === '=') changeColumns(-1)
  if (key === '-') changeColumns(1)
})

$('jump').onchange = ({ target }) => $(target.value).scrollIntoView()

const savedColumns = localStorage.getItem('columns')
if (savedColumns) document.documentElement.style.setProperty('--columns', savedColumns)
