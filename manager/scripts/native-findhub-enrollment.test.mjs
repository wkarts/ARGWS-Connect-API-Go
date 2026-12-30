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
