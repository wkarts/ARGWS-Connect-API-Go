<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import AppShell from '@/layouts/AppShell.vue'
import PageHeader from '@/components/PageHeader.vue'
import PanelCard from '@/components/PanelCard.vue'
import AppModal from '@/components/AppModal.vue'
import AppIcon from '@/components/AppIcon.vue'
import { connect } from '@/services/connect'
import { friendlyError } from '@/services/errors'
import { backupName, backupSize, backupDate, orderedBackups, backupLabel, backupConfirmation, validBackupUpload, validBackupSecret, type BackupAction, type BackupFile, type BackupJob } from '@/services/backup-ui'

const files=ref<BackupFile[]>([]), job=ref<BackupJob>({state:'idle'})
const activeTab=ref<'backups'|'migration'>('backups')
const selected=ref<BackupFile|null>(null), action=ref<BackupAction|null>(null)
const secret=ref(''), repeated=ref(''), checked=ref(false), modalError=ref(''), error=ref(''), notice=ref('')
const importOpen=ref(false), uploadFile=ref<File|null>(null), busy=ref(false), loading=ref(false), transferLabel=ref('')
let timer:number|undefined, disposed=false, transfer:AbortController|null=null
const locked=computed(()=>busy.value||loading.value||job.value.state==='running')
const totalBytes=computed(()=>files.value.reduce((sum,file)=>sum+file.bytes,0))
const confirmation=computed(()=>action.value?backupConfirmation(action.value,selected.value?.id||'',secret.value,repeated.value,checked.value,locked.value):null)
const operationTitle=computed(()=>action.value==='create'?'Criar backup':action.value==='verify'?'Verificar integridade':'Restaurar em área isolada')
const jobTitle=computed(()=>({create:'Criação de backup',verify:'Verificação de integridade',restore:'Restauração isolada',upload:'Importação de arquivo'}[job.value.kind||'']||'Operação de backup'))
const lastBackup=computed(()=>files.value[0]||null)
const uploadReady=computed(()=>!locked.value&&validBackupUpload(uploadFile.value))
const passwordHint=computed(()=>secret.value&&!validBackupSecret(secret.value)?'Use uma senha longa, com no mínimo 16 bytes e até 1.024.':'')
function clearFields(){secret.value='';repeated.value='';checked.value=false;modalError.value=''}
function closeAction(){if(busy.value)return;action.value=null;selected.value=null;clearFields()}
function closeImport(){if(busy.value)return;importOpen.value=false;uploadFile.value=null;modalError.value=''}
function openAction(kind:BackupAction,file:BackupFile|null=null){
  if(locked.value||kind!=='create'&&!file)return
  clearFields();selected.value=kind==='create'?null:file;action.value=kind;notice.value='';error.value=''
}
function openImport(){if(locked.value)return;uploadFile.value=null;modalError.value='';notice.value='';error.value='';importOpen.value=true}
function schedule(){
  if(disposed)return
  window.clearTimeout(timer)
  if(job.value.state==='running')timer=window.setTimeout(load,1800)
}
async function load(){
  if(loading.value||disposed)return
  loading.value=true
  try{
    const data=await connect.backupStatus();if(disposed)return
    files.value=orderedBackups(data.files)
    job.value=data.job||{state:'idle'}
    error.value=''
  }catch(e){if(!disposed)error.value=friendlyError(e)}
  finally{loading.value=false;schedule()}
}
async function start(){
  const kind=action.value, proof=confirmation.value, fileId=selected.value?.id||''
  if(!kind||!proof)return
  busy.value=true;modalError.value='';error.value='';notice.value=''
  const password=secret.value
  // The explicit checkbox plus the action submit maps to the backend's
  // exact phrases. No secret or confirmation is retained after submission.
  secret.value='';repeated.value='';checked.value=false
  try{
    const res=await connect.backupStart(kind,fileId,password,proof)
    if(disposed)return
    job.value={id:res?.jobId,state:'running',kind,backupId:fileId,message:'Preparando operação.'}
    action.value=null;selected.value=null
    await load()
  }catch(e){
    if(disposed)return
    // A request may have reached the server despite a transport failure.
    modalError.value=friendlyError(e)+' Confira o estado antes de confirmar outra operação.'
    await load()
    if(job.value.state==='running') {action.value=null;selected.value=null;notice.value='Há uma operação em andamento. Acompanhe o estado abaixo.'}
  }finally{busy.value=false;clearFieldsOnClose();schedule()}
}
function clearFieldsOnClose(){if(!action.value)clearFields()}
function pick(e:Event){uploadFile.value=(e.target as HTMLInputElement).files?.[0]||null;modalError.value=''}
async function upload(){
  const file=uploadFile.value
  if(!file||!uploadReady.value)return
  const controller=new AbortController();transfer=controller;transferLabel.value='Importando arquivo';busy.value=true;modalError.value='';notice.value=''
  try{
    await connect.backupUpload(file,controller.signal);if(disposed)return
    importOpen.value=false;uploadFile.value=null
    notice.value='Arquivo recebido. Use Verificar na lista para confirmar a integridade com sua senha.'
    await load()
  }catch(e){if(!disposed&&!controller.signal.aborted)modalError.value=friendlyError(e);if(!disposed)await load()}
  finally{busy.value=false;transferLabel.value='';if(transfer===controller)transfer=null}
}
async function download(id:string){
  if(busy.value)return
  const controller=new AbortController();transfer=controller;transferLabel.value='Baixando backup';busy.value=true;error.value=''
  try{await connect.backupDownload(id,controller.signal)}
  catch(e){if(!disposed&&!controller.signal.aborted&&(e as Error)?.name!=='AbortError')error.value=friendlyError(e)}
  finally{busy.value=false;transferLabel.value='';if(transfer===controller)transfer=null}
}
async function nodeExporter(){
  if(busy.value)return;busy.value=true;error.value=''
  try{await connect.downloadNodeSessionExporter()}
  catch(e){if(!disposed)error.value=friendlyError(e)}
  finally{busy.value=false}
}
watch([secret,repeated],()=>{checked.value=false})
onMounted(load)
onUnmounted(()=>{disposed=true;window.clearTimeout(timer);transfer?.abort();clearFields();uploadFile.value=null})
</script>

<template>
  <AppShell>
    <PageHeader title="Backup e restauração" description="Proteja os dados da instalação e recupere uma cópia segura dos seus arquivos.">
      <div class="backup-header-actions">
        <button class="btn ghost" type="button" :disabled="loading" @click="load"><AppIcon name="refresh" :size="16"/>Atualizar</button>
        <button class="btn ghost" type="button" :disabled="locked" @click="openImport"><AppIcon name="folder" :size="16"/>Importar backup</button>
        <button class="btn primary" type="button" :disabled="locked" @click="openAction('create')"><AppIcon name="plus" :size="16"/>Criar backup</button>
      </div>
    </PageHeader>
    <div v-if="error" class="alert error" role="alert">{{ error }}</div>
    <div v-if="notice" class="alert success" role="status">{{ notice }}</div>
    <div v-if="transferLabel && !importOpen" class="transfer-status" role="status"><span>{{ transferLabel }}…</span><button v-if="transfer" class="btn ghost compact" type="button" @click="transfer?.abort()">Cancelar transferência</button></div>

    <nav class="backup-tabs" aria-label="Backup e portabilidade">
      <button class="backup-tab" :class="{ active:activeTab==='backups' }" :aria-current="activeTab==='backups'?'page':undefined" @click="activeTab='backups'"><AppIcon name="database" :size="17"/>Backups</button>
      <button class="backup-tab" :class="{ active:activeTab==='migration' }" :aria-current="activeTab==='migration'?'page':undefined" @click="activeTab='migration'"><AppIcon name="workflow" :size="17"/>Portabilidade e migração</button>
    </nav>
    <section class="backup-summary" v-if="activeTab==='backups'" aria-label="Resumo dos backups">
      <div><span class="summary-icon"><AppIcon name="folder" :size="22"/></span><div><small>Backups disponíveis</small><strong>{{ files.length }}</strong></div></div>
      <div><span class="summary-icon"><AppIcon name="database" :size="22"/></span><div><small>Espaço ocupado pelos arquivos</small><strong>{{ backupSize(totalBytes) }}</strong></div></div>
      <div><span class="summary-icon"><AppIcon name="shield" :size="22"/></span><div><small>Arquivo mais recente</small><strong class="summary-date">{{ lastBackup?backupDate(lastBackup.createdAt):'Nenhum arquivo' }}</strong></div></div>
    </section>
    <PanelCard v-if="job.state!=='idle'" :title="jobTitle" class="backup-operation">
      <div class="operation-top" role="status">
        <div><span class="backup-status" :class="job.state==='running'?'warning':job.state==='complete'?'ok':'error'">{{ job.state==='running'?'Em andamento':job.state==='complete'?'Concluída':'Não concluída' }}</span><p>{{ job.message || (job.state==='running'?'Aguarde a conclusão.':'Consulte os detalhes da operação.') }}</p></div>
        <button v-if="job.state==='complete'&&job.kind==='create'&&job.backupId" class="btn primary" :disabled="busy" @click="download(job.backupId)"><AppIcon name="download" :size="16"/>Baixar backup</button>
      </div>
      <div v-if="job.state==='running'" class="operation-progress" aria-label="A operação ainda está em andamento"><span/></div>
      <p v-if="job.result" class="result-meta">{{ job.result.files }} arquivos · {{ backupSize(job.result.bytes) }} · Origem {{ job.result.sourceProvider }}</p>
      <p v-if="job.result?.externalMediaRequiresSeparateBackup" class="alert">Objetos do armazenamento externo precisam de backup separado.</p>
      <section v-if="job.restoreId" class="restore-result">
        <strong>Restauração isolada criada</strong><p>A instalação ativa foi preservada. A cópia está bloqueada e não inicia sessões automaticamente.</p>
        <details><summary>Detalhes para ativação manual</summary><p>Desligue a instalação de origem e valide o plano antes de ativar a cópia.</p><dl><dt>Área isolada</dt><dd><code>restores/{{ job.restoreId }}</code></dd><dt>SHA-256 do plano de ativação</dt><dd><code>{{ job.activationPlan }}</code></dd></dl></details>
      </section>
    </PanelCard>
    <PanelCard v-if="activeTab==='backups'" title="Arquivos de backup" description="Arquivos criptografados mantidos nesta instalação.">
      <div v-if="!files.length" class="backup-empty">
        <span class="empty-icon"><AppIcon name="shield" :size="35"/></span>
        <strong>{{ loading?'Carregando arquivos…':'Nenhum backup disponível' }}</strong>
        <p>Crie uma cópia criptografada ou importe um arquivo de outra instalação Go.</p>
        <div><button class="btn primary" :disabled="locked" @click="openAction('create')">Criar backup</button><button class="btn ghost" :disabled="locked" @click="openImport">Importar</button></div>
      </div>
      <template v-else>
        <div class="backup-list" role="table" aria-label="Arquivos de backup">
          <div class="backup-list-head" role="row"><span role="columnheader">Arquivo</span><span role="columnheader">Data</span><span role="columnheader">Tamanho</span><span role="columnheader">Situação</span><span role="columnheader">Ações</span></div>
          <article v-for="file in files" :key="file.id" class="backup-list-row" role="row">
            <div class="file-identity" role="cell"><span class="file-icon"><AppIcon name="database" :size="21"/></span><div><strong>{{ backupName(file.id) }}</strong><small>Backup criptografado</small></div></div>
            <div role="cell" class="file-meta"><small>Data</small>{{ backupDate(file.createdAt) }}</div>
            <div role="cell" class="file-meta"><small>Tamanho</small>{{ backupSize(file.bytes) }}</div>
            <div role="cell" class="file-meta"><small>Situação</small><span class="backup-status" :class="backupLabel(file,job).tone">{{ backupLabel(file,job).title }}</span></div>
            <div role="cell" class="file-actions">
              <button class="btn ghost compact" :disabled="busy" @click="download(file.id)" :aria-label="'Baixar '+backupName(file.id)"><AppIcon name="download" :size="15"/>Baixar</button>
              <button class="btn ghost compact" :disabled="locked" @click="openAction('verify',file)" :aria-label="'Verificar '+backupName(file.id)">Verificar</button>
              <button class="btn ghost compact" :disabled="locked" @click="openAction('restore',file)" :aria-label="'Restaurar '+backupName(file.id)">Restaurar</button>
            </div>
          </article>
        </div>
        <small class="backup-note">A situação reflete apenas a última operação registrada pelo serviço. Arquivos disponíveis não são necessariamente verificados; confirme a integridade antes de restaurar.</small>
      </template>
    </PanelCard>
    <div v-else class="migration-grid">
      <PanelCard title="Mover uma instalação Go" description="Recuperação entre computadores ou servidores.">
        <ol class="migration-steps"><li>Crie e baixe o backup criptografado da origem.</li><li>Importe o arquivo no destino e verifique a integridade com a senha.</li><li>Restaure em área isolada. Só ative a cópia após desligar a origem e validar o plano.</li></ol>
        <p>SQLite, PostgreSQL e MySQL compatíveis são convertidos em uma cópia portátil SQLite. A migração de armazenamento permite voltar ao banco externo.</p>
        <button class="btn ghost" @click="activeTab='backups'">Abrir backups <AppIcon name="arrow" :size="16"/></button>
      </PanelCard>
      <PanelCard title="Migrar da versão Node.js" description="Utilitário de migração offline de sessões.">
        <ol class="migration-steps"><li>Verifique o backup Node.js e restaure uma cópia isolada da origem.</li><li>Baixe o utilitário de migração, que contém as instruções para os formatos e sessões aceitos.</li><li>Importe somente os metadados e sessões validados. Não aponte o Go ao banco de produção Node.js.</li></ol>
        <button class="btn primary" type="button" :disabled="busy" @click="nodeExporter"><AppIcon name="download" :size="16"/>Baixar utilitário Node.js</button>
      </PanelCard>
      <PanelCard class="migration-info" title="Atenção aos recursos externos">
        <p>Configure novamente as credenciais externas e o armazenamento remoto conforme necessário. Objetos S3/MinIO exigem uma cópia separada. A restauração não inicia sessões automaticamente.</p>
      </PanelCard>
    </div>

    <AppModal :open="Boolean(action)" :title="operationTitle" :dismissible="!busy" @close="closeAction">
      <form class="backup-wizard form-stack" @submit.prevent="start">
        <div v-if="modalError" class="alert error" role="alert">{{ modalError }}</div>
        <div v-if="selected" class="selected-file"><AppIcon name="database" :size="22"/><div><strong>{{ backupName(selected.id) }}</strong><small>{{ backupDate(selected.createdAt) }} · {{ backupSize(selected.bytes) }}</small></div></div>
        <div v-if="action==='create'" class="wizard-info"><AppIcon name="shield" :size="23"/><div><strong>Manutenção temporária</strong><p>A criação pausa o serviço, sem desvincular dispositivos. Aguarde mensagens e chamadas ativas terminarem. O backup é criptografado e verificado ao final.</p></div></div>
        <div v-else-if="action==='verify'" class="wizard-info"><AppIcon name="shield" :size="23"/><div><strong>Somente verificação</strong><p>Confirma a senha, a integridade e a consistência do arquivo, sem restaurar ou alterar a instalação.</p></div></div>
        <div v-else class="wizard-info"><AppIcon name="shield" :size="23"/><div><strong>A instalação ativa não será sobrescrita</strong><p>A cópia fica bloqueada em uma área isolada. A ativação é manual e exige desligar a origem e validar o plano.</p></div></div>
        <label class="field"><span>{{ action==='create'?'Escolha a senha do backup':'Senha do backup' }}</span><input v-model="secret" type="password" autocomplete="new-password" :disabled="busy" required placeholder="Informe uma senha longa"/><small>{{ passwordHint || 'Guarde a senha separadamente. Ela não pode ser recuperada.' }}</small></label>
        <label v-if="action==='create'" class="field"><span>Confirme a senha</span><input v-model="repeated" type="password" autocomplete="new-password" :disabled="busy" required placeholder="Repita a senha"/><small v-if="repeated&&repeated!==secret">As senhas precisam coincidir.</small></label>
        <label class="wizard-check"><input v-model="checked" type="checkbox" :disabled="busy" required/><span>{{ action==='create'?'Estou ciente da pausa temporária e autorizo a criação do backup.':action==='verify'?'Confirmo a verificação deste arquivo.':'Confirmo a restauração isolada, sem alterar a instalação ativa.' }}</span></label>
        <div class="wizard-actions"><button class="btn ghost" type="button" :disabled="busy" @click="closeAction">Cancelar</button><button class="btn primary" type="submit" :disabled="!confirmation">{{ busy?'Iniciando…':action==='create'?'Criar e verificar':action==='verify'?'Verificar backup':'Restaurar cópia isolada' }}</button></div>
      </form>
    </AppModal>
    <AppModal :open="importOpen" title="Importar backup" :dismissible="!busy" @close="closeImport">
      <form class="backup-wizard form-stack" @submit.prevent="upload">
        <div v-if="modalError" class="alert error" role="alert">{{ modalError }}</div>
        <p>Escolha um arquivo criptografado <strong>.connectbak</strong> criado pelo Connect|API Go. Importar não restaura nem altera a instalação.</p>
        <label class="upload-picker"><span><AppIcon name="folder" :size="28"/><strong>{{ uploadFile?.name || 'Selecionar arquivo de backup' }}</strong><small>{{ uploadFile?backupSize(uploadFile.size):'Formato .connectbak' }}</small></span><input type="file" accept=".connectbak,application/octet-stream" :disabled="busy" @change="pick"/></label>
        <small v-if="uploadFile&&!validBackupUpload(uploadFile)">Selecione um arquivo .connectbak não vazio.</small>
        <p v-if="transferLabel" role="status">{{ transferLabel }}… Aguarde a conclusão da transferência.</p>
        <div class="wizard-actions"><button v-if="transfer" class="btn ghost" type="button" @click="transfer?.abort()">Cancelar transferência</button><button v-else class="btn ghost" type="button" :disabled="busy" @click="closeImport">Cancelar</button><button class="btn primary" type="submit" :disabled="!uploadReady">Importar arquivo</button></div>
      </form>
    </AppModal>
  </AppShell>
</template>

<style scoped>
.backup-header-actions{display:flex;gap:8px;flex-wrap:wrap;min-width:0;justify-content:flex-end}
.backup-tabs{display:flex;gap:10px;flex-wrap:wrap;border-bottom:1px solid var(--border);margin:8px 0 18px}
.backup-tab{display:flex;align-items:center;gap:7px;background:transparent;border:0;border-bottom:3px solid transparent;padding:12px 8px;color:var(--muted);font-weight:600}
.backup-tab.active{color:var(--primary);border-bottom-color:var(--primary)}
.backup-summary{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:14px;margin-bottom:16px}
.backup-summary>div{display:flex;align-items:center;gap:12px;min-width:0;background:var(--surface);border:1px solid var(--border);border-radius:var(--radius);box-shadow:var(--shadow);padding:15px}
.summary-icon,.file-icon{flex:none;display:grid;place-items:center;width:42px;height:42px;border-radius:12px;background:var(--surface-2);color:var(--primary)}
.backup-summary small,.file-identity small{display:block;color:var(--muted);margin-bottom:4px}
.backup-summary strong{font-size:1.35rem;display:block;overflow-wrap:anywhere}.backup-summary .summary-date{font-size:1rem}
.backup-operation{margin-bottom:16px;min-width:0}
.operation-top,.transfer-status{display:flex;justify-content:space-between;align-items:center;gap:12px;flex-wrap:wrap}
.operation-top p,.result-meta,.restore-result p{margin:.65rem 0;overflow-wrap:anywhere}
.operation-progress{height:5px;overflow:hidden;border-radius:4px;background:var(--surface-2)}
.operation-progress>span{display:block;height:100%;width:35%;background:var(--primary);animation:backup-process 1.7s ease-in-out infinite alternate}
@keyframes backup-process{from{transform:translateX(0)}to{transform:translateX(185%)}}
@media(prefers-reduced-motion:reduce){.operation-progress>span{animation:none}}
.restore-result{padding:13px 15px;margin-top:12px;background:var(--surface-2);border:1px solid var(--border);border-radius:10px}
.restore-result details{margin-top:8px}.restore-result summary{cursor:pointer;color:var(--primary);font-weight:600}
.restore-result dt{font-weight:600;margin-top:9px}.restore-result dd{margin:4px 0;overflow-wrap:anywhere}.restore-result code{white-space:normal;word-break:break-all}
.transfer-status{border:1px solid var(--border);border-radius:10px;padding:10px 12px;margin-bottom:12px;background:var(--surface)}
.backup-list{display:grid;min-width:0}
.backup-list-head,.backup-list-row{display:grid;grid-template-columns:minmax(175px,1.65fr) minmax(115px,.9fr) minmax(66px,.45fr) minmax(115px,1fr) minmax(210px,1.35fr);gap:12px;align-items:center}
.backup-list-head{font-size:.81rem;font-weight:600;color:var(--muted);background:var(--surface-2);border-radius:8px;padding:10px 8px}
.backup-list-row{padding:14px 8px;border-bottom:1px solid var(--border)}
.backup-list-row>div,.file-identity>div{min-width:0;overflow-wrap:anywhere}
.file-identity{display:flex;gap:10px;align-items:center}
.file-identity strong{font-size:.87rem;display:block;word-break:break-all;margin-bottom:4px}
.file-identity small{font-size:.76rem;margin:0}
.file-meta{font-size:.85rem}
.file-meta>small{display:none;color:var(--muted)}
.file-actions,.wizard-actions,.backup-empty>div{display:flex;gap:7px;flex-wrap:wrap}
.file-actions .btn{white-space:nowrap;padding-left:8px;padding-right:8px}
.backup-status{display:inline-block;padding:4px 8px;border:1px solid var(--border);border-radius:20px;font-size:.77rem;font-weight:600;line-height:1.25;color:var(--muted);background:var(--surface-2)}
.backup-status.ok{color:var(--success)}.backup-status.error{color:var(--danger)}.backup-status.warning{color:var(--warning)}
.backup-note{display:block;margin:12px 0 0;color:var(--muted);line-height:1.5}
.backup-empty{padding:40px 12px;text-align:center;display:grid;justify-items:center;gap:12px}
.backup-empty p{margin:0 auto 5px;max-width:400px;color:var(--muted)}.backup-empty>div{justify-content:center}
.empty-icon{background:var(--surface-2);color:var(--primary);width:68px;height:68px;border-radius:20px;display:grid;place-items:center}
.migration-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:16px}
.migration-info{grid-column:1/-1}
.migration-steps{padding-left:1.3rem;display:grid;gap:10px;line-height:1.45}
.migration-grid p{line-height:1.55}
.backup-wizard{min-width:0;gap:14px}
.backup-wizard .field input{width:100%;min-width:0}
.selected-file,.wizard-info{display:flex;align-items:flex-start;gap:10px;background:var(--surface-2);border:1px solid var(--border);border-radius:10px;padding:12px;min-width:0}
.selected-file strong,.selected-file small{display:block;overflow-wrap:anywhere}
.selected-file strong{word-break:break-all}.selected-file small{color:var(--muted)}
.wizard-info svg,.selected-file svg{flex:none;color:var(--primary)}
.wizard-info p,.backup-wizard p{margin:5px 0;line-height:1.5}
.wizard-check{display:flex;align-items:flex-start;gap:10px;line-height:1.45;background:var(--surface-2);border:1px solid var(--border);padding:12px;border-radius:10px;cursor:pointer}
.wizard-check input{flex:none;width:18px;min-height:18px;height:18px;margin-top:2px;accent-color:var(--primary)}
.wizard-actions{justify-content:flex-end;padding-top:4px}
.upload-picker{display:grid;gap:12px;min-width:0;border:1px dashed var(--border);border-radius:12px;background:var(--surface-2);padding:18px}
.upload-picker>span{display:grid;justify-items:center;gap:6px;text-align:center;overflow-wrap:anywhere}
.upload-picker svg{color:var(--primary)}.upload-picker small{color:var(--muted)}
.upload-picker input{max-width:100%;min-width:0}
@media(max-width:1180px){
  .page-header{flex-direction:column;align-items:stretch}
  .backup-header-actions{justify-content:flex-start;min-width:0}
  .backup-list-head{display:none}
  .backup-list-row{grid-template-columns:repeat(3,minmax(0,1fr));gap:10px;padding:14px 4px}
  .file-identity,.file-actions{grid-column:1/-1}
  .file-meta>small{display:block;margin-bottom:4px}
}
@media(max-width:760px){
  .backup-header-actions{justify-content:flex-start}
  .backup-summary{grid-template-columns:1fr;gap:8px}
  .backup-summary>div{padding:12px}
  .backup-summary strong{font-size:1.15rem}
  .migration-grid{grid-template-columns:1fr}
}
@media(max-width:680px){
  .backup-header-actions{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));width:100%}
  .backup-header-actions>.btn{width:100%;min-width:0;white-space:normal;line-height:1.2}
  .backup-header-actions>.btn.primary{grid-column:1/-1}
}
@media(max-width:420px){
  .backup-list-row .file-meta{grid-column:span 1}
  .backup-list-row{grid-template-columns:repeat(2,minmax(0,1fr))}
  .file-meta:nth-child(4){grid-column:1/-1}
  .file-actions .btn{flex:1}
  .wizard-actions{align-items:stretch}
  .wizard-actions .btn{flex:1;white-space:normal;line-height:1.25;height:auto;padding:10px}
}
</style>
