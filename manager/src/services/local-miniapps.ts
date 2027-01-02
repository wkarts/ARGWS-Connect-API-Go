import { runtime } from '@/config/runtime'
import { getCurrentAccessCode } from './current'
import { readInstanceToken } from './instance-token'

export interface MiniOption { id: string; label: string; next: string }
export interface MiniNode { id: string; text: string; options: MiniOption[]; action?: string }
export interface MiniDefinition { code: string; name: string; version: number; enabled: boolean; start: string; nodes: MiniNode[] }
export interface MiniSession { id: string; code: string; version: number; node: string; status: string; steps: number; expires: number; messageId?: string; action?: string }
type Scope = { id: string; name: string }

// The editor already renders "#". Accept a pasted/typed leading "#" once,
// but keep any other invalid character visible for validation. Fold ASCII only.
export function normalizeMiniCommandInput(value: string): string {
  return value.replace(/^#/, '').replace(/[a-z]/g, letter => letter.toUpperCase())
}
export function validMiniCommandCode(code: string): boolean {
  return code.length >= 1 && code.length <= 16 && !/[^A-Za-z0-9]/.test(code)
}

async function call<T>(instance: Scope, path: string, method = 'GET', body?: unknown): Promise<T> {
  const credential = getCurrentAccessCode()
  const token = await readInstanceToken(instance.id)
  const ctl = new AbortController()
  const timeout = setTimeout(() => ctl.abort(), runtime.requestTimeoutMs || 30000)
  try {
    const url = new URL(runtime.apiBaseUrl + '/miniapps/' + encodeURIComponent(instance.name) + path)
    const res = await fetch(url, {
      credentials: 'same-origin', cache: 'no-store', redirect: 'error', method, signal: ctl.signal,
      headers: { apikey: token, 'content-type': 'application/json' }, body: body === undefined ? undefined : JSON.stringify(body),
    })
    if (credential !== getCurrentAccessCode()) throw new Error('Sessão alterada.')
    if (!res.ok) {
      if (res.status === 409) throw new Error('O recurso foi alterado. Atualize a lista antes de continuar.')
      if (res.status === 401 || res.status === 403) throw new Error('Acesso à instância negado.')
      if (res.status === 400) throw new Error('Definição inválida. Use de 1 a 16 letras sem acentos ou números no comando. Confira as opções e os destinos das etapas.')
      throw new Error('Não foi possível concluir a operação com o miniaplicativo.')
    }
    return res.json() as Promise<T>
  } finally { clearTimeout(timeout) }
}

export const localMiniapps = {
  settings: (scope: Scope) => call<{ enabled: boolean; mode: string }>(scope,'/settings'),
  enable: (scope: Scope, enabled: boolean) => call<{ enabled: boolean }>(scope,'/settings','PUT',{ enabled, confirm: true }),
  definitions: (scope: Scope) => call<{ data: MiniDefinition[] }>(scope,'/definitions'),
  save: (scope: Scope, definition: MiniDefinition) => call<MiniDefinition>(scope,'/definitions/'+encodeURIComponent(definition.code),'PUT',definition),
  revision: (scope: Scope, code: string, version: number) => call<MiniDefinition>(scope,'/definitions/'+encodeURIComponent(code)+'/'+encodeURIComponent(String(version))),
  sessions: (scope: Scope) => call<{ data: MiniSession[] }>(scope,'/sessions'),
  cancel: (scope: Scope, sessionId: string) => call<MiniSession>(scope,'/sessions/'+encodeURIComponent(sessionId)+'/cancel','POST',{confirm:true}),
}
