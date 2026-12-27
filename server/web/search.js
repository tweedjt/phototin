import { showQuickly } from './api.js'
import { $, el } from './dom.js'

export const searchText = () => $('search').value.trim()

export function setSearch(text) {
  if (searchText() !== text) $('search').value = text
}

export const showSuggestions = () => showQuickly('suggestions', drawSuggestions)

function drawSuggestions({ places, cameras }) {
  if (searchText() || !location.hash.startsWith('#search')) return
  $('page').replaceChildren(el('div', { className: 'suggestions' },
    ...group('Places', places),
    ...group('Cameras', cameras)))
  if (!places.length && !cameras.length) {
    $('page').replaceChildren(el('p', { className: 'empty' }, 'Search for anything in your photos, like “dog” or “birthday cake”, or by place, album, camera or date.'))
  }
}

function group(title, items) {
  return items.length ? [el('h2', {}, title), ...items.map(suggestion)] : []
}

function suggestion({ text, count }) {
  return el('a', { href: `#search/${encodeURIComponent(text)}` }, el('span', {}, text), el('small', {}, count.toLocaleString()))
}
