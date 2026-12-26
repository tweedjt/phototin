import { $ } from './dom.js'

// Zooms the photo in the viewer with two fingers or a double tap, and moves it around with one.
const stage = $('stage')
const most = 6
const byTap = 2.5
let view = { scale: 1, x: 0, y: 0 }
let start = null
let tap = null
let tapTimer

const picture = () => stage.querySelector(':scope > img:not([data-side])')
const middle = () => {
  const { left, top, width, height } = stage.getBoundingClientRect()
  return { x: left + width / 2, y: top + height / 2 }
}
const between = ([a, b]) => ({ x: (a.clientX + b.clientX) / 2, y: (a.clientY + b.clientY) / 2 })
const apart = ([a, b]) => Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY)

export const isZoomed = () => view.scale > 1.02

export function resetZoom() {
  view = { scale: 1, x: 0, y: 0 }
  start = null
}

function apply(next, isSmooth = false) {
  const image = picture()
  view = next
  if (!image) return
  const transform = isZoomed() || next.x || next.y ? `translate(${next.x}px, ${next.y}px) scale(${next.scale})` : ''
  if (isSmooth) image.animate([{ transform: getComputedStyle(image).transform }, { transform: transform || 'none' }], { duration: 220, easing: 'cubic-bezier(.22, .8, .3, 1)' })
  image.style.transform = transform
}

// Keeps the point under the fingers in its place.
function around(from, point, scale, moved = point) {
  const { x, y } = middle()
  return {
    scale,
    x: moved.x - x - scale * (point.x - x - from.x) / from.scale,
    y: moved.y - y - scale * (point.y - y - from.y) / from.scale,
  }
}

// No black beside the photo where there is more of it to see.
function inside({ scale, x, y }) {
  const image = picture()
  if (scale <= 1 || !image) return { scale: 1, x: 0, y: 0 }
  const fit = Math.min(stage.clientWidth / image.naturalWidth, stage.clientHeight / image.naturalHeight)
  const room = (size, space) => Math.max(0, (size * fit * scale - space) / 2)
  const wide = room(image.naturalWidth, stage.clientWidth), tall = room(image.naturalHeight, stage.clientHeight)
  return { scale, x: Math.max(-wide, Math.min(wide, x)), y: Math.max(-tall, Math.min(tall, y)) }
}

const settle = () => apply(inside({ ...view, scale: Math.min(most - 1, view.scale) }), true)

function toggle(point) {
  apply(isZoomed() ? { scale: 1, x: 0, y: 0 } : inside(around(view, point, byTap)), true)
}

export function followFingers({ onTap }) {
  stage.addEventListener('touchstart', ({ touches, timeStamp }) => {
    if (touches.length === 2) {
      tap = null
      start = { ...view, point: between(touches), distance: apart(touches) }
    } else if (touches.length === 1) {
      const point = { x: touches[0].clientX, y: touches[0].clientY }
      tap = { point, at: timeStamp, before: tap?.isDone && timeStamp - tap.at < 300 && Math.hypot(point.x - tap.point.x, point.y - tap.point.y) < 40 }
      start = isZoomed() ? { ...view, point } : null
    }
  }, { passive: true })

  stage.addEventListener('touchmove', event => {
    const { touches } = event
    const point = touches.length === 2 ? between(touches) : { x: touches[0].clientX, y: touches[0].clientY }
    if (tap && Math.hypot(point.x - tap.point.x, point.y - tap.point.y) > 8) tap = null
    if (!start || !picture()) return
    event.preventDefault()
    if (touches.length === 2 && start.distance) {
      const scale = Math.max(0.8, Math.min(most, start.scale * apart(touches) / start.distance))
      return apply(around(start, start.point, scale, point))
    }
    if (touches.length === 1 && !start.distance) apply({ ...view, x: start.x + point.x - start.point.x, y: start.y + point.y - start.point.y })
  }, { passive: false })

  stage.addEventListener('touchend', ({ touches, timeStamp, target }) => {
    if (start) {
      if (touches.length === 1) start = { ...view, point: { x: touches[0].clientX, y: touches[0].clientY } } // one finger stays
      else settle()
    }
    if (!touches.length) start = null
    if (!tap || touches.length || timeStamp - tap.at > 250 || target.matches('video')) return
    clearTimeout(tapTimer)
    if (tap.before) {
      toggle(tap.point)
      tap = null
      return
    }
    tap = { ...tap, at: timeStamp, isDone: true }
    tapTimer = setTimeout(onTap, 280) // unless it becomes a double tap
  })
  stage.addEventListener('dblclick', ({ clientX, clientY, target, sourceCapabilities }) => {
    if (!sourceCapabilities?.firesTouchEvents && !('ontouchstart' in window) && target.matches('img')) toggle({ x: clientX, y: clientY })
  })
}
