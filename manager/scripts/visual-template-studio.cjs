const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright')
const assert=require('node:assert/strict')
const fs=require('node:fs')
const path=require('node:path')
const http=require('node:http')
const assetRoot=path.resolve(__dirname,'../dist')
const shots=path.join(process.env.MANAGER_VISUAL_OUTPUT || require('node:os').tmpdir(),'connect-manager-template-studio')
fs.mkdirSync(shots,{recursive:true})
let base
const server=http.createServer((req,res)=>{
  const p=new URL(req.url,'http://fixture.invalid').pathname
  if(p==='/manager/assets/runtime-config.js'){
    res.writeHead(200,{'Content-Type':'application/javascript'})
    return res.end('window.__CONNECT_WEB__='+JSON.stringify({compatibility:'current',authMode:'access-code',features:{flows:true,settings:true,docs:true,findhub:true,voice:true}}))
  }
  if(!p.startsWith('/manager/')){res.writeHead(404);return res.end()}
  let file=path.resolve(assetRoot,p.slice('/manager/'.length))
  if(file!==assetRoot && !file.startsWith(assetRoot+path.sep)){res.writeHead(404);return res.end()}
  if(!fs.existsSync(file)||!fs.statSync(file).isFile())file=path.join(assetRoot,'index.html')
  const mime={'.html':'text/html','.js':'application/javascript','.css':'text/css','.svg':'image/svg+xml','.png':'image/png','.json':'application/json','.ico':'image/x-icon'}[path.extname(file)]||'application/octet-stream'
  res.writeHead(200,{'Content-Type':mime});fs.createReadStream(file).pipe(res)
})
const fixture={id:'fixture',name:'Homologação local',integration:'WHATSAPP-WHATSMEOW',connectionStatus:'open',token:'fixture-token'}
const record=(id,name,enabled=true,body='Olá {{1}}, seu atendimento foi atualizado. Obrigado.',execution='rendered_text')=>({id,name,language:'pt_BR',components:[{type:'BODY',text:body}],enabled,available:enabled,status:'APPROVED',approved:true,approval_scope:'local',official_approval:false,source:'connectapi_local',execution,version:2})
const records=[record('a','confirmacao_atendimento'),record('b','aviso_de_vencimento',false,'Seu boleto está disponível.'),record('c','mensagem_modelo_exemplo_com_identificador_longo_e_midia',true,'Confira o documento atualizado. '.repeat(12),'native_media')]
;(async()=>{
 await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve))
 base='http://127.0.0.1:'+server.address().port
 const browser=await chromium.launch({executablePath:process.env.CHROMIUM_EXECUTABLE || undefined,headless:true,args:['--no-sandbox','--disable-dev-shm-usage']})
 try{
 for(const width of [1600,390]){
  const page=await browser.newPage({viewport:{width,height:width===390?850:1000},deviceScaleFactor:1})
  page.setDefaultTimeout(10000); const errors=[], mutations=[]
  page.on('pageerror',err=>errors.push(String(err)))
  await page.route('**/*',async route=>{
    const req=route.request(),url=new URL(req.url())
    if(url.origin!==base){await route.abort();return}
    if(!['fetch','xhr'].includes(req.resourceType())){await route.continue();return}
    let json={}
    if(url.pathname==='/instance/fetchInstances')json=[fixture]
    else if(url.pathname.startsWith('/localTemplate/find/'))json={data:records}
    else if(url.pathname==='/verify-creds')json={status:'ok'}
    else if(url.pathname==='/')json={version:'0.6.26'}
    else if(req.method()!=='GET' && url.pathname!=='/diagnostics/client-events'){mutations.push(url.pathname)}
    await route.fulfill({json})
  })
  await page.goto(base+'/manager/login')
  await page.locator('input[type=password]').fill('fixture-key')
  await page.locator('form button').click()
  await page.waitForURL(u=>!u.pathname.endsWith('/login'))
  await page.evaluate(()=>{history.pushState({},'', '/manager/instancias/fixture/modelos');window.dispatchEvent(new PopStateEvent('popstate'))})
  await page.getByText('confirmacao_atendimento',{exact:true}).waitFor()
  const shot=async(name)=>{
    const metrics=await page.evaluate(()=>({vw:innerWidth,doc:document.documentElement.scrollWidth,modal:[...document.querySelectorAll('.modal-body')].map(e=>({w:e.clientWidth,scroll:e.scrollWidth}))}))
    assert.ok(metrics.doc<=metrics.vw+2,JSON.stringify(metrics));for(const m of metrics.modal)assert.ok(m.scroll<=m.w+2,JSON.stringify(metrics))
    await page.screenshot({path:path.join(shots,name+'-'+width+'.png'),animations:'disabled'})
  }
  await shot('catalogue')
  await page.getByRole('row').nth(1).count().catch(()=>0)
  await page.locator('.catalog-table tbody tr').first().getByText('Mais ações').click()
  await shot('row-actions')
  await page.locator('.catalog-table tbody tr').first().getByText('Mais ações').click()
  await page.locator('.catalog-table tbody tr').filter({hasText:'confirmacao_atendimento'}).getByRole('button',{name:'Enviar',exact:true}).click()
  await page.getByText('Enviar modelo local',{exact:true}).waitFor()
  assert.equal(await page.getByRole('button',{name:'Enviar mensagem',exact:true}).isDisabled(),true)
  await page.getByPlaceholder('5511999999999').fill('5511999999999')
  await page.locator('.app-modal input').nth(1).fill('Andrea')
  await shot('send')
  await page.locator('.app-modal').getByRole('button',{name:'Cancelar',exact:true}).click()
  await page.getByRole('tab',{name:/Biblioteca de modelos/}).click()
  await page.getByText('85 modelos reutilizáveis',{exact:true}).waitFor()
  assert.equal(await page.locator('.preset-library-grid .preset-card').count(),100)
  assert.equal(await page.locator('.preset-library-grid .preset-card button').count(),85)
  await shot('library')
  await page.locator('.preset-library-grid .preset-card button').first().click()
  await page.getByText('Novo modelo',{exact:true}).last().waitFor()
  assert.ok(await page.locator('.app-modal textarea').first().inputValue())
  await shot('editor')
  await page.locator('.app-modal').getByRole('button',{name:'Cancelar',exact:true}).click()
  assert.deepEqual(mutations,[]);assert.deepEqual(errors,[])
  console.log(width+'px: catalogue, menus, send confirmation, 100 presets, 85 reuse, editor, no horizontal overflow, no mutations; screenshot PASS')
  await page.close()
 }
 }finally{await browser.close();server.close()}
})().catch(e=>{console.error(e);server.close();process.exit(1)})
