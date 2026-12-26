import { api } from './api.js'
import { $, el, fileSize, plural } from './dom.js'
import { row } from './security.js'

export async function showExport() {
  const years = await api('export/years')
  if (location.hash !== '#export') return
  const total = years.reduce((sum, { bytes }) => sum + bytes, 0)
  $('page').replaceChildren(el('div', { className: 'settings' },
    el('h2', {}, 'Everything'),
    el('p', { className: 'hint' }, 'A zip with your original photos and videos in folders by year, and a list of albums, dates and places. Hidden ones are in it too.'),
    el('ul', {}, row('All years', fileSize(total), years.length ? download('') : '')),
    years.length > 1 ? el('h2', {}, 'One year at a time') : '',
    years.length > 1 ? el('ul', {}, ...years.map(yearRow)) : ''))
}

function yearRow({ year, count, bytes }) {
  return row(year, `${plural(count, 'file')}, ${fileSize(bytes)}`, download(`?year=${year}`))
}

function download(query) {
  return el('a', { className: 'button', href: `/api/export${query}`, download: '' }, 'Download')
}
