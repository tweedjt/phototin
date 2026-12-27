import { api, recall, remember } from './api.js'
import { $, el, plural } from './dom.js'
import { canBuyPlans, canKeepKey, isAndroid, isInApp, phoneCard, tellApp, thisPhone } from './phone-app.js'
import { currentPlan, isAdmin, isOnPhone } from './session.js'
import { cloudBar, longDate, storageBar } from './storage.js'

const lowSpace = 10e9
const daysOf = date => Math.floor((Date.now() - new Date(date)) / 86400000)

export async function showBackup() {
  const last = recall('status')
  if (last) drawBackup(last)
  const status = await refreshStatus()
  drawBackup(status)
  if (status.returning) setTimeout(() => location.hash === '#backup' && showBackup(), 5000)
  else if (status.unchecked) setTimeout(() => location.hash === '#backup' && showBackup(), 3000)
}

function drawBackup(status) {
  if (location.hash !== '#backup') return
  const [headline, advice] = summary(status)
  const isOpen = document.querySelector('.backup details')?.open
  $('page').replaceChildren(el('div', { className: 'backup' },
    phoneCard(),
    el('h2', {}, headline),
    el('p', { className: 'lead' }, advice),
    storageBar(status, storageName()),
    status.cloud ? cloudBar(status.cloud) : cloudOffer(),
    status.cloud?.needsRecoveryFile ? recoveryReminder() : '',
    status.problems.length ? problems(status) : '',
    isOnPhone() ? '' : details(status)))
  if (!isOnPhone()) document.querySelector('.backup details').open = isOpen
}

export async function refreshStatus() {
  const status = await api('status')
  remember('status', status)
  $('backup-tab').classList.toggle('attention', needsAttention(status))
  return status
}

function cloudOffer() {
  if (!canBuyPlans() || !isAdmin() || currentPlan()) return ''
  return el('button', { className: 'cloud-offer', onclick: () => tellApp('cloud-new') },
    el('strong', {}, 'Add a copy in PhotoTin Cloud'), el('small', {}, 'Your photos stay safe if something happens to your server.'))
}

function recoveryReminder() {
  const place = isAndroid ? 'your password manager' : 'your passwords'
  const save = canKeepKey()
    ? el('button', { className: 'solid', onclick: () => tellApp('keep-key') }, `Save to ${place}`)
    : el('a', { className: 'solid', href: '/api/cloud/recovery', download: 'phototin-recovery.txt' }, 'Save key')
  save.addEventListener('click', () => setTimeout(() => location.hash === '#backup' && showBackup(), 3000))
  return el('div', { className: 'panel reminder' },
    el('h2', {}, 'Save your cloud key'),
    el('p', {}, 'It’s only on your server now. If your server is ever lost, you need this key to open the copy in PhotoTin Cloud.'),
    el('div', { className: 'choices' }, save))
}

window.keyIsKept = () => location.hash === '#backup' && showBackup()

// Someone with only a plan has everything in the cloud. Family members see just their own share.
function storageName() {
  if (currentPlan()) return 'PhotoTin Cloud'
  return isAdmin() ? 'Your server' : 'Storage'
}

async function checkNow() {
  await api('check', 'POST')
  await showBackup()
}

function needsAttention(status) {
  return Boolean(status.plan?.keptUntil) || ['ended', 'full', 'refused'].includes(status.cloud?.state) || status.cloud?.needsRecoveryFile || isAdmin() && ['disconnected', 'different'].includes(status.copy) || isBackupLate(status) || status.stale || status.problems.length > 0 || isSpaceLow(status)
}

function isSpaceLow({ free, limit }) {
  return free < (limit ? limit / 10 : lowSpace)
}

function isBackupLate({ lastBackup }) {
  return lastBackup && Date.now() - new Date(lastBackup) > 2 * 24 * 3600 * 1000
}

// What to know, and what to do about it.
function summary(status) {
  const { problems, free, limit, photos, videos, lastUpload } = status
  const makeRoom = limit ? 'Empty your trash, or ask for more space.' : 'Make some room on the server, or move to a bigger disk.'
  if (status.returning) {
    const { done, total } = status.returning
    return ['Your photos are coming back', `${done.toLocaleString()} of ${total.toLocaleString()}, newest first. You can use PhotoTin meanwhile, and new photos are backed up too.`]
  }
  if (problems.length) {
    return [`${plural(problems.length, 'file')} ${problems.length === 1 ? 'needs' : 'need'} fixing`, 'Add them again from your phone, and PhotoTin repairs them.']
  }
  if (status.plan?.keptUntil) {
    return ['Your plan has ended', `New photos are not being saved. Yours are kept until ${longDate(status.plan.keptUntil)}. Choose a plan, or download everything in Settings.`]
  }
  if (free <= 0) return ['There is no room left', `New photos are not being saved. ${makeRoom}`]
  if (isSpaceLow(status)) return ['Space is running out', makeRoom]
  if (isBackupLate(status)) {
    return ['Your albums are not being copied', 'Your photos are fine. Check that PhotoTin can still write to its photo folder.']
  }
  if (!photos && !videos) return ['Nothing is backed up yet', isInApp ? `Photos from ${thisPhone} will show up here.` : 'Add a phone in Settings to get started.']
  if (isAdmin() && ['disconnected', 'different'].includes(status.copy)) {
    return ['The second copy has stopped', 'Its drive is not connected. See Second copy in Settings.']
  }
  if (status.cloud?.state === 'ended') return ['Your cloud plan has ended', 'Your photos are safe on your server, but new ones are not being copied to the cloud.']
  if (status.cloud?.state === 'full') return ['PhotoTin Cloud is full', 'Your photos are safe on your server, but not all of them are in the cloud.']
  if (status.cloud?.state === 'refused') return ['The cloud copy has stopped', 'Your photos are safe on your server. Connect PhotoTin Cloud again.']
  if (status.stale) return [`Nothing new for ${daysOf(lastUpload)} days`, 'If you have taken photos since then, open PhotoTin on your phone.']
  return [`${contents(status)} backed up`, [lastUpload && `The last one arrived ${ago(lastUpload)}.`, copyNote(status)].filter(Boolean).join(' ')]
}

function copyNote({ copy, withoutCopy, cloud }) {
  if (cloud?.state === 'on') return cloud.copied < cloud.total ? 'The cloud copy is catching up.' : 'Everything is in the cloud too.'
  if (copy !== 'on') return ''
  return withoutCopy ? 'The second copy is catching up.' : 'Everything is on a second drive too.'
}

function contents({ photos, videos }) {
  return [photos && plural(photos, 'photo'), videos && plural(videos, 'video')].filter(Boolean).join(' and ')
}

function details(status) {
  const rows = [
    ['Last photo arrived', status.lastUpload ? ago(status.lastUpload) : 'Not yet'],
    ['Photo check', status.unchecked ? `${status.unchecked.toLocaleString()} left to check` : checkResult(status)],
    ...status.unseen ? [['Picture search', `${status.unseen.toLocaleString()} photos left to look at`]] : [],
    ['Albums and accounts copied', status.lastBackup ? ago(status.lastBackup) : 'Not yet'],
  ]
  return el('details', {}, el('summary', {}, 'Details'),
    el('dl', {}, ...rows.flatMap(([term, value]) => [el('dt', {}, term), el('dd', {}, value)])),
    isAdmin() ? el('button', { className: 'solid', onclick: checkNow }, 'Check every photo now') : '')
}

function checkResult({ problems }) {
  return problems.length ? `${problems.length} to fix` : 'All good'
}

function problems(status) {
  return el('ul', { className: 'problems' }, ...status.problems.map(({ name, path }) => el('li', {}, el('strong', {}, name), el('small', {}, path))))
}

function ago(date) {
  const format = new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' })
  const minutes = Math.round((new Date(date) - Date.now()) / 60000)
  if (minutes > -1) return 'just now'
  if (minutes > -60) return format.format(minutes, 'minute')
  if (minutes > -60 * 24) return format.format(Math.round(minutes / 60), 'hour')
  return format.format(Math.round(minutes / 60 / 24), 'day')
}
