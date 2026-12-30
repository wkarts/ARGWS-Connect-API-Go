import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
import vm from 'node:vm'
import ts from 'typescript'
import * as Vue from 'vue'
import { parse, compileScript } from '@vue/compiler-sfc'

const source = stripTypeScriptTypes(readFileSync(new URL('../src/services/current.ts', import.meta.url), 'utf8'), { mode: 'transform' })
  .replace(/^import .*;$/gm, '').replace(/^export /gm, '')
function harness({ adapter = 'native_catalogue', admin = 'fixture-admin', status = 200, enrollmentStatus = 201 } = {}) {
  const requests = [], context = {
    URL, URLSearchParams, AbortController, FormData, Error, setTimeout, clearTimeout,
    window: { setTimeout }, runtime: { apiBaseUrl: 'https://fixture.invalid', requestTimeoutMs: 5000 },
    normalize: {}, parseRetryAfterSeconds: () => 0,
    fetch: async (url, init) => {
      requests.push({ path: url.pathname, method: init.method, token: init.headers.apikey })
      if (url.pathname === '/instance/fetchInstances') return Response.json([{ id: 'own', name: 'own name', token: 'fixture-instance', integration: 'GOOGLE-FIND-HUB' }])
      if (url.pathname.includes('/auth/status/')) return Response.json({ adapter }, { status })
      return Response.json({}, { status: enrollmentStatus })
    },
  }
  vm.runInNewContext(source + '\n globalThis.adapter = current; globalThis.setAccess = saveAccess;', context)
  context.setAccess(admin)
  return { api: context.adapter, requests }
}
test('native enrollment uses the memory administrator credential only after scoped status', async () => {
  const h = harness()
  await h.api.findHubAuthStart('own','owner@example.invalid')
  await h.api.findHubImportCredentials('own',{})
  assert.deepEqual(h.requests.filter(r => r.path.includes('/findhub/')).map(r=>[r.path,r.token]),[
    ['/findhub/auth/status/own%20name','fixture-instance'],
    ['/findhub/auth/start/own%20name','fixture-admin'],
    ['/findhub/auth/status/own%20name','fixture-instance'],
    ['/findhub/auth/import/own%20name','fixture-admin'],
  ])
})
test('external enrollment retains scoped token', async () => {
  const h = harness({ adapter:'external' })
  await h.api.findHubAuthStart('own','owner@example.invalid')
  await h.api.findHubImportCredentials('own',{})
  assert.ok(h.requests.filter(r=>r.path.includes('/findhub/')).every(r=>r.token==='fixture-instance'))
})
test('missing admin and failed status stop before mutation',async()=>{
  for (const options of [{admin:''},{status:403}]) {
    const h=harness(options)
    await assert.rejects(h.api.findHubAuthStart('own','owner@example.invalid'))
    assert.ok(!h.requests.some(r=>r.path.includes('/auth/start/')))
  }
})
test('enrollment failure is not retried with alternate credentials',async()=>{
  const h=harness({enrollmentStatus:403})
  await assert.rejects(h.api.findHubAuthStart('own','owner@example.invalid'))
  assert.equal(h.requests.filter(r=>r.path.includes('/auth/start/')).length,1)
})

test('native Traccar configuration and provisioning use the admin only for scoped mutations', async () => {
  for (const adapter of ['native_catalogue','external']) {
    const h=harness({adapter})
    await h.api.findHubTraccarConnection('own')
    await h.api.findHubTraccarConnection('own',{mode:'external'})
    await h.api.findHubTraccarProvision('own','fixture-device')
    await h.api.findHubTraccar('own','fixture-device','DELETE')
    const calls=h.requests.filter(r=>r.path.includes('/traccar/'))
    assert.equal(calls.length,4)
    assert.equal(calls[0].token,'fixture-instance')
    assert.ok(calls.slice(1).every(r=>r.token===(adapter==='native_catalogue'?'fixture-admin':'fixture-instance')))
  }
})
const nativeStateSource = stripTypeScriptTypes(readFileSync(new URL('../src/services/findhub-native-state.ts', import.meta.url), 'utf8'), { mode: 'transform' })
  .replace(/^export /gm, '')
const nativeStateContext = {}
vm.runInNewContext(nativeStateSource + '\n globalThis.present = nativeCataloguePresentation; globalThis.url = officialFindHubUrl; globalThis.external = externalTrackingAllowed;', nativeStateContext)

test('only a verified or stale previously authorized native catalogue can be queried', () => {
  for (const state of ['WAITING_AUTH','AUTH_REQUIRED','VERIFYING','REFRESHING','UNKNOWN']) {
    const p = nativeStateContext.present({state,linked:true,catalogueReady:false})
    assert.equal(p.canRead,false,state)
    assert.equal(p.canRefresh,false,state)
  }
  assert.equal(nativeStateContext.present({state:'CATALOGUE_READY',linked:false,catalogueReady:true}).canRefresh,false)
  assert.equal(nativeStateContext.present({state:'CATALOGUE_READY',linked:true,catalogueReady:false}).canRefresh,false)
  assert.equal(nativeStateContext.present({state:'CATALOGUE_READY',linked:true,catalogueReady:true}).canRefresh,true)
  assert.equal(nativeStateContext.present({state:'CATALOGUE_STALE',linked:true}).stale,true)
  assert.equal(nativeStateContext.present({state:'CATALOGUE_STALE',linked:false}).canRead,false)
})
test('native Manager offers direct official Google access without credential or callback handling', () => {
  const view = readFileSync(new URL('../src/views/FindHubView.vue',import.meta.url),'utf8')
  const native = view.split('<template v-if="nativeMode">')[1].split('<template v-else>')[0]
  assert.equal(nativeStateContext.url,'https://android.com/find')
  assert.match(native, /:href="officialFindHubUrl" target="_blank" rel="noopener noreferrer" referrerpolicy="no-referrer"/)
  assert.match(native, /não vincula esta instância/)
  assert.doesNotMatch(native, /FindHubBrowserAuth|findHubAuthStart|findHubImportCredentials|accountToken|androidId|bridgeToken/)
  assert.match(native, /!nativePresentation\.canRefresh/)
  assert.match(view, /watch\(id, \(\) => \{[^\n]*devices\.value=\[\]/)
})

test('realtime streams require the explicitly identified external mode; never native or unknown', () => {
  for(const status of [undefined,null,{}, {adapter:'native_catalogue'}, {adapter:'untrusted'}, {linked:true}])
    assert.equal(nativeStateContext.external(status), false)
  assert.equal(nativeStateContext.external({adapter:'external-findhub'}), true)
  for(const file of ['views/FindHubView.vue','components/FindHubInstanceCard.vue','components/FindHubTrackingModal.vue']) {
    const source = readFileSync(new URL('../src/'+file, import.meta.url), 'utf8')
    assert.match(source, /externalTrackingAllowed/)
    assert.match(source, /501/)
  }
  const current = readFileSync(new URL('../src/services/current.ts', import.meta.url),'utf8')
  const stream = current.split('async findHubStream(')[1].split('async findHubBrowserAuth(')[0]
  assert.ok(stream.indexOf('/findhub/auth/status/') < stream.indexOf('/findhub/tracking/stream/'))
  assert.match(stream, /throw new CurrentApiError\([^\n]+501\)/)
})

const enrollmentSource = stripTypeScriptTypes(readFileSync(new URL('../src/services/findhub-native-enrollment.ts', import.meta.url), 'utf8'), { mode:'transform' }).replace(/^export /gm,'')
const enrollmentHelpers = { URL, Date, Number, BigInt }
vm.runInNewContext(enrollmentSource+'\nglobalThis.helpers = {normalizeNativeEmail,nativeEnrollmentSecure,validNativeAndroidID,validNativeAccountToken,parseNativeEnrollmentChallenge,nativeCatalogueConfirmed,nativeEnrollmentFailure};',enrollmentHelpers)
test('native credential input validates exact local/https origin and canonical fields',()=>{
  const h=enrollmentHelpers.helpers
  assert.equal(h.nativeEnrollmentSecure('http://127.0.0.1:28181/manager','http://127.0.0.1:28181'),true)
  assert.equal(h.nativeEnrollmentSecure('https://fixture.invalid/manager','https://fixture.invalid'),true)
  for(const [page,api] of [['http://fixture.invalid','http://fixture.invalid'],['https://fixture.invalid','https://foreign.invalid'],['https://fixture.invalid','http://fixture.invalid'],['https://fixture.invalid','https://fixture.invalid/?token=foo']])
    assert.equal(h.nativeEnrollmentSecure(page,api),false)
  assert.equal(h.normalizeNativeEmail(' Owner@Example.Invalid '),'owner@example.invalid')
  assert.equal(h.normalizeNativeEmail('bad@bad'),'')
  for(const value of ['0','01','-1','1.2','18446744073709551616',''])assert.equal(h.validNativeAndroidID(value),false)
  assert.equal(h.validNativeAndroidID('18446744073709551615'),true)
  assert.ok(h.validNativeAccountToken('synthetic-opaque-token'));assert.equal(h.validNativeAccountToken('contains space'),false)
  assert.doesNotMatch(h.nativeEnrollmentFailure({status:409,message:'fixture-private-token'}),/fixture-private-token/)
})
test('native enrollment confirms catalogue but never treats pending/unknown as linked',()=>{
  const h=enrollmentHelpers.helpers, now=Date.now()
  const valid={authMode:'authorized-catalogue-credential',sessionId:'12345678-1234-1234-1234-123456789abc',bridgeToken:'a'.repeat(64),expiresAt:new Date(now+600000).toISOString()}
  assert.ok(h.parseNativeEnrollmentChallenge(valid,now))
  for(const bad of [{...valid,authMode:'browser'},{...valid,expiresAt:new Date(now-1).toISOString()},{...valid,bridgeToken:'fake'}, {...valid,sessionId:'fake'}])assert.equal(h.parseNativeEnrollmentChallenge(bad,now),null)
  assert.equal(h.nativeCatalogueConfirmed({adapter:'native_catalogue',state:'WAITING_AUTH',linked:true}),false)
  assert.equal(h.nativeCatalogueConfirmed({adapter:'native_catalogue',state:'CATALOGUE_READY',linked:true,catalogueReady:true,ready:false}),true)
})
test('creation and native account page expose authorization without download or secret persistence',()=>{
  const creation=readFileSync(new URL('../src/views/InstancesView.vue',import.meta.url),'utf8')
  const page=readFileSync(new URL('../src/views/FindHubView.vue',import.meta.url),'utf8')
  const component=readFileSync(new URL('../src/components/NativeFindHubEnrollment.vue',import.meta.url),'utf8')
  const native=page.split('<template v-if="nativeMode">')[1].split('<template v-else>')[0]
  assert.match(creation,/findHubEmail: normalizeNativeEmail/)
  assert.match(creation,/E-mail da conta Google/)
  assert.match(native,/NativeFindHubEnrollment/)
  assert.doesNotMatch(native,/Baixar assistente|downloadDeployer|\.zip/)
  assert.match(component,/accountToken\.value = ''/)
  assert.match(component,/authorizedAccount: true/)
  assert.match(component,/type="password"/)
  assert.doesNotMatch(component,/localStorage|sessionStorage|document\.cookie|console\.(?:log|error)|chrome\.runtime/)
  const current=readFileSync(new URL('../src/services/current.ts',import.meta.url),'utf8')
  assert.match(current,/redirect: 'error' as RequestRedirect/)
  assert.match(current,/cache: 'no-store' as RequestCache/)
  assert.match(current,/enrollment: true, timeout: 100000/)
})

function enrollmentComponentHarness({page='https://fixture.invalid/manager', api='https://fixture.invalid', failure=false}={}){
  const requests=[], emitted=[]; let unmount
  const file=readFileSync(new URL('../src/components/NativeFindHubEnrollment.vue',import.meta.url),'utf8')
  const script=compileScript(parse(file,{filename:'NativeFindHubEnrollment.vue'}).descriptor,{id:'native-enrollment-test'}).content
  const js=ts.transpileModule(script,{compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.CommonJS}}).outputText
  const module={exports:{}}
  const apiMock={
    findHubAuthStart:async(id,email)=>{requests.push({operation:'start',id,email});return {authMode:'authorized-catalogue-credential',sessionId:'12345678-1234-1234-1234-123456789abc',bridgeToken:'a'.repeat(64),expiresAt:new Date(Date.now()+600000).toISOString()}},
    findHubImportCredentials:async(id,data)=>{requests.push({operation:'import',id,data:JSON.parse(JSON.stringify(data))});if(failure)throw Object.assign(new Error('synthetic-secret-must-not-display'),{status:409});return {adapter:'native_catalogue',state:'CATALOGUE_READY',linked:true,catalogueReady:true,ready:false}}
  }
  const deps={vue:{...Vue,onMounted:()=>{},onBeforeUnmount:fn=>{unmount=fn}},'@/components/PanelCard.vue':{},'@/services/connect':{connect:apiMock},'@/config/runtime':{runtime:{apiBaseUrl:api}},'@/services/findhub-native-enrollment':enrollmentHelpers.helpers}
  vm.runInNewContext(js,{module,exports:module.exports,require:key=>{assert.ok(Object.hasOwn(deps,key));return deps[key]},window:{location:{href:page},removeEventListener(){}},Date,JSON,Error,setTimeout:()=>1,clearTimeout:()=>{}})
  const ui=module.exports.default.setup(Vue.reactive({instanceId:'fixture-instance',initialEmail:'owner@example.invalid',available:true}),{emit:event=>emitted.push(event),expose(){}})
  return {ui,requests,emitted,unmount:()=>unmount()}
}
test('Vue binding action starts challenge, requires consent, submits once, erases local secrets on success/failure',async()=>{
  for(const failure of [false,true]){
    const h=enrollmentComponentHarness({failure})
    await h.ui.start();assert.equal(h.requests.length,1);assert.ok(h.ui.challenge.value)
    h.ui.androidId.value='123456';h.ui.accountToken.value='synthetic-only-token'
    await h.ui.importAccount();assert.equal(h.requests.length,1)
    h.ui.authorized.value=true;await h.ui.importAccount()
    assert.equal(h.requests.length,2);assert.equal(h.requests[1].data.authorizedAccount,true)
    assert.equal(h.ui.accountToken.value,'');assert.equal(h.ui.androidId.value,'');assert.equal(h.ui.challenge.value,null)
    assert.doesNotMatch(h.ui.error.value,/synthetic-secret-must-not-display|synthetic-only-token/)
    assert.equal(Boolean(h.ui.feedback.value),!failure)
    await h.ui.importAccount();assert.equal(h.requests.length,2)
    h.unmount()
  }
})
test('Vue credential card refuses insecure or cross-origin endpoints before challenge',async()=>{
  for(const options of [{page:'http://fixture.invalid/manager',api:'http://fixture.invalid'},{api:'https://external.invalid'}]){
    const h=enrollmentComponentHarness(options);await h.ui.start();assert.equal(h.requests.length,0);h.unmount()
  }
})
test('dedicated Find Hub account creation includes native email, no URL or storage handoff',()=>{
  const view=readFileSync(new URL('../src/views/findhub/FindHubAccountsView.vue',import.meta.url),'utf8')
  assert.match(view,/findHubEmail:normalizeNativeEmail\(email.value\)/)
  assert.match(view,/E-mail da conta Google/)
  assert.match(view,/nativeEnrollmentSecure/)
  assert.doesNotMatch(view,/localStorage|sessionStorage/)
})
