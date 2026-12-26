import { api } from './api.js'
import { $, el } from './dom.js'

export async function showSetupCheck() {
  const findings = await api('setup-check')
  if (location.hash !== '#setup-check') return
  const problems = findings.filter(({ good }) => !good)
  $('page').replaceChildren(el('div', { className: 'settings' },
    el('div', { className: 'panel' },
      el('h2', {}, problems.length ? `${problems.length} ${problems.length === 1 ? 'thing needs' : 'things need'} attention` : 'Everything looks good'),
      el('p', {}, 'Settings are in the .env file on your server. Run “docker compose up -d” after changing them.')),
    ...section('Needs attention', problems),
    ...section('Working', findings.filter(({ good }) => good))))
}

function section(title, findings) {
  if (!findings.length) return []
  return [el('h2', {}, title), el('ul', {}, ...findings.map(({ title, text }) => el('li', {}, el('span', {}, title, el('small', {}, text)))))]
}
