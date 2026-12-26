import { $, el } from './dom.js'

const parallelUploads = 3

export async function uploadFiles(files) {
  const queue = [...files]
  const progress = {
    files: queue.length,
    bytes: queue.reduce((sum, file) => sum + file.size, 0),
    sent: new Map(),
    saved: 0,
    duplicate: 0,
    failed: 0,
  }
  const assets = []

  $('failures').replaceChildren()
  $('progress-close').hidden = true
  $('progress').hidden = false
  $('add').inert = true
  report(progress)
  const wakeLock = await navigator.wakeLock?.request('screen').catch(() => null)

  async function worker() {
    while (queue.length) {
      const asset = await send(queue.shift(), progress)
      if (asset) assets.push(asset)
    }
  }
  await Promise.all(Array.from({ length: parallelUploads }, worker))

  wakeLock?.release()
  $('add').inert = false
  $('progress-close').hidden = false
  return assets
}

async function send(file, progress) {
  const track = sent => {
    progress.sent.set(file, sent)
    report(progress)
  }
  try {
    const { asset, isNew } = await post(file, track)
    progress[isNew ? 'saved' : 'duplicate']++
    return asset
  } catch (error) {
    progress.failed++
    $('failures').append(el('li', {}, `${file.name}: ${error.message}`))
  } finally {
    track(file.size)
  }
}

// XMLHttpRequest, because fetch cannot report upload progress.
export function post(file, onProgress, path = 'assets') {
  const query = new URLSearchParams({ name: file.name, modified: file.lastModified })
  const request = new XMLHttpRequest()
  return new Promise((resolve, reject) => {
    request.upload.onprogress = ({ loaded }) => onProgress(loaded)
    request.onerror = () => reject(new Error('connection lost'))
    request.onload = () => {
      if (request.status >= 400) return reject(new Error(request.responseText.trim()))
      resolve({ asset: JSON.parse(request.responseText || 'null'), isNew: request.status === 201 })
    }
    request.open('POST', `/api/${path}?${query}`)
    request.send(file)
  })
}

function report({ files, bytes, sent, saved, duplicate, failed }) {
  const total = [...sent.values()].reduce((sum, size) => sum + size, 0)
  const parts = [`${saved} saved`, duplicate && `${duplicate} already here`, failed && `${failed} failed`]
  $('progress-text').textContent = `${saved + duplicate + failed} of ${files} · ${parts.filter(Boolean).join(', ')}`
  $('progress-bar').value = bytes ? total / bytes : 1
}

$('progress-close').onclick = () => { $('progress').hidden = true }
