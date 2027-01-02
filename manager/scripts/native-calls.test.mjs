import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
import vm from 'node:vm'

// Exercise the real request adapter with isolated browser/network fixtures.
const source = stripTypeScriptTypes(readFileSync(new URL('../src/services/current.ts', import.meta.url), 'utf8'), { mode: 'transform' })
  .replace(/^import .*;$/gm, '')
  .replace(/^export /gm, '')

function harness({ provider = 'WHATSAPP-WHATSMEOW', caps = { audio: true, video: true, videoCodec: 'h264', connected: true } } = {}) {
  const requests = []
  const media = []
  const context = {
    URL, URLSearchParams, AbortController, FormData, Error, setTimeout, clearTimeout,
    window: { setTimeout }, runtime: { apiBaseUrl: 'https://fixture.invalid', requestTimeoutMs: 5000 },
    normalize: {
      normalizeProvider: v => v,
      providerCapabilities: v => ({ calls: v === 'WHATSAPP-ZAPO', voice: v === 'WHATSAPP-ZAPO' }),
      calls: v => v,
    },
    parseRetryAfterSeconds: () => 0,
    VoiceMediaSession: class { constructor(config) { media.push(config) } async start() {} },
    fetch: async (url, init) => {
      requests.push({ path: url.pathname, method: init.method, token: init.headers.apikey, body: init.body })
      if (url.pathname === '/instance/fetchInstances') return Response.json([{ id: 'own', name: 'own name', token: 'fixture-token', integration: provider }])
      assert.equal(init.headers.apikey, 'fixture-token')
      if (url.pathname.startsWith('/call/capabilities/')) return Response.json(caps)
      if (url.pathname.startsWith('/call/list/')) return Response.json([{ callId: 'c1' }])
      return Response.json({ callId: 'c1' })
    },
  }
  vm.runInNewContext(source + '\n globalThis.adapter = current;', context)
  return { api: context.adapter, requests, media }
}

test('native calls use live capabilities for audio/video instead of legacy provider table', async () => {
  const h = harness()
  await h.api.offerCall('own', '+15550000000')
  await h.api.offerCall('own', '+15550000000', 10, true)
  assert.deepEqual(h.requests.filter(r => r.path.includes('/call/')).map(r => r.path), [
    '/call/capabilities/own%20name', '/call/offer/own%20name',
    '/call/capabilities/own%20name', '/call/offer/own%20name',
  ])
  assert.equal(JSON.parse(h.requests.at(-1).body).isVideo, true)
  assert.equal((await h.api.calls('own'))[0].callId, 'c1')
  for (const action of ['accept', 'reject', 'end', 'mute']) await h.api.callAction('own', action, { callId: 'c1' })
  await h.api.voiceMedia('own', 'c1')
  assert.equal(h.media[0].token, 'fixture-token')
  assert.ok(h.requests.some(r => r.path === '/call/accept/own%20name'))
  assert.ok(h.requests.some(r => r.path === '/call/list/own%20name'))
})

test('native unavailable, disconnected, or unsupported video never starts a call', async () => {
  for (const caps of [{ audio: false, reason: 'codec-unavailable' }, { audio: true, connected: false }, { audio: true, video: false, connected: true }]) {
    const h = harness({ caps })
    await assert.rejects(h.api.offerCall('own', '15550000000', undefined, true))
    assert.ok(!h.requests.some(r => r.path.includes('/call/offer/')))
  }
})

test('legacy provider behavior remains unchanged', async () => {
  const zapo = harness({ provider: 'WHATSAPP-ZAPO' })
  await zapo.api.offerCall('own', '15550000000')
  assert.ok(!zapo.requests.some(r => r.path.includes('/call/capabilities/')))
  const other = harness({ provider: 'WHATSAPP-BAILEYS' })
  await assert.rejects(other.api.offerCall('own', '15550000000'))
  await assert.rejects(other.api.callAction('own', 'accept'))
  assert.equal((await other.api.calls('own')).length, 0)
})
