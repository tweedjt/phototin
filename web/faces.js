import { askName } from './albums.js'
import { api } from './api.js'
import { $, el, notify, plural } from './dom.js'

export async function showFaces() {
  const [status, people, same] = await Promise.all([api('faces'), api('faces/people'), api('faces/same')])
  if (location.hash !== '#faces') return
  if (!status.on) return showOffer(status)
  const shown = people.filter(({ hidden }) => !hidden), hidden = people.filter(({ hidden }) => hidden)
  $('page').replaceChildren(
    same.length ? question(same) : '',
    status.waiting ? el('p', { className: 'hint about' }, `Looking for faces. ${plural(status.waiting, 'photo')} to go.`) : '',
    shown.length ? el('div', { className: 'faces' }, ...shown.map(face)) : el('p', { className: 'empty' }, status.waiting ? 'People show up here once they are in a few photos.' : 'Nobody is in enough photos yet.'),
    el('div', { className: 'settings' },
      hidden.length ? el('details', {}, el('summary', {}, `Hidden (${hidden.length})`), el('div', { className: 'faces' }, ...hidden.map(face))) : '',
      el('div', { className: 'choices' }, el('button', { onclick: turnOff }, 'Turn off'))))
  if (status.waiting) setTimeout(() => location.hash === '#faces' && !document.querySelector('details[open]') && showFaces(), 5000)
}

function showOffer({ available }) {
  $('page').replaceChildren(el('div', { className: 'settings' }, el('div', { className: 'panel' },
    el('h2', {}, 'Find photos by person'),
    el('p', {}, 'PhotoTin can group your photos by the faces in them. You add the names.'),
    el('p', {}, 'It happens on your server, and only you see it. You can turn it off at any time, which deletes the groups and names.'),
    el('div', { className: 'choices' }, available
      ? el('button', { className: 'solid', onclick: turnOn }, 'Turn on')
      : el('p', {}, 'This server doesn’t have the recognition models.')))))
}

function question([one, other]) {
  const answer = same => async () => {
    await api('faces/same', 'POST', new URLSearchParams({ one: one.id, other: other.id, same }))
    await showFaces()
  }
  return el('div', { className: 'settings same' }, el('div', { className: 'panel' },
    el('h2', {}, one.name || other.name ? `Is this ${one.name || other.name}?` : 'Same person?'),
    el('div', { className: 'pair' }, ...[one, other].map(({ id }) => el('a', { href: `#person/${id}` }, el('img', { alt: 'Show photos', src: `/api/faces/people/${id}/picture` })))),
    el('div', { className: 'choices' }, el('button', { className: 'solid', onclick: answer(true) }, 'Yes'), el('button', { onclick: answer(false) }, 'No'))))
}

function face({ id, name, count }) {
  return el('a', { href: `#person/${id}` },
    el('img', { alt: '', loading: 'lazy', src: `/api/faces/people/${id}/picture` }),
    el('strong', { className: name ? '' : 'unnamed' }, name || 'Add a name'),
    el('small', {}, count.toLocaleString()))
}

async function turnOn() {
  await api('faces', 'PUT', new URLSearchParams({ on: true }))
  await showFaces()
}

async function turnOff() {
  if (!confirm('Turn off People? This deletes the groups and the names you added. Your photos stay as they are.')) return
  await api('faces', 'PUT', new URLSearchParams({ on: false }))
  await showFaces()
}

// Returns who it is now, since the same name joins two groups.
export async function namePerson(person) {
  const name = await askName(person.name, 'Name')
  if (!name) return null
  const { id } = await api(`faces/people/${person.id}`, 'PATCH', new URLSearchParams({ name }))
  if (id !== person.id) notify(`Added to ${name}.`)
  return id
}

export async function hidePerson({ id, hidden }) {
  await api(`faces/people/${id}`, 'PATCH', new URLSearchParams({ hidden: !hidden }))
}

export async function notThisPerson(person, assets) {
  if (!confirm(`Take ${plural(assets.length, 'photo')} out of ${person.name || 'this group'}? The photos stay in your library.`)) return false
  await Promise.all(assets.map(({ id }) => api(`faces/people/${person.id}/assets/${id}`, 'DELETE')))
}
