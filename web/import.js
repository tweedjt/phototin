import { api } from './api.js'
import { $, el, notify, plural } from './dom.js'
import { isAndroid, isInApp } from './phone-app.js'
import { post } from './upload.js'

let upload = null

export async function showImport() {
  const progress = await api('archives')
  if (location.hash !== '#import') return
  const isBusy = upload || progress.isRunning || progress.waiting > 0
  $('page').replaceChildren(el('div', { className: 'settings' },
    progressPanel(progress),
    el('h2', {}, 'Google Photos'),
    el('ol', { className: 'steps' },
      el('li', {}, 'Go to ', external('https://takeout.google.com', 'takeout.google.com'), ' and select only Google Photos.'),
      el('li', {}, 'Choose .zip, and wait for the email from Google.'),
      el('li', {}, 'Download every part, then choose them all here.')),
    el('h2', {}, 'iCloud Photos'),
    isInApp && !isAndroid ? el('p', { className: 'hint' }, 'Nothing to do. Photos in iCloud are part of this iPhone’s backup.') : el('ol', { className: 'steps' },
      el('li', {}, 'On an iPhone, sign in to the PhotoTin app instead. It includes iCloud.'),
      el('li', {}, 'Go to ', external('https://privacy.apple.com', 'privacy.apple.com'), ' and request a copy of your data.'),
      el('li', {}, 'Select iCloud Photos, and wait for the email from Apple.'),
      el('li', {}, 'Download every part, then choose them all here.')),
    isBusy ? '' : chooser()))
  if (isBusy) setTimeout(() => location.hash === '#import' && showImport(), 2000)
}

function external(href, text) {
  return el('a', { href, target: '_blank', rel: 'noreferrer' }, text)
}

function chooser() {
  const input = el('input', { type: 'file', multiple: true, accept: '.zip,application/zip', ariaLabel: 'Choose zip files' })
  input.onchange = () => sendAll([...input.files])
  return el('label', { className: 'file solid' }, 'Choose zip files', input)
}

function progressPanel(progress) {
  if (upload) {
    return panel(`Uploading ${upload.name}`, upload.count > 1 ? `File ${upload.number} of ${upload.count}. Keep this page open.` : 'Keep this page open.', upload.share)
  }
  if (progress.isRunning || progress.waiting) {
    const found = progress.total ? `${progress.done.toLocaleString()} of ${progress.total.toLocaleString()} looked at` : 'Opening the zip'
    return panel('Sorting your photos', `${found}. You can leave this page.`, progress.total ? progress.done / progress.total : 0)
  }
  if (progress.total || progress.problem) return panel(result(progress), summary(progress))
  return ''
}

function panel(title, text, share = null) {
  return el('div', { className: 'panel' }, el('h2', {}, title), el('p', {}, text),
    share === null ? '' : el('progress', { max: 1, value: share }))
}

function result({ saved, problem, total }) {
  if (problem && !total) return 'That didn’t work'
  return saved ? `${plural(saved, 'item')} added` : 'Nothing new to add'
}

function summary({ duplicate, failed, problem }) {
  const parts = [
    duplicate && `${duplicate.toLocaleString()} already here.`,
    failed && `${failed.toLocaleString()} could not be added.`,
    problem && `${problem[0].toUpperCase()}${problem.slice(1)}.`,
  ]
  return parts.filter(Boolean).join(' ') || 'Dates, places and albums came along.'
}

// One at a time, because these files can be many gigabytes.
async function sendAll(files) {
  for (const [index, file] of files.entries()) {
    upload = { name: file.name, number: index + 1, count: files.length, share: 0 }
    if (index === 0) showImport()
    try {
      await post(file, sent => { upload.share = file.size ? sent / file.size : 0 }, 'archives')
    } catch (error) {
      notify(`${file.name}: ${error.message}`)
    }
  }
  upload = null
  await showImport()
}
