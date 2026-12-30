<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import AppShell from '@/layouts/AppShell.vue'
import PageHeader from '@/components/PageHeader.vue'
import PanelCard from '@/components/PanelCard.vue'
import { connect } from '@/services/connect'
import { friendlyError } from '@/services/errors'
import { instanceTokenSupported } from '@/services/instance-token'
import { localMiniapps, type MiniDefinition, type MiniNode, type MiniSession } from '@/services/local-miniapps'
import type { ConnectionItem } from '@/types/domain'

const instances = ref<ConnectionItem[]>([])
const selectedId = ref('')
const scope = computed(() => instances.value.find(x => x.id === selectedId.value))
const definitions = ref<MiniDefinition[]>([])
const sessions = ref<MiniSession[]>([])
const enabled = ref(false)
const confirmSwitch = ref(false)
const busy = ref(false)
const error = ref('')
const feedback = ref('')
const draft = ref<MiniDefinition | null>(null)
const previewId = ref('')
const oldRevision = ref(1)
const revision = ref<MiniDefinition | null>(null)
let sequence=0
const preview = computed(() => draft.value?.nodes.find(x=>x.id===previewId.value) || draft.value?.nodes.find(x=>x.id===draft.value?.start))
function sessionStep(run:MiniSession){return run.node}
const statusLabel: Record<string,string> = { pending:'Na fila', waiting:'Aguardando opção', sending:'Enviando', uncertain:'Envio incerto; não reenviar', completed:'Concluído', disconnected:'Instância desconectada', expired:'Expirado', cancelled:'Cancelado', interrupted:'Interrompido', failed:'Falhou' }

async function refresh() {
  const target=scope.value; const seq=++sequence
  if(!target)return
  busy.value=true; error.value=''
  try {
    const [settings,guides,runs]=await Promise.all([localMiniapps.settings(target),localMiniapps.definitions(target),localMiniapps.sessions(target)])
    if(seq!==sequence||selectedId.value!==target.id)return
    enabled.value=settings.enabled; definitions.value=guides.data; sessions.value=runs.data
  } catch(e) {if(seq===sequence)error.value=friendlyError(e)}
  finally {if(seq===sequence)busy.value=false}
}
watch(selectedId,()=>{ draft.value=null;revision.value=null;definitions.value=[];sessions.value=[];enabled.value=false;confirmSwitch.value=false;feedback.value='';void refresh() })
onMounted(async()=>{
  if(!instanceTokenSupported()){error.value='Recurso indisponível nesta instalação.';return}
  try {instances.value=(await connect.connections()).filter(i=>i.provider==='WHATSAPP-WHATSMEOW');selectedId.value=instances.value[0]?.id || ''}
  catch(e){error.value=friendlyError(e)}
})
function edit(item?: MiniDefinition){
  if(item){draft.value=JSON.parse(JSON.stringify(item));oldRevision.value=item.version}
  else {draft.value={code:'',name:'',enabled:false,version:0,start:'inicio',nodes:[{id:'inicio',text:'Olá! Escolha uma opção.',options:[]}]};oldRevision.value=1}
  previewId.value=draft.value?.start||'';revision.value=null;feedback.value='';error.value=''
}
function addNode(){
  const d=draft.value;if(!d)return
  let n=d.nodes.length+1;while(d.nodes.some(x=>x.id==='etapa_'+n))n++
  d.nodes.push({id:'etapa_'+n,text:'',options:[]})
}
function renameNode(node:MiniNode,event:Event){
  if(!draft.value)return
  const previous=node.id, next=(event.target as HTMLInputElement).value
  if(!next || previous===next)return
  if(draft.value.nodes.some(x=>x!==node&&x.id===next)){error.value='O identificador da etapa já existe.';(event.target as HTMLInputElement).value=previous;return}
  node.id=next
  if(draft.value.start===previous)draft.value.start=next
  if(previewId.value===previous)previewId.value=next
  for(const other of draft.value.nodes)for(const option of other.options)if(option.next===previous)option.next=next
}
function addOption(node:MiniNode){
  let n=node.options.length+1;while(node.options.some(x=>x.id==='opcao_'+n))n++
  node.action='';node.options.push({id:'opcao_'+n,label:'',next:''})
}
function removeNode(node:MiniNode){
  if(!draft.value||draft.value.nodes.length<=1)return
  draft.value.nodes=draft.value.nodes.filter(x=>x!==node)
  for(const other of draft.value.nodes)for(const option of other.options)if(option.next===node.id)option.next=''
  if(draft.value.start===node.id)draft.value.start=draft.value.nodes[0].id
  if(previewId.value===node.id)previewId.value=draft.value.start
}
async function save(){
  const target=scope.value, item=draft.value;if(!target||!item)return
  busy.value=true;error.value='';feedback.value=''
  try {
    const saved=await localMiniapps.save(target,JSON.parse(JSON.stringify(item)))
    if(selectedId.value!==target.id)return
    draft.value=saved;oldRevision.value=saved.version
    feedback.value='Versão '+saved.version+' salva. Sessões iniciadas preservam sua versão.'
    await refresh()
  }catch(e){if(selectedId.value===target.id)error.value=friendlyError(e)}finally{if(selectedId.value===target.id)busy.value=false}
}
async function setEnabled(){
  const target=scope.value;if(!target||!confirmSwitch.value)return
  busy.value=true;error.value=''
  try {const value=await localMiniapps.enable(target,!enabled.value);if(target.id!==selectedId.value)return;enabled.value=value.enabled;feedback.value=value.enabled?'Ativação por comando habilitada.':'Ativação desabilitada.';confirmSwitch.value=false;await refresh()}
  catch(e){if(target.id===selectedId.value)error.value=friendlyError(e)}finally{if(target.id===selectedId.value)busy.value=false}
}
async function inspectRevision(){
  const target=scope.value, item=draft.value;if(!target||!item)return
  try {const data=await localMiniapps.revision(target,item.code,oldRevision.value);if(target.id===selectedId.value&&draft.value?.code===item.code)revision.value=data}
  catch(e){error.value=friendlyError(e)}
}
async function cancel(item:MiniSession){
  const target=scope.value;if(!target||!window.confirm('Cancelar esta sessão? Mensagens já enviadas não serão removidas.'))return
  busy.value=true;error.value=''
  try{await localMiniapps.cancel(target,item.id);if(target.id===selectedId.value)await refresh()}
  catch(e){if(target.id===selectedId.value)error.value=friendlyError(e)}finally{if(target.id===selectedId.value)busy.value=false}
}
</script>
<template>
  <AppShell>
    <PageHeader title="Miniaplicativos" description="Jornadas locais por botões e listas nativos do WhatsApp. Não dependem de Meta externa.">
      <button class="btn ghost" :disabled="busy||!scope" @click="refresh">Atualizar</button><button class="btn primary" :disabled="busy||!scope" @click="edit()">Novo miniaplicativo</button>
    </PageHeader>
    <div v-if="error" class="alert error">{{error}}</div><div v-if="feedback" class="alert">{{feedback}}</div>
    <PanelCard title="Ativação da instância" description="O recurso fica desligado por padrão. Somente um comando exato configurado, recebido do contato, inicia uma jornada.">
      <div class="form-stack">
        <label class="field"><span>Instância WhatsMeow</span><select v-model="selectedId" class="select" :disabled="busy"><option v-if="!instances.length" value="">Nenhuma instância disponível</option><option v-for="item in instances" :key="item.id" :value="item.id">{{item.name}}</option></select></label>
        <p class="muted">Estado: <strong>{{enabled?'Habilitado':'Desabilitado'}}</strong>. Mensagens normais permanecem no fluxo existente. Grupos, status e histórico não ativam miniaplicativos.</p>
        <label class="confirm"><input v-model="confirmSwitch" type="checkbox"/> Confirmo {{enabled?'interromper novos disparos e sessões pendentes':'permitir respostas automáticas apenas após comandos cadastrados'}}.</label>
        <button class="btn ghost" :disabled="!scope||busy||!confirmSwitch" @click="setEnabled">{{enabled?'Desabilitar':'Habilitar'}}</button>
      </div>
    </PanelCard>
    <div class="studio-grid top-gap">
      <PanelCard title="Catálogo local" description="Cada edição cria uma versão imutável.">
        <div v-if="!definitions.length" class="muted">Nenhum miniaplicativo cadastrado.</div>
        <div v-for="item in definitions" :key="item.code" class="mini-row">
          <div><strong>{{item.name}}</strong><div class="muted">#{{item.code}} · v{{item.version}} · {{item.enabled?'Ativo':'Inativo'}}</div></div>
          <button class="btn ghost" :disabled="busy" @click="edit(item)">Editar</button>
        </div>
      </PanelCard>
      <PanelCard v-if="draft" title="Editor de jornada" description="Configure etapas alcançáveis sem ciclos; opções levam a outra etapa. Uma etapa sem opções encerra a jornada.">
        <div class="form-stack">
          <label class="field"><span>Nome</span><input v-model="draft.name" maxlength="100"/></label>
          <label class="field"><span>Comando (somente dígitos; o contato digita # + código)</span><input v-model="draft.code" inputmode="numeric" maxlength="16" :disabled="draft.version>0" placeholder="13456"/></label>
          <label class="field"><span>Etapa inicial</span><select v-model="draft.start" class="select"><option v-for="n in draft.nodes" :value="n.id" :key="n.id">{{n.id}}</option></select></label>
          <label class="confirm"><input v-model="draft.enabled" type="checkbox"/> Habilitado para ativação por #{{draft.code||'código'}} nesta instância.</label>
          <article v-for="(step,index) in draft.nodes" :key="index" class="step">
            <div class="mini-row"><strong>Etapa {{index+1}}</strong><button class="btn ghost" :disabled="draft.nodes.length===1" @click="removeNode(step)">Remover</button></div>
            <label class="field"><span>Identificador</span><input :value="step.id" maxlength="40" @change="renameNode(step,$event)"/></label>
            <label class="field"><span>Mensagem</span><textarea v-model="step.text" rows="3" maxlength="1000"/></label>
            <div v-for="(option,j) in step.options" :key="j" class="option">
              <label class="field"><span>Código da opção</span><input v-model="option.id" maxlength="40"/></label>
              <label class="field"><span>Rótulo</span><input v-model="option.label" maxlength="24"/></label>
              <label class="field"><span>Destino</span><select v-model="option.next" class="select"><option value="">Escolha</option><option v-for="next in draft.nodes.filter(n=>n!==step)" :value="next.id" :key="next.id">{{next.id}}</option></select></label>
              <button class="btn ghost" @click="step.options.splice(j,1)">Remover opção</button>
            </div>
            <label v-if="!step.options.length" class="field"><span>Código de ação final (opcional, enviado no evento miniapp.transition; não executa código)</span><input v-model="step.action" maxlength="40" placeholder="COMANDO_XYZ"/></label>
            <button class="btn ghost" :disabled="step.options.length>=10" @click="addOption(step)">Adicionar opção</button>
          </article>
          <button class="btn ghost" :disabled="draft.nodes.length>=32" @click="addNode">Adicionar etapa</button>
          <button class="btn primary" :disabled="busy||!draft.code||!draft.name" @click="save">Salvar {{draft.version?'nova versão':'miniapp'}}</button>
          <div v-if="draft.version" class="form-stack">
            <label class="field"><span>Consultar revisão anterior</span><input type="number" min="1" :max="draft.version" v-model.number="oldRevision"/></label>
            <button class="btn ghost" :disabled="oldRevision<1||oldRevision>draft.version" @click="inspectRevision">Consultar revisão</button>
            <div v-if="revision" class="muted">v{{revision.version}} · {{revision.name}} · {{revision.nodes.length}} etapa(s)</div>
          </div>
        </div>
      </PanelCard>
      <PanelCard v-if="draft&&preview" title="Prévia local" description="Simule a navegação aqui; esta prévia não envia mensagem. O cliente WhatsApp renderiza os elementos conforme sua versão.">
        <div class="chat-preview">
          <div class="bubble">{{preview.text}}</div>
          <div v-if="preview.options.length>3" class="muted">Lista nativa ({{preview.options.length}} opções)</div>
          <button v-for="option in preview.options" :key="option.id" class="btn ghost" :disabled="!option.next" @click="previewId=option.next">{{option.label||'Opção'}}</button>
          <div v-if="!preview.options.length" class="muted">Fim da jornada{{preview.action?' · '+preview.action:''}}</div>
        </div>
        <button class="btn ghost top-gap" @click="previewId=draft.start">Reiniciar prévia</button>
        <p v-if="draft.code&&draft.version" class="muted">Teste de ponta a ponta: após habilitar a instância e o miniaplicativo, envie #{{draft.code}} de um contato autorizado para a instância. Não é enviado nada por esta tela.</p>
      </PanelCard>
    </div>
    <PanelCard class="top-gap" title="Sessões recentes" description="Correlacione a versão e a etapa sem expor conteúdo, número ou histórico de conversa.">
      <div v-if="!sessions.length" class="muted">Nenhuma sessão.</div>
      <div v-for="run in sessions" :key="run.id" class="mini-row">
        <div><strong>#{{run.code}} · v{{run.version}} · {{sessionStep(run)}}</strong><div class="muted">{{statusLabel[run.status]||run.status}} · {{run.steps}} etapa(s)<template v-if="run.action"> · {{run.action}}</template></div></div>
        <button v-if="['pending','waiting'].includes(run.status)" :disabled="busy" class="btn ghost" @click="cancel(run)">Cancelar</button>
      </div>
    </PanelCard>
  </AppShell>
</template>
<style scoped>
.studio-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,300px),1fr));gap:16px;align-items:start}
.mini-row{display:flex;justify-content:space-between;gap:10px;align-items:center;padding:10px 0;border-bottom:1px solid var(--border)}
.step,.option,.chat-preview{border:1px solid var(--border);border-radius:12px;padding:12px;display:grid;gap:10px}
.step{background:var(--surface-2)}
.option{background:var(--surface)}
.confirm{display:flex;align-items:center;gap:8px;font-size:12px}
.confirm input{min-height:16px;flex:none}
.chat-preview{background:var(--surface-2)}
.bubble{background:var(--primary-soft);padding:12px;border-radius:12px;white-space:pre-wrap;overflow-wrap:anywhere}
</style>
