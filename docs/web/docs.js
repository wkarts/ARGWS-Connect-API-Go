'use strict'
// Local, read-only OpenAPI reference. No external requests, storage, auth
// injection, tracking, execution of examples or disclosure of Manager tokens.
const specs = {
  rest: 'openapi.json',
  graph: 'openapi-graph-compat.json',
  templates: 'openapi-meta-templates.json',
  miniapps: 'openapi-miniapps.json',
}
const byId = id => document.getElementById(id)
const operations = byId('operations')
const detail = byId('detail')
const search = byId('search')
const methodNames = new Set(['get','post','put','patch','delete','head','options'])
const labels = {'native-core':'Nativo Go','native-optional-provider':'Depende do provedor/configuração','external-adapter':'Adaptador externo / compatibilidade'}
let active = 'rest', spec, all = [], request = 0, selected = null
function elm(tag,text,cls) {
  const el = document.createElement(tag)
  if (text !== undefined) el.textContent = String(text)
  if (cls) el.className = cls
  return el
}
function addText(parent,tag,text,cls) {
  const el = elm(tag,text,cls); parent.append(el); return el
}
function schemaBlock(parent,title,value) {
  const box = elm('details'); box.append(elm('summary', title))
  box.append(elm('pre',JSON.stringify(value,null,2))); parent.append(box)
}
function expand(value, stack = new Set(), depth = 0) {
  if (!value || typeof value !== 'object' || depth > 10) return value
  if (typeof value.$ref === 'string' && value.$ref.startsWith('#/components/')) {
    const ref = value.$ref
    if (stack.has(ref)) return value
    let target = spec
    for (const part of ref.slice(2).split('/')) {
      const key = part.replace(/~1/g,'/').replace(/~0/g,'~')
      if (key === '__proto__' || key === 'constructor' || key === 'prototype' || !target || !Object.hasOwn(target,key)) return value
      target = target[key]
    }
    return expand(target,new Set([...stack,ref]),depth+1)
  }
  if (Array.isArray(value)) return value.map(v=>expand(v,stack,depth+1))
  return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,expand(v,stack,depth+1)]))
}
function status(op,path) {
  if (Object.keys(op.responses || {}).length === 1 && op.responses?.['501']) return 'Não implementado nesta edição (HTTP 501)'
  if (path.startsWith('/findhub/')) {
    if (/^\/findhub\/(auth\/(start|import|status)|disconnect|devices(\/refresh)?|device\/\{deviceId\})\//.test(path) &&
        !path.includes('/browser/')) return 'Catálogo nativo autorizado ou adaptador configurado'
    return 'Adaptador externo; não disponível no catálogo nativo'
  }
  if (path.startsWith('/graph/') || path.startsWith('/localTemplate/')) return 'API interna local; sem vínculo Meta externo'
  return labels[op['x-connect-go-status']] || 'Consulte os limites e respostas do contrato'
}
function methodBadge(method) {
  const node = elm('span',method.toUpperCase(),'method')
  node.dataset.method = method.toUpperCase(); return node
}
function showOperation(row, button) {
  selected = row
  for (const el of operations.querySelectorAll('button')) el.removeAttribute('aria-current')
  button?.setAttribute('aria-current','true')
  detail.replaceChildren()
  const h = elm('h2'); h.append(methodBadge(row.method),document.createTextNode(row.path)); detail.append(h)
  addText(detail,'span',status(row.op,row.path),'badge')
  addText(detail,'p',row.op.summary || row.path)
  if (row.op.description) addText(detail,'p',row.op.description)
  if (row.path.startsWith('/findhub/')) addText(detail,'p','Nota Go: a referência preserva o contrato Node.js; o modo nativo atual permite apenas catálogo de conta autorizada. Localização, som, streaming e autenticação por navegador não são capacidades nativas verificadas.')
  const security = row.op.security ?? spec.security ?? []
  addText(detail,'h3','Autenticação')
  addText(detail,'p',security.length ? security.map(option=>Object.keys(option).map(name=> {
    const info = spec.components?.securitySchemes?.[name]
    return info?.description || (info?.scheme==='bearer'?'Bearer da instância':info?.name || name)
  }).join(' e ')).join(' ou ') : 'Nenhum requisito declarado neste contrato.')
  if (row.op.parameters) schemaBlock(detail,'Parâmetros',expand(row.op.parameters))
  if (row.op.requestBody) schemaBlock(detail,'Corpo da requisição',expand(row.op.requestBody))
  addText(detail,'h3','Exemplo de acesso (não executado)')
  const auth = security[0] && Object.keys(security[0])[0]
  const scheme = spec.components?.securitySchemes?.[auth]
  const header = scheme?.scheme==='bearer' ? " -H 'Authorization: Bearer SEU_TOKEN_LOCAL'" : scheme?.in==='header' && scheme.name==='apikey' ? " -H 'apikey: SEU_TOKEN_LOCAL'" : ''
  const body = row.op.requestBody ? " -H 'Content-Type: application/json' --data @payload.json" : ''
  // The URL uses the browser's own origin, never the Node contract's or a proxy.
  const command = 'curl -X '+row.method.toUpperCase()+" '"+location.origin+row.path+"'"+header+body
  addText(detail,'pre',command)
  const copy = addText(detail,'button','Copiar exemplo'); copy.type='button'
  copy.addEventListener('click',async()=> {
    try { await navigator.clipboard.writeText(command); copy.textContent='Copiado' }
    catch { copy.textContent='Selecione e copie o texto acima' }
  })
  addText(detail,'h3','Respostas')
  for (const [code,response] of Object.entries(row.op.responses || {})) {
    const val = expand(response)
    schemaBlock(detail,code+' — '+(val.description||'Resposta'),val)
  }
}
function renderNav() {
  operations.replaceChildren()
  const needle = search.value.trim().toLocaleLowerCase('pt-BR')
  const visible = all.filter(row=>[row.path,row.method,row.group,row.op.summary,row.op.description].join(' ').toLocaleLowerCase('pt-BR').includes(needle))
  byId('count').textContent=visible.length+' / '+all.length+' operações'
  const groups = new Map()
  for (const row of visible) {
    if (!groups.has(row.group)) groups.set(row.group,[])
    groups.get(row.group).push(row)
  }
  for (const [group,rows] of groups) {
    const block = elm('details'); block.open=Boolean(needle)||groups.size<4||rows.includes(selected)
    block.append(elm('summary',group+' ('+rows.length+')'))
    for (const row of rows) {
      const b=elm('button'); b.type='button'
      b.append(methodBadge(row.method),document.createTextNode(row.path))
      if (row===selected) b.setAttribute('aria-current','true')
      b.addEventListener('click',()=>showOperation(row,b)); block.append(b)
    }
    operations.append(block)
  }
  if (!visible.length) addText(operations,'p','Nenhuma operação encontrada.')
}
function showEvents() {
  byId('intro').textContent='Eventos do Connect|API Go: webhooks e Socket.IO v4 por instância.'
  byId('version').textContent=''
  byId('notice').textContent='Configure os destinos e os eventos da instância explicitamente; a aplicação não envia dados a terceiros somente por abrir esta documentação.'
  byId('raw').hidden=true
  byId('count').textContent='Referência de eventos'
  operations.replaceChildren(); detail.replaceChildren()
  addText(detail,'h2','Webhooks')
  addText(detail,'p','Use POST /webhook/set/{instanceName} para configurar o destino da instância com autenticação local. Consulte essa operação na seção REST para o contrato completo.')
  addText(detail,'pre',JSON.stringify({webhook:{enabled:true,url:'https://seu-endpoint.example',events:['MESSAGES_UPSERT','CONNECTION_UPDATE']}},null,2))
  addText(detail,'h2','Socket.IO v4')
  addText(detail,'p','Engine.IO v4: polling e upgrade WebSocket; autenticação local e salas por instância. Os controles WEBSOCKET_ALLOWED_ORIGINS e WEBSOCKET_GLOBAL_EVENTS regulam origens e eventos globais. Não transmite mídia VoIP. Consulte /websocket/set/{instanceName} e /websocket/find/{instanceName} no contrato REST.')
  addText(detail,'h2','Miniaplicativos locais')
  addText(detail,'p','MINIAPP_TRANSITION (miniapp.transition no payload) correlaciona a etapa e a versão de uma jornada local, a resposta e a mensagem enviada. O terminal aceito pode fornecer um código de ação e as opções selecionadas. Não executa transações de negócio, não confirma entrega e não contorna filtros de telefone.')
  addText(detail,'h2','Suporte real')
  addText(detail,'p','Webhooks e Socket.IO são recursos nativos. Pusher, RabbitMQ e SQS requerem configuração explícita do serviço correspondente; não são dependências obrigatórias.')
}
async function load(key) {
  active=key; selected=null; all=[]; search.value=''; operations.replaceChildren(); detail.replaceChildren()
  search.disabled=key==='events'
  const generation=++request
  for (const b of document.querySelectorAll('[data-spec]')) b.setAttribute('aria-pressed',String(b.dataset.spec===key))
  byId('notice').textContent=''; byId('raw').hidden=true; byId('count').textContent=''; byId('version').textContent=''
  if (key==='events') { showEvents(); return }
  byId('intro').textContent='Carregando documentação local desta instalação…'
  try {
    // Only fixed relative same-origin assets, without sending cookies.
    const res=await fetch(specs[key],{credentials:'omit',cache:'no-cache',redirect:'error'})
    if(!res.ok) throw new Error('HTTP '+res.status)
    const json=await res.json()
    if(generation!==request) return
    if(!json.info || !json.paths) throw new Error('Contrato inválido')
    spec=json
    byId('intro').textContent=json.info.description||json.info.title
    byId('version').textContent='Versão '+json.info.version+' · OpenAPI '+json.openapi
    const raw=byId('raw'); raw.href=specs[key]; raw.hidden=false
    byId('notice').textContent='Referência desta versão Go, preservando o contrato de compatibilidade Node.js. Use os indicadores e as respostas por operação: recursos externos, experimentais ou não homologados não equivalem a funcionalidade nativa confirmada. Exemplos não são executados automaticamente.'
    for(const [path,methods] of Object.entries(json.paths)) {
      for(const [method,op] of Object.entries(methods)) if(methodNames.has(method)) all.push({path,method,op,group:op.tags?.[0]||'Graph / API'})
    }
    renderNav()
    addText(detail,'p','Selecione uma operação no menu para consultar parâmetros, autenticação, exemplos, esquemas e respostas.')
  } catch(error) {
    if(generation!==request) return
    byId('intro').textContent='Não foi possível carregar o contrato desta instalação. Recarregue a página.'
    addText(detail,'p',String(error.message),'error')
  }
}
for(const b of document.querySelectorAll('[data-spec]')) b.addEventListener('click',()=>load(b.dataset.spec))
search.addEventListener('input',renderNav)
byId('theme').addEventListener('click',()=>{
  const dark=document.documentElement.dataset.theme!=='dark'
  document.documentElement.dataset.theme=dark?'dark':'light'
  byId('theme').textContent=dark?'Tema claro':'Tema escuro'
})
load(active)
