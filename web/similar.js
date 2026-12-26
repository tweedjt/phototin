import { confirmTrash } from './trash.js'
import { api, previewUrl, update } from './api.js'
import { $, el, plural } from './dom.js'

export async function showSimilar() {
  const groups = await api('similar')
  if (location.hash !== '#similar') return
  $('page').replaceChildren(groups.length
    ? el('div', { className: 'similar' },
      el('p', { className: 'note' }, 'Bright photos are kept. Tap to change which ones.'), ...groups.map(section))
    : el('p', { className: 'empty' }, 'No similar photos. New uploads are compared within a minute or so.'))
}

function section(assets) {
  const photos = assets.map((asset, index) => photo(asset, index === 0))
  const trash = el('button', { className: 'danger' })
  const discarded = () => photos.filter(button => button.ariaPressed === 'false').map(button => button.asset)
  const count = () => {
    const number = discarded().length
    trash.textContent = `Move ${number} to trash`
    trash.disabled = number === 0 || number === assets.length
  }

  photos.forEach(button => {
    button.onclick = () => {
      button.ariaPressed = button.ariaPressed === 'false'
      count()
    }
  })
  trash.onclick = async () => {
    if (!confirmTrash(discarded())) return
    await Promise.all(discarded().map(asset => update(asset, { trashed: true })))
    await finish(assets)
  }
  count()
  return el('section', { ariaLabel: plural(assets.length, 'similar photo') },
    el('div', { className: 'row' }, ...photos),
    el('div', { className: 'actions' }, el('button', { onclick: () => finish(assets) }, 'Keep all'), trash))
}

function photo(asset, isKept) {
  const taken = new Date(asset.takenAt).toLocaleDateString(undefined, { dateStyle: 'medium' })
  const button = el('button', { ariaPressed: isKept },
    el('img', { alt: asset.name, loading: 'lazy', src: previewUrl(asset.id, 'thumb') }),
    el('span', {}, `${(asset.size / 1e6).toFixed(1)} MB`, el('br'), taken))
  button.asset = asset
  return button
}

async function finish(assets) {
  await api('similar/reviewed', 'POST', { ids: assets.map(({ id }) => id) })
  await showSimilar()
}
