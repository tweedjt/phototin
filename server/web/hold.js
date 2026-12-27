import { previewUrl } from './api.js'
import { $, el, icon } from './dom.js'
import { haptic } from './phone-app.js'
import { isSelecting } from './select.js'
import { isMine } from './session.js'

const layer = $('hold')
const holdTime = 420
const calm = matchMedia('(prefers-reduced-motion: reduce)')
let held = null
let pressed = null
let timer
let isJustHeld = false
let releasedAt = 0 // when the finger that opened the menu let go

// Holding a photo in the grid, or a right click, lifts it up and offers what can be done with it.
export function watchHolding(actions) {
  const page = $('page')
  page.addEventListener('touchstart', ({ touches, target }) => {
    letGo()
    isJustHeld = false
    const cell = target.closest('.cells button')
    if (!cell?.asset || touches.length > 1 || isSelecting()) return
    const { clientX: x, clientY: y } = touches[0]
    pressed = { cell, x, y }
    timer = setTimeout(() => {
      isJustHeld = true
      releasedAt = Infinity
      open(cell, actions)
    }, holdTime)
    setTimeout(() => pressed?.cell === cell && cell.classList.add('pressed'), 110)
  }, { passive: true })
  page.addEventListener('touchmove', event => {
    if (held) return event.preventDefault() // the page should not scroll behind it
    const { clientX, clientY } = event.touches[0]
    if (pressed && Math.hypot(clientX - pressed.x, clientY - pressed.y) > 8) letGo()
  }, { passive: false })
  for (const name of ['touchend', 'touchcancel']) page.addEventListener(name, () => {
    letGo()
    releasedAt = performance.now()
  })
  // Letting go is not a choice, even when one happens to be under the finger.
  layer.addEventListener('click', event => {
    if (performance.now() - releasedAt < 120) event.stopImmediatePropagation()
  }, { capture: true })
  // Nothing behind the menu moves, whichever finger tries.
  for (const name of ['touchmove', 'wheel']) layer.addEventListener(name, event => event.preventDefault(), { passive: false })
  addEventListener('scroll', letGo, { passive: true })

  page.addEventListener('contextmenu', event => {
    const cell = event.target.closest('.cells button')
    if (!cell?.asset) return
    event.preventDefault()
    if (isSelecting() || held || isJustHeld) return
    releasedAt = 0
    open(cell, actions)
  })
  page.addEventListener('dragstart', event => event.preventDefault())
  // The tap that ends a hold should not open the photo.
  page.addEventListener('click', event => {
    if (isJustHeld) event.stopImmediatePropagation()
    isJustHeld = false
  }, { capture: true })
  document.addEventListener('keydown', ({ key }) => key === 'Escape' && close())
}

function letGo() {
  clearTimeout(timer)
  pressed?.cell.classList.remove('pressed')
  pressed = null
}

function choices({ favorite, trashed, hidden }, isOwn) {
  return [
    isOwn && ['favorite', favorite ? 'Remove from favorites' : 'Add to favorites', 'heart'],
    ['share', 'Share', 'send'],
    isOwn && !hidden && ['album', 'Add to album', 'album'],
    ['select', 'Select', 'select'],
    isOwn && !trashed && (hidden ? ['unhide', 'Unhide', 'shown'] : ['hide', 'Hide', 'hidden']),
    isOwn && trashed && ['restore', 'Restore', 'restore'],
    isOwn && !trashed && ['trash', 'Move to trash', 'trash'],
  ].filter(Boolean)
}

function open(cell, actions) {
  letGo()
  const { asset } = cell, image = cell.querySelector('img')
  const picture = el('img', { alt: '', src: image.src, draggable: false })
  const sharp = el('img', { src: previewUrl(asset.id, 'view') })
  sharp.onload = () => { picture.src = sharp.src }
  const menu = el('div', { className: 'hold-menu' }, ...choices(asset, isMine(asset)).map(([name, text, symbol]) =>
    el('button', { className: name === 'trash' ? 'danger' : '', onclick: () => close(() => actions[name](asset)) }, text, icon(symbol))))
  menu.querySelectorAll('button').forEach((button, index) => { button.dataset.do = choices(asset, isMine(asset))[index][0] })
  layer.replaceChildren(el('div', { className: 'hold-shade', onclick: () => close() }), picture, menu)
  layer.showPopover()

  const from = cell.getBoundingClientRect(), to = placeFor(image, menu)
  Object.assign(picture.style, pixels(to))
  Object.assign(menu.style, { left: `${Math.max(16, Math.min(innerWidth - menu.offsetWidth - 16, to.left))}px`, top: `${to.top + to.height + 14}px` })
  held = { cell, picture, menu }
  cell.style.visibility = 'hidden'
  picture.onclick = () => close(() => cell.click())
  const spring = calm.matches ? 1 : 380
  picture.animate([{ ...pixels(from), borderRadius: '0px' }, { ...pixels(to), borderRadius: '16px' }], { duration: spring, easing: 'cubic-bezier(.25, 1.25, .4, 1)' })
  menu.animate([{ opacity: 0, scale: 0.6 }, { opacity: 1, scale: 1 }], { duration: spring, easing: 'cubic-bezier(.25, 1.2, .4, 1)' })
  layer.firstChild.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 220 })
  haptic('press')
}

// As large as fits together with the menu, in the middle of the screen.
function placeFor(image, menu) {
  const wide = image.naturalWidth || 1, tall = image.naturalHeight || 1
  const space = innerHeight - menu.offsetHeight - 14 - 130
  const scale = Math.min(Math.min(innerWidth - 48, 460) / wide, Math.min(space, innerHeight * 0.52) / tall)
  const width = wide * scale, height = tall * scale
  return { left: (innerWidth - width) / 2, top: Math.max(64, (innerHeight - height - 14 - menu.offsetHeight) / 2), width, height }
}

const pixels = ({ left, top, width, height }) => ({ left: `${left}px`, top: `${top}px`, width: `${width}px`, height: `${height}px` })

function close(after) {
  if (!held) return
  const { cell, picture, menu } = held
  held = null
  const options = { duration: calm.matches ? 1 : 240, easing: 'cubic-bezier(.3, .8, .3, 1)', fill: 'forwards' }
  menu.animate([{ opacity: 1, scale: 1 }, { opacity: 0, scale: 0.7 }], options)
  layer.firstChild.animate([{ opacity: 1 }, { opacity: 0 }], options)
  picture.animate([{ ...pixels(picture.getBoundingClientRect()), borderRadius: '16px' }, { ...pixels(cell.getBoundingClientRect()), borderRadius: '0px' }], options).onfinish = () => {
    cell.style.visibility = ''
    layer.hidePopover()
    layer.replaceChildren()
    isJustHeld = false
    after?.()
  }
}
