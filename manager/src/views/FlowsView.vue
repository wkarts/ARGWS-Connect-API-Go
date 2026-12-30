<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import AppShell from '@/layouts/AppShell.vue'
import PageHeader from '@/components/PageHeader.vue'
import PanelCard from '@/components/PanelCard.vue'
import AppIcon from '@/components/AppIcon.vue'
import AppModal from '@/components/AppModal.vue'
import EmptyState from '@/components/EmptyState.vue'
import StatusPill from '@/components/StatusPill.vue'
import { connect } from '@/services/connect'
import { friendlyError } from '@/services/errors'
import { instanceTokenSupported } from '@/services/instance-token'
import { localMiniapps, normalizeMiniCommandInput, validMiniCommandCode, type MiniDefinition, type MiniNode, type MiniSession } from '@/services/local-miniapps'
import type { ConnectionItem } from '@/types/domain'

const instances = ref<ConnectionItem[]>([])
const selectedId = ref('')
const scope = computed(() => instances.value.find(i => i.id === selectedId.value))
const definitions = ref<MiniDefinition[]>([])
const sessions = ref<MiniSession[]>([])
const enabled = ref(false)
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const feedback = ref('')
const query = ref('')
const draft = ref<MiniDefinition | null>(null)
const tab = ref<'journey'|'preview'|'history'>('journey')
const selectedStep = ref('')
const previewId = ref('')
const oldRevision = ref(1)
const revision = ref<MiniDefinition | null>(null)
const modalError = ref('')
const activationOpen = ref(false)
const confirmSwitch = ref(false)
const cancellation = ref<MiniSession | null>(null)
let sequence = 0

const activeCount = computed(() => definitions.value.filter(item => item.enabled).length)
const ongoingCount = computed(() => sessions.value.filter(item => ['pending','waiting','sending'].includes(item.status)).length)
const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  return definitions.value.filter(item => !q || (item.name + ' #' + item.code + ' v' + item.version).toLowerCase().includes(q))
})
const editingStep = computed(() => draft.value?.nodes.find(item => item.id === selectedStep.value) || draft.value?.nodes[0])
const preview = computed(() => draft.value?.nodes.find(item => item.id === previewId.value) || draft.value?.nodes.find(item => item.id === draft.value?.start))
const statusLabel: Record<string,string> = { pending:'Na fila', waiting:'Aguardando opção', sending:'Enviando', uncertain:'Envio incerto', completed:'Concluído', disconnected:'Desconectado', expired:'Expirado', cancelled:'Cancelado', interrupted:'Interrompido', failed:'Falhou' }
function sessionStep(run: MiniSession) { return run.node }
function sessionTone(status: string): 'ok'|'attention'|'unavailable'|'unknown' {
  if (status === 'completed') return 'ok'
  if (['uncertain','failed','disconnected'].includes(status)) return 'unavailable'
  return ['pending','waiting','sending'].includes(status) ? 'attention' : 'unknown'
}
function sessionNote(run: MiniSession) {
  if (run.status === 'uncertain') return 'Não reenvie automaticamente'
  if (run.action) return run.action
  return sessionStep(run)
}
const validPattern = /^[A-Za-z0-9_-]{1,40}$/
const validText = (value: string, maximum: number) => value.trim() && !value.includes('\0') && Array.from(value).length <= maximum
const validation = computed(() => {
  const d = draft.value
  if (!d || !validText(d.name,100)) return 'Informe o nome do miniaplicativo (até 100 caracteres).'
  if (!validMiniCommandCode(d.code)) return 'Informe um comando com 1 a 16 letras sem acentos ou números (ex.: #PONTO).'
  if (!d.version && definitions.value.some(item => item.code === d.code)) return 'Este comando já está cadastrado nesta instância.'
  if (!d.nodes.length || d.nodes.length > 32) return 'Cadastre de 1 a 32 etapas.'
  const steps = new Map(d.nodes.map(item => [item.id,item]))
  if (steps.size !== d.nodes.length) return 'Os identificadores das etapas devem ser únicos.'
  if (!steps.has(d.start)) return 'Escolha uma etapa inicial existente.'
  for (const item of d.nodes) {
    if (!validPattern.test(item.id)) return 'Use letras, números, _ ou - no identificador da etapa.'
    if (!validText(item.text,1000)) return `Preencha a mensagem da etapa "${item.id}" (até 1000 caracteres).`
    if (item.options.length > 10) return `A etapa "${item.id}" aceita até 10 opções.`
    if (item.action && (item.options.length || !validPattern.test(item.action))) {
      return `Confira a ação da etapa "${item.id}": somente a etapa final, sem opções, aceita ações.`
    }
    const ids = new Set<string>()
    for (const [index, option] of item.options.entries()) {
      const label = `Opção ${index+1} da etapa "${item.id}"`
      if (!validPattern.test(option.id)) return `${label}: informe um código válido.`
      if (ids.has(option.id)) return `${label}: use um código único.`
      if (!validText(option.label,24)) return `${label}: preencha o rótulo (até 24 caracteres).`
      if (!steps.has(option.next)) return `${label}: escolha uma etapa de destino.`
      ids.add(option.id)
    }
  }
  const visited = new Set<string>(), visiting = new Set<string>()
  function visit(id: string): string {
    if (visited.has(id)) return ''
    visiting.add(id)
    for (const [index, option] of steps.get(id)!.options.entries()) {
      if (visiting.has(option.next)) {
        return `Opção ${index+1} da etapa "${id}" cria um ciclo para "${option.next}". Remova a opção ou mude o destino.`
      }
      const problem = visit(option.next)
      if (problem) return problem
    }
    visiting.delete(id); visited.add(id)
    return ''
  }
  const cycle = visit(d.start)
  if (cycle) return cycle
  const unreachable = d.nodes.find(item => !visited.has(item.id))
  if (unreachable) return `A etapa "${unreachable.id}" não é alcançada. Conecte uma opção anterior a ela ou remova a etapa.`
  return ''
})

async function refresh() {
  const target = scope.value, seq = ++sequence
  if (!target) { loading.value=false; return }
  loading.value = true; error.value = ''
  try {
    const [settings,guides,runs] = await Promise.all([localMiniapps.settings(target),localMiniapps.definitions(target),localMiniapps.sessions(target)])
    if (seq !== sequence || selectedId.value !== target.id) return
    enabled.value = settings.enabled; definitions.value = guides.data; sessions.value = runs.data
  } catch(e) { if (seq === sequence) error.value = friendlyError(e) }
  finally { if (seq === sequence) loading.value = false }
}
watch(selectedId, () => {
  draft.value = null; revision.value = null; definitions.value = []; sessions.value = []; enabled.value = false
  activationOpen.value = false; confirmSwitch.value = false; cancellation.value = null
  feedback.value = ''; modalError.value = ''; query.value = ''
  void refresh()
})
onMounted(async () => {
  if (!instanceTokenSupported()) { error.value = 'Recurso indisponível nesta instalação.'; loading.value = false; return }
  try {
    instances.value = (await connect.connections()).filter(i => i.provider === 'WHATSAPP-WHATSMEOW')
    selectedId.value = instances.value[0]?.id || ''
    if (!selectedId.value) loading.value = false
  } catch(e) { error.value = friendlyError(e); loading.value = false }
})
function edit(item?: MiniDefinition) {
  if (item) { draft.value = JSON.parse(JSON.stringify(item)); if (draft.value) draft.value.nodes.forEach(node => { if (!Array.isArray(node.options)) node.options = [] }); oldRevision.value = item.version }
  else { draft.value = { code:'',name:'',enabled:false,version:0,start:'inicio',nodes:[{id:'inicio',text:'',options:[]}] }; oldRevision.value = 1 }
  selectedStep.value = draft.value?.start || ''; previewId.value = selectedStep.value
  tab.value = 'journey'; revision.value = null; modalError.value = ''; feedback.value = ''
}
function closeEditor() { if (!busy.value) { draft.value = null; modalError.value = ''; revision.value = null } }
function changeCommand(event: Event) {
  if (!draft.value || draft.value.version) return
  const input = event.target as HTMLInputElement
  const code = normalizeMiniCommandInput(input.value)
  input.value = code
  draft.value.code = code
  modalError.value = ''
}
function addNode() {
  const d = draft.value; if (!d || d.nodes.length >= 32) return
  let n = d.nodes.length + 1
  while (d.nodes.some(x => x.id === 'etapa_'+n)) n++
  const id = 'etapa_'+n
  d.nodes.push({id,text:'',options:[]})
  selectedStep.value = id; modalError.value = ''
}
function renameNode(item: MiniNode, event: Event) {
  if (!draft.value) return
  const input = event.target as HTMLInputElement
  const previous = item.id, next = input.value
  if (previous === next) return
  if (!validPattern.test(next) || draft.value.nodes.some(x => x !== item && x.id === next)) {
    modalError.value = 'Use um identificador único com letras, números, _ ou -.'
    input.value = previous; return
  }
  item.id = next
  if (draft.value.start === previous) draft.value.start = next
  if (previewId.value === previous) previewId.value = next
  if (selectedStep.value === previous) selectedStep.value = next
  for (const other of draft.value.nodes) for (const option of other.options) if (option.next === previous) option.next = next
  modalError.value = ''
}
function addOption(item: MiniNode) {
  if (item.options.length >= 10) return
  let n = item.options.length + 1
  while (item.options.some(x => x.id === 'opcao_'+n)) n++
  item.action = ''; item.options.push({id:'opcao_'+n,label:'',next:''})
}
function removeNode(item: MiniNode) {
  const d = draft.value; if (!d || d.nodes.length <= 1) return
  d.nodes = d.nodes.filter(x => x !== item)
  for (const other of d.nodes) for (const option of other.options) if (option.next === item.id) option.next = ''
  if (d.start === item.id) d.start = d.nodes[0].id
  if (previewId.value === item.id) previewId.value = d.start
  if (selectedStep.value === item.id) selectedStep.value = d.start
}
function changeTab(value: typeof tab.value) {
  tab.value = value
  if (value === 'preview') previewId.value = draft.value?.start || ''
}
async function save() {
  const target = scope.value, item = draft.value
  if (!target || !item || validation.value || busy.value) return
  busy.value = true; modalError.value = ''; feedback.value = ''
  try {
    const saved = await localMiniapps.save(target,JSON.parse(JSON.stringify(item)))
    if (selectedId.value !== target.id) return
    draft.value = null
    feedback.value = 'Versão '+saved.version+' salva. Sessões em andamento preservam a versão inicial.'
    await refresh()
  } catch(e) { if (selectedId.value === target.id) modalError.value = friendlyError(e) }
  finally { if (selectedId.value === target.id) busy.value = false }
}
function openActivation() { activationOpen.value = true; confirmSwitch.value = false; modalError.value = '' }
function closeActivation() { if (!busy.value) { activationOpen.value = false; confirmSwitch.value = false; modalError.value = '' } }
async function setEnabled() {
  const target = scope.value
  if (!target || !confirmSwitch.value || busy.value) return
  busy.value = true; modalError.value = ''
  try {
    const value = await localMiniapps.enable(target,!enabled.value)
    if (target.id !== selectedId.value) return
    enabled.value = value.enabled; activationOpen.value = false; confirmSwitch.value = false
    feedback.value = value.enabled ? 'Ativação por comando habilitada.' : 'Ativação desabilitada.'
    await refresh()
  } catch(e) { if (target.id === selectedId.value) modalError.value = friendlyError(e) }
  finally { if (target.id === selectedId.value) busy.value = false }
}
async function inspectRevision() {
  const target = scope.value, item = draft.value
  if (!target || !item || !Number.isInteger(oldRevision.value) || busy.value) return
  const version = oldRevision.value
  busy.value = true; modalError.value = ''; revision.value = null
  try {
    const data = await localMiniapps.revision(target,item.code,version)
    if (target.id === selectedId.value && draft.value?.code === item.code && oldRevision.value === version) revision.value = data
  } catch(e) { if (target.id === selectedId.value) modalError.value = friendlyError(e) }
  finally { if (target.id === selectedId.value) busy.value = false }
}
function openCancel(item: MiniSession) { cancellation.value = item; modalError.value = '' }
function closeCancel() { if (!busy.value) { cancellation.value = null; modalError.value = '' } }
async function cancel() {
  const target = scope.value, item = cancellation.value
  if (!target || !item || busy.value) return
  busy.value = true; modalError.value = ''
  try {
    await localMiniapps.cancel(target,item.id)
    if (target.id === selectedId.value) { cancellation.value = null; feedback.value = 'Sessão cancelada.'; await refresh() }
  } catch(e) { if (target.id === selectedId.value) modalError.value = friendlyError(e) }
  finally { if (target.id === selectedId.value) busy.value = false }
}
</script>

<template>
  <AppShell>
    <div class="mini-page">
      <PageHeader title="Miniaplicativos" description="Crie jornadas interativas por comandos e opções no WhatsApp.">
        <button class="btn ghost" :disabled="busy||loading||!scope" @click="refresh"><AppIcon name="refresh" :size="16"/>Atualizar</button>
        <button class="btn primary" :disabled="busy||loading||!scope" @click="edit()"><AppIcon name="plus" :size="17"/>Novo miniaplicativo</button>
      </PageHeader>
      <div v-if="error" class="alert error" role="alert">{{error}}</div>
      <div v-if="feedback" class="alert success" role="status">{{feedback}}</div>

      <section class="instance-strip" aria-label="Contexto da instância">
        <div class="instance-picker">
          <span class="whatsapp-icon"><AppIcon name="whatsapp" :size="21"/></span>
          <label class="instance-select"><span>Instância WhatsMeow</span><select v-model="selectedId" class="select" :disabled="busy||loading||!instances.length"><option v-if="!instances.length" value="">Nenhuma instância disponível</option><option v-for="item in instances" :key="item.id" :value="item.id">{{item.name}}</option></select></label>
        </div>
        <div v-if="scope" class="activation-status">
          <div>
            <StatusPill v-if="enabled" status="ok" label="Ativação habilitada"/>
            <span v-else class="status-pill neutral-pill"><i/>Ativação desabilitada</span>
            <small>Somente comandos cadastrados iniciam jornadas.</small>
          </div>
          <button class="btn ghost compact" :disabled="busy||loading" @click="openActivation"><AppIcon :name="enabled?'pause':'check'" :size="15"/>{{enabled?'Desabilitar':'Habilitar'}}</button>
        </div>
      </section>

      <EmptyState v-if="!scope&&!loading" icon="radio" title="Nenhuma instância WhatsMeow" description="Crie ou conecte uma instância compatível para organizar miniaplicativos.">
        <RouterLink class="btn primary" to="/instancias">Abrir instâncias <AppIcon name="arrow" :size="16"/></RouterLink>
      </EmptyState>
      <div v-else-if="loading" class="mini-loading" role="status">Carregando miniaplicativos…</div>
      <template v-else>
        <section class="summary-strip" aria-label="Resumo dos miniaplicativos">
          <div><span class="summary-icon"><AppIcon name="workflow" :size="20"/></span><div><small>Miniaplicativos cadastrados</small><strong>{{definitions.length}}</strong></div></div>
          <div><span class="summary-icon green"><AppIcon name="check" :size="20"/></span><div><small>Definições habilitadas</small><strong>{{activeCount}}</strong></div></div>
          <div><span class="summary-icon purple"><AppIcon name="chat" :size="20"/></span><div><small>Sessões em andamento</small><strong>{{ongoingCount}}</strong></div></div>
        </section>

        <div class="dashboard-grid">
          <PanelCard title="Catálogo local" description="Organize seus comandos e versões.">
            <template v-if="definitions.length" #actions>
              <div class="catalog-search"><AppIcon name="search" :size="15"/><input v-model="query" aria-label="Buscar miniaplicativo" placeholder="Buscar comando..."/></div>
            </template>
            <EmptyState v-if="!definitions.length" icon="workflow" title="Crie seu primeiro miniaplicativo" description="Defina um comando, adicione etapas e configure as opções da jornada.">
              <button class="btn primary" @click="edit()"><AppIcon name="plus" :size="16"/>Novo miniaplicativo</button>
            </EmptyState>
            <EmptyState v-else-if="!filtered.length" icon="search" title="Nenhum resultado" description="Tente buscar por outro nome ou comando.">
              <button class="btn ghost compact" @click="query=''">Limpar busca</button>
            </EmptyState>
            <table v-else class="mini-catalog" aria-label="Catálogo de miniaplicativos">
              <thead><tr><th>Miniaplicativo</th><th>Versão e etapas</th><th>Estado</th><th class="align-right">Ações</th></tr></thead>
              <tbody>
                <tr v-for="item in filtered" :key="item.code">
                  <td>
                    <div class="definition-name"><span class="definition-icon"><AppIcon name="workflow" :size="19"/></span><div><strong>{{item.name}}</strong><small class="command">#{{item.code}}</small></div></div>
                  </td>
                  <td><span class="revision-text">v{{item.version}}</span><small class="row-detail">{{item.nodes.length}} {{item.nodes.length===1?'etapa':'etapas'}}</small></td>
                  <td><StatusPill v-if="item.enabled" status="ok" label="Habilitado"/><span v-else class="status-pill neutral-pill"><i/>Inativo</span></td>
                  <td class="align-right"><button class="btn ghost compact" :disabled="busy" :aria-label="'Editar '+item.name" @click="edit(item)">Editar <AppIcon name="chevron" :size="14"/></button></td>
                </tr>
              </tbody>
            </table>
          </PanelCard>

          <PanelCard title="Sessões recentes" description="Acompanhe as últimas jornadas sem expor contatos.">
            <template #actions><span class="count-badge">{{sessions.length}}</span></template>
            <EmptyState v-if="!sessions.length" icon="chat" title="Nenhuma sessão" description="As sessões aparecem após um contato usar um comando habilitado."/>
            <div v-else class="session-list" aria-label="Sessões recentes">
              <article v-for="run in sessions" :key="run.id" class="session-item">
                <span class="session-icon"><AppIcon :name="run.status==='completed'?'check':'chat'" :size="17"/></span>
                <div class="session-text">
                  <div class="session-title"><strong>#{{run.code}}</strong><small>v{{run.version}} · {{run.steps}} etapa(s)</small></div>
                  <StatusPill :status="sessionTone(run.status)" :label="statusLabel[run.status]||run.status"/>
                  <small class="session-note">{{sessionNote(run)}}</small>
                </div>
                <button v-if="['pending','waiting'].includes(run.status)" :disabled="busy" class="icon-button session-cancel" :aria-label="'Cancelar sessão #'+run.code" title="Cancelar sessão" @click="openCancel(run)"><AppIcon name="close" :size="15"/></button>
              </article>
            </div>
          </PanelCard>
        </div>
        <p class="local-note"><AppIcon name="shield" :size="15"/>As jornadas usam botões e listas nativos. Mensagens normais continuam no fluxo existente.</p>
      </template>
    </div>

    <AppModal :open="Boolean(draft)" :title="draft?.version?'Editar miniaplicativo':'Novo miniaplicativo'" subtitle="Configure o comando, as etapas e as respostas." wide :dismissible="!busy" @close="closeEditor">
      <div v-if="draft" class="mini-editor">
        <div v-if="modalError" class="alert error" role="alert">{{modalError}}</div>
        <div class="identity-fields">
          <label class="field"><span>Nome</span><input v-model="draft.name" maxlength="100" placeholder="Ex.: Atendimento"/></label>
          <label class="field"><span>Comando</span><div class="prefix-input"><span>#</span><input :value="draft.code" aria-label="Comando" aria-describedby="mini-command-help" @input="changeCommand" autocomplete="off" autocapitalize="characters" spellcheck="false" :disabled="draft.version>0" placeholder="PONTO ou 13456"/></div><small id="mini-command-help" class="field-note">1 a 16 letras sem acentos ou números.</small></label>
          <label class="field initial-field"><span>Etapa inicial</span><select v-model="draft.start" class="select"><option v-for="item in draft.nodes" :value="item.id" :key="item.id">{{item.id}}</option></select></label>
        </div>
        <label class="definition-enabled"><input v-model="draft.enabled" type="checkbox"/><span><strong>Habilitar miniaplicativo</strong><small>Autoriza ativação por #{{draft.code||'código'}} quando a instância estiver habilitada.</small></span></label>

        <nav class="editor-tabs" aria-label="Editor de miniaplicativo">
          <button type="button" :class="{active:tab==='journey'}" :aria-current="tab==='journey'?'page':undefined" @click="changeTab('journey')"><AppIcon name="workflow" :size="16"/>Jornada</button>
          <button type="button" :class="{active:tab==='preview'}" :aria-current="tab==='preview'?'page':undefined" @click="changeTab('preview')"><AppIcon name="chat" :size="16"/>Prévia</button>
          <button v-if="draft.version" type="button" :class="{active:tab==='history'}" :aria-current="tab==='history'?'page':undefined" @click="changeTab('history')"><AppIcon name="list" :size="16"/>Revisões</button>
        </nav>

        <div v-if="tab==='journey'" class="journey-editor">
          <aside class="step-navigation" aria-label="Etapas da jornada">
            <header><strong>Etapas</strong><small>{{draft.nodes.length}} / 32</small></header>
            <div class="step-scroll">
              <button v-for="(item,index) in draft.nodes" :key="index" type="button" :class="['step-choice',{selected:item.id===editingStep?.id}]" :aria-pressed="item.id===editingStep?.id" @click="selectedStep=item.id">
                <span>{{index+1}}</span><div><strong>{{item.id}}</strong><small>{{item.id===draft.start?'Inicial':item.options.length?item.options.length+' opção(ões)':'Final'}}</small></div><AppIcon name="chevron" :size="13"/>
              </button>
            </div>
            <button class="btn ghost compact" :disabled="draft.nodes.length>=32" @click="addNode"><AppIcon name="plus" :size="15"/>Adicionar etapa</button>
            <small class="field-note">Novas etapas começam sem opções. Para encerrar a jornada, preencha a mensagem final e não adicione opções.</small>
          </aside>
          <section v-if="editingStep" class="step-detail">
            <header class="step-detail-head"><div><strong>{{editingStep.id}}</strong><small>{{editingStep.options.length?'Etapa interativa':'Etapa final'}}</small></div><button class="icon-button delete-icon" :disabled="draft.nodes.length===1" title="Remover etapa" aria-label="Remover etapa selecionada" @click="removeNode(editingStep)"><AppIcon name="trash" :size="16"/></button></header>
            <label class="field"><span>Identificador</span><input :value="editingStep.id" maxlength="40" @change="renameNode(editingStep,$event)"/></label>
            <label class="field"><span>Mensagem</span><textarea v-model="editingStep.text" rows="3" maxlength="1000" placeholder="Escreva a mensagem desta etapa..."/></label>
            <div class="option-heading"><div><strong>Opções de resposta</strong><small>{{editingStep.options.length>3?'Lista de seleção':'Até 3 botões ou 10 opções em lista'}}</small></div><button class="btn ghost compact" :disabled="editingStep.options.length>=10" @click="addOption(editingStep)"><AppIcon name="plus" :size="15"/>Adicionar opção</button></div>
            <div v-if="!editingStep.options.length" class="terminal-info"><AppIcon name="check" :size="16"/>Etapa final: a mensagem é enviada e a jornada termina. Não precisa adicionar opção.</div>
            <div v-for="(option,index) in editingStep.options" :key="index" class="option-row">
              <label class="field option-code"><span>Código</span><input v-model="option.id" maxlength="40"/></label>
              <label class="field"><span>Rótulo</span><input v-model="option.label" maxlength="24" placeholder="Ex.: Continuar"/></label>
              <label class="field"><span>Destino</span><select v-model="option.next" aria-label="Destino" class="select"><option value="">Selecionar...</option><option v-for="next in draft.nodes.filter(n=>n!==editingStep)" :value="next.id" :key="next.id">{{next.id}}</option></select></label>
              <button class="icon-button delete-icon" :aria-label="'Remover opção '+(index+1)" title="Remover opção" @click="editingStep?.options.splice(index,1)"><AppIcon name="trash" :size="16"/></button>
            </div>
            <label v-if="!editingStep.options.length" class="field"><span>Código de ação final (opcional)</span><input v-model="editingStep.action" maxlength="40" placeholder="Ex.: COMANDO_XYZ"/><small class="field-note">Identifica o resultado no webhook, sem executar código.</small></label>
          </section>
        </div>

        <section v-else-if="tab==='preview'" class="preview-layout">
          <div class="preview-info">
            <span class="summary-icon"><AppIcon name="chat" :size="22"/></span>
            <h4>Simule a conversa</h4>
            <p>Selecione as opções para percorrer as etapas. Nenhuma mensagem é enviada.</p>
            <p v-if="draft.code" class="preview-command">Comando <b>#{{draft.code}}</b></p>
            <button class="btn ghost compact" @click="previewId=draft.start"><AppIcon name="refresh" :size="15"/>Reiniciar prévia</button>
          </div>
          <div class="chat-preview" aria-label="Prévia local">
            <header><span><AppIcon name="whatsapp" :size="17"/></span><div><strong>{{draft.name||'Miniaplicativo'}}</strong><small>Prévia do WhatsApp</small></div></header>
            <div v-if="preview" class="chat-content">
              <span class="chat-step">{{preview.id}}</span>
              <div class="bubble">{{preview.text||'Mensagem ainda não preenchida.'}}
                <span v-if="preview.options.length>3" class="native-list-label"><AppIcon name="list" :size="15"/>Lista de opções</span>
                <div v-if="preview.options.length" class="chat-options"><button v-for="option in preview.options" :key="option.id" :disabled="!draft.nodes.some(item=>item.id===option.next)" @click="previewId=option.next">{{option.label||'Opção'}}<AppIcon name="chevron" :size="14"/></button></div>
              </div>
              <small v-if="!preview.options.length" class="chat-end"><AppIcon name="check" :size="14"/>Fim da jornada</small>
            </div>
          </div>
        </section>

        <section v-else-if="tab==='history'" class="revision-panel">
          <div class="revision-query"><label class="field"><span>Versão que deseja consultar</span><input type="number" min="1" :max="draft.version" v-model.number="oldRevision"/></label><button class="btn ghost" :disabled="busy||!Number.isInteger(oldRevision)||oldRevision<1||oldRevision>draft.version" @click="inspectRevision">Consultar revisão</button></div>
          <p class="muted">Cada versão é imutável. A consulta não altera o roteiro atual.</p>
          <section v-if="revision" class="revision-result"><strong>{{revision.name}} · v{{revision.version}}</strong><small>{{revision.nodes.length}} etapa(s) · #{{revision.code}}</small><div v-for="item in revision.nodes" :key="item.id"><strong>{{item.id}}</strong><p>{{item.text}}</p><small v-if="item.options?.length">{{item.options.length}} opção(ões)</small></div></section>
        </section>
      </div>
      <template #footer>
        <div v-if="draft" class="editor-footer"><small v-if="validation" class="validation-message" aria-live="polite">{{validation}}</small><small v-else class="ready-message"><AppIcon name="check" :size="14"/>Jornada válida</small><div><button class="btn ghost" :disabled="busy" @click="closeEditor">Cancelar</button><button class="btn primary" :disabled="busy||Boolean(validation)" @click="save">{{busy?'Salvando…':draft.version?'Salvar nova versão':'Criar miniaplicativo'}}</button></div></div>
      </template>
    </AppModal>

    <AppModal :open="activationOpen" :title="enabled?'Desabilitar ativação':'Habilitar ativação'" :dismissible="!busy" @close="closeActivation">
      <div class="confirm-body">
        <div v-if="modalError" class="alert error" role="alert">{{modalError}}</div>
        <div class="confirm-intro"><span class="summary-icon"><AppIcon :name="enabled?'pause':'workflow'" :size="23"/></span><div><strong>{{scope?.name}}</strong><p>{{enabled?'Interrompe novos disparos e sessões pendentes. Mensagens já enviadas são preservadas.':'Permite respostas automáticas somente quando um contato envia um comando cadastrado.'}}</p></div></div>
        <label class="consent-check"><input v-model="confirmSwitch" type="checkbox"/><span>{{enabled?'Confirmo desabilitar a ativação nesta instância.':'Confirmo habilitar respostas por comandos cadastrados nesta instância.'}}</span></label>
      </div>
      <template #footer><button class="btn ghost" :disabled="busy" @click="closeActivation">Cancelar</button><button class="btn primary" :disabled="busy||!confirmSwitch" @click="setEnabled">{{enabled?'Desabilitar':'Habilitar'}}</button></template>
    </AppModal>

    <AppModal :open="Boolean(cancellation)" title="Cancelar sessão" :dismissible="!busy" @close="closeCancel">
      <div class="confirm-body"><div v-if="modalError" class="alert error" role="alert">{{modalError}}</div><div class="confirm-intro"><span class="summary-icon"><AppIcon name="warning" :size="23"/></span><div><strong>#{{cancellation?.code}} · v{{cancellation?.version}}</strong><p>Interrompe esta jornada. Mensagens já enviadas não serão removidas.</p></div></div></div>
      <template #footer><button class="btn ghost" :disabled="busy" @click="closeCancel">Voltar</button><button class="btn danger" :disabled="busy" @click="cancel">Cancelar sessão</button></template>
    </AppModal>
  </AppShell>
</template>

<style scoped>
.mini-page{min-width:0}
.instance-strip{display:flex;align-items:center;justify-content:space-between;gap:24px;padding:15px 18px;background:var(--surface);border:1px solid var(--border);border-radius:var(--radius);box-shadow:var(--shadow);margin-bottom:16px}
.instance-picker,.activation-status{display:flex;align-items:center;gap:12px;min-width:0}
.whatsapp-icon{width:42px;height:42px;display:grid;place-items:center;flex:none;border-radius:11px;color:var(--success);background:var(--success-soft)}
.instance-select{display:grid;gap:5px;min-width:0;font-size:11px;font-weight:700;color:var(--muted)}
.instance-select select{width:clamp(200px,24vw,340px);max-width:100%;height:36px;min-height:36px;color:var(--text);font-weight:650}
.activation-status>div{display:grid;justify-items:start;gap:6px}
.activation-status small,.field-note{font-size:11px;color:var(--muted);line-height:1.45}
.neutral-pill{background:var(--surface-2);color:var(--muted);white-space:nowrap}
.summary-strip{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:14px;margin-bottom:16px}
.summary-strip>div{display:flex;align-items:center;gap:12px;min-width:0;border:1px solid var(--border);border-radius:var(--radius);background:var(--surface);padding:15px 16px;box-shadow:var(--shadow)}
.summary-icon{display:grid;place-items:center;flex:none;width:42px;height:42px;border-radius:11px;color:var(--primary);background:var(--primary-soft)}
.summary-icon.green{color:var(--success);background:var(--success-soft)}
.summary-icon.purple{color:#7c3aed;background:color-mix(in srgb,#7c3aed 12%,var(--surface))}
.summary-strip>div>div{display:grid;gap:3px;min-width:0}
.summary-strip small{color:var(--muted);font-size:11px}
.summary-strip strong{font-size:23px;line-height:1.2;font-weight:750}
.dashboard-grid{display:grid;grid-template-columns:minmax(0,1.75fr) minmax(285px,1fr);gap:16px;align-items:start}
.dashboard-grid :deep(.panel-card){min-width:0}
.dashboard-grid :deep(.empty-state){min-height:185px;padding:18px 8px;gap:9px}
.dashboard-grid :deep(.empty-icon){width:52px;height:52px;border-radius:14px}
.dashboard-grid :deep(.empty-state p){font-size:12px;line-height:1.5}
.dashboard-grid :deep(.empty-state .btn){margin-top:3px}
.catalog-search{display:flex;align-items:center;gap:6px;color:var(--muted);border:1px solid var(--border);background:var(--surface-2);border-radius:8px;padding:0 9px;max-width:170px}
.catalog-search input{min-height:34px;width:100%;border:0;padding:0;background:transparent;font-size:12px}
.mini-catalog{width:100%;table-layout:auto}
.mini-catalog th{padding:10px 8px;white-space:nowrap}
.mini-catalog td{padding:11px 8px;vertical-align:middle}
.mini-catalog tr:last-child td{border-bottom:0}
.definition-name{display:flex;align-items:center;gap:9px;min-width:0}
.definition-name>div{display:grid;gap:4px;min-width:0;overflow-wrap:anywhere}
.definition-name strong{font-size:13px;line-height:1.35}
.definition-icon,.session-icon{display:grid;place-items:center;width:34px;height:34px;flex:none;border-radius:9px;background:var(--primary-soft);color:var(--primary)}
.command{font-family:ui-monospace,SFMono-Regular,Consolas,monospace;font-weight:650;color:var(--muted);font-size:12px}
.row-detail{display:block;font-size:11px;color:var(--muted);margin-top:4px}
.revision-text{font-size:13px;font-weight:650}
.align-right{text-align:right}
.mini-catalog .btn{white-space:nowrap}
.count-badge{display:inline-grid;place-items:center;padding:3px 9px;border-radius:999px;background:var(--surface-2);border:1px solid var(--border);color:var(--muted);font-size:11px;font-weight:700}
.session-list{max-height:390px;overflow:auto;overscroll-behavior:contain;padding-right:3px}
.session-item{display:grid;grid-template-columns:auto minmax(0,1fr) auto;gap:10px;align-items:start;border-bottom:1px solid var(--border);padding:11px 0}
.session-item:first-child{padding-top:0}
.session-item:last-child{border-bottom:0;padding-bottom:0}
.session-text{display:grid;gap:5px;justify-items:start;min-width:0}
.session-title{display:flex;align-items:center;flex-wrap:wrap;gap:7px}
.session-title strong{font-size:13px}
.session-text small{font-size:11px;color:var(--muted);overflow-wrap:anywhere}
.session-text :deep(.status-pill){white-space:normal;width:max-content;max-width:100%}
.session-icon{background:var(--surface-2);color:var(--muted)}
.session-cancel{width:29px;height:29px}
.local-note{display:flex;align-items:center;gap:7px;margin:14px 1px 0;font-size:11px;color:var(--muted);line-height:1.5}
.local-note svg{flex:none}
.mini-loading{padding:24px 12px;text-align:center;color:var(--muted);font-size:13px}

.mini-editor{display:grid;gap:14px}
.identity-fields{display:grid;grid-template-columns:minmax(0,1.8fr) minmax(0,1fr) minmax(0,1fr);gap:12px}
.mini-editor .field{min-width:0}
.mini-editor .field input,.mini-editor .field textarea,.mini-editor .field select{width:100%;min-width:0;max-width:100%}
.mini-editor textarea{padding:10px 12px;resize:vertical;line-height:1.5}
.prefix-input{display:flex;align-items:center;border:1px solid var(--border);border-radius:10px;overflow:hidden;min-width:0;background:var(--surface)}
.prefix-input>span{padding-left:10px;color:var(--muted);font-weight:700}
.prefix-input input{border:0;border-radius:0;padding-left:5px}
.definition-enabled,.consent-check{display:flex;align-items:center;gap:10px;min-width:0;padding:11px 13px;background:var(--surface-2);border:1px solid var(--border);border-radius:10px;font-size:12px}
.definition-enabled input,.consent-check input{width:16px;height:16px;min-height:16px;flex:none;accent-color:var(--primary)}
.definition-enabled span{display:grid;gap:3px}
.definition-enabled small{color:var(--muted);font-weight:400;font-size:11px}
.editor-tabs{display:flex;align-items:center;border-bottom:1px solid var(--border);gap:15px;overflow:auto}
.editor-tabs button{display:flex;align-items:center;gap:7px;border:0;background:none;color:var(--muted);font-size:12px;padding:10px 4px;white-space:nowrap;border-bottom:2px solid transparent}
.editor-tabs button.active{color:var(--primary);border-bottom-color:var(--primary);font-weight:700}
.journey-editor{display:grid;grid-template-columns:200px minmax(0,1fr);gap:14px;align-items:start}
.step-navigation{border:1px solid var(--border);background:var(--surface-2);border-radius:12px;padding:10px;min-width:0;display:grid;gap:9px}
.step-navigation header{display:flex;align-items:center;justify-content:space-between;padding:2px 2px 4px;font-size:12px}
.step-navigation header small,.step-detail-head small,.option-heading small{color:var(--muted);font-size:11px}
.step-scroll{display:grid;gap:5px;max-height:265px;overflow:auto}
.step-choice{border:1px solid transparent;background:var(--surface);border-radius:8px;display:flex;align-items:center;gap:7px;padding:8px;min-width:0;text-align:left}
.step-choice>span{display:grid;place-items:center;flex:none;width:23px;height:23px;border-radius:6px;background:var(--surface-2);color:var(--muted);font-size:11px;font-weight:700}
.step-choice>div{display:grid;gap:3px;min-width:0;flex:1;overflow:hidden}
.step-choice strong{font-size:12px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.step-choice small{color:var(--muted);font-size:10px}
.step-choice svg{flex:none;color:var(--muted)}
.step-choice.selected{background:var(--primary-soft);border-color:color-mix(in srgb,var(--primary) 25%,var(--border))}
.step-choice.selected>span{background:var(--primary);color:white}
.step-navigation>.btn{justify-self:start;font-size:11px}
.step-detail{display:grid;gap:12px;min-width:0;border:1px solid var(--border);border-radius:12px;padding:13px}
.step-detail-head,.option-heading{display:flex;align-items:center;justify-content:space-between;gap:8px}
.step-detail-head>div,.option-heading>div{display:grid;gap:3px;min-width:0}
.step-detail-head strong{font-size:14px;overflow-wrap:anywhere}
.option-heading strong{font-size:12px}
.delete-icon{border-color:var(--border);width:32px;height:32px;flex:none;color:var(--muted)}
.delete-icon:hover:not(:disabled){color:var(--danger);border-color:var(--danger)}
.terminal-info{display:flex;align-items:center;gap:7px;padding:8px 9px;line-height:1.4;border-radius:8px;background:var(--surface-2);color:var(--muted);font-size:11px}
.terminal-info svg{flex:none;color:var(--success)}
.option-row{display:grid;grid-template-columns:minmax(78px,1fr) minmax(100px,1.3fr) minmax(100px,1.1fr) auto;gap:8px;align-items:end;padding:9px;border:1px solid var(--border);border-radius:9px;background:var(--surface-2)}
.option-row .field>span{font-size:10px}
.option-row .field input,.option-row .field select{padding:0 7px;min-height:34px;font-size:12px;border-radius:8px}
.option-row .icon-button{margin-bottom:1px}
.preview-layout{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:20px;align-items:start;padding:4px 4px 8px}
.preview-info{display:grid;gap:9px;justify-items:start;padding:15px 6px}
.preview-info h4{margin:2px 0;font-size:16px}
.preview-info p{font-size:12px;color:var(--muted);line-height:1.5;margin:0 0 4px}
.preview-command b{color:var(--text);font-family:ui-monospace,monospace}
.chat-preview{max-width:350px;width:100%;justify-self:center;border:1px solid var(--border);border-radius:14px;overflow:hidden;background:var(--surface-2);min-height:240px}
.chat-preview header{background:#146e61;color:white;display:flex;align-items:center;gap:9px;padding:11px 12px}
.chat-preview header>span{width:32px;height:32px;border-radius:50%;display:grid;place-items:center;background:rgba(255,255,255,.16)}
.chat-preview header>div{display:grid;gap:3px;min-width:0;overflow-wrap:anywhere}
.chat-preview header strong{font-size:13px}
.chat-preview header small{font-size:10px;opacity:.8}
.chat-content{padding:16px 12px;display:grid;gap:9px;justify-items:start}
.chat-step{font-size:10px;color:var(--muted);font-weight:700;max-width:100%;overflow-wrap:anywhere}
.bubble{background:var(--surface);border:1px solid var(--border);border-radius:3px 11px 11px 11px;padding:12px;line-height:1.5;white-space:pre-wrap;overflow-wrap:anywhere;font-size:13px;max-width:100%;width:100%;box-shadow:0 2px 4px rgba(0,0,0,.05)}
.native-list-label{display:flex;align-items:center;gap:5px;margin-top:10px;color:var(--muted);font-size:11px}
.chat-options{border-top:1px solid var(--border);margin-top:10px}
.chat-options button{display:flex;align-items:center;justify-content:space-between;gap:5px;padding:9px 2px;width:100%;border:0;background:none;text-align:left;color:var(--success);border-bottom:1px solid var(--border);font-size:12px;white-space:normal}
.chat-options button:last-child{border-bottom:0;padding-bottom:2px}
.chat-options button:disabled{opacity:.45}
.chat-end{color:var(--muted);display:flex;align-items:center;gap:5px;font-size:11px}
.revision-panel{display:grid;gap:10px;min-width:0}
.revision-query{display:flex;align-items:flex-end;gap:9px;flex-wrap:wrap}
.revision-query input{width:150px}
.revision-panel p{margin:0;font-size:12px;color:var(--muted)}
.revision-result{display:grid;gap:7px;border:1px solid var(--border);border-radius:10px;padding:12px;background:var(--surface-2)}
.revision-result>div{border-top:1px solid var(--border);padding-top:8px}
.revision-result small{font-size:11px;color:var(--muted)}
.revision-result p{white-space:pre-wrap;overflow-wrap:anywhere}
.editor-footer{display:flex;align-items:center;justify-content:space-between;gap:12px;width:100%;min-width:0}
.editor-footer>div{display:flex;gap:8px;flex:none}
.validation-message,.ready-message{overflow-wrap:anywhere;font-size:11px;color:var(--muted);line-height:1.5;max-width:330px}
.ready-message{display:flex;gap:5px;align-items:center;color:var(--success)}
.confirm-body{display:grid;gap:14px}
.confirm-intro{display:flex;gap:11px;align-items:flex-start}
.confirm-intro strong{font-size:14px}
.confirm-intro p{font-size:13px;line-height:1.55;margin:5px 0;color:var(--muted)}
.consent-check{align-items:flex-start;line-height:1.5}

@media(max-width:1150px){.dashboard-grid{grid-template-columns:minmax(0,1fr)}.session-list{max-height:320px}}
@media(max-width:760px){.instance-strip{align-items:stretch;flex-wrap:wrap;gap:12px}.summary-strip{gap:8px}.summary-strip>div{padding:10px 9px;gap:7px}.summary-strip .summary-icon{width:33px;height:33px;border-radius:9px}.summary-strip small{font-size:10px}.summary-strip strong{font-size:20px}.journey-editor{grid-template-columns:160px minmax(0,1fr)}.option-row{grid-template-columns:minmax(0,1fr) minmax(0,1fr) auto}.option-row .field:nth-child(3){grid-column:1/3}.option-row .icon-button{grid-column:3;grid-row:2}}
@media(max-width:680px){
  .mini-page :deep(.page-actions){width:auto;flex-wrap:wrap}
  .mini-page :deep(.page-actions .btn){width:auto;font-size:12px;height:38px;padding:0 11px}
  .instance-strip{padding:12px;gap:13px}
  .instance-picker{width:100%}.instance-select{flex:1}.instance-select select{width:100%}
  .activation-status{justify-content:space-between;width:100%;gap:8px;padding-top:9px;border-top:1px solid var(--border)}
  .summary-strip>div{align-items:flex-start;flex-direction:column;padding:10px 9px;gap:7px}
  .summary-strip small{line-height:1.3}
  .dashboard-grid :deep(.panel-card){padding:14px}
  .dashboard-grid :deep(.panel-head){gap:10px;flex-wrap:wrap}
  .catalog-search{max-width:none;width:100%}
  .mini-catalog,.mini-catalog tbody{display:block}
  .mini-catalog thead{display:none}
  .mini-catalog tr{display:grid;grid-template-columns:minmax(0,1fr) auto;gap:7px 8px;border-bottom:1px solid var(--border);padding:11px 0;align-items:center}
  .mini-catalog tr:last-child{border-bottom:0}
  .mini-catalog td{display:block;border:0;padding:0}
  .mini-catalog td:nth-child(2){grid-column:1;grid-row:2;padding-left:43px}
  .mini-catalog td:nth-child(3){grid-column:2;grid-row:1;text-align:right}
  .mini-catalog td:nth-child(4){grid-column:2;grid-row:2}
  .mini-catalog .row-detail{display:inline;margin-left:5px}
  .summary-strip strong{font-size:19px}
  .identity-fields{grid-template-columns:repeat(2,minmax(0,1fr));gap:10px}
  .identity-fields .field:first-child{grid-column:1/3}
  .journey-editor{grid-template-columns:minmax(0,1fr);gap:10px}
  .step-navigation{gap:7px}
  .step-scroll{display:flex;overflow:auto;max-width:100%;gap:6px;padding-bottom:4px}
  .step-choice{flex:0 0 auto;max-width:160px}
  .step-choice svg{display:none}
  .step-detail{padding:11px}
  .option-heading{align-items:flex-start;flex-wrap:wrap}
  .preview-layout{grid-template-columns:1fr;gap:10px;padding:0}
  .preview-info{padding:0 0 4px}
  .chat-preview{max-width:310px}
  .editor-footer{display:grid;gap:8px}
  .editor-footer>div{width:100%;display:flex;gap:8px}
  .editor-footer>div .btn{flex:1;width:auto;font-size:12px;padding:0 9px}
  .editor-footer>div .btn.primary{flex:1.5}
  .revision-query label{flex:1;min-width:120px}
  .revision-query input{width:100%}
}
</style>
