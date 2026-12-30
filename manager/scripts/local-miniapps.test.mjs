import { test } from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import vm from 'node:vm'
import { stripTypeScriptTypes } from 'node:module'

const source = stripTypeScriptTypes(fs.readFileSync(new URL('../src/services/local-miniapps.ts', import.meta.url),'utf8'),{mode:'transform'})
  .replace(/^import .*;?$/gm,'').replace(/^export /gm,'')
function harness(status=200) {
  const calls=[], tokens=[]
  const context={ URL, AbortController, setTimeout, clearTimeout, Error, runtime:{apiBaseUrl:'https://fixture.invalid',requestTimeoutMs:5000},
    getCurrentAccessCode:()=> 'fixture-admin',
    readInstanceToken:async id=>{tokens.push(id);return 'fixture-connection-token'},
    fetch:async(url,init)=>{calls.push([url.pathname,init.method,init.headers.apikey,init.body ? JSON.parse(init.body):null]);return Response.json({}, {status})}
  }
  vm.runInNewContext(source+'\n globalThis.api=localMiniapps;',context)
  return { api:context.api, tokens, calls }
}
test('mini-app list, opt-in, version and cancellation are instance scoped', async()=>{
  const h=harness(), scope={id:'own',name:'instance-one'}
  await h.api.settings(scope)
  await h.api.enable(scope,true)
  await h.api.save(scope,{code:'13456',version:0})
  await h.api.revision(scope,'13456',1)
  await h.api.cancel(scope,'fixture-session')
  assert.ok(h.tokens.every(x=>x==='own'))
  assert.deepEqual(h.calls,[
    ['/miniapps/instance-one/settings','GET','fixture-connection-token',null],
    ['/miniapps/instance-one/settings','PUT','fixture-connection-token',{enabled:true,confirm:true}],
    ['/miniapps/instance-one/definitions/13456','PUT','fixture-connection-token',{code:'13456',version:0}],
    ['/miniapps/instance-one/definitions/13456/1','GET','fixture-connection-token',null],
    ['/miniapps/instance-one/sessions/fixture-session/cancel','POST','fixture-connection-token',{confirm:true}],
  ])
})
test('mini-app mutations do not retry an error or use admin fallback',async()=>{
  const h=harness(409)
  await assert.rejects(h.api.enable({id:'own',name:'instance-one'},true))
  assert.equal(h.calls.length,1)
  assert.equal(h.calls[0][2],'fixture-connection-token')
})
