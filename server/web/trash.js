import { plural } from './dom.js'

export function confirmTrash(assets) {
  const isOne = assets.length === 1
  const what = isOne ? `this ${assets[0].mime.startsWith('video/') ? 'video' : 'photo'}` : plural(assets.length, 'item')
  return confirm(`Move ${what} to the trash? You can restore ${isOne ? 'it' : 'them'} from there.`)
}
