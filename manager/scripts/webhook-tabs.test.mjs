import { test } from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import vm from 'node:vm'
import ts from 'typescript'
const source = fs.readFileSync(new URL('../src/services/webhook-tabs.ts', import.meta.url), 'utf8')
const module = { exports: {} }
vm.runInNewContext(ts.transpileModule(source, {compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.CommonJS}}).outputText, {module,exports:module.exports})
const { MAX_WEBHOOKS, clampWebhookTab, webhookTabAfterRemoval, webhookTabOnKey, webhookTabLabel, parseWebhookHeaders } = module.exports

test('sequential tabs can reach webhook 444 and the bounded last tab', () => {
  assert.equal(MAX_WEBHOOKS, 512)
  assert.equal(webhookTabLabel(0), 'Webhook 1 · Principal')
  assert.equal(webhookTabLabel(443), 'Webhook 444')
  assert.equal(webhookTabLabel(443,' ERP '), 'Webhook 444 · ERP')
  assert.equal(clampWebhookTab(700, 511), 511)
  assert.equal(clampWebhookTab(-1, 511), 0)
})

test('removing the current, preceding or last additional destination retains a valid selection', () => {
  assert.equal(webhookTabAfterRemoval(443, 1, 510), 442)
  assert.equal(webhookTabAfterRemoval(443, 443, 510), 443)
  assert.equal(webhookTabAfterRemoval(511, 511, 510), 510)
  assert.equal(webhookTabAfterRemoval(1, 1, 0), 0)
  assert.equal(webhookTabAfterRemoval(0, 1, 0), 0)
})

test('keyboard moves between every tab including the first and last, wraps and leaves unrelated keys alone', () => {
  assert.equal(webhookTabOnKey(0, 511, 'ArrowLeft'), 511)
  assert.equal(webhookTabOnKey(511, 511, 'ArrowRight'), 0)
  assert.equal(webhookTabOnKey(443, 511, 'Home'), 0)
  assert.equal(webhookTabOnKey(443, 511, 'End'), 511)
  assert.equal(webhookTabOnKey(0, 0, 'ArrowRight'), 0)
  assert.equal(webhookTabOnKey(443, 511, 'Tab'), null)
})

test('headers validation identifies the specific hidden tab and never coerces invalid values', () => {
  assert.equal(parseWebhookHeaders('{"X-Synthetic":"abc"}', 443)['X-Synthetic'], 'abc')
  for (const raw of ['{', 'null', '[]', '{"X-Synthetic":123}']) {
    assert.throws(() => parseWebhookHeaders(raw, 443), /Webhook 444/)
  }
})

test('real InstanceConfigView setup preserves drafts across tabs and persists only after save', async () => {
  const {parse,compileScript} = await import('@vue/compiler-sfc')
  const vue = await import('vue')
  const view = fs.readFileSync(new URL('../src/views/InstanceConfigView.vue',import.meta.url),'utf8')
  const {descriptor,errors} = parse(view)
  assert.equal(errors.length,0)
  const source = compileScript(descriptor,{id:'webhook-tabs-test'}).content
  const js = ts.transpileModule(source,{compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.CommonJS}}).outputText
  const instance = {name:'fixture',providerLabel:'WhatsMeow'}
  const targets = Array.from({length:443},(_,index)=>({name:'Destino '+(index+2),enabled:false,url:'https://fixture.invalid/'+(index+2),headers:{'X-Fixture':String(index+2)},byEvents:false,events:[],phoneNumbers:['5511999990000']}))
  let stored = {enabled:false,url:'https://fixture.invalid/1',headers:{'X-Fixture':'1'},events:[],phoneNumbers:[],base64:true,additionalTargets:targets}
  let saves = 0, saved
  const deps = {
    vue:{...vue,onMounted:()=>{}},
    'vue-router':{useRoute:()=>({params:{id:'fixture'}}),useRouter:()=>({})},
    '@/services/connect':{connect:{connection:async()=>instance,loadInstanceConfig:async(_id,key)=>key==='webhook'?structuredClone(stored):{},saveInstanceConfig:async(_id,key,data)=>{assert.equal(key,'webhook');saves++;saved=JSON.parse(JSON.stringify(data));stored=saved}}},
    '@/services/integration-definitions':{eventOptions:[['MESSAGES_UPSERT','Mensagens'],['CONNECTION_UPDATE','Conexão']],instanceConfigDefinitions:{settings:{},webhook:{}}},
    '@/services/errors':{friendlyError:e=>e.message},
    '@/config/runtime':{featureEnabled:()=>true},
    '@/services/webhook-tabs':module.exports
  }
  const mod={exports:{}}
  vm.runInNewContext(js,{module:mod,exports:mod.exports,require:n=>deps[n]??{},URL,Error,JSON,structuredClone})
  const state=mod.exports.default.setup({}, {expose(){}})
  await state.choose('webhook')
  assert.equal(state.webhookTabs.value.length,444)
  await state.chooseWebhookTab(443)
  assert.equal(state.activeTarget.value.name,'Destino 444')
  state.activeTarget.value.url='https://fixture.invalid/edited'
  state.targetHeaders.value[442]='{"X-Fixture":"edited"}'
  state.targetPhoneNumbers.value[442]='5511888880000'
  state.toggleTargetEvent(442,'MESSAGES_UPSERT')
  await state.chooseWebhookTab(1)
  assert.equal(state.activeTarget.value.url,'https://fixture.invalid/2')
  assert.equal(state.targetHeaders.value[0],'{'+'\n  "X-Fixture": "2"\n}')
  await state.chooseWebhookTab(443)
  assert.equal(state.activeTarget.value.url,'https://fixture.invalid/edited')
  state.addTarget()
  assert.equal(state.webhookTab.value,444)
  assert.equal(state.webhookTabs.value.length,445)
  state.activeTarget.value.url='https://fixture.invalid/new'
  state.removeTarget(443)
  assert.equal(state.webhookTab.value,443)
  assert.equal(state.activeTarget.value.url,'https://fixture.invalid/edited')
  assert.equal(saves,0)
  // Hidden invalid headers select the destination, fail atomically and preserve drafts.
  state.targetHeaders.value[12]='{'
  await state.save()
  assert.equal(saves,0)
  assert.equal(state.webhookTab.value,13)
  assert.match(state.error.value,/Webhook 14/)
  state.targetHeaders.value[12]='{"X-Fixture":"14"}'
  await state.chooseWebhookTab(443)
  await state.save()
  assert.equal(saves,1)
  assert.equal(saved.additionalTargets.length,443)
  assert.equal(saved.additionalTargets[442].url,'https://fixture.invalid/edited')
  assert.equal(saved.additionalTargets[442].headers['X-Fixture'],'edited')
  assert.equal(saved.additionalTargets[442].phoneNumbers[0],'5511888880000')
  assert.equal(saved.additionalTargets[442].events[0],'MESSAGES_UPSERT')
  assert.equal(saved.additionalTargets[0].url,'https://fixture.invalid/2')
  assert.equal(saved.additionalTargets[0].headers['X-Fixture'],'2')
  assert.equal(saved.base64,true)
  assert.equal(state.webhookTab.value,443)
  assert.match(state.feedback.value,/salva com sucesso/)
  assert.equal((descriptor.template.content.match(/id="webhook-panel"/g)||[]).length,1)
  assert.match(descriptor.template.content,/v-else-if="activeTarget"/)
})
