// Native catalogue only. This link never carries account identifiers, tokens,
// data from the Connect API instance or an OAuth callback.
export const officialFindHubUrl = 'https://android.com/find'

type NativeStatus = {
  adapter?: string
  state?: string
  linked?: boolean
  catalogueReady?: boolean
  cataloguePartial?: boolean
  catalogueCount?: number
  refreshAvailable?: boolean
  failureCode?: string
}

const failures:Record<string,string>={
  invalid_credentials:'A autorização foi recusada. Um novo vínculo autorizado é necessário.',
  interactive_auth_required:'A conta exige uma autorização interativa válida.',
  integrity_required:'O provider exige uma nova autorização válida.',
  account_mismatch:'A autorização não corresponde a esta conta.',
  token_missing:'A autorização foi removida ou não está disponível.',
  authorization_required:'Conclua uma nova autorização da conta.',
  rate_limited:'O provider limitou as consultas. Aguarde antes de sincronizar.',
  service_unavailable:'O provider está temporariamente indisponível.',
  invalid_response:'Não foi possível validar a resposta do catálogo.',
  invalid_request:'O pedido ao catálogo foi recusado.',
  request_interrupted:'A última consulta foi interrompida.',
  catalogue_unavailable:'Não foi possível atualizar o catálogo.',
}
export function nativeCataloguePresentation(status?: NativeStatus | null) {
  const linked = status?.linked === true
  const state = String(status?.state || '')
  const verified = linked && state === 'CATALOGUE_READY' && status?.catalogueReady === true
  const stale = linked && state === 'CATALOGUE_STALE'
  const canRead = verified || stale
  const partial=canRead&&status?.cataloguePartial===true
  const count=canRead&&Number.isSafeInteger(status?.catalogueCount)&&Number(status?.catalogueCount)>=0?status!.catalogueCount!:null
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
    partial,
    count,
    canRead,
    // Older service versions did not expose the server-side cooldown flag.
    canRefresh: canRead && status?.refreshAvailable !== false,
    failure: failures[String(status?.failureCode || '')] || '',
    tone: verified&&!partial?'ok' as const:'attention' as const,
    label: stale ? 'Catálogo desatualizado' : verified ? partial ? 'Catálogo parcial' : 'Catálogo verificado' : labels[state] || 'Catálogo indisponível',
  }
}

/** Unknown mode is never permission to open a position/event stream. */
export function externalTrackingAllowed(status?: NativeStatus | null): boolean {
  return status?.adapter === 'external-findhub' || status?.adapter === 'external'
}

// The current native backend does not implement location, sound, tracking,
// position history, event delivery or raw protocol capture. Only these three
// sections are navigable; deep links to unsupported sections give a clear
// explanation and must not initialize an external transport.
const nativeNavigation = [
  {key:'conta',label:'Conta e conexão',icon:'location',description:'Autorização e situação do catálogo.'},
  {key:'dispositivos',label:'Dispositivos',icon:'channels',description:'Catálogo de aparelhos da conta.'},
  {key:'integracoes',label:'Traccar externo',icon:'workflow',description:'Integração REST opcional.'},
] as const
const unsupportedSections:Record<string,{label:string;description:string}>={
  mapa:{label:'Mapa em tempo real',description:'O catálogo nativo não fornece coordenadas nem acompanhamento em tempo real.'},
  configuracao:{label:'Rastreamento',description:'O catálogo nativo ainda não oferece controles de rastreamento ou retenção.'},
  historico:{label:'Histórico de localização',description:'O catálogo nativo não coleta nem armazena posições neste modo.'},
  eventos:{label:'Conexões e eventos',description:'A entrega de eventos de localização não está implementada para o catálogo nativo.'},
  'protocol-lab':{label:'Laboratório do protocolo',description:'Captura e exportação do protocolo não estão disponíveis no catálogo nativo.'},
}
export function nativeFindHubNavigation(){return nativeNavigation}
export function nativeFindHubSection(section:string){
  const supported=nativeNavigation.find(item=>item.key===section)
  if(supported)return {...supported,supported:true}
  return {key:section,icon:'location',...(unsupportedSections[section]||{label:'Recurso indisponível',description:'Esta seção não está disponível no catálogo nativo.'}),supported:false}
}
export function nativeCatalogueStamp(value:unknown){
  if(typeof value!=='string'||!value)return 'Não disponível'
  const date=new Date(value)
  return Number.isFinite(date.getTime())?date.toLocaleString('pt-BR'):'Não disponível'
}
export function filterNativeDevices<T extends { id?:unknown; name?:unknown; manufacturer?:unknown; model?:unknown; deviceType?:unknown; googleDeviceId?:unknown }>(devices:T[],search:string):T[]{
  const q=search.trim().toLowerCase()
  if(!q)return devices
  return devices.filter(device=>[device.id,device.name,device.manufacturer,device.model,device.deviceType,device.googleDeviceId].some(value=>typeof value==='string'&&value.toLowerCase().includes(q)))
}
