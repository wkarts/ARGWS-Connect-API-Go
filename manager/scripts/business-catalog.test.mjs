import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
import vm from 'node:vm'

const read=name=>readFileSync(new URL('../'+name,import.meta.url),'utf8')
const source=stripTypeScriptTypes(read('src/services/current.ts'),{mode:'transform'}).replace(/^import .*;$/gm,'').replace(/^export /gm,'')
function harness(){
 const requests=[];let refuse=false
 const context={URL,URLSearchParams,AbortController,FormData,Error,setTimeout,clearTimeout,window:{setTimeout},runtime:{apiBaseUrl:'https://fixture.invalid',requestTimeoutMs:5000},parseRetryAfterSeconds:()=>0,
  fetch:async(url,init)=>{
   requests.push({path:url.pathname,method:init.method,token:init.headers.apikey,body:init.body})
   if(url.pathname==='/instance/fetchInstances')return Response.json([{id:'one',name:'own name',token:'one-token',integration:'WHATSAPP-WHATSMEOW'},{id:'two',name:'other name',token:'two-token',integration:'WHATSAPP-WHATSMEOW'}])
   if(url.pathname.includes('own%20name'))assert.equal(init.headers.apikey,'one-token');else if(url.pathname.includes('other%20name'))assert.equal(init.headers.apikey,'two-token');else assert.fail('unknown instance')
   if(url.pathname.includes('capabilities'))return Response.json({status:'experimental',writeCatalog:true,readCatalog:true})
   if(refuse)return Response.json({status:502,response:{message:['WhatsApp recusou a consulta de catálogo (IQ 403).']}},{status:502})
   return Response.json({provider:'WHATSAPP-WHATSMEOW',capability:'experimental',catalog:[],hasMore:true,nextPageCursor:'opaque-cursor'})
  }
 }
 vm.runInNewContext(source+'\n globalThis.adapter=current;',context)
 return {api:context.adapter,requests,refuse:()=>{refuse=true}}
}
test('catalog adapter uses exact authorized instance, native routes and opaque cursor',async()=>{
 const h=harness();const caps=await h.api.businessCatalogCapability('one');assert.equal(caps.status,'experimental');assert.equal(caps.writeCatalog,true)
 await h.api.businessCatalog('one','getCatalog',{limit:20,maxPages:1,cursor:'opaque-cursor'});await h.api.businessCatalog('two','getCollections',{limit:20})
 const ops=h.requests.filter(x=>x.path.startsWith('/business/'));assert.deepEqual(ops.map(x=>x.path),['/business/capabilities/own%20name','/business/getCatalog/own%20name','/business/getCollections/other%20name']);assert.equal(ops[0].method,'GET');assert.equal(ops[1].method,'POST');assert.equal(JSON.parse(ops[1].body).cursor,'opaque-cursor');assert.ok(!('cursor'in JSON.parse(ops[2].body)))
 h.refuse();await assert.rejects(h.api.businessCatalog('one','getCatalog',{limit:20}),e=>e.status===502&&e.message.includes('IQ 403'));assert.equal(h.requests.filter(x=>x.path==='/business/getCatalog/own%20name').length,2,'refused request retried unexpectedly')
 await assert.rejects(h.api.businessCatalog('unknown','getCatalog',{limit:20}));assert.equal(h.requests.filter(x=>x.path.startsWith('/business/')).length,4)
})
test('catalog UI requires explicit native capability and action; errors are not successful empty results',()=>{
 const view=read('src/views/InstanceView.vue'),panel=read('src/components/BusinessCatalogPanel.vue'),caps=read('src/services/normalizers.ts')
 assert.match(view,/catalogCapability\.value\?\.status === 'experimental'/);assert.match(view,/session\.hasPermission\('messages\.read'\)/)
 assert.match(caps,/WHATSAPP-WHATSMEOW.*businessCatalog: false/,'static capabilities must not promise provider confirmation')
 assert.match(panel,/@submit\.prevent="query\(false\)"/);assert.match(panel,/if\(!canQuery\.value\|\|busy\.value/);assert.match(panel,/if\(current!==epoch\|\|id!==props\.instanceId/)
 assert.match(panel,/loaded&&!error&&kind==='getCatalog'/);assert.match(panel,/if\(!imagePreview\.value\)return ''/);assert.match(panel,/referrerpolicy="no-referrer"/);assert.ok(!/onMounted\(query\)|v-html/.test(panel))
})

test('catalog publish adapter never retries mutation and queries local request status',async()=>{const h=harness();h.refuse();await assert.rejects(h.api.businessCatalogMutate('one','productCreate',{requestId:'fixture-request-0001',expectedOwnerJid:'5511999999999@s.whatsapp.net',confirm:true}));assert.equal(h.requests.filter(x=>x.path.includes('/productCreate/')).length,1);await assert.rejects(h.api.businessCatalogMutationStatus('one','fixture-request-0001','5511999999999@s.whatsapp.net'));assert.equal(h.requests.filter(x=>x.path.includes('/mutationStatus/')).length,1)})
