// Native enrollment accepts only credentials already provisioned by the
// authorized external account flow. It never reads browser cookies, opens a
// Google OAuth callback, obtains a password or stores account credentials.
export function normalizeNativeEmail(value: string): string {
  const email = value.trim().toLowerCase()
  if (email.length > 320 || /[^\x21-\x7e]/.test(email)) return ''
  const parts = email.split('@')
  return parts.length === 2 && parts[0] && parts[1]?.includes('.') ? email : ''
}

export function nativeEnrollmentSecure(page: string, api: string): boolean {
  try {
    const p = new URL(page), a = new URL(api, p)
    if (p.origin !== a.origin || a.username || a.password || a.search || a.hash) return false
    return p.protocol === 'https:' || (p.protocol === 'http:' && ['localhost','127.0.0.1','[::1]'].includes(p.hostname))
  } catch { return false }
}

export function validNativeAndroidID(value: string): boolean {
  if (!/^[1-9][0-9]{0,19}$/.test(value)) return false
  try { return BigInt(value) <= 18446744073709551615n } catch { return false }
}

export function validNativeAccountToken(value: string): boolean {
  return value.length > 0 && value.length <= 16384 && /^[\x21-\x7e]+$/.test(value)
}

export type NativeEnrollmentChallenge = {
  sessionId: string
  bridgeToken: string
  expiresAt: string
}
export function parseNativeEnrollmentChallenge(value: any, now = Date.now()): NativeEnrollmentChallenge | null {
  const expires = Date.parse(value?.expiresAt || '')
  if (value?.authMode !== 'authorized-catalogue-credential' ||
      !/^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/i.test(value?.sessionId || '') ||
      !/^[a-f0-9]{64}$/.test(value?.bridgeToken || '') ||
      !Number.isFinite(expires) || expires <= now || expires - now > 660000) return null
  return { sessionId: value.sessionId, bridgeToken: value.bridgeToken, expiresAt: value.expiresAt }
}

export function nativeCatalogueConfirmed(value: any): boolean {
  return value?.adapter === 'native_catalogue' && value?.state === 'CATALOGUE_READY' &&
    value?.linked === true && value?.catalogueReady === true
}

// Never display an arbitrary server error body while processing credentials.
export function nativeEnrollmentFailure(error: unknown): string {
  const status = Number((error as any)?.status || 0)
  if (status === 401 || status === 403) return 'Autorização não confirmada. Use acesso administrativo e conexão HTTPS ou local segura; inicie um novo desafio.'
  if (status === 429) return 'Aguarde antes de iniciar outro desafio.'
  if (status === 409 || status === 400) return 'O vínculo não foi confirmado pelo servidor ou pelo Google. Confira as credenciais autorizadas e atualize o estado antes de tentar novamente.'
  return 'Não foi possível confirmar o resultado. Atualize o estado da conta; não reenvie automaticamente as credenciais.'
}
