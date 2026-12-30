import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
import vm from 'node:vm'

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
