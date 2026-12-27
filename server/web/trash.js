import { el, plural } from './dom.js'
import { daysInTrash } from './session.js'

export function confirmTrash(assets) {
  const isOne = assets.length === 1
  const what = isOne ? `this ${assets[0].mime.startsWith('video/') ? 'video' : 'photo'}` : plural(assets.length, 'item')
  const where = assets.some(({ hidden }) => hidden) ? 'from Deleted items, at the end of Hidden' : 'from there'
  const forHowLong = daysInTrash() ? ` for ${plural(daysInTrash(), 'day')}` : ''
  return confirm(`Move ${what} to the trash? You can restore ${isOne ? 'it' : 'them'} ${where}${forHowLong}.`)
}

export function trashNote() {
  if (!daysInTrash()) return ''
  return el('p', { className: 'trash-note' }, `Items are deleted after ${plural(daysInTrash(), 'day')}. Each one shows how long it has left.`)
}
