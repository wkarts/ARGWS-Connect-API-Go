<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import AppShell from '@/layouts/AppShell.vue'
import PageHeader from '@/components/PageHeader.vue'
import PanelCard from '@/components/PanelCard.vue'
import { connect } from '@/services/connect'
import { friendlyError } from '@/services/errors'

type BackupFile = {id:string;bytes:number;createdAt:string}
type Job = {state:string;kind?:string;message?:string;backupId?:string;restoreId?:string;activationPlan?:string;result?:{sourceProvider:string;files:number;bytes:number;externalMediaRequiresSeparateBackup:boolean}}
const files=ref<BackupFile[]>([]), job=ref<Job>({state:'idle'})
const kind=ref<'create'|'verify'|'restore'>('create'), selected=ref(''), secret=ref(''), consent=ref(''), error=ref(''), notice=ref('')
const uploadFile=ref<File|null>(null), busy=ref(false), loading=ref(false)
let timer:number|undefined, disposed=false, transfer:AbortController|null=null
const phrase=computed(()=>({create:'CRIAR BACKUP COM MANUTENCAO',verify:'VERIFICAR BACKUP',restore:'RESTAURAR EM AREA ISOLADA'}[kind.value]))
const locked=computed(()=>busy.value||job.value.state==='running')
const ready=computed(()=>!locked.value&&secret.value.length>=16&&consent.value===phrase.value&&(kind.value==='create'||!!selected.value))
function size(bytes:number){if(bytes<1024)return bytes+' B';const unit=Math.min(4,Math.floor(Math.log(bytes)/Math.log(1024)));return (bytes/1024**unit).toFixed(1)+' '+['B','KB','MB','GB','TB'][unit]}
function resetSecret(){secret.value='';consent.value=''}
function schedule(){if(!disposed){window.clearTimeout(timer);if(job.value.state==='running')timer=window.setTimeout(load,1800)}}
async function load(){
  if(loading.value||disposed)return
  loading.value=true;error.value=''
  try{const data=await connect.backupStatus();if(disposed)return;files.value=data.files||[];job.value=data.job||{state:'idle'};if(!selected.value&&files.value.length)selected.value=files.value[0].id}
  catch(e){if(!disposed)error.value=friendlyError(e)}
  finally{loading.value=false;schedule()}
}
async function start(){
  if(!ready.value)return
  busy.value=true;error.value='';notice.value=''
  try{await connect.backupStart(kind.value,selected.value,secret.value,consent.value);job.value={state:'running',kind:kind.value};resetSecret();await load()}
  catch(e){error.value=friendlyError(e);resetSecret()}
  finally{busy.value=false;schedule()}
}
function changeKind(value:'create'|'verify'|'restore'){kind.value=value;resetSecret();notice.value=''}
function pick(e:Event){uploadFile.value=(e.target as HTMLInputElement).files?.[0]||null}
async function upload(){
  if(!uploadFile.value||locked.value)return
  const controller=new AbortController();transfer=controller;busy.value=true;error.value='';notice.value=''
  try{const res=await connect.backupUpload(uploadFile.value,controller.signal);selected.value=res.id;changeKind('verify');notice.value='Arquivo criptografado recebido. Verifique a integridade com a senha.';uploadFile.value=null;await load()}
  catch(e){if(!controller.signal.aborted)error.value=friendlyError(e)}
  finally{busy.value=false;if(transfer===controller)transfer=null}
}
async function download(id:string){
  if(busy.value)return
  const controller=new AbortController();transfer=controller;busy.value=true;error.value=''
  try{await connect.backupDownload(id,controller.signal)}
  catch(e){if(!controller.signal.aborted&&(e as Error)?.name!=='AbortError')error.value=friendlyError(e)}
  finally{busy.value=false;if(transfer===controller)transfer=null}
}
async function nodeExporter(){ if(busy.value)return;busy.value=true;error.value='';try{await connect.downloadNodeSessionExporter()}catch(e){error.value=friendlyError(e)}finally{busy.value=false} }
onMounted(load);onUnmounted(()=>{disposed=true;window.clearTimeout(timer);transfer?.abort();resetSecret()})
</script>

<template>
  <AppShell>
    <PageHeader title="Backup, restauração e migração" description="Proteja os dados da instalação e prepare a recuperação sem sobrescrever a origem.">
      <template #actions><button class="btn ghost" type="button" :disabled="loading" @click="load">Atualizar</button></template>
    </PageHeader>
    <div v-if="error" class="alert error">{{ error }}</div>
    <div v-if="notice" class="alert success">{{ notice }}</div>
    <div class="backup-grid">
      <PanelCard title="Operações de backup" description="Arquivo criptografado e verificado, dados do banco e sessões, sem envio de mensagens durante a manutenção.">
        <div class="backup-buttons">
          <button v-for="v in (['create','verify','restore'] as const)" :key="v" type="button" class="btn ghost" :class="{ active:kind===v }" :disabled="locked" @click="changeKind(v)">{{ v==='create'?'Criar':v==='verify'?'Verificar':'Restaurar' }}</button>
        </div>
        <div v-if="kind==='create'" class="alert">A criação interrompe temporariamente o serviço, sem desvincular os dispositivos. Aguarde mensagens e chamadas em andamento terminarem. Trabalhos pendentes ou conexões ativas podem impedir o backup.</div>
        <div v-if="kind==='restore'" class="alert">Restaura em área isolada e bloqueada. Nada será sobrescrito, e nenhuma conta será conectada automaticamente. A ativação exige desligar a instalação de origem e validar o plano.</div>
        <div class="form-stack">
          <label v-if="kind!=='create'" class="field"><span>Arquivo de backup</span><select v-model="selected" :disabled="locked"><option value="">Selecione</option><option v-for="f in files" :key="f.id" :value="f.id">{{ new Date(f.createdAt).toLocaleString('pt-BR') }} · {{ size(f.bytes) }}</option></select></label>
          <label class="field"><span>Senha do backup</span><input v-model="secret" type="password" minlength="16" autocomplete="new-password" :disabled="locked"/><small>Guarde a senha separadamente. Ela não é recuperável pelo aplicativo.</small></label>
          <label class="field"><span>Digite a confirmação: <strong>{{ phrase }}</strong></span><input v-model="consent" :disabled="locked" autocomplete="off" spellcheck="false"/></label>
          <button class="btn primary" type="button" :disabled="!ready" @click="start">{{ kind==='create'?'Criar e verificar backup':kind==='verify'?'Verificar integridade':'Restaurar em área isolada' }}</button>
        </div>
        <div v-if="job.state!=='idle'" class="backup-job" role="status">
          <strong>{{ job.state==='running'?'Operação em andamento':job.state==='complete'?'Operação concluída':'Operação não concluída' }}</strong>
          <p>{{ job.message }}</p>
          <p v-if="job.result">{{ job.result.files }} arquivos · {{ size(job.result.bytes) }} · Origem {{ job.result.sourceProvider }}</p>
          <p v-if="job.result?.externalMediaRequiresSeparateBackup" class="alert">Objetos de armazenamento externo S3/MinIO precisam de backup separado.</p>
          <p v-if="job.restoreId">Área isolada: <code>restores/{{ job.restoreId }}</code><br>Plano de ativação: <code>{{ job.activationPlan }}</code></p>
          <button v-if="job.state==='complete'&&job.kind==='create'&&job.backupId" class="btn primary compact" :disabled="busy" @click="download(job.backupId)">Baixar backup</button>
        </div>
      </PanelCard>
      <PanelCard title="Arquivos disponíveis" description="Arquivos .connectbak criptografados. Verifique a integridade antes de restaurar.">
        <label class="field"><span>Importar arquivo Go</span><input type="file" accept=".connectbak,application/octet-stream" :disabled="locked" @change="pick"/></label>
        <div class="backup-buttons"><button class="btn ghost" type="button" :disabled="!uploadFile||locked" @click="upload">Enviar arquivo criptografado</button><button v-if="transfer" class="btn ghost" type="button" @click="transfer?.abort()">Cancelar transferência</button></div>
        <div v-if="!files.length" class="muted-block">Nenhum backup disponível.</div>
        <div v-for="f in files" :key="f.id" class="backup-file">
          <div><strong>{{ new Date(f.createdAt).toLocaleString('pt-BR') }}</strong><small>{{ size(f.bytes) }}</small></div>
          <div class="backup-buttons"><button class="btn ghost compact" :disabled="busy" @click="download(f.id)">Baixar</button><button class="btn ghost compact" :disabled="locked" @click="selected=f.id;changeKind('verify')">Verificar</button></div>
        </div>
      </PanelCard>
      <PanelCard title="Portabilidade de instalações" description="Migração offline e recuperação em outro host.">
        <p>Os bancos SQLite, PostgreSQL e MySQL compatíveis são convertidos para uma cópia portátil SQLite, com os metadados, a chave local e as sessões nativas WhatsMeow. Para voltar a PostgreSQL ou MySQL, use a migração de armazenamento após verificar a cópia.</p>
        <p>Um backup da versão Node.js precisa primeiro ser verificado e restaurado em uma cópia isolada da origem. O importador de metadados e a conversão de sessões tratam os formatos distintos; não aponte o Go diretamente ao banco de produção da versão anterior.</p>
        <button class="btn ghost" type="button" :disabled="busy" @click="nodeExporter">Baixar utilitário de migração Node.js</button>
        <p>Configure novamente as credenciais externas e o armazenamento remoto conforme necessário. A área de restauração não inicia sessões sem ativação explícita.</p>
      </PanelCard>
    </div>
  </AppShell>
</template>

<style scoped>
.backup-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:16px}
.backup-buttons{display:flex;gap:8px;flex-wrap:wrap;margin-bottom:12px}
.backup-buttons .active{border-color:var(--primary);color:var(--primary)}
.backup-job{margin-top:15px;padding:12px;border:1px solid var(--border);border-radius:10px;overflow-wrap:anywhere}
.backup-job p{margin:6px 0}
.backup-file{display:flex;justify-content:space-between;gap:10px;padding:12px 0;border-bottom:1px solid var(--border)}
.backup-file small{display:block;color:var(--muted);margin-top:4px}
.backup-file .backup-buttons{margin:0}
@media(max-width:960px){.backup-grid{grid-template-columns:1fr}}
</style>
