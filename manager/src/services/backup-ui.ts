// Manager-only presentation and confirmation helpers. Keep the exact server
// contracts and never infer backup integrity from the filename or age.
export type BackupAction = 'create'|'verify'|'restore'
export type BackupFile = {id:string;bytes:number;createdAt:string}
export type BackupJob = {id?:string;state:string;kind?:string;message?:string;backupId?:string;restoreId?:string;activationPlan?:string;result?:{sourceProvider:string;files:number;bytes:number;externalMediaRequiresSeparateBackup:boolean}}
const phrases: Record<BackupAction,string> = {
  create:'CRIAR BACKUP COM MANUTENCAO', verify:'VERIFICAR BACKUP', restore:'RESTAURAR EM AREA ISOLADA',
}
export function validBackupId(id:string):boolean {return /^[a-f0-9]{32}$/.test(id)}
export function backupName(id:string):string {return 'connect-go-'+id+'.connectbak'}
export function backupSize(value:number):string {
  if(!Number.isFinite(value)||value<=0)return '0 B'
  const i=Math.min(4,Math.floor(Math.log(value)/Math.log(1024)))
  return (value/1024**i).toLocaleString('pt-BR',{maximumFractionDigits:i?1:0})+' '+['B','KB','MB','GB','TB'][Math.max(0,i)]
}
export function backupDate(value:string):string {
  const time=new Date(value)
  return Number.isFinite(time.getTime())?time.toLocaleString('pt-BR',{dateStyle:'short',timeStyle:'short'}):'Data indisponível'
}
export function orderedBackups(value:unknown):BackupFile[] {
  if(!Array.isArray(value))return []
  const seen=new Set<string>()
  return value.filter((f):f is BackupFile=>{
    if(!f||typeof f.id!=='string'||!validBackupId(f.id)||seen.has(f.id)||!Number.isSafeInteger(f.bytes)||f.bytes<0||typeof f.createdAt!=='string')return false
    seen.add(f.id);return true
  }).sort((a,b)=>(Date.parse(b.createdAt)||0)-(Date.parse(a.createdAt)||0)||a.id.localeCompare(b.id))
}
export function backupLabel(file:BackupFile,job:BackupJob):{title:string;tone:'muted'|'ok'|'warning'|'error'} {
  if(job.backupId!==file.id||job.state==='idle')return {title:'Disponível',tone:'muted'}
  if(job.state==='running')return {title:job.kind==='restore'?'Restaurando':'Verificando',tone:'warning'}
  if(job.state==='failed')return {title:'Última operação falhou',tone:'error'}
  if(job.state==='complete' && job.kind==='upload')return {title:'Importado · verificar',tone:'warning'}
  if(job.state==='complete' && (job.kind==='verify'||job.kind==='create'))return {title:'Verificado',tone:'ok'}
  if(job.state==='complete' && job.kind==='restore')return {title:'Restaurado · isolado',tone:'ok'}
  return {title:'Disponível',tone:'muted'}
}
export function validBackupSecret(value:string):boolean {
  const length=new TextEncoder().encode(value).length
  return length>=16&&length<=1024
}
export function backupConfirmation(action:BackupAction,id:string,secret:string,repeat:string,checked:boolean,locked:boolean):string|null {
  if(locked||!checked||!validBackupSecret(secret))return null
  if(action==='create'){if(id!==''||repeat!==secret)return null}
  else if(!validBackupId(id))return null
  return phrases[action]||null
}
export function validBackupUpload(file:{name:string;size:number}|null):boolean {
  return !!file&&/\.connectbak$/i.test(file.name)&&Number.isSafeInteger(file.size)&&file.size>0
}
