// Loaded before the page is drawn, so the right theme shows from the start.
window.theme = (() => {
  const prefersLight = matchMedia('(prefers-color-scheme: light)')
  const names = ['dark', 'light', 'device', 'terminal', 'glass']

  function chosen() {
    const saved = localStorage.getItem('theme')
    if (names.includes(saved)) return saved
    return window.webkit?.messageHandlers?.phototin ? 'glass' : 'dark'
  }

  function apply() {
    const deviceTheme = prefersLight.matches ? 'light' : 'dark'
    const root = document.documentElement
    root.dataset.theme = chosen() === 'device' ? deviceTheme : chosen()
    window.dispatchEvent(new Event('resize')) // redraws the map
    const chrome = getComputedStyle(root).getPropertyValue('--chrome')
    const color = chrome.startsWith('#') ? chrome : '#0d1526'
    document.querySelector('meta[name=theme-color]').content = color
    window.PhotoTinAndroid?.post(JSON.stringify({ chrome: color }))
  }

  function choose(theme) {
    localStorage.setItem('theme', theme)
    apply()
  }

  prefersLight.addEventListener('change', apply)
  window.addEventListener('DOMContentLoaded', apply)
  apply()
  return { choose, chosen }
})()
