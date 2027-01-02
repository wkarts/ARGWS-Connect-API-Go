const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright')
const http = require('node:http'), fs=require('node:fs'), path=require('node:path'), assert=require('node:assert/strict')
const base=path.resolve(__dirname,'../dist'), shots=path.join(process.env.MANAGER_VISUAL_OUTPUT || require('node:os').tmpdir(),'connect-manager-miniapps')
fs.mkdirSync(shots,{recursive:true})
const copy=v=>JSON.parse(JSON.stringify(v))
const sample={
  code:'13456',name:'Atendimento comercial',version:3,enabled:true,start:'inicio',
  nodes:[{id:'inicio',text:'Olá! Como podemos ajudar hoje?',options:[{id:'agendar',label:'Agendar atendimento',next:'agendamento'},{id:'informacoes',label:'Mais informações',next:'informacoes'}]},{id:'agendamento',text:'Sua solicitação de atendimento foi registrada.',options:[],action:'AGENDAR'},{id:'informacoes',text:'Nossa equipe retornará com informações.',options:[]}],
}
let fixtures
function reset(kind='standard') {
  const instances=[{id:'one',name:'Atendimento',integration:'WHATSAPP-WHATSMEOW',connectionStatus:'open',token:'fixture-instance-token-one'},{id:'two',name:'Loja virtual',integration:'WHATSAPP-WHATSMEOW',connectionStatus:'open',token:'fixture-instance-token-two'}]
  fixtures={ instances:kind==='none'?[]:instances, states:{Atendimento:{enabled:true,definitions:[copy(sample),{code:'9081',name:'Segunda via de boletos',version:2,enabled:false,start:'inicio',nodes:[{id:'inicio',text:'Como podemos ajudar?',options:[]}]},{code:'77',name:'Suporte técnico e solicitações',version:1,enabled:true,start:'inicio',nodes:[{id:'inicio',text:'Bem-vindo!',options:[]}]}],sessions:[{id:'session-1',code:'13456',version:3,node:'inicio',status:'waiting',steps:1},{id:'session-2',code:'9081',version:2,node:'fim',status:'completed',steps:3,action:'SEGUNDA_VIA'},{id:'session-3',code:'77',version:1,node:'inicio',status:'uncertain',steps:1}]},'Loja virtual':{enabled:false,definitions:[],sessions:[]}}, calls:[], error:false }
}
reset()
const server=http.createServer(async(req,res)=>{
 const url=new URL(req.url,'http://fixture.invalid'), p=url.pathname
 const send=(code,obj)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(obj))}
 if(p==='/verify-creds') return send(200,{ok:true})
 if(p==='/') return send(200,{version:'0.6.26',status:'ok'})
 if(p==='/instance/fetchInstances') {
  let rows=fixtures.instances
  if(url.searchParams.has('instanceId'))rows=rows.filter(x=>x.id===url.searchParams.get('instanceId'))
  return send(200,rows)
 }
 if(p.startsWith('/miniapps/')) {
  const [_,__,instance,resource,id,tail]=p.split('/').map(decodeURIComponent)
  const state=fixtures.states[instance]
  if(!state)return send(404,{message:'Instância não encontrada'})
  let body=null;if(req.method!=='GET'){const chunks=[];for await(const chunk of req)chunks.push(chunk);body=JSON.parse(Buffer.concat(chunks).toString())}
  fixtures.calls.push({instance,resource,id,tail,method:req.method,body,apikey:req.headers.apikey})
  assert.equal(req.headers.apikey,instance==='Atendimento'?'fixture-instance-token-one':'fixture-instance-token-two')
  if(fixtures.error){fixtures.error=false;return send(503,{message:'Fixture indisponível'})}
  if(resource==='settings'){
   if(req.method==='PUT'){assert.equal(body.confirm,true);state.enabled=body.enabled}
   return send(200,{enabled:state.enabled,mode:'local_native',officialFlow:false})
  }
  if(resource==='definitions'){
   if(req.method==='PUT'){const idx=state.definitions.findIndex(d=>d.code===id);const value={...body,version:body.version+1};if(idx<0)state.definitions.push(value);else state.definitions[idx]=value;return send(200,value)}
   if(id&&tail)return send(200,{...copy(sample),version:Number(tail)})
   return send(200,{data:state.definitions})
  }
  if(resource==='sessions'){
   if(req.method==='POST'){assert.equal(body.confirm,true);const item=state.sessions.find(x=>x.id===id);item.status='cancelled';return send(200,item)}
   return send(200,{data:state.sessions})
  }
 }
 if(p==='/manager/assets/runtime-config.js'){res.writeHead(200,{'Content-Type':'application/javascript'});return res.end('window.__CONNECT_WEB__='+JSON.stringify({compatibility:'current',authMode:'access-code',appVersion:'0.6.26',features:{flows:true,settings:true,docs:true,voice:true}}))}
 if(p.startsWith('/manager/')){
  let file=path.resolve(base,p.slice('/manager/'.length))
  if(file!==base && !file.startsWith(base+path.sep))return send(404,{})
  if(!fs.existsSync(file)||!fs.statSync(file).isFile())file=path.join(base,'index.html')
  const ext=path.extname(file), mime={'.html':'text/html','.js':'application/javascript','.css':'text/css','.svg':'image/svg+xml','.png':'image/png','.json':'application/json','.ico':'image/x-icon'}[ext]||'application/octet-stream'
  res.writeHead(200,{'Content-Type':mime});return fs.createReadStream(file).pipe(res)
 }
 return send(404,{message:'Unexpected fixture request'})
})
async function noOverflow(page,label) {
 const sizes=await page.evaluate(()=>({viewport:innerWidth,document:document.documentElement.scrollWidth,modal:[...document.querySelectorAll('.app-modal')].map(x=>({width:x.clientWidth,scrollWidth:x.scrollWidth,left:x.getBoundingClientRect().left,right:x.getBoundingClientRect().right})), body:[...document.querySelectorAll('.modal-body')].map(x=>({client:x.clientWidth,scroll:x.scrollWidth}))}))
 assert(sizes.document<=sizes.viewport+1,label+' document overflow '+JSON.stringify(sizes))
 for(const m of sizes.modal)assert(m.left>=-1&&m.right<=sizes.viewport+1&&m.scrollWidth<=m.width+1,label+' modal overflow '+JSON.stringify(m))
 for(const m of sizes.body)assert(m.scroll<=m.client+1,label+' modal body overflow '+JSON.stringify(m))
}
async function snap(page,key){await page.waitForTimeout(150);await noOverflow(page,key);await page.screenshot({path:path.join(shots,key+'.png'),fullPage:true,animations:'disabled'})}
async function openPage(browser,port,width,height){
 const context=await browser.newContext({viewport:{width,height},locale:'pt-BR',deviceScaleFactor:1})
 const page=await context.newPage(), errors=[]
 page.setDefaultTimeout(7000)
 page.on('pageerror',e=>errors.push(String(e)))
 await page.route('**/*',route=>new URL(route.request().url()).origin===`http://127.0.0.1:${port}`?route.continue():route.abort())
 await page.goto(`http://127.0.0.1:${port}/manager/login`)
 await page.getByLabel('Código de acesso').fill('fixture-admin')
 await page.getByRole('button',{name:'Entrar',exact:true}).click()
 await page.getByRole('heading',{name:'Visão Geral',exact:true}).waitFor({timeout:10000})
 if(width<681) await page.getByRole('button',{name:'Abrir menu',exact:true}).click()
 await page.getByRole('link',{name:'Miniaplicativos',exact:true}).click()
 await page.getByRole('heading',{name:'Miniaplicativos',exact:true}).waitFor()
 await page.locator('.mini-loading').waitFor({state:'hidden'})
 return {context,page,errors}
}
async function run(browser,port,width,height){
 reset()
 const {context,page,errors}=await openPage(browser,port,width,height), prefix=width<681?'mobile':'desktop'
 await page.getByText('Atendimento comercial',{exact:true}).waitFor()
 await snap(page,prefix+'-catalog')
 await page.getByRole('textbox',{name:'Buscar miniaplicativo'}).fill('nao-encontrado')
 await page.getByText('Nenhum resultado',{exact:true}).waitFor()
 await snap(page,prefix+'-search-empty')
 await page.getByRole('button',{name:'Limpar busca'}).click()
 await page.getByRole('button',{name:'Editar Atendimento comercial',exact:true}).click()
 await page.getByRole('heading',{name:'Editar miniaplicativo',exact:true}).waitFor()
 assert.equal(await page.getByLabel('Comando',{exact:true}).isDisabled(),true)
 await snap(page,prefix+'-editor')
 await page.getByRole('button',{name:'2 agendamento Final'}).click()
 await page.locator('.step-detail textarea').fill('Solicitação recebida e em análise.')
 await snap(page,prefix+'-terminal')
 await page.getByRole('button',{name:'Prévia',exact:true}).click()
 await page.getByRole('button',{name:'Agendar atendimento',exact:true}).click()
 await page.getByText('Solicitação recebida e em análise.',{exact:true}).waitFor()
 await snap(page,prefix+'-preview')
 await page.getByRole('button',{name:'Revisões',exact:true}).click()
 await page.getByLabel('Versão que deseja consultar').fill('1')
 await page.getByRole('button',{name:'Consultar revisão'}).click()
 await page.getByText('Atendimento comercial · v1',{exact:true}).waitFor()
 await snap(page,prefix+'-revision')
 await page.getByRole('button',{name:'Salvar nova versão',exact:true}).click()
 await page.getByText('Versão 4 salva.',{exact:false}).waitFor()
 assert.equal(fixtures.states.Atendimento.definitions[0].version,4)
 await page.getByRole('button',{name:'Cancelar sessão #13456',exact:true}).click()
 await page.getByRole('heading',{name:'Cancelar sessão',exact:true}).waitFor()
 await snap(page,prefix+'-cancel')
 await page.getByRole('button',{name:'Cancelar sessão',exact:true}).click()
 await page.getByText('Sessão cancelada.',{exact:true}).waitFor()
 assert.equal(fixtures.states.Atendimento.sessions[0].status,'cancelled')
 await page.getByRole('button',{name:'Desabilitar',exact:true}).click()
 await page.getByRole('heading',{name:'Desabilitar ativação',exact:true}).waitFor()
 assert.equal(await page.getByRole('button',{name:'Desabilitar',exact:true}).last().isDisabled(),true)
 await snap(page,prefix+'-disable-consent')
 await page.getByRole('checkbox',{name:'Confirmo desabilitar a ativação nesta instância.'}).check()
 await page.getByRole('button',{name:'Desabilitar',exact:true}).last().click()
 await page.getByText('Ativação desabilitada.',{exact:true}).waitFor()
 await page.getByLabel('Instância WhatsMeow').selectOption('two')
 await page.getByText('Crie seu primeiro miniaplicativo',{exact:true}).waitFor()
 await snap(page,prefix+'-empty')
 await page.getByRole('button',{name:'Novo miniaplicativo',exact:true}).first().click()
 await page.getByRole('heading',{name:'Novo miniaplicativo',exact:true}).waitFor()
 assert(await page.getByRole('button',{name:'Criar miniaplicativo',exact:true}).isDisabled())
 await snap(page,prefix+'-new-empty')
 await page.getByLabel('Nome',{exact:true}).fill('Pesquisa de satisfação')
 await page.getByLabel('Comando',{exact:true}).fill('#ponto')
 assert.equal(await page.getByLabel('Comando',{exact:true}).inputValue(),'PONTO')
 await page.locator('.step-detail textarea').fill('Você gostou do atendimento?')
 await page.getByRole('button',{name:'Adicionar etapa',exact:true}).click()
 await page.locator('.step-detail textarea').fill('Obrigado por responder!')
 await page.getByRole('button',{name:'1 inicio Inicial'}).click()
 await page.getByRole('button',{name:'Adicionar opção',exact:true}).click()
 await page.getByLabel('Rótulo',{exact:true}).fill('Sim')
 await page.getByLabel('Destino',{exact:true}).selectOption('etapa_2')
 assert.equal(await page.getByRole('button',{name:'Criar miniaplicativo',exact:true}).isDisabled(),false)
 await snap(page,prefix+'-new-valid')
 await page.getByRole('checkbox',{name:'Habilitar miniaplicativo',exact:false}).check()
 await page.getByRole('button',{name:'Criar miniaplicativo',exact:true}).click()
 await page.getByText('Versão 1 salva.',{exact:false}).waitFor()
 assert.equal(fixtures.states['Loja virtual'].definitions[0].code,'PONTO')
 await page.getByRole('button',{name:'Habilitar',exact:true}).click()
 await snap(page,prefix+'-enable-consent')
 assert.equal(await page.getByRole('button',{name:'Habilitar',exact:true}).last().isDisabled(),true)
 await page.getByRole('checkbox',{name:'Confirmo habilitar respostas por comandos cadastrados nesta instância.'}).check()
 await page.getByRole('button',{name:'Habilitar',exact:true}).last().click()
 await page.getByText('Ativação por comando habilitada.',{exact:true}).waitFor()
 assert.equal(fixtures.states['Loja virtual'].enabled,true)
 fixtures.error=true
 await page.getByRole('button',{name:'Atualizar',exact:true}).click()
 await page.locator('.mini-page .alert.error').waitFor()
 await snap(page,prefix+'-error')
 assert.deepEqual(errors,[])
 await context.close()
 reset('none')
 const none=await openPage(browser,port,width,height)
 await none.page.getByText('Nenhuma instância WhatsMeow',{exact:true}).waitFor()
 await snap(none.page,prefix+'-no-instance')
 assert.deepEqual(none.errors,[])
 await none.context.close()
 console.log(prefix,'PASS',width,height)
}
;(async()=>{
 await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve))
 const port=server.address().port, browser=await chromium.launch({executablePath:process.env.CHROMIUM_EXECUTABLE || undefined,headless:true,args:['--no-sandbox','--disable-dev-shm-usage']})
 try{
  for(const [w,h] of [[1600,1000],[390,844]])await run(browser,port,w,h)
 }finally{await browser.close();server.close()}
})().catch(e=>{console.error(e);server.close();process.exit(1)})
