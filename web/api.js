// An object is sent as JSON, URLSearchParams as a form.
export async function api(path, method = 'GET', body) {
  const isForm = body instanceof URLSearchParams
  const response = await fetch(`/api/${path}`, { method, body: isForm ? body : body && JSON.stringify(body) })
  if (response.status === 401) window.dispatchEvent(new Event('signed-out'))
  if (!response.ok) throw new Error((await response.text()).trim())
  return response.status === 204 ? null : response.json()
}

export const update = (asset, changes) => api(`assets/${asset.id}`, 'PATCH', changes)
export const previewUrl = (id, size) => `/api/assets/${id}/preview/${size}`
export const originalUrl = id => `/api/assets/${id}/original`
export const isVideo = asset => asset.mime.startsWith('video/')
