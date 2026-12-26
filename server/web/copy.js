import { api } from './api.js'
import { $, el, fileSize } from './dom.js'

export async function showSecondCopy() {
  const status = await api('copy')
  if (location.hash !== '#second-copy') return
  const { title, text, action } = describe(status)
  const isOn = status.state === 'on'
  $('page').replaceChildren(el('div', { className: 'settings' },
    el('h2', {}, 'In case a disk fails'),
    el('div', { className: 'panel' },
      el('h2', {}, title),
      el('p', {}, text),
      isOn && status.copied < status.total ? el('progress', { max: status.total, value: status.copied }) : '',
      status.isSameDisk && status.state !== 'unavailable'
        ? el('p', {}, 'This folder seems to be on the same disk as your photos, so it would fail along with them.') : '',
      action ? el('div', { className: 'choices' }, action) : ''),
    el('p', { className: 'hint about' }, 'Damaged photos are repaired from the copy. Deleted photos stay on it for 30 days.')))
  if (isOn && status.copied < status.total) setTimeout(() => location.hash === '#second-copy' && showSecondCopy(), 2000)
}

function describe({ state, total, copied, free, isFull }) {
  const start = label => el('button', { className: 'solid', onclick: turnOn }, label)
  const stop = el('button', { onclick: turnOff }, 'Stop copying')
  const count = `${copied.toLocaleString()} of ${total.toLocaleString()}`

  if (state === 'unavailable') {
    return { title: 'No drive yet', text: 'Connect a drive to your server and set PHOTOTIN_COPY to a folder on it. The README has the steps.' }
  }
  if (state === 'ready') return { title: 'Drive found', text: `It has ${fileSize(free)} free.`, action: start('Start copying') }
  if (state === 'disconnected') {
    return { title: 'Drive not connected', text: `${count} are on it. Connect it again, then restart PhotoTin.`, action: stop }
  }
  if (state === 'different') {
    return { title: 'This is a different drive', text: 'Use this one instead, or connect the other one again.', action: start('Use this drive') }
  }
  if (isFull) return { title: 'The drive is full', text: `${count} copied. Use a bigger drive to carry on.`, action: stop }
  if (copied < total) return { title: `${count} copied`, text: 'You can leave this page.', action: stop }
  return { title: 'Everything has a second copy', text: `${fileSize(free)} free on the drive.`, action: stop }
}

async function turnOn() {
  await api('copy', 'POST')
  await showSecondCopy()
}

async function turnOff() {
  if (!confirm('Stop making the second copy? What is already on the drive stays there.')) return
  await api('copy', 'DELETE')
  await showSecondCopy()
}
