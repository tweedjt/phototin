// What was on a page the last time, so it can be there at once. Any change makes it start over.
const remembered = new Map()
const goodFor = 5 * 60 * 1000

export function recall(name) {
  const found = remembered.get(name)
  return found && Date.now() - found.at < goodFor ? found.value : undefined
}

export function remember(name, value) {
  remembered.set(name, { value, at: Date.now() })
}

// Shows the last answer right away, and the new one if it is different.
export async function showQuickly(path, show) {
  const last = recall(path)
  if (last) show(last)
  const answer = await api(path)
  remember(path, answer)
  if (!last || JSON.stringify(last) !== JSON.stringify(answer)) show(answer)
}

// Gets the answers for pages that someone may open next.
export async function prepare(...paths) {
  for (const path of paths) if (!recall(path)) remember(path, await api(path))
}

// An object is sent as JSON, URLSearchParams as a form.
export async function api(path, method = 'GET', body) {
  const isForm = body instanceof URLSearchParams
  const response = await fetch(`/api/${path}`, { method, body: isForm ? body : body && JSON.stringify(body) })
  if (response.status === 401) remembered.clear()
  if (response.status === 401) window.dispatchEvent(new Event('signed-out'))
  if (method !== 'GET') remembered.clear()
  if (!response.ok) throw new Error((await response.text()).trim())
  return response.status === 204 ? null : response.json()
}

export const update = (asset, changes) => api(`assets/${asset.id}`, 'PATCH', changes)
export const previewUrl = (id, size) => `/api/assets/${id}/preview/${size}`
export const originalUrl = id => `/api/assets/${id}/original`
export const isVideo = asset => asset.mime.startsWith('video/')
