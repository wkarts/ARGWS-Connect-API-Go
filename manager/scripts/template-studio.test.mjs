import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
const source=stripTypeScriptTypes(readFileSync(new URL('../src/services/template-studio.ts',import.meta.url),'utf8'),{mode:'transform'})
const m=await import('data:text/javascript;base64,'+Buffer.from(source).toString('base64'))
const draft={name:'confirmar',language:'pt_BR',headerFormat:'TEXT',header:'Seu pedido',body:'Olá {{1}}, pedido {{2}}',footer:'Obrigado',buttons:[{type:'QUICK_REPLY',text:'Confirmar'}],securityRecommendation:false,expirationMinutes:null}
test('studio validates consecutive parameters, UTF-8 length, static header, and button group',()=>{
 assert.deepEqual(m.validateDraft(draft),[])
 for(const body of ['Olá {{2}}','Olá {{0}}','Olá {{x}}','Olá {{21}}'])assert.ok(m.validateDraft({...draft,body}).length)
 assert.ok(m.validateDraft({...draft,header:'Solicitação {{1}}'}).length)
 assert.ok(m.validateDraft({...draft,buttons:[...draft.buttons,{type:'URL',text:'Link',url:'https://example.invalid/'}]}).length)
 assert.equal(m.characterCount('😀'),1)
 assert.equal(m.substitute('{{1}}, {{2}}',['Ana','42']),'Ana, 42')
})
test('dynamic URL cannot affect authority or leak credentials; local action is rendered as expected',()=>{
 const valid=url=>m.validateDraft({...draft,buttons:[{type:'URL',text:'Abrir',url}]}).length===0
 assert.ok(valid('https://example.invalid/order/{{1}}'))
 assert.ok(valid('https://example.invalid/?q={{1}}'))
 assert.ok(!valid('https://example.invalid{{1}}'))
 assert.ok(!valid('https://a:b@example.invalid/x'))
 assert.ok(!valid('javascript:alert(1)'))
})
const item={name:'sample',language:'pt_BR',category:'OPENING',components:[{type:'HEADER',format:'IMAGE',text:''},{type:'BODY',text:'Olá {{1}}'},{type:'BUTTONS',text:'',buttons:[{type:'QUICK_REPLY',text:'Confirmar'},{type:'QUICK_REPLY',text:'Cancelar'}]}]}
test('guided send compiles actual local media and reply component contract, no fabricated values',()=>{
 const input=m.createDeliveryInput(item)
 assert.ok(m.compileDelivery(item,input).errors.length)
 input.body[0]='Ana';input.mediaSource='id';input.media='media_1';input.buttons=['yes','no']
 assert.deepEqual(m.compileDelivery(item,input),{errors:[],args:[{type:'body',parameters:[{type:'text',text:'Ana'}]},{type:'header',parameters:[{type:'image',image:{id:'media_1'}}]},{type:'button',index:'0',sub_type:'quick_reply',parameters:[{type:'payload',payload:'yes'}]},{type:'button',index:'1',sub_type:'quick_reply',parameters:[{type:'payload',payload:'no'}]}]})
 input.buttons[1]='yes';assert.ok(m.compileDelivery(item,input).errors.length)
})
test('OTP uses exactly one entered code for body and button',()=>{
 const auth={...item,category:'AUTHENTICATION',components:[{type:'BODY',text:''},{type:'BUTTONS',buttons:[{type:'OTP',text:'Copiar'}]}]}
 const input=m.createDeliveryInput(auth);input.otp='000123'
 assert.deepEqual(m.compileDelivery(auth,input),{errors:[],args:[{type:'body',parameters:[{type:'text',text:'000123'}]},{type:'button',index:'0',sub_type:'otp',parameters:[{type:'text',text:'000123'}]}]})
 input.otp='invalid code';assert.ok(m.compileDelivery(auth,input).errors.length)
 assert.equal(m.otpText('pt_BR','',true,10).footer,'Código válido por 10 min.')
})
test('recovered 100 presets have expected categories, explicit draft only and supported models validate',()=>{
 const a=JSON.parse(readFileSync(new URL('../src/data/template-presets.pt-BR.json',import.meta.url),'utf8'))
 const counts={MARKETING:0,UTILITY:0,AUTHENTICATION:0}
 const supported=new Set(['STANDARD_TEXT','STANDARD_MEDIA','COUPON_COPY_CODE','QUICK_REPLY','AUTH_COPY_CODE'])
 assert.equal(a.length,100); assert.equal(new Set(a.map(p=>p.key)).size,100)
 for(const item of a){counts[item.category]++;if(supported.has(item.kind)&&item.body){assert.equal(m.placeholders(item.body).error,'',item.key);assert.equal(m.validateDraft({...draft,name:item.key,headerFormat:'NONE',footer:'',body:item.body,buttons:[]}).length,0,item.key)}}
 assert.deepEqual(counts,{MARKETING:40,UTILITY:57,AUTHENTICATION:3})
 assert.equal(a.filter(x=>supported.has(x.kind)).length,85)
})
