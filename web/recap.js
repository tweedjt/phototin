import { api, previewUrl } from './api.js'
import { $, el, notify, plural } from './dom.js'
import { isInApp, tellApp } from './phone-app.js'
import { cardsFor, forgetDrawings, height, picturesOf, width } from './recap-cards.js'

const entrance = 1100 // ms
const perCard = 6500
const calm = matchMedia('(prefers-reduced-motion: reduce)')

export async function showRecaps() {
  const years = await api('recaps')
  if (location.hash !== '#recaps') return
  $('page').replaceChildren(years.length
    ? el('div', { className: 'albums' }, ...years.map(({ year, count, cover }) => el('a', { href: `#recap/${year}` },
      el('span', { className: 'cover' }, cover ? el('img', { alt: '', loading: 'lazy', src: previewUrl(cover, 'thumb') }) : ''),
      el('strong', {}, `Your ${year}`),
      el('small', {}, plural(count, 'item')))))
    : el('p', { className: 'empty' }, 'A year shows up here once it has 20 photos.'))
}

// Around New Year, the photos page points to the year that is ending.
export async function recapInvite() {
  const now = new Date(), month = now.getMonth()
  if (month !== 11 && month !== 0) return ''
  const year = String(month === 11 ? now.getFullYear() : now.getFullYear() - 1)
  const isThere = (await api('recaps')).some(recap => recap.year === year)
  return isThere ? el('a', { className: 'recap-invite', href: `#recap/${year}` }, el('strong', {}, `Your ${year}`), el('span', {}, 'See your year in photos')) : ''
}

export async function showRecap(year) {
  const page = $('page')
  page.replaceChildren(el('div', { className: 'story' }, el('p', { className: 'story-wait' }, `Putting your ${year} together…`)))
  const recap = await api(`recaps/${year}`)
  const pictures = await load(recap)
  if (location.hash !== `#recap/${year}`) return
  play(cardsFor(recap, pictures), year)
}

async function load(recap) {
  const { photos, faces } = picturesOf(recap)
  const get = async (ids, address) => Object.fromEntries((await Promise.all(ids.map(async id => {
    const image = new Image()
    image.src = address(id)
    try {
      await image.decode()
      return [id, image]
    } catch {
      return null // a picture that cannot be shown is left out
    }
  }))).filter(Boolean))
  const [photoImages, faceImages] = await Promise.all([get(photos, id => previewUrl(id, 'view')), get(faces, id => `/api/faces/people/${id}/picture`)])
  return { photos: photoImages, faces: faceImages }
}

function play(cards, year) {
  const canvas = el('canvas', { width, height })
  const context = canvas.getContext('2d')
  const bars = cards.map(() => el('i', {}, el('b')))
  const share = el('button', { className: 'solid' }, 'Share')
  const story = el('div', { className: 'story' },
    canvas,
    el('div', { className: 'story-bars' }, ...bars),
    el('button', { className: 'story-close', ariaLabel: 'Close', onclick: close }, '×'),
    el('div', { className: 'story-share' }, share))
  let index = 0, elapsed = 0, painted = '', last = performance.now(), isHeld = false, pressedAt = 0

  const show = next => {
    if (next >= cards.length) next = cards.length - 1
    index = Math.max(0, next)
    elapsed = 0
    canvas.ariaLabel = `Card ${index + 1} of ${cards.length}`
    share.textContent = index === cards.length - 1 ? 'Share all cards' : 'Share this card'
  }
  const draw = now => {
    if (!story.isConnected) return forgetDrawings()
    if (!isHeld && !document.hidden) elapsed += Math.min(250, now - last)
    last = now
    const isLast = index === cards.length - 1
    if (elapsed > perCard && !isLast && !calm.matches) show(index + 1)
    const moment = calm.matches ? 1 : Math.min(1, elapsed / entrance)
    if (painted !== `${index} ${moment}`) paint(context, cards[index], moment)
    painted = `${index} ${moment}`
    bars.forEach((bar, at) => { bar.firstChild.style.width = `${at < index || at === index && isLast ? 100 : at > index ? 0 : Math.min(100, elapsed / perCard * 100)}%` })
    requestAnimationFrame(draw)
  }

  canvas.onpointerdown = () => { isHeld = true; pressedAt = performance.now() }
  canvas.onpointercancel = () => { isHeld = false }
  canvas.onpointerup = ({ clientX }) => {
    isHeld = false
    if (performance.now() - pressedAt > 350) return // it was held to look longer
    const { left, width: wide } = canvas.getBoundingClientRect()
    show(clientX - left < wide / 3 ? index - 1 : index + 1)
  }
  share.onclick = async () => {
    isHeld = true
    try {
      const chosen = index === cards.length - 1 ? [cards.at(-1), ...cards.slice(0, -1)] : [cards[index]]
      await shareCards(chosen, year)
    } finally {
      isHeld = false
    }
  }
  story.tabIndex = -1
  story.onkeydown = ({ key }) => {
    if (key === 'ArrowRight') show(index + 1)
    if (key === 'ArrowLeft') show(index - 1)
    if (key === 'Escape') close()
  }
  $('page').replaceChildren(story)
  story.focus()
  show(0)
  requestAnimationFrame(draw)
}

function close() {
  $('back').click()
}

function paint(context, card, moment) {
  context.save()
  card.draw(context, moment)
  context.restore()
}

async function shareCards(cards, year) {
  const pictures = await Promise.all(cards.map(async card => {
    const canvas = el('canvas', { width, height })
    paint(canvas.getContext('2d'), card, 1)
    const blob = await new Promise(resolve => canvas.toBlob(resolve, 'image/jpeg', 0.92))
    return new File([blob], `PhotoTin ${year} ${card.name}.jpg`, { type: 'image/jpeg' })
  }))
  if (isInApp) return tellApp({ share: await Promise.all(pictures.map(asText)) })
  if (navigator.canShare?.({ files: pictures })) return navigator.share({ files: pictures }).catch(() => {})
  for (const picture of pictures) {
    const link = el('a', { href: URL.createObjectURL(picture), download: picture.name })
    link.click()
    setTimeout(() => URL.revokeObjectURL(link.href), 10000)
  }
  notify(`Saved ${plural(pictures.length, 'picture')}.`)
}

function asText(file) {
  return new Promise(resolve => {
    const reader = new FileReader()
    reader.onload = () => resolve({ name: file.name, data: reader.result.split(',')[1] })
    reader.readAsDataURL(file)
  })
}
