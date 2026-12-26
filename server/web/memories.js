import { api, previewUrl } from './api.js'
import { el, plural } from './dom.js'

export async function memoriesStrip() {
  const memories = await api(`memories?today=${today()}`)
  if (!memories.length) return ''
  return el('section', { className: 'memories', ariaLabel: 'On this day' }, ...memories.map(card))
}

export function dayTitle(day) {
  return new Date(`${day}T00:00`).toLocaleDateString(undefined, { dateStyle: 'long' })
}

function card({ day, count, cover }) {
  const years = new Date().getFullYear() - Number(day.slice(0, 4))
  return el('a', { href: `#day/${day}` },
    el('img', { alt: '', src: previewUrl(cover, 'thumb') }),
    el('span', {}, `${plural(years, 'year')} ago today`, el('small', {}, plural(count, 'item'))))
}

function today() {
  const now = new Date()
  return [now.getFullYear(), now.getMonth() + 1, now.getDate()].map(part => String(part).padStart(2, '0')).join('-')
}
