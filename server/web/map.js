import { previewUrl, showQuickly } from './api.js'
import { $, el } from './dom.js'

const tileSize = 64
const maxScale = 3e6
const outlines = [
  ['land', 'fill', '--land'],
  ['lakes', 'fill', '--page'],
  ['regions', 'stroke', '--region'],
  ['borders', 'stroke', '--border'],
]

const canvas = el('canvas')
const markers = el('div', { className: 'markers' })
const credit = el('small', { className: 'credit' }, 'Natural Earth, GeoNames')
const map = el('div', { className: 'map' }, canvas, markers, credit)
const pointers = new Map()

let world
let pins = []
let view
let title = ''
let frame
let drawn = '' // for which size and theme

export const areaTitle = () => title || 'Map area'

export async function showMap() {
  await prepareMap()
  await showQuickly('map', drawPins)
}

export async function prepareMap() {
  world ??= await loadWorld()
}

let known
function drawPins(found) {
  if (found !== known) pins = found.map(toPin)
  const isSame = found === known
  known = found
  if (location.hash !== '#map') return
  if (!map.isConnected) $('page').replaceChildren(map)
  const isFitted = Boolean(view)
  view ??= fitPins()
  if (!isSame || !isFitted || drawn !== look()) draw() // otherwise it is still there from the last time
}

const look = () => `${map.clientWidth} ${map.clientHeight} ${document.documentElement.dataset.theme}`

// Positions are Web Mercator, with the whole world from 0 to 1.
function project(longitude, latitude) {
  const limited = Math.max(-85, Math.min(85, latitude)) * Math.PI / 180
  return [longitude / 360 + 0.5, 0.5 - Math.log(Math.tan(Math.PI / 4 + limited / 2)) / (2 * Math.PI)]
}

async function loadWorld() {
  const response = await fetch('world.json')
  const lines = await response.json()
  return Object.fromEntries(Object.entries(lines).map(([name, shapes]) => [name, toPath(shapes)]))
}

function toPath(shapes) {
  const path = new Path2D()
  shapes.forEach(shape => addShape(path, shape))
  return path
}

function addShape(path, shape) {
  path.moveTo(...project(shape[0], shape[1]))
  for (let i = 2; i < shape.length; i += 2) path.lineTo(...project(shape[i], shape[i + 1]))
}

function toPin(pin) {
  const [x, y] = project(pin.longitude, pin.latitude)
  return { ...pin, x, y }
}

function fitPins() {
  const xs = pins.map(({ x }) => x)
  const ys = pins.map(({ y }) => y)
  if (!pins.length) return { x: 0.5, y: 0.4, scale: map.clientWidth }

  const [left, right] = [min(xs), max(xs)]
  const [top, bottom] = [min(ys), max(ys)]
  const scale = Math.min((map.clientWidth - 100) / (right - left), (map.clientHeight - 100) / (bottom - top), 40000)
  return { x: (left + right) / 2, y: (top + bottom) / 2, scale }
}

const min = values => values.reduce((a, b) => Math.min(a, b))
const max = values => values.reduce((a, b) => Math.max(a, b))

function draw() {
  frame = null
  drawn = look()
  const { clientWidth: width, clientHeight: height } = map
  view.scale = Math.max(Math.min(width, height) * 0.8, Math.min(maxScale, view.scale))
  view.x = Math.max(0, Math.min(1, view.x))
  view.y = Math.max(0, Math.min(1, view.y))

  canvas.width = width * devicePixelRatio
  canvas.height = height * devicePixelRatio
  const context = canvas.getContext('2d')
  context.scale(devicePixelRatio, devicePixelRatio)
  context.translate(width / 2, height / 2)
  context.scale(view.scale, view.scale)
  context.translate(-view.x, -view.y)
  context.lineWidth = 1 / view.scale
  const theme = getComputedStyle(map)
  outlines.forEach(([name, method, color]) => {
    context[`${method}Style`] = theme.getPropertyValue(color)
    context[method](world[name], ...(method === 'fill' ? ['evenodd'] : []))
  })
  markers.replaceChildren(...clusters(width, height).map(marker))
}

function clusters(width, height) {
  const groups = Map.groupBy(pins, ({ x, y }) =>
    `${Math.floor(x * view.scale / tileSize)},${Math.floor(y * view.scale / tileSize)}`)
  return [...groups.values()]
    .map(group => ({ group, ...toScreen(group[0], width, height) }))
    .filter(({ left, top }) => left > -tileSize && left < width + tileSize && top > -tileSize && top < height + tileSize)
}

function toScreen({ x, y }, width, height) {
  return { left: (x - view.x) * view.scale + width / 2, top: (y - view.y) * view.scale + height / 2 }
}

function marker({ group, left, top }) {
  const place = sharedPlace(group)
  const button = el('button', { ariaLabel: `${group.length} in ${place || 'this area'}`, onclick: () => openArea(group, place) },
    el('img', { alt: '', draggable: false, src: previewUrl(group[0].id, 'thumb') }))
  if (group.length > 1) button.append(el('span', {}, group.length.toLocaleString()))
  button.style.translate = `${left}px ${top}px`
  return button
}

// The town if every photo is there, otherwise the region or country they share.
function sharedPlace(group) {
  return group[0].place.split(', ').find(part => group.every(({ place }) => place.split(', ').includes(part)))
}

function openArea(group, place) {
  const latitudes = group.map(({ latitude }) => latitude)
  const longitudes = group.map(({ longitude }) => longitude)
  title = place
  location.hash = `#area/${[min(latitudes), min(longitudes), max(latitudes), max(longitudes)]}`
}

function requestDraw() {
  frame ??= requestAnimationFrame(draw)
}

// Zooming keeps the point under the fingers or cursor where it is.
function zoomAt(clientX, clientY, factor) {
  const box = map.getBoundingClientRect()
  const dx = clientX - box.left - box.width / 2
  const dy = clientY - box.top - box.height / 2
  const scale = Math.max(Math.min(box.width, box.height) * 0.8, Math.min(maxScale, view.scale * factor))
  view.x += dx / view.scale - dx / scale
  view.y += dy / view.scale - dy / scale
  view.scale = scale
  requestDraw()
}

function fingers() {
  const [a, b] = [...pointers.values()]
  return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, distance: Math.hypot(a.x - b.x, a.y - b.y) }
}

function movePointer(event) {
  const last = pointers.get(event.pointerId)
  if (!last) return
  const before = pointers.size === 2 && fingers()
  pointers.set(event.pointerId, { x: event.clientX, y: event.clientY })
  view.x -= (event.clientX - last.x) / pointers.size / view.scale
  view.y -= (event.clientY - last.y) / pointers.size / view.scale
  requestDraw()
  if (!before) return
  const after = fingers()
  zoomAt(after.x, after.y, after.distance / before.distance)
}

canvas.addEventListener('pointerdown', event => {
  canvas.setPointerCapture(event.pointerId)
  pointers.set(event.pointerId, { x: event.clientX, y: event.clientY })
})
canvas.addEventListener('pointermove', movePointer)
canvas.addEventListener('pointerup', ({ pointerId }) => pointers.delete(pointerId))
canvas.addEventListener('pointercancel', ({ pointerId }) => pointers.delete(pointerId))
canvas.addEventListener('dblclick', ({ clientX, clientY }) => zoomAt(clientX, clientY, 2))
map.addEventListener('wheel', event => {
  event.preventDefault()
  zoomAt(event.clientX, event.clientY, Math.exp(-event.deltaY / 300))
}, { passive: false })
document.querySelector('nav a[href="#map"]').addEventListener('click', () => {
  if (location.hash !== '#map') return
  view = null
  showMap()
})
window.addEventListener('resize', () => map.isConnected && requestDraw())
