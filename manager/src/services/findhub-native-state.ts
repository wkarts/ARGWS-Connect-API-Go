// Native catalogue only. This link never carries account identifiers, tokens,
// data from the Connect API instance or an OAuth callback.
export const officialFindHubUrl = 'https://android.com/find'

type NativeStatus = {
  adapter?: string
  state?: string
  linked?: boolean
  catalogueReady?: boolean
  cataloguePartial?: boolean
}

export function nativeCataloguePresentation(status?: NativeStatus | null) {
  const linked = status?.linked === true
  const state = String(status?.state || '')
  const verified = linked && state === 'CATALOGUE_READY' && status?.catalogueReady === true
  const stale = linked && state === 'CATALOGUE_STALE'
  const labels: Record<string, string> = {
    WAITING_AUTH: 'Aguardando autorização',
    AUTH_REQUIRED: 'Autorização não confirmada',
    VERIFYING: 'Verificando autorização',
    REFRESHING: 'Consultando catálogo',
  }
  return {
    linked,
    verified,
    stale,
    canRead: verified || stale,
    canRefresh: verified || stale,
    label: verified ? 'Catálogo verificado' : stale ? 'Catálogo desatualizado' : labels[state] || 'Catálogo indisponível',
  }
}

/** Unknown mode is never permission to open a position/event stream. */
export function externalTrackingAllowed(status?: NativeStatus | null): boolean {
  return status?.adapter === 'external-findhub' || status?.adapter === 'external'
}
