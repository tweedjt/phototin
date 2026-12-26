import { $ } from './dom.js'
import { isSheetOpen, sheet, speedOf } from './details.js'
import { isZoomed } from './zoom.js'

// Moves the photos in the viewer sideways: with a finger, or by themselves.
const stage = $('stage')
const gap = 24
const quickly = 0.35 // px per ms, for a short flick
const calm = matchMedia('(prefers-reduced-motion: reduce)')

let drag = null
let finish = null

const viewer = $('viewer')
const farDown = 130 // px, to let go of a photo

// Pulls the photo down, smaller the further it goes, with the page showing behind it.
function pull(down) {
  const share = Math.min(1, Math.max(0, down) / 400)
  viewer.classList.toggle('pulled', down > 0)
  viewer.style.setProperty('--shade', 1 - share * 0.9)
  stage.style.translate = down > 0 ? `${drag?.across ?? 0}px ${down}px` : ''
  stage.style.scale = down > 0 ? 1 - share * 0.35 : ''
}

function pullBack() {
  const { translate, scale } = stage.style
  pull(0)
  if (!calm.matches) stage.animate([{ translate, scale }, { translate: '0px 0px', scale: 1 }], { duration: 240, easing: 'cubic-bezier(.22, .8, .3, 1)' })
}

const place = distance => {
  viewer.classList.toggle('sideways', distance !== 0)
  stage.style.translate = distance ? `${distance}px` : ''
}

// Puts a photo next to the current one, where it waits to slide in.
export function setBeside(direction, element) {
  stage.querySelector(`[data-side="${direction}"]`)?.remove()
  if (!element) return
  element.dataset.side = direction
  element.ariaHidden = true
  element.style.left = `calc(${direction * 100}% + ${direction * gap}px)`
  stage.append(element)
}

export function takeBeside(direction) {
  const element = stage.querySelector(`[data-side="${direction}"]`)
  if (!element) return null
  delete element.dataset.side
  element.ariaHidden = null
  element.style.left = ''
  return element
}

// Slides on to a neighbour, or back with 0. Whatever was still sliding is finished first.
export function slideTo(direction, done, speed = 0) {
  finish?.()
  const target = -direction * (stage.clientWidth + gap)
  const from = parseFloat(stage.style.translate) || 0
  const left = Math.abs(target - from)
  const time = Math.max(140, Math.min(320, speed > 0.2 ? left / speed : 320))
  let animation = null
  finish = () => {
    finish = null
    animation?.cancel()
    place(0)
    done?.()
  }
  if (calm.matches || left < 1) return finish()
  viewer.classList.add('sideways')
  animation = stage.animate([{ translate: `${from}px` }, { translate: `${target}px` }], { duration: time, easing: 'cubic-bezier(.22, .8, .3, 1)', fill: 'forwards' })
  animation.onfinish = () => finish?.()
}

// `neighbours` tells which sides have a photo, `go` is called with the side that was chosen, and `close` after a pull down.
export function followFinger({ neighbours, go, close }) {
  stage.addEventListener('touchstart', ({ touches, target }) => {
    finish?.()
    drag = null
    if (touches.length !== 1 || isZoomed() || isOnControls(target, touches[0])) return
    drag = { x: touches[0].clientX, y: touches[0].clientY, points: [], isSideways: null }
  }, { passive: true })

  stage.addEventListener('touchmove', event => {
    if (!drag) return
    if (event.touches.length > 1) return letGo()
    const { clientX, clientY } = event.touches[0]
    const across = clientX - drag.x, down = clientY - drag.y
    if (drag.isSideways === null && Math.hypot(across, down) > 8) {
      drag.isSideways = Math.abs(across) > Math.abs(down)
      drag.isSheet = !drag.isSideways && (down < 0 || isSheetOpen())
      drag.isDown = !drag.isSideways && !drag.isSheet
      if (drag.isSheet) sheet.begin()
      drag.x = clientX // so that it does not jump
      drag.y = clientY
      return
    }
    if (drag.isSheet) {
      event.preventDefault()
      drag.points = [...drag.points, { y: clientY, at: event.timeStamp }].slice(-5)
      return sheet.move(down)
    }
    if (drag.isDown) {
      event.preventDefault()
      drag.points = [...drag.points, { y: clientY, at: event.timeStamp }].slice(-5)
      drag.across = across
      return pull(down)
    }
    if (!drag.isSideways) return
    event.preventDefault()
    drag.points = [...drag.points, { x: clientX, at: event.timeStamp }].slice(-5)
    drag.distance = neighbours(across < 0 ? 1 : -1) ? across : across / 3 // the last one gives way a little
    place(drag.distance)
  }, { passive: false })

  stage.addEventListener('touchend', release)
  stage.addEventListener('touchcancel', letGo)

  function release() {
    if (drag?.isSheet) {
      sheet.settle(speedOf(drag.points))
      return drag = null
    }
    if (drag?.isDown && drag.points.length) return releaseDown()
    if (!drag?.isSideways || !drag.points.length) return letGo()
    const { distance, points } = drag
    const first = points[0], last = points.at(-1)
    const speed = (last.x - first.x) / Math.max(1, last.at - first.at)
    const direction = distance < 0 ? 1 : -1
    const isFar = Math.abs(distance) > stage.clientWidth / 3, isFlick = Math.abs(speed) > quickly && Math.sign(speed) === Math.sign(distance)
    const isBack = Math.abs(speed) > quickly && !isFlick // changed their mind
    drag = null
    if ((isFar || isFlick) && !isBack && neighbours(direction)) return slideTo(direction, () => go(direction), Math.abs(speed))
    slideTo(0)
  }

  function releaseDown() {
    const { points, y } = drag
    const first = points[0], last = points.at(-1)
    const speed = (last.y - first.y) / Math.max(1, last.at - first.at)
    drag = null
    if (speed < -quickly || last.y - y < farDown && speed < quickly) return pullBack()
    close(() => pull(0))
  }

  function letGo() {
    if (drag?.isDown) pullBack()
    if (drag?.isSheet) sheet.settle(0)
    const wasMoved = drag?.isSideways
    drag = null
    if (wasMoved) slideTo(0)
  }
}

// The time bar of a video also moves sideways.
function isOnControls(target, { clientY }) {
  return target.matches('video[controls]') && clientY > target.getBoundingClientRect().bottom - 90
}
