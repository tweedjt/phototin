import { $ } from './dom.js'

// The sheet with a photo's details. It follows a finger, and the photo moves up to make room.
const panel = $('details')
const stage = $('stage')
const viewer = $('viewer')
const quickly = 0.35 // px per ms
let isOpen = false
let share = 0 // how far it is out, from 0 to 1
let start = 0
let hiding

export const isSheetOpen = () => isOpen

function place(next, isSmooth) {
  share = next
  panel.hidden = false
  viewer.classList.toggle('sheeted', share > 0)
  const tall = panel.offsetHeight, photo = pictureHeight()
  const room = Math.max(120, viewer.clientHeight - tall - stage.offsetTop - 12)
  const small = photo > room ? Math.max(0.45, room / photo) : 1
  const up = stage.offsetTop + stage.clientHeight / 2 - (stage.offsetTop + room / 2)
  for (const part of [panel, stage]) part.classList.toggle('gliding', isSmooth)
  panel.style.translate = `0 ${(1 - share) * 100}%`
  stage.style.transform = share ? `translateY(${-up * share}px) scale(${1 - (1 - small) * Math.min(1, share)})` : ''
}

function pictureHeight() {
  const image = stage.querySelector(':scope > img:not([data-side])')
  if (!image?.naturalWidth) return stage.clientHeight
  return Math.min(stage.clientHeight, stage.clientWidth * image.naturalHeight / image.naturalWidth)
}

export function showSheet(open) {
  if (open === isOpen && share === Number(open)) return
  if (panel.hidden) {
    place(0, false)
    panel.getBoundingClientRect() // so that it starts from below
  }
  isOpen = open
  $('info').ariaExpanded = open
  panel.dispatchEvent(new Event(open ? 'opening' : 'closing'))
  place(Number(open), true)
  clearTimeout(hiding)
  if (!open) hiding = setTimeout(hideSheet, 450)
}

export function hideSheet() {
  clearTimeout(hiding)
  isOpen = false
  share = 0
  panel.hidden = true
  viewer.classList.remove('sheeted')
  panel.scrollTop = 0
  $('info').ariaExpanded = false
  stage.style.transform = ''
}

export const sheet = {
  begin() {
    clearTimeout(hiding)
    start = isOpen ? 1 : 0
    if (!isOpen) panel.dispatchEvent(new Event('opening'))
  },
  move(down) {
    const next = start - down / Math.max(1, panel.offsetHeight || viewer.clientHeight / 2)
    place(next > 1 ? 1 + (next - 1) * 0.15 : Math.max(0, next), false)
  },
  settle(speed) {
    const opens = Math.abs(speed) > quickly ? speed < 0 : share > 0.4
    isOpen = !opens // so that it always moves on
    showSheet(opens)
  },
}


// Pulling the sheet itself down closes it, once it is scrolled to its top.
let touch = null
panel.addEventListener('touchstart', ({ touches }) => { touch = touches.length === 1 ? { y: touches[0].clientY, points: [], isOn: false } : null }, { passive: true })
panel.addEventListener('touchmove', event => {
  if (!touch) return
  const y = event.touches[0].clientY, down = y - touch.y
  if (!touch.isOn) {
    if (Math.abs(down) < 6) return
    if (down < 0 || panel.scrollTop > 0) return touch = null
    touch = { ...touch, isOn: true, y }
    sheet.begin()
  }
  event.preventDefault()
  touch.points = [...touch.points, { y, at: event.timeStamp }].slice(-5)
  sheet.move(y - touch.y)
}, { passive: false })
for (const name of ['touchend', 'touchcancel']) panel.addEventListener(name, () => {
  if (touch?.isOn) sheet.settle(speedOf(touch.points))
  touch = null
})

export function speedOf(points) {
  const first = points[0], last = points.at(-1)
  return first ? (last.y - first.y) / Math.max(1, last.at - first.at) : 0
}
