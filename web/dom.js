export const $ = id => document.getElementById(id)

export function el(tag, props = {}, ...children) {
  const node = Object.assign(document.createElement(tag), props)
  node.append(...children)
  return node
}

export function icon(name) {
  const template = document.createElement('template')
  template.innerHTML = `<svg class="icon" aria-hidden="true"><use href="#i-${name}"/></svg>`
  return template.content
}

export function plural(count, noun) {
  return `${count.toLocaleString()} ${noun}${count === 1 ? '' : 's'}`
}

export function notify(message) {
  $('notice').textContent = message
  $('notice').showPopover()
  clearTimeout(notify.timer)
  notify.timer = setTimeout(() => $('notice').hidePopover(), 5000)
}

export function fileSize(bytes) {
  const units = ['MB', 'GB', 'TB']
  const power = Math.min(2, Math.max(0, Math.floor(Math.log10(bytes || 1) / 3) - 2))
  return `${(bytes / 1000 ** (power + 2)).toFixed(1)} ${units[power]}`
}
