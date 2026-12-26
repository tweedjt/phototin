import { $, el } from './dom.js'

const token = location.pathname.split('/').pop()
const fileUrl = (asset, size) => `/shared/${token}/${asset.id}/${size}`
let assets = []
let index = 0

async function load() {
  const response = await fetch(`/shared/${token}`)
  if (!response.ok) {
    $('page').append(el('p', { className: 'empty' }, 'This link has expired or was turned off.'))
    return
  }
  const share = await response.json()
  assets = share.assets
  $('title').textContent = share.name || 'Shared photos'
  document.title = $('title').textContent
  $('expires').textContent = `Until ${new Date(share.expiresAt).toLocaleDateString(undefined, { dateStyle: 'medium' })}`
  $('page').append(el('div', { className: 'cells' }, ...assets.map(cell)))
}

function cell(asset, position) {
  const button = el('button', { ariaLabel: asset.video ? 'Video' : 'Photo', onclick: () => open(position) },
    el('img', { alt: '', loading: 'lazy', src: fileUrl(asset, 'thumb') }))
  if (asset.video) button.append(el('span', { className: 'duration' }, 'Video'))
  return button
}

function open(position) {
  show(position)
  $('viewer').showModal()
}

function show(position) {
  index = position
  const asset = assets[index]
  const size = asset.video ? 'video' : 'view'
  $('stage').replaceChildren(asset.video
    ? el('video', { src: fileUrl(asset, size), poster: fileUrl(asset, 'view'), controls: true, playsInline: true })
    : el('img', { alt: '', src: fileUrl(asset, size) }))
  $('download').href = fileUrl(asset, size)
  $('download').download = `photo-${index + 1}.${asset.video ? 'mov' : 'jpg'}`
  $('previous-shared').disabled = index === 0
  $('next-shared').disabled = index === assets.length - 1
}

$('previous-shared').onclick = () => show(index - 1)
$('next-shared').onclick = () => show(index + 1)
$('close').onclick = () => $('viewer').close()
$('viewer').onclose = () => $('stage').replaceChildren()
load()
