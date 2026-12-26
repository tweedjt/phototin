import { $, el } from './dom.js'
import { haptic } from './phone-app.js'

// A handle on the right edge to run through the years quickly. It shows while scrolling.
const label = el('span')
const handle = el('div', { id: 'scrubber', hidden: true, ariaHidden: true }, label, el('i'))
const isTouch = matchMedia('(pointer: coarse)')
let isHeld = false
let hiding
let month = ''

const room = () => document.documentElement.scrollHeight - innerHeight
const track = () => ({ top: 70, tall: innerHeight - 70 - 110 })

function update() {
  const isLong = document.querySelectorAll('.month').length > 2 && room() > innerHeight * 3
  if (!isTouch.matches || !isLong) return handle.hidden = true
  const { top, tall } = track()
  handle.hidden = false
  handle.classList.add('shown')
  handle.style.translate = `0 ${top + tall * Math.min(1, scrollY / room())}px`
  clearTimeout(hiding)
  if (!isHeld) hiding = setTimeout(() => handle.classList.remove('shown'), 1200)
}

function showMonth() {
  const at = [...document.querySelectorAll('.month')].findLast(section => section.getBoundingClientRect().top < innerHeight / 3)
  const name = at?.querySelector('h2').textContent ?? ''
  if (name !== month) haptic('tick')
  month = name
  label.textContent = name
}

export function watchScrolling() {
  document.body.append(handle)
  addEventListener('scroll', update, { passive: true })
  handle.addEventListener('touchstart', event => {
    event.preventDefault()
    isHeld = true
    handle.classList.add('held')
    showMonth()
  }, { passive: false })
  handle.addEventListener('touchmove', event => {
    event.preventDefault()
    const { top, tall } = track()
    scrollTo(0, room() * Math.max(0, Math.min(1, (event.touches[0].clientY - top - 20) / tall)))
    showMonth()
  }, { passive: false })
  for (const name of ['touchend', 'touchcancel']) handle.addEventListener(name, () => {
    isHeld = false
    handle.classList.remove('held')
    update()
  })
  $('page').addEventListener('touchstart', () => { month = '' }, { passive: true })
}
