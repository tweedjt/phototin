import { el, fileSize } from './dom.js'
import { isOnPhone } from './session.js'

export function storageBar(status, title) {
  const { bytes, free, limit, total } = status
  const summary = limit ? `${fileSize(bytes)} of ${fileSize(limit)} used` : `${fileSize(bytes)} used, ${fileSize(free)} free`
  return bar(title, summary, total, [...storageParts(status), { name: 'Free', size: free, color: 'var(--free)' }])
}

// The cloud can't tell photos from videos, because everything there is encrypted. Your server knows what it sent.
export function cloudBar(cloud) {
  const { limit, used, photoBytes, videoBytes, trashBytes } = cloud
  const parts = [
    ...mediaParts(cloud),
    { name: 'Albums and recently deleted', size: used - photoBytes - videoBytes - trashBytes, color: 'var(--other)' },
  ].filter(({ size }) => size > 0)
  parts.push({ name: 'Free', size: Math.max(0, limit - used), color: 'var(--free)' })
  return el('a', { className: 'to-cloud', href: '#cloud' },
    bar('PhotoTin Cloud', limit ? `${fileSize(used)} of ${fileSize(limit)} used` : '', limit || 1, parts, cloudNote(cloud)))
}

export function cloudNote({ state, total, copied, keptUntil }) {
  const count = `${copied.toLocaleString()} of ${total.toLocaleString()} copied`
  if (state === 'ended') return `Your plan has ended. The copy is kept until ${longDate(keptUntil)}.`
  if (state === 'full') return `There is no room left. ${count}.`
  if (state === 'refused') return 'Not connected anymore. Connect it again.'
  if (state === 'unreachable') return `Can’t be reached right now. ${count}.`
  return copied < total ? `${count}.` : 'Everything is copied.'
}

export function longDate(date) {
  return new Date(`${date}T12:00`).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' })
}

function bar(title, summary, total, parts, note = '') {
  const description = parts.map(({ name, size }) => `${name} ${fileSize(size)}`).join(', ')
  return el('section', { className: 'storage' },
    el('p', { className: 'total' }, el('strong', {}, title), el('span', {}, summary)),
    el('div', { className: 'meter', role: 'img', ariaLabel: description }, ...parts.slice(0, -1).filter(({ size }) => size > 0).map(part => segment(part, total))),
    el('ul', {}, ...parts.map(legendItem)),
    note ? el('p', { className: 'storage-note' }, note) : '')
}

function storageParts(status) {
  const { bytes, free, limit, total } = status
  const parts = [
    ...mediaParts(status),
    { name: isOnPhone() ? 'Previews and albums' : limit ? 'No room on the disk' : 'Other files on this disk', size: total - bytes - free, color: 'var(--other)' },
  ]
  return parts.filter(({ size }) => size > 0)
}

function mediaParts({ photoBytes, videoBytes, trashBytes }) {
  return [
    { name: 'Photos', size: photoBytes, color: 'var(--photos)' },
    { name: 'Videos', size: videoBytes, color: 'var(--videos)' },
    { name: 'Trash', size: trashBytes, color: 'var(--trash)' },
  ]
}

function segment({ name, size, color }, total) {
  const part = el('span', { title: `${name}: ${fileSize(size)}` })
  part.style.width = `${size / total * 100}%`
  part.style.background = color
  return part
}

function legendItem({ name, size, color }) {
  const item = el('li', {}, name, el('small', {}, fileSize(size)))
  item.style.setProperty('--color', color)
  return item
}
