import { runtime } from '@/config/runtime'
import { getCurrentAccessCode } from './current'
import { readInstanceToken } from './instance-token'

export type MetaRecord = Record<string, any>
type Scope = { id: string; name: string }
type MetaPage = { data: MetaRecord[]; paging?: { next?: string; cursors?: { after?: string } } }
async function request(scope: Scope, path: string, method = 'GET', data?: unknown, query?: Record<string,string>, admin=false): Promise<any> {
  const session = getCurrentAccessCode()
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), runtime.requestTimeoutMs || 30000)
  try {
    const token = admin ? session : await readInstanceToken(scope.id, controller.signal)
    if (!token) throw new Error("Sessão expirada. Entre novamente.")
    if (session !== getCurrentAccessCode()) throw new Error('Sessão alterada. Entre novamente.')
    const url = new URL(runtime.apiBaseUrl + path)
    for (const [key,value] of Object.entries(query || {})) url.searchParams.set(key,value)
    const result = await fetch(url, {method, cache:'no-store', credentials:'same-origin',redirect:'error',
      signal:controller.signal, headers:{apikey:token,'content-type':'application/json'}, body:data===undefined?undefined:JSON.stringify(data)})
    if (session !== getCurrentAccessCode()) throw new Error('Sessão alterada. Entre novamente.')
    const v = await result.json()
    if (!result.ok) throw new Error(typeof v?.response?.message === 'string' ? v.response.message : 'Não foi possível concluir a operação na Meta.')
    return v
  } finally {clearTimeout(timer)}
}
const name = (scope: Scope) => encodeURIComponent(scope.name)
const safeId = (id: string) => encodeURIComponent(id)
async function pages(scope: Scope, path: string, query: Record<string,string> = {}): Promise<MetaRecord[]> {
  const out:MetaRecord[]=[];const seen=new Set<string>()
  let after=''
  for(let index=0;index<100;index++){
    const page:MetaPage=await request(scope,path,'GET',undefined,{...query,limit:'100',...(after?{after}:{})})
    if(!Array.isArray(page.data)) throw new Error('Resposta de catálogo inválida.')
    out.push(...page.data)
    if(!page.paging?.next) return out
    after=String(page.paging.cursors?.after||'')
    if(!after||seen.has(after)) throw new Error('Cursor do catálogo inválido.')
    seen.add(after)
  }
  throw new Error('Limite de paginação atingido. Consulte o catálogo com filtros.')
}
export const metaResources = {
  templates:(s:Scope)=>pages(s,`/template/find/${name(s)}`,{paginated:'true'}),
  saveTemplate:(s:Scope,payload:unknown,editing:boolean)=>request(s,`/template/${editing?'edit':'create'}/${name(s)}`,'POST',payload),
  deleteTemplate:(s:Scope,item:MetaRecord)=>request(s,`/template/delete/${name(s)}`,'DELETE',{name:item.name,hsmId:item.id}),
  sendTemplate:(s:Scope,payload:unknown)=>request(s,`/message/sendTemplate/${name(s)}`,'POST',payload),
  flows:(s:Scope)=>pages(s,`/meta/flows/find/${name(s)}`),
  flowGet:(s:Scope,id:string)=>request(s,`/meta/flows/get/${name(s)}/${safeId(id)}`),
  createFlow:(s:Scope,payload:unknown)=>request(s,`/meta/flows/create/${name(s)}`,'POST',payload),
  editFlow:(s:Scope,id:string,payload:unknown)=>request(s,`/meta/flows/edit/${name(s)}/${safeId(id)}`,'PUT',payload),
  uploadFlow:(s:Scope,id:string,flow_json:unknown)=>request(s,`/meta/flows/assets/${name(s)}/${safeId(id)}`,'POST',{flow_json}),
  transitionFlow:(s:Scope,id:string,action:'publish'|'deprecate'|'delete')=>request(s,`/meta/flows/${action}/${name(s)}/${safeId(id)}`,action==='delete'?'DELETE':'POST',{confirm:true}),
  sendFlow:(s:Scope,payload:unknown)=>request(s,`/meta/flows/send/${name(s)}`,'POST',payload),
  flowEndpoint:(s:Scope)=>request(s,`/meta/flow-endpoint/${name(s)}`,'GET',undefined,undefined,true),
  saveFlowEndpoint:(s:Scope,payload:unknown)=>request(s,`/meta/flow-endpoint/${name(s)}`,'PUT',payload,undefined,true),
  registerFlowKey:(s:Scope)=>request(s,`/meta/flow-endpoint/${name(s)}`,'POST',{confirm:true},undefined,true),
  createFlowSession:(s:Scope,payload:unknown)=>request(s,`/meta/flows/session/${name(s)}`,'POST',payload),
}
