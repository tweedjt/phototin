import { $ } from './dom.js'

// Lets a photo grow out of its place in the grid, and shrink back into it.
const viewer = $('viewer')
const stage = $('stage')
const calm = matchMedia('(prefers-reduced-motion: reduce)')
const easing = 'cubic-bezier(.22, .8, .3, 1)'

export const cellOf = asset => [...document.querySelectorAll('.cells button')].find(cell => cell.asset?.id === asset.id)

export function flyOpen(cell) {
  const image = cell?.querySelector('img')
  if (!image?.naturalWidth || calm.matches) return
  const { width, height } = stage.getBoundingClientRect()
  fly(image.src, box(cell), contained(image, stage.getBoundingClientRect(), width, height), 260)
  viewer.animate([{ backgroundColor: 'rgb(0 0 0 / 0)' }, { backgroundColor: 'rgb(0 0 0 / 1)' }], { duration: 220 })
}

// Calls `done` when the photo is back. The cell is brought into view first, behind the photo.
export function flyClose(cell, done) {
  const picture = stage.querySelector(':scope > :not([data-side])')
  if (!cell || !picture || calm.matches) return done()
  const area = cell.getBoundingClientRect()
  if (area.top < 60 || area.bottom > innerHeight - 90) cell.scrollIntoView({ block: 'center' })
  const from = picture.matches('video') ? picture.getBoundingClientRect() : contained(picture, picture.getBoundingClientRect())
  const shade = getComputedStyle(viewer).backgroundColor
  viewer.classList.add('pulled')
  viewer.animate([{ backgroundColor: shade }, { backgroundColor: 'rgb(0 0 0 / 0)' }], { duration: 240, fill: 'forwards', id: 'fade' })
  fly(cell.querySelector('img').src, from, box(cell), 240, () => {
    viewer.getAnimations().forEach(animation => animation.cancel())
    viewer.classList.remove('pulled')
    done()
  })
}

function fly(source, from, to, duration, done) {
  const flyer = Object.assign(new Image(), { src: source, alt: '', className: 'flyer' })
  const at = ({ left, top, width, height }) => ({ left: `${left}px`, top: `${top}px`, width: `${width}px`, height: `${height}px` })
  stage.style.visibility = 'hidden'
  viewer.append(flyer)
  flyer.animate([at(from), at(to)], { duration, easing, fill: 'forwards' }).onfinish = () => {
    done?.()
    stage.style.visibility = ''
    flyer.remove()
  }
}

const box = cell => cell.getBoundingClientRect()

// Where a photo really is in its area, without the black around it.
function contained(image, { left, top, width, height }) {
  const scale = Math.min(width / image.naturalWidth, height / image.naturalHeight)
  const wide = image.naturalWidth * scale, tall = image.naturalHeight * scale
  return { left: left + (width - wide) / 2, top: top + (height - tall) / 2, width: wide, height: tall }
}
