import { plural } from './dom.js'

export function confirmTrash(assets) {
  const isOne = assets.length === 1
  const what = isOne ? `this ${assets[0].mime.startsWith('video/') ? 'video' : 'photo'}` : plural(assets.length, 'item')
  const where = assets.some(({ hidden }) => hidden) ? 'from Deleted items, at the end of Hidden' : 'from there'
  return confirm(`Move ${what} to the trash? You can restore ${isOne ? 'it' : 'them'} ${where}.`)
}
