// Keep the primary at index 0 for the existing REST contract. All other
// indices are the positions in additionalTargets plus one.
export const MAX_WEBHOOKS = 512

export function clampWebhookTab(index: number, additionalCount: number) {
  return Math.max(0, Math.min(index, additionalCount))
}

export function webhookTabAfterRemoval(selected: number, removed: number, remaining: number) {
  if (removed <= 0) return clampWebhookTab(selected, remaining)
  return clampWebhookTab(selected > removed ? selected - 1 : selected, remaining)
}

export function webhookTabOnKey(index: number, additionalCount: number, key: string) {
  if (key === 'Home') return 0
  if (key === 'End') return additionalCount
  if (key === 'ArrowRight') return (index + 1) % (additionalCount + 1)
  if (key === 'ArrowLeft') return (index + additionalCount) % (additionalCount + 1)
  return null
}

export function webhookTabLabel(index: number, name?: string) {
  const label = `Webhook ${index + 1}`
  return index === 0 ? `${label} · Principal` : name?.trim() ? `${label} · ${name.trim()}` : label
}

export function parseWebhookHeaders(raw: string, index: number) {
  let headers: unknown
  try { headers = JSON.parse(raw || '{}') }
  catch { throw new Error(`Cabeçalhos inválidos no Webhook ${index + 1}. Informe um objeto JSON.`) }
  if (!headers || Array.isArray(headers) || typeof headers !== 'object' || Object.values(headers).some(item => typeof item !== 'string')) {
    throw new Error(`Os cabeçalhos do Webhook ${index + 1} precisam ser um objeto de textos.`)
  }
  return headers
}
