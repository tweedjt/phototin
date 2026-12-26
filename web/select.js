import { $ } from './dom.js'
import { haptic } from './phone-app.js'

const selected = new Set()
let selecting = false

export const isSelecting = () => selecting
export const selectedAssets = () => [...selected]

export function setSelecting(on) {
  selecting = on
  selected.clear()
  document.querySelectorAll('.selected').forEach(cell => cell.classList.remove('selected'))
  $('select').ariaPressed = on
  $('selection').hidden = !on
  showCount()
}

export function toggleSelected(cell) {
  mark(cell, !cell.classList.contains('selected'))
  haptic('tick')
  showCount()
}

function mark(cell, isSelected) {
  if (!cell.asset) return
  cell.classList.toggle('selected', isSelected)
  selected[isSelected ? 'add' : 'delete'](cell.asset)
}

// Sliding sideways first, and then anywhere, selects everything in between. Up and down first still scrolls.
export function watchDragging() {
  const page = $('page')
  let drag = null, scroller = 0

  page.addEventListener('touchstart', ({ touches, target }) => {
    const cell = target.closest('.cells button')
    drag = selecting && cell && touches.length === 1 ? { x: touches[0].clientX, y: touches[0].clientY, cell, isOn: false } : null
  }, { passive: true })

  page.addEventListener('touchmove', event => {
    if (!drag || event.touches.length > 1) return
    const { clientX: x, clientY: y } = event.touches[0]
    if (!drag.isOn) {
      const across = Math.abs(x - drag.x), down = Math.abs(y - drag.y)
      if (Math.max(across, down) < 8) return
      if (down > across) return drag = null
      drag = { ...drag, isOn: true, isAdding: !drag.cell.classList.contains('selected'), changed: new Map() }
    }
    event.preventDefault()
    drag.at = { x, y }
    choose()
    if (!scroller) scroller = requestAnimationFrame(scroll)
  }, { passive: false })

  // What can be seen of the grid, between the bars.
  const edges = () => ({ top: document.querySelector('header').getBoundingClientRect().bottom, bottom: $('selection').getBoundingClientRect().top })

  // Past an edge the grid moves along, faster the further the finger is.
  function scroll() {
    scroller = 0
    if (!drag?.isOn) return
    const { top, bottom } = edges(), room = 36
    const past = drag.at.y < top + room ? drag.at.y - top - room : Math.max(0, drag.at.y - bottom + room)
    if (past) {
      scrollBy(0, Math.sign(past) * Math.min(18, 2 + Math.abs(past) / 6))
      choose()
    }
    scroller = requestAnimationFrame(scroll)
  }

  // The photo under the finger, or the nearest one when it is on a bar or past the last photo.
  function cellAt({ x, y }) {
    const { top, bottom } = edges()
    const height = Math.max(top + 2, Math.min(bottom - 2, y))
    const direct = document.elementsFromPoint(Math.max(1, Math.min(innerWidth - 2, x)), height).find(element => element.closest('.cells button'))
    if (direct) return direct.closest('.cells button')
    const visible = [...document.querySelectorAll('.cells button')].filter(cell => {
      const area = cell.getBoundingClientRect()
      return area.bottom > top && area.top < bottom
    })
    const distance = cell => {
      const area = cell.getBoundingClientRect()
      return Math.hypot(area.left + area.width / 2 - x, area.top + area.height / 2 - height)
    }
    return visible.sort((a, b) => distance(a) - distance(b))[0]
  }

  // Photos that load on the way count too, so the grid is read again each time.
  function choose() {
    const cell = cellAt(drag.at)
    if (!cell || cell === drag.last) return
    drag.last = cell
    const cells = [...document.querySelectorAll('.cells button')], first = cells.indexOf(drag.cell), last = cells.indexOf(cell)
    const chosen = new Set(cells.slice(Math.min(first, last), Math.max(first, last) + 1))
    for (const [other, was] of drag.changed) if (!chosen.has(other)) {
      mark(other, was)
      drag.changed.delete(other)
    }
    for (const one of chosen) if (!drag.changed.has(one)) {
      drag.changed.set(one, one.classList.contains('selected'))
      mark(one, drag.isAdding)
    }
    haptic('tick')
    showCount()
  }

  for (const name of ['touchend', 'touchcancel']) page.addEventListener(name, () => {
    cancelAnimationFrame(scroller)
    scroller = 0
    drag = null
  })
}

function showCount() {
  $('selected-count').textContent = selected.size ? `${selected.size} selected` : 'Select items'
  $('selection').classList.toggle('none', !selected.size)
}

$('select').onclick = () => setSelecting(!selecting)
