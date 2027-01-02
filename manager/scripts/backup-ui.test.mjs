import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
const source=stripTypeScriptTypes(readFileSync(new URL('../src/services/backup-ui.ts',import.meta.url),'utf8'),{mode:'transform'})
const m=await import('data:text/javascript;base64,'+Buffer.from(source).toString('base64'))
const id='a'.repeat(32), other='b'.repeat(32)
const pass='fixture-passphrase-16'
const file={id,bytes:1024,createdAt:'2026-12-30T06:00:00Z'}
test('each explicit confirmation maps to only its canonical backend operation',()=>{
 assert.equal(m.backupConfirmation('create','',pass,pass,true,false),'CRIAR BACKUP COM MANUTENCAO')
 assert.equal(m.backupConfirmation('verify',id,pass,'',true,false),'VERIFICAR BACKUP')
 assert.equal(m.backupConfirmation('restore',id,pass,'',true,false),'RESTAURAR EM AREA ISOLADA')
 for(const action of ['create','verify','restore']) {
   const args=[action,action==='create'?'':id,pass,action==='create'?pass:'']
   assert.equal(m.backupConfirmation(...args,false,false),null)
   assert.equal(m.backupConfirmation(...args,true,true),null)
 }
 assert.equal(m.backupConfirmation('create','',pass,'different',true,false),null)
 assert.equal(m.backupConfirmation('restore','../unsafe',pass,'',true,false),null)
 assert.equal(m.backupConfirmation('restore','',pass,'',true,false),null)
 assert.equal(m.backupConfirmation('create',id,pass,pass,true,false),null)
 assert.equal(m.backupConfirmation('create','','short','short',true,false),null)
})
test('password byte validation matches server minimum and max, including UTF-8',()=>{
 assert.equal(m.validBackupSecret('a'.repeat(15)),false)
 assert.equal(m.validBackupSecret('á'.repeat(8)),true)
 assert.equal(m.validBackupSecret('a'.repeat(1024)),true)
 assert.equal(m.validBackupSecret('á'.repeat(513)),false)
})
test('list filters invalid IDs and byte counts, deduplicates, sorts by date and shows real names',()=>{
 const recent={id:other,bytes:4096,createdAt:'2026-12-30T07:00:00Z'}
 assert.deepEqual(m.orderedBackups([file,{...file},recent,{id:'../unsafe',bytes:1,createdAt:'x'},{id:'f'.repeat(32),bytes:-1,createdAt:'x'}]),[recent,file])
 assert.match(m.backupName(id),/^connect-go-[a-f0-9]{32}\.connectbak$/)
 assert.equal(m.backupSize(1024),'1 KB')
 assert.equal(m.backupDate('bad'),'Data indisponível')
})
test('no false persisted verification: available status until exact current job confirms it',()=>{
 assert.deepEqual(m.backupLabel(file,{state:'idle'}),{title:'Disponível',tone:'muted'})
 assert.equal(m.backupLabel(file,{state:'complete',kind:'create',backupId:other}).title,'Disponível')
 assert.equal(m.backupLabel(file,{state:'complete',kind:'upload',backupId:id}).title,'Importado · verificar')
 assert.equal(m.backupLabel(file,{state:'complete',kind:'verify',backupId:id}).title,'Verificado')
 assert.equal(m.backupLabel(file,{state:'complete',kind:'restore',backupId:id}).title,'Restaurado · isolado')
 assert.equal(m.backupLabel(file,{state:'running',kind:'restore',backupId:id}).title,'Restaurando')
 assert.equal(m.backupLabel(file,{state:'failed',kind:'verify',backupId:id}).tone,'error')
})
test('accept only real encrypted file extension; server still validates contents',()=>{
 assert.equal(m.validBackupUpload({name:'fixture.connectbak',size:1024}),true)
 assert.equal(m.validBackupUpload({name:'fixture.CONNECTBAK',size:1024}),true)
 assert.equal(m.validBackupUpload({name:'fixture.zip',size:1024}),false)
 assert.equal(m.validBackupUpload({name:'fixture.connectbak',size:0}),false)
})
test('Manager wires explicit confirmation and selected file; no manually typed phrases or auto restore',()=>{
 const view=readFileSync(new URL('../src/views/BackupView.vue',import.meta.url),'utf8')
 assert.match(view,/backupConfirmation\(action.value,selected.value\?\.id\|\|'',secret.value,repeated.value,checked.value,locked.value\)/)
 assert.match(view,/connect\.backupStart\(kind,fileId,password,proof\)/)
 assert.match(view,/v-model="checked" type="checkbox"/)
 assert.match(view,/:disabled="!confirmation"/)
 assert.match(view,/@click="openAction\('restore',file\)"/)
 assert.doesNotMatch(view,/CRIAR BACKUP COM MANUTENCAO|RESTAURAR EM AREA ISOLADA|VERIFICAR BACKUP/)
 assert.match(view,/await connect\.backupUpload\(file,controller.signal\)/)
 assert.match(view,/não inicia sessões automaticamente/)
 assert.match(view,/activeTab==='migration'/)
 assert.match(view,/@media\(max-width:1180px\)/)
 assert.match(view,/clearFieldsOnClose\(\)/)
})
