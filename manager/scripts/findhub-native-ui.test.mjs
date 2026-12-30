import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
const source = readFileSync(new URL('../src/services/findhub-native-state.ts', import.meta.url),'utf8')
const h = await import('data:text/javascript;base64,'+Buffer.from(stripTypeScriptTypes(source,{mode:'transform'})).toString('base64'))
const authorized={adapter:'native_catalogue',linked:true,state:'CATALOGUE_READY',catalogueReady:true,catalogueCount:4}
test('catalogue count, partial data and cooldown reflect actual server state',()=>{
  assert.equal(h.nativeCataloguePresentation(authorized).count,4)
  const partial=h.nativeCataloguePresentation({...authorized,cataloguePartial:true,refreshAvailable:false})
  assert.equal(partial.label,'Catálogo parcial');assert.equal(partial.canRefresh,false);assert.equal(partial.tone,'attention')
  const stale=h.nativeCataloguePresentation({...authorized,state:'CATALOGUE_STALE',catalogueReady:false})
  assert.equal(stale.canRead,true);assert.equal(stale.verified,false)
  for(const state of ['WAITING_AUTH','AUTH_REQUIRED','REFRESHING'])assert.equal(h.nativeCataloguePresentation({...authorized,state}).count,null)
  assert.equal(h.nativeCataloguePresentation({...authorized,linked:false}).count,null)
  assert.equal(h.nativeCataloguePresentation({...authorized,catalogueCount:-1}).count,null)
})
test('native navigation does not offer unsupported live controls',()=>{
  assert.deepEqual(h.nativeFindHubNavigation().map(x=>x.key),['conta','dispositivos','integracoes'])
  for(const route of ['mapa','configuracao','historico','eventos','protocol-lab','unknown'])assert.equal(h.nativeFindHubSection(route).supported,false)
  assert.equal(h.externalTrackingAllowed(authorized),false)
  assert.equal(h.nativeCatalogueStamp('invalid'),'Não disponível')
  assert.deepEqual(h.filterNativeDevices([{name:'Redmi',id:'abc'},{name:'Pixel',manufacturer:'Google'}],' GOOGLE '),[{name:'Pixel',manufacturer:'Google'}])
})
test('safe failure labels do not display raw provider errors',()=>{
  assert.equal(h.nativeCataloguePresentation({...authorized,failureCode:'private-token'}).failure,'')
  assert.match(h.nativeCataloguePresentation({...authorized,failureCode:'rate_limited'}).failure,/limitou/)
})
test('native avatar reload is local catalogue only and scoped',()=>{
 const page=readFileSync(new URL('../src/views/FindHubView.vue',import.meta.url),'utf8')
 const reload=page.split('async function reloadNativeCatalogue()')[1].split('const historyAvatar')[0]
 assert.match(reload,/connect.findHubDevices\(currentId\)/)
 assert.doesNotMatch(reload,/refreshDevices|findHubSnapshot|findHubStream/)
 assert.match(reload,/generation!==loadGeneration/)
 assert.match(page,/FindHubDeviceAvatar v-if="nativePresentation.verified && !device.catalogueStale"/)
})
