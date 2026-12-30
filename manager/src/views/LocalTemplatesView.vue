<script setup lang="ts">
import { computed, ref, watch, nextTick } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AppShell from '@/layouts/AppShell.vue'
import PageHeader from '@/components/PageHeader.vue'
import PanelCard from '@/components/PanelCard.vue'
import AppModal from '@/components/AppModal.vue'
import AppIcon from '@/components/AppIcon.vue'
import StatusPill from '@/components/StatusPill.vue'
import EmptyState from '@/components/EmptyState.vue'
import { connect } from '@/services/connect'
import { friendlyError } from '@/services/errors'
import { instanceTokenSupported } from '@/services/instance-token'
import { archiveLocalTemplate, listLocalTemplates, saveLocalTemplate, sendLocalTemplate, type LocalTemplate, type LocalTemplateButton } from '@/services/local-templates'

import {characterCount, placeholders, substitute, validateDraft, otpText, createDeliveryInput, compileDelivery, deliveryField, type DeliveryInput} from '@/services/template-studio'
import presets from '@/data/template-presets.pt-BR.json'
import capabilities from '@/data/template-capabilities.json'
import referenceSurface from '@/data/template-reference-surface.json'

const route = useRoute()
const router = useRouter()
const id = computed(() => String(route.params.id))
let requestSequence = 0
const instance = ref<any>(null)
const records = ref<LocalTemplate[]>([])
const busy = ref(false)
const error = ref('')
const feedback = ref('')
const search = ref('')
const editor = ref(false)
const selected = ref<LocalTemplate | null>(null)
const archive = ref<LocalTemplate | null>(null)
const sending = ref<LocalTemplate | null>(null)
const recipient = ref('')
const delivery = ref<DeliveryInput | null>(null)
const manualJSON = ref(false)
const argumentsJSON = ref('[]')
const sendConfirmed = ref(false)
const name = ref('')
const language = ref('pt_BR')
const header = ref('')
const headerFormat = ref<'NONE' | 'TEXT' | 'IMAGE' | 'VIDEO' | 'DOCUMENT'>('NONE')
const body = ref('')
const footer = ref('')
const buttons = ref<LocalTemplateButton[]>([])
const securityRecommendation = ref(false)
const expirationMinutes = ref<number | null>(null)
const otpMode = computed(() => buttons.value.some(b => b.type === 'OTP'))
const enabled = ref(true)
const available = computed(() => instanceTokenSupported() && ['WHATSAPP-WHATSMEOW'].includes(instance.value?.integration || instance.value?.provider))
const instanceName = computed(() => String(instance.value?.name || instance.value?.instanceName || ''))
const instanceId = computed(() => String(instance.value?.id || instance.value?.instanceId || id.value))
const statusFilter=ref('all')
const filtered = computed(() => records.value.filter(item => `${item.name} ${item.language}`.toLowerCase().includes(search.value.trim().toLowerCase()) && (statusFilter.value==='all' || item.enabled===(statusFilter.value==='enabled'))))
const examples = ref<string[]>([])
const bodyInput = ref<HTMLTextAreaElement | null>(null)
const presetSearch = ref('')
const presetOpen = ref(false)
const presetCategory = ref('ALL')
const categoryLabel=(value:string)=>({MARKETING:'Marketing',UTILITY:'Utilidade',AUTHENTICATION:'Autenticação'}[value]||value)
const presetKindLabel=(value:string)=>({STANDARD_TEXT:'Texto',STANDARD_MEDIA:'Mídia',COUPON_COPY_CODE:'Cupom',QUICK_REPLY:'Resposta rápida',AUTH_COPY_CODE:'Código de autenticação'}[value]||'Referência')
const supportedPresets = new Set(['STANDARD_TEXT','STANDARD_MEDIA','COUPON_COPY_CODE','QUICK_REPLY','AUTH_COPY_CODE'])
const supportedCapabilities = new Set(['standard_text','text_header','image_header','video_header','document_header','quick_reply','url_cta','phone_number_cta','coupon_copy_code','auth_copy_code'])
const filteredPresets = computed(() => presets.filter(p => (presetCategory.value==='ALL' || p.category===presetCategory.value) && (p.title+' '+p.key).toLowerCase().includes(presetSearch.value.toLowerCase())))
const bodyVars = computed(() => placeholders(body.value))
const draft = computed(() => ({name:name.value,language:language.value,headerFormat:headerFormat.value,header:header.value,body:body.value,footer:footer.value,buttons:buttons.value,securityRecommendation:securityRecommendation.value,expirationMinutes:expirationMinutes.value===null||String(expirationMinutes.value)===''?null:expirationMinutes.value}))
const validation = computed(() => validateDraft(draft.value))
const otpPreview = computed(() => otpText(language.value,body.value,securityRecommendation.value,expirationMinutes.value))
const previewBody = computed(() => substitute(otpMode.value ? otpPreview.value.body : body.value,examples.value))
const previewFooter = computed(() => otpMode.value ? otpPreview.value.footer : footer.value)
const sendButtons = computed(() => sending.value?.components.find(c=>c.type==='BUTTONS')?.buttons || [])
const sendHeader = computed(() => sending.value?.components.find(c=>c.type==='HEADER'))
const sendOTP = computed(() => sending.value?.category==='AUTHENTICATION' || sendButtons.value.some(b=>b.type==='OTP'))
const sendCompiled = computed(() => sending.value && delivery.value ? compileDelivery(sending.value,delivery.value) : {args:[],errors:['Selecione o modelo.']})
const sendPreview = computed(() => {
  const item=sending.value, values=delivery.value
  if (!item || !values) return ''
  const b=item.components.find(c=>c.type==='BODY'), f=item.components.find(c=>c.type==='FOOTER')
  if (sendOTP.value) { const l=otpText(item.language,b?.text||'',!!b?.add_security_recommendation,f?.code_expiration_minutes??null); return [substitute(l.body,[values.otp]),l.footer].filter(Boolean).join('\n\n') }
  return [sendHeader.value?.format==='TEXT' ? sendHeader.value.text : '',substitute(b?.text||'',values.body),f?.text].filter(Boolean).join('\n\n')
})
function insertVariable() {
  if (bodyVars.value.error || bodyVars.value.count>=20) return
  const token='{{'+(bodyVars.value.count+1)+'}}', input=bodyInput.value
  const start=input?.selectionStart??body.value.length, end=input?.selectionEnd??start
  body.value=body.value.slice(0,start)+token+body.value.slice(end)
  void nextTick(()=>{input?.focus();input?.setSelectionRange(start+token.length,start+token.length)})
}
function usePreset(item: typeof presets[number]) {
  if (!supportedPresets.has(item.kind)) return
  edit()
  name.value=item.key; body.value=item.body || ''; language.value='pt_BR'
  if(item.kind==='STANDARD_MEDIA') headerFormat.value='IMAGE'
  if(item.kind==='COUPON_COPY_CODE') buttons.value=[{type:'COPY_CODE',text:'Copiar código'}]
  if(item.kind==='QUICK_REPLY') buttons.value=[{type:'QUICK_REPLY',text:'Confirmar'},{type:'QUICK_REPLY',text:'Cancelar'}]
  if(item.kind==='AUTH_COPY_CODE') {buttons.value=[{type:'OTP',text:'Copiar código'}];securityRecommendation.value=true;expirationMinutes.value=10}
  presetOpen.value=false
}
function duplicate(item: LocalTemplate) { edit(item); selected.value=null; name.value=item.name.slice(0,59)+'_copy' }
watch(bodyVars, p=>{examples.value=Array.from({length:otpMode.value?1:p.count},(_,i)=>examples.value[i]||'')})
watch(otpMode, value=>{if(value) examples.value=['']})
watch([recipient,delivery,argumentsJSON,manualJSON],()=>{sendConfirmed.value=false},{deep:true})
function switchArgumentMode() {if(!manualJSON.value) argumentsJSON.value=JSON.stringify(sendCompiled.value.args,null,2)}


async function refresh() {
  const sequence = ++requestSequence
  const target = id.value
  busy.value = true
  error.value = ''
  try {
    const next = await connect.connection(target)
    const supported = instanceTokenSupported() && ['WHATSAPP-WHATSMEOW'].includes(next?.integration || next?.provider)
    const nextRecords = supported
      ? await listLocalTemplates(String(next?.id || next?.instanceId || target), String(next?.name || next?.instanceName || ''))
      : []
    if (sequence !== requestSequence || target !== id.value) return
    instance.value = next
    records.value = nextRecords
  } catch (e) { if (sequence === requestSequence) error.value = friendlyError(e) }
  finally { if (sequence === requestSequence) busy.value = false }
}

function edit(item: LocalTemplate | null = null) {
  selected.value = item
  name.value = item?.name || ''
  language.value = item?.language || 'pt_BR'
  const headerComponent = item?.components.find(c => c.type === 'HEADER')
  headerFormat.value = headerComponent ? (headerComponent.format || 'TEXT') : 'NONE'
  header.value = headerComponent?.text || ''
  body.value = item?.components.find(c => c.type === 'BODY')?.text || ''
  securityRecommendation.value = item?.components.find(c => c.type === 'BODY')?.add_security_recommendation ?? false
  expirationMinutes.value = item?.components.find(c => c.type === 'FOOTER')?.code_expiration_minutes ?? null
  footer.value = item?.components.find(c => c.type === 'FOOTER')?.text || ''
  buttons.value = (item?.components.find(c => c.type === 'BUTTONS')?.buttons || []).map(b => ({ ...b }))
  enabled.value = item?.enabled ?? true
  examples.value = []
  error.value = ''
  editor.value = true
}

async function save() {
  if (busy.value || validation.value.length) return
  busy.value = true
  error.value = ''; feedback.value = ''
  try {
    const components = [
      ...(!otpMode.value && headerFormat.value === 'TEXT' && header.value.trim() ? [{ type: 'HEADER', format: 'TEXT', text: header.value }] : !otpMode.value && headerFormat.value !== 'NONE' && headerFormat.value !== 'TEXT' ? [{ type: 'HEADER', format: headerFormat.value }] : []),
      { type: 'BODY', text: body.value, ...(otpMode.value ? { add_security_recommendation: securityRecommendation.value } : {}) },
      ...(otpMode.value ? (expirationMinutes.value ? [{ type: 'FOOTER', code_expiration_minutes: expirationMinutes.value }] : []) : footer.value.trim() ? [{ type: 'FOOTER', text: footer.value }] : []),
      ...(buttons.value.length ? [{ type: 'BUTTONS', buttons: buttons.value.map(b => ({
        type: b.type, text: b.text,
        ...(b.type === 'URL' ? { url: b.url || '' } : {}),
        ...(b.type === 'PHONE_NUMBER' ? { phone_number: b.phone_number || '' } : {}),
        ...(b.type === 'OTP' ? { otp_type: 'COPY_CODE' } : {}),
      })) }] : []),
    ]
    await saveLocalTemplate(instanceId.value, instanceName.value, {
      name: name.value, language: language.value, components, enabled: enabled.value,
      ...(otpMode.value ? { category: 'AUTHENTICATION' } : {}),
      ...(selected.value ? { version: selected.value.version } : {}),
    }, Boolean(selected.value))
    editor.value = false
    feedback.value = 'Modelo salvo. Reconcilie a caixa no HUB para atualizar o catálogo.'
    await refresh()
  } catch (e) { error.value = friendlyError(e) }
  finally { busy.value = false }
}

function openSend(item: LocalTemplate) {
  sending.value = item
  recipient.value = ''
  // Start empty rather than invent values or credentials.
  delivery.value=createDeliveryInput(item)
  manualJSON.value=false
  argumentsJSON.value = '[]'
  sendConfirmed.value = false
  error.value = ''
}
async function submitSend() {
  if (!sending.value || !sendConfirmed.value || busy.value) return
  const item = sending.value
  const target = id.value
  const targetID = instanceId.value
  const targetName = instanceName.value
  let parameters: unknown[]
  try {
    if (!manualJSON.value) {
      if (sendCompiled.value.errors.length) throw new Error('Preencha os argumentos obrigatórios.')
      parameters=sendCompiled.value.args
    } else {
    if (argumentsJSON.value.length > 100000) throw new Error('Parâmetros excedem o limite.')
    const parsed = JSON.parse(argumentsJSON.value)
    if (!Array.isArray(parsed)) throw new Error('Informe um array JSON.')
    parameters = parsed
    }
  } catch {
    error.value = manualJSON.value ? 'Informe os argumentos como um array JSON válido.' : 'Preencha os argumentos obrigatórios.'
    return
  }
  if (!/^[+]?[1-9][0-9]{7,14}$/.test(recipient.value)) {
    error.value = 'Informe o número internacional, com DDI e DDD.'
    return
  }
  busy.value = true; error.value = ''; feedback.value = ''
  try {
    const response = await sendLocalTemplate(targetID, targetName, item, recipient.value, parameters)
    if (target !== id.value) return
    sending.value = null
    feedback.value = response?.warning
      ? 'Envio aceito; a gravação local não foi confirmada. Não reenvie automaticamente.'
      : 'Envio aceito pelo provedor. A entrega ainda não está confirmada.'
  } catch (e) {
    if (target !== id.value) return
    // A network failure may occur after provider acceptance. Avoid enabling a
    // repeated send from the same modal and instruct explicit verification.
    sending.value = null
    error.value = friendlyError(e) + ' Verifique o histórico antes de tentar outro envio.'
  } finally { if (target === id.value) { busy.value = false; sendConfirmed.value = false } }
}

function addButton() {
  if (!otpMode.value && buttons.value.length < 10) buttons.value.push({ type: 'QUICK_REPLY', text: '' })
}
function removeButton(index: number) { buttons.value.splice(index, 1) }

async function toggle(item: LocalTemplate) {
  busy.value = true; error.value = ''; feedback.value = ''
  try {
    await saveLocalTemplate(instanceId.value, instanceName.value, {
      name: item.name, language: item.language, version: item.version, enabled: !item.enabled,
    }, true)
    feedback.value = item.enabled ? 'Modelo desabilitado para envio.' : 'Modelo habilitado. Reconcilie a caixa no HUB.'
    await refresh()
  } catch (e) { error.value = friendlyError(e) }
  finally { busy.value = false }
}

async function confirmArchive() {
  if (!archive.value) return
  busy.value = true; error.value = ''; feedback.value = ''
  try {
    await archiveLocalTemplate(instanceId.value, instanceName.value, archive.value)
    archive.value = null
    feedback.value = 'Modelo arquivado. Ele não será recriado pela sincronização.'
    await refresh()
  } catch (e) { error.value = friendlyError(e) }
  finally { busy.value = false }
}

watch(id, () => {
  instance.value = null; records.value = []
  editor.value = false; archive.value = null; sending.value = null; selected.value = null; delivery.value=null; presetOpen.value=false
  error.value = ''; feedback.value = ''
  void refresh()
}, { immediate: true })
</script>

<template>
  <AppShell>
    <PageHeader title="Template Studio" :description="instanceName || 'Modelos vinculados a esta instância.'">
      <button class="btn ghost" @click="router.push(`/instancias/${encodeURIComponent(id)}`)">Voltar à instância</button>
      <button class="btn ghost" :disabled="busy" @click="refresh">Atualizar</button>

      <button v-if="available" class="btn primary" :disabled="busy" @click="edit()">Novo modelo</button>
    </PageHeader>
    <div v-if="error && !editor && !archive && !sending" class="alert error" role="alert">{{ error }}</div>
    <div v-if="feedback" class="alert success" role="status">{{ feedback }}</div>
    <div v-if="available" class="studio-tabs" role="tablist" aria-label="Catálogo de modelos">
      <button type="button" role="tab" :aria-selected="!presetOpen" :class="{active:!presetOpen}" aria-controls="studio-local-catalogue" @click="presetOpen=false">Meus modelos <span>{{ records.length }}</span></button>
      <button type="button" role="tab" :aria-selected="presetOpen" :class="{active:presetOpen}" aria-controls="studio-preset-library" @click="presetOpen=true">Biblioteca de modelos <span>{{ presets.length }}</span></button>
    </div>
    <div v-if="available && !presetOpen" id="studio-local-catalogue" role="tabpanel">
    <PanelCard title="Catálogo desta instância" description="Modelos locais disponíveis para esta integração.">
      <div class="catalog-tools"><div class="catalog-search"><AppIcon name="search" :size="16"/><input v-model="search" type="search" placeholder="Buscar por nome ou idioma" aria-label="Buscar modelos" /></div><select class="select" v-model="statusFilter" aria-label="Filtrar situação"><option value="all">Todos os estados</option><option value="enabled">Disponíveis</option><option value="disabled">Desabilitados</option></select><small class="muted">{{ filtered.length }} de {{ records.length }} modelos</small></div>
      <EmptyState v-if="!filtered.length && !busy" icon="list" :title="records.length?'Nenhum modelo encontrado':'Nenhum modelo cadastrado'" :description="records.length?'Altere os filtros para encontrar outros modelos.':'Crie um modelo personalizado ou use a biblioteca para começar.'"><button v-if="!records.length" class="btn primary" @click="edit()">Novo modelo</button><button v-if="!records.length" class="btn ghost" @click="presetOpen=true">Explorar biblioteca ({{ presets.length }})</button></EmptyState>
      <div v-if="busy && !records.length" class="muted catalogue-loading" role="status">Carregando modelos…</div>
      <div v-if="filtered.length" class="catalog-scroll">
        <table class="catalog-table">
          <thead><tr><th>Modelo</th><th>Idioma / versão</th><th>Situação</th><th>Ações</th></tr></thead>
          <tbody>
            <tr v-for="item in filtered" :key="item.id">
              <td><strong>{{ item.name }}</strong><p>{{ item.components.find(c => c.type === 'BODY')?.text }}</p><small v-if="item.category === 'AUTHENTICATION'">Autenticação local</small><small v-else-if="item.execution === 'native_media'">Modelo com mídia</small><small v-else-if="item.execution === 'native_interactive'">Modelo interativo</small></td>
              <td><span class="mobile-label">Idioma / versão</span>{{ item.language }}<br /><small>v{{ item.version }}</small></td><td><StatusPill :status="item.enabled?'ok':'attention'" :label="item.enabled?'Disponível':'Desabilitado'"/></td>
              <td><div class="catalog-actions"><button v-if="item.enabled" class="btn primary" :disabled="busy" @click="openSend(item)"><AppIcon name="arrow" :size="14"/>Enviar</button><button class="btn ghost" :disabled="busy" @click="edit(item)">Editar</button><details class="row-more"><summary aria-label="Mais ações">Mais ações</summary><div class="row-menu"><button class="btn ghost" :disabled="busy" @click="duplicate(item)">Duplicar</button><button class="btn ghost" :disabled="busy" @click="toggle(item)">{{ item.enabled ? 'Desabilitar' : 'Habilitar' }}</button><button class="btn danger" :disabled="busy" @click="archive = item; error = ''">Arquivar</button></div></details></div></td>
            </tr>

          </tbody>
        </table>
      </div>
      <small class="catalog-note muted">Catálogo local. A disponibilidade não equivale à aprovação oficial Meta.</small>
    </PanelCard></div>
    <div v-else-if="instance && !available" class="alert">Modelos indisponíveis para esta integração.</div>

    <AppModal :open="editor" :title="selected ? 'Editar modelo' : 'Novo modelo'" :dismissible="!busy" wide @close="editor = false">
      <form id="template-editor-form" class="template-form studio-grid" @submit.prevent="save"><section class="studio-fields">
        <div v-if="error" class="alert error" role="alert">{{ error }}</div>
        <div class="field-grid two"><label class="field">Nome<input v-model="name" required pattern="[a-z][a-z0-9_]{0,63}" maxlength="64" :disabled="Boolean(selected) || busy" placeholder="confirmacao_atendimento" /></label>
        <label class="field">Idioma<input v-model="language" required maxlength="16" :disabled="Boolean(selected) || busy" placeholder="pt_BR" /></label></div>
        <label v-if="!otpMode">Tipo de cabeçalho<select class="select" v-model="headerFormat" :disabled="busy"><option value="NONE">Sem cabeçalho</option><option value="TEXT">Texto</option><option value="IMAGE">Imagem</option><option value="VIDEO">Vídeo</option><option value="DOCUMENT">Documento</option></select></label>
        <label v-if="!otpMode && headerFormat === 'TEXT'">Texto do cabeçalho<input v-model="header" maxlength="60" :disabled="busy" /></label>
        <p v-else-if="!otpMode && headerFormat !== 'NONE'">A mídia é informada no envio pela API REST ou Cloud interna, por link ou ID local da instância.</p>
        <label>Mensagem<textarea ref="bodyInput" v-model="body" rows="5" :required="!otpMode" maxlength="4096" :disabled="busy" /></label>
        <div class="studio-inline"><small>{{ characterCount(body) }}/4096 caracteres</small><button type="button" class="btn ghost" :disabled="busy || otpMode || !!bodyVars.error || bodyVars.count>=20" @click="insertVariable">Inserir variável</button></div><p v-pre>Variáveis do corpo: {{1}}, {{2}} etc. Cabeçalho de texto e rodapé são fixos.</p>
        <label v-if="!otpMode">Rodapé opcional<input v-model="footer" maxlength="60" :disabled="busy" /></label>
        <div v-if="otpMode"><p>Autenticação local: um único botão de copiar código, sem cabeçalho. Deixe a mensagem vazia para português ou inglês, ou informe texto com o código na posição 1. O controle de validade é de responsabilidade do emissor.</p><label class="enabled-field"><input v-model="securityRecommendation" type="checkbox" :disabled="busy" /> Incluir aviso de segurança</label><label>Validade informativa em minutos (1–90)<input v-model.number="expirationMinutes" type="number" min="1" max="90" :disabled="busy" /></label></div>
        <fieldset class="button-editor">
          <legend>Botões opcionais</legend>
          <p>Até três respostas rápidas ou até dez ações. Não misture respostas rápidas com ações. Identificador da resposta, código de cópia e parte variável de URL são informados no envio.</p>
          <div v-for="(button, index) in buttons" :key="index" class="button-row">
            <label>Tipo<select class="select" v-model="button.type" :disabled="busy"><option value="QUICK_REPLY">Resposta rápida</option><option value="URL">Abrir link</option><option value="PHONE_NUMBER">Ligar</option><option value="COPY_CODE">Copiar código</option><option value="OTP">Autenticação (OTP, copiar)</option></select></label>
            <label>Texto<input v-model="button.text" required maxlength="25" :disabled="busy" /></label>
            <label v-if="button.type === 'URL'">URL<input v-model="button.url" required :disabled="busy" placeholder="https://exemplo.com.br/pedido" /></label>
            <p v-if="button.type === 'URL'" v-pre>Opcional: use {{1}} no final do caminho ou parâmetro da URL.</p>
            <label v-if="button.type === 'PHONE_NUMBER'">Telefone internacional<input v-model="button.phone_number" required pattern="[0-9]{8,15}" :disabled="busy" placeholder="5571999999999" /></label>
            <button type="button" class="btn ghost" :disabled="busy" @click="removeButton(index)">Remover botão</button>
          </div>
          <button type="button" class="btn ghost"  :disabled="busy || otpMode || buttons.length >= 10" @click="addButton">Adicionar botão</button>
        </fieldset>
        <label class="enabled-field"><input v-model="enabled" type="checkbox" :disabled="busy" /> Disponível para envio</label>
        <ul v-if="validation.length" class="studio-validation"><li v-for="problem in validation" :key="problem">{{ problem }}</li></ul>

        </section>
        <aside class="studio-preview"><strong>Prévia da mensagem</strong>
          <p>Amostras somente na tela; não são salvas nem enviadas.</p>
          <label v-for="n in (otpMode?1:bodyVars.count)" :key="n">Variável {{ n }} — amostra<input v-model="examples[n-1]" maxlength="1024" :placeholder="'Exemplo '+n" /></label>
          <article class="chat-preview">
            <div v-if="!otpMode && headerFormat==='TEXT'" class="chat-header">{{ header }}</div>
            <div v-else-if="!otpMode && headerFormat!=='NONE'" class="chat-media">{{ {NONE:'',TEXT:'Texto',IMAGE:'Imagem',VIDEO:'Vídeo',DOCUMENT:'Documento'}[headerFormat] }} — mídia definida no envio</div>
            <div class="chat-body">{{ previewBody || 'Escreva a mensagem para visualizar.' }}</div>
            <small v-if="previewFooter">{{ previewFooter }}</small>
            <div class="preview-buttons"><span v-for="(button, index) in buttons" :key="index">{{ button.text || 'Botão' }}</span></div>
          </article>
        </aside>
      </form>
      <template #footer><button class="btn ghost" :disabled="busy" @click="editor=false">Cancelar</button><button form="template-editor-form" class="btn primary" :disabled="busy || validation.length>0" type="submit">{{ busy ? 'Salvando…' : 'Salvar modelo' }}</button></template>
    </AppModal>
    <PanelCard v-if="available && !presetOpen" title="Interações locais" description="Respostas e listas disponíveis na Cloud interna."><details class="studio-info"><summary>Como funcionam as interações</summary>
      <p>Use modelos de resposta rápida e listas na Cloud interna para receber escolhas pelo webhook. Cada resposta de botão informa seu identificador; um sistema integrado pode decidir o próximo passo. Formulários oficiais de múltiplas telas do WhatsApp não fazem parte desta integração local.</p>
      <p>As listas usam mensagens interativas na Cloud interna. Os modelos deste catálogo usam os botões configurados acima.</p>
    </details></PanelCard>
    <AppModal :open="Boolean(sending)" title="Enviar modelo local" :dismissible="!busy" @close="sending = null">
      <form id="template-send-form" class="template-form" @submit.prevent="submitSend">
        <div v-if="error" class="alert error" role="alert">{{ error }}</div>
        <p>{{ sending?.name }} · {{ sending?.language }} · versão {{ sending?.version }}</p>
        <label>Destinatário (DDI + DDD + número)<input v-model="recipient" required :disabled="busy" placeholder="5511999999999" /></label>
        <template v-if="delivery">
          <label v-if="sendOTP">Código de autenticação<input v-model="delivery.otp" maxlength="15" autocomplete="off" :disabled="busy" /></label>
          <template v-else>
            <label v-for="(_,index) in delivery.body" :key="index">Variável do corpo {{ index+1 }}<input v-model="delivery.body[index]" maxlength="1024" :disabled="busy" /></label>
            <fieldset v-if="['IMAGE','VIDEO','DOCUMENT'].includes(sendHeader?.format || '')" class="button-editor"><legend>Mídia do cabeçalho</legend>
              <label>Origem<select class="select" v-model="delivery.mediaSource" :disabled="busy"><option value="link">URL HTTP(S)</option><option value="id">ID local de mídia</option></select></label>
              <label>Link ou identificador<input v-model="delivery.media" :disabled="busy" maxlength="4096" /></label>
              <label>Nome do arquivo (opcional)<input v-model="delivery.filename" maxlength="255" :disabled="busy" /></label>
              <label>Tipo MIME (opcional)<input v-model="delivery.mime" maxlength="127" :disabled="busy" /></label>
              <small>A origem será resolvida pela API no envio, não pela prévia.</small>
            </fieldset>
            <template v-for="(button,index) in sendButtons" :key="index">
              <label v-if="deliveryField(button)">{{ button.text }} — {{ deliveryField(button) }}<input v-model="delivery.buttons[index]" :disabled="busy" :maxlength="button.type==='URL'?1024:256" /></label>
            </template>
          </template>
          <pre class="template-preview">{{ sendPreview }}</pre>
          <details><summary>Argumentos avançados (JSON)</summary><button type="button" class="btn ghost" :disabled="busy" @click="switchArgumentMode(); manualJSON=!manualJSON">{{ manualJSON ? 'Voltar ao envio guiado' : 'Editar JSON' }}</button><textarea v-if="manualJSON" v-model="argumentsJSON" rows="6" :disabled="busy" /><small v-else>O Studio monta os argumentos conforme o modelo.</small></details>
          <ul v-if="!manualJSON && sendCompiled.errors.length" class="studio-validation"><li v-for="problem in sendCompiled.errors" :key="problem">{{ problem }}</li></ul>
        </template>
        <label class="enabled-field confirmation-field"><input v-model="sendConfirmed" type="checkbox" :disabled="busy" /> Confirmo o envio desta mensagem ao destinatário informado.</label>
      </form>
      <template #footer><button class="btn ghost" :disabled="busy" @click="sending=null">Cancelar</button><button form="template-send-form" type="submit" class="btn primary" :disabled="busy || !sendConfirmed || !recipient.trim() || (!manualJSON && sendCompiled.errors.length>0)">{{ busy ? 'Enviando…' : 'Enviar mensagem' }}</button></template>
    </AppModal>
    <div v-if="available && presetOpen" id="studio-preset-library" role="tabpanel"><PanelCard title="Biblioteca de modelos" description="Modelos em português, organizados por finalidade.">
      <div class="library-intro"><span><strong>{{ presets.filter(p=>supportedPresets.has(p.kind)).length }} modelos reutilizáveis</strong><small>Use como rascunho para a instância.</small></span><span><strong>{{ presets.filter(p=>!supportedPresets.has(p.kind)).length }} referências</strong><small>Somente consulta, sem execução local.</small></span></div>
      <div class="catalog-tools library-tools"><input v-model="presetSearch" placeholder="Buscar assunto" aria-label="Buscar biblioteca" /><select class="select" v-model="presetCategory" aria-label="Categoria"><option value="ALL">Todas</option><option value="MARKETING">Marketing</option><option value="UTILITY">Utilidade</option><option value="AUTHENTICATION">Autenticação</option></select><small class="muted">{{ filteredPresets.length }} modelos</small></div>
      <EmptyState v-if="!filteredPresets.length" icon="list" title="Nenhum resultado" description="Altere a busca ou a categoria."/>
      <div class="preset-grid preset-library-grid"><article v-for="preset in filteredPresets" :key="preset.key" class="preset-card">
        <strong>{{ preset.title }}</strong><small>{{ categoryLabel(preset.category) }} · {{ presetKindLabel(preset.kind) }}</small><p>{{ preset.body || 'Modelo de autenticação' }}</p>
        <button v-if="supportedPresets.has(preset.kind)" class="btn ghost" @click="usePreset(preset)">Reutilizar modelo</button><StatusPill v-else status="attention" label="Somente referência"/>
      </article></div>
      <details><summary>Famílias e recursos do contrato de referência</summary><div class="preset-grid"><article v-for="capability in capabilities" :key="capability.id" class="preset-card"><strong>{{ capability.id }}</strong><small>{{ capability.components.join(', ') }} {{ capability.buttons.join(', ') }}</small><p>{{ supportedCapabilities.has(capability.id) ? 'Suportado no catálogo local' : 'Referência — não executável neste catálogo local' }}</p></article></div></details>
      <details><summary>Superfície histórica de referência (sem execução automática)</summary>
        <h4>Famílias</h4><p>{{ referenceSurface.families.join(' · ') }}</p>
        <h4>Tipos de botão</h4><p>{{ referenceSurface.buttons.join(' · ') }}</p><small>O editor local aceita somente QUICK_REPLY, URL, PHONE_NUMBER, COPY_CODE e OTP COPY_CODE.</small>
        <h4>Formatos de execução relacionados</h4><p>{{ referenceSurface.runtimeFormats.join(' · ') }}</p><small>Referência do catálogo histórico; não são declarados como operações do Template Studio local.</small>
        <h4>Definições de exemplo</h4><ul><li v-for="example in referenceSurface.examples" :key="example.name">{{ example.name }} — {{ example.category }} — {{ example.components.map(c=>c.type+(c.format?':'+c.format:'')).join(', ') }}</li></ul>
      </details>
    <small class="catalog-note muted">A biblioteca não concede aprovação oficial nem realiza envios automáticos.</small></PanelCard></div>
    <AppModal :open="Boolean(archive)" title="Arquivar modelo" :dismissible="!busy" @close="archive = null">
      <div v-if="error" class="alert error" role="alert">{{ error }}</div>
      <p>Arquivar <strong>{{ archive?.name }}</strong>? Novos envios serão bloqueados e o modelo sairá do catálogo. O nome e o idioma ficam reservados; a sincronização não recria o cadastro.</p>
      <template #footer><button class="btn ghost" :disabled="busy" @click="archive = null">Cancelar</button><button class="btn danger" :disabled="busy" @click="confirmArchive">Arquivar</button></template>
    </AppModal>
  </AppShell>
</template>

<style scoped>
.catalog-tools { padding: 1rem; }
.catalog-scroll { overflow-x: auto; }
.catalog-table { width: 100%; border-collapse: collapse; text-align: left; }
.catalog-table th, .catalog-table td { padding: 1rem; vertical-align: top; border-bottom: 1px solid var(--border); }
.catalog-table p { max-width: 32rem; white-space: pre-wrap; overflow-wrap: anywhere; margin-top: .4rem; }
.catalog-actions { display: flex; gap: .5rem; flex-wrap: wrap; }
.template-form { display: grid; gap: 1rem; }
.template-form label { display: grid; gap: .4rem; }
.template-form .enabled-field { display: flex; align-items: center; }
.template-form .enabled-field input { width: auto; }
.template-preview { white-space: pre-wrap; overflow-wrap: anywhere; font-family: inherit; padding: 1rem; border: 1px solid var(--border); border-radius: .5rem; }
.button-editor { display: grid; gap: .75rem; border: 1px solid var(--border); padding: .75rem; border-radius: .5rem; }
.button-row { display: grid; gap: .5rem; }
.preview-buttons { display: flex; flex-wrap: wrap; gap: .5rem; }
.preview-buttons span { padding: .4rem .8rem; border: 1px solid var(--border); border-radius: .4rem; }
 .studio-grid { grid-template-columns: minmax(0,1.35fr) minmax(230px,1fr); align-items:start; }
.studio-fields,.studio-preview { display:grid;gap:.85rem;min-width:0; }
.studio-inline {display:flex;align-items:center;gap:.7rem;flex-wrap:wrap;}
.studio-preview {position:sticky;top:0; padding:1rem;border-radius:.6rem;background:var(--surface-2);border:1px solid var(--border);}
.chat-preview {display:grid;gap: .75rem; padding:1rem;background:var(--surface);border:1px solid var(--border);border-radius:.7rem;box-shadow:var(--shadow);}
.chat-header {font-weight:700;}
.chat-media {padding:2rem .75rem;text-align:center;border-radius:.5rem;background:var(--surface-3);color:var(--muted);}
.chat-body {white-space:pre-wrap;overflow-wrap:anywhere;}
.preview-buttons {display:grid;grid-template-columns:1fr;}
.preview-buttons span {text-align:center;color:var(--primary);}
.studio-validation {padding:.65rem 1rem .65rem 2rem;color:var(--danger);white-space:normal;}
.preset-grid {display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:.7rem;margin:.8rem 0;}
.preset-card {display:grid;gap:.45rem;border:1px solid var(--border);padding:.8rem;border-radius:.5rem;overflow-wrap:anywhere;}
.preset-card p {white-space:pre-wrap;}
@media(max-width:680px){.studio-grid{grid-template-columns:1fr}.studio-preview{position:static}}
</style>
<style scoped>
.catalog-tools{display:flex;align-items:center;gap:12px;flex-wrap:wrap;padding:0 0 14px}
.catalog-search{display:flex;align-items:center;gap:8px;border:1px solid var(--border);border-radius:9px;background:var(--surface);color:var(--muted);padding:0 12px;flex:1 1 260px;max-width:470px;min-width:0}
.catalog-search input{border:0;background:transparent;outline:0;box-shadow:none;width:100%;min-width:0;padding-left:0}
.catalog-search:focus-within{outline:2px solid var(--primary)}
.catalog-tools select{width:auto;min-width:150px;flex:0 1 auto}
.catalog-tools>small{margin-left:auto;white-space:nowrap}
.catalog-scroll{overflow:visible}
.catalog-table{table-layout:fixed;font-size:13px}
.catalog-table th{background:var(--surface-2);font-size:11px;text-transform:uppercase;color:var(--muted);letter-spacing:.03em}
.catalog-table th,.catalog-table td{padding:12px;vertical-align:middle;overflow-wrap:anywhere}
.catalog-table th:first-child{width:41%}.catalog-table th:nth-child(2){width:15%}.catalog-table th:nth-child(3){width:16%}.catalog-table th:last-child{width:28%}
.catalog-table td p{display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden;line-height:1.45;margin:4px 0;color:var(--muted)}
.catalog-table small{color:var(--muted)}
.catalog-actions{justify-content:flex-end;align-items:center;gap:5px;flex-wrap:wrap}
.catalog-actions .btn,.row-more summary{padding:5px 9px;height:34px;min-height:34px;font-size:11px;white-space:nowrap}
.row-more{position:relative}
.row-more summary{display:flex;align-items:center;cursor:pointer;border:1px solid var(--border);border-radius:8px;color:var(--text);background:var(--surface);list-style:none}
.row-more summary::after{content:'⌄';margin-left:7px}
.row-menu{display:grid;gap:4px;position:absolute;z-index:5;right:0;top:calc(100% + 4px);min-width:132px;background:var(--surface);border:1px solid var(--border);padding:6px;border-radius:8px;box-shadow:var(--shadow)}
.row-menu button{justify-content:flex-start}
.catalog-note{display:block;margin-top:13px}
.catalogue-loading{padding:20px 0;text-align:center}
.mobile-label{display:none}
.panel-card:has(.studio-info){margin-top:15px}
.studio-info summary,.template-form details summary{cursor:pointer;font-weight:600;color:var(--primary)}
.studio-info p{margin:8px 0;line-height:1.5}
.template-form{gap:12px;min-width:0}
.template-form label{font-size:12px;font-weight:600;min-width:0}
.template-form input:not([type=checkbox]),.template-form select,.template-form textarea{width:100%;min-width:0;font-weight:400}
.template-form .enabled-field{display:flex;gap:8px;align-items:center;font-weight:500}
.template-form .enabled-field input{width:16px;min-height:16px;height:16px;flex:0 0 16px}
.confirmation-field{background:var(--primary-soft);padding:11px;border:1px solid var(--border);border-radius:9px}
.template-form p,.studio-preview p,.button-editor p{font-size:12px;color:var(--muted);line-height:1.45;margin:0}
.button-editor{min-width:0;gap:12px;padding:12px}
.button-editor legend{font-size:13px;font-weight:600;padding:0 5px}
.button-row{border-bottom:1px solid var(--border);padding-bottom:10px}
.studio-fields>.field-grid{min-width:0}
.studio-preview{min-width:0;top:0}
.studio-validation{background:var(--surface-2);border-radius:8px;font-size:12px}
.library-tools{padding:12px 0}.library-tools>input{flex:1 1 220px;min-width:0}
.preset-grid{grid-template-columns:repeat(2,minmax(0,1fr))}
.preset-card{min-width:0;font-size:12px;align-content:start}
.preset-card p{margin:0;color:var(--muted);display:-webkit-box;-webkit-line-clamp:4;-webkit-box-orient:vertical;overflow:hidden}
.preset-card .btn{justify-self:start}
@media(max-width:950px){.catalog-table th:first-child{width:33%}.catalog-table th:nth-child(2){width:15%}.catalog-table th:nth-child(3){width:17%}.catalog-table th:last-child{width:35%}}
@media(max-width:760px){.catalog-tools select,.catalog-search{max-width:none;flex:1 1 100%;width:100%}.catalog-tools>small{margin-left:0}.catalog-table,.catalog-table tbody,.catalog-table tr,.catalog-table td{display:block;width:100%}.catalog-table thead{display:none}.catalog-table tr{display:grid;grid-template-columns:minmax(0,1fr) auto;gap:8px;border:1px solid var(--border);border-radius:10px;padding:12px;margin:9px 0}.catalog-table td{padding:0;border:0}.catalog-table td:first-child,.catalog-table td:last-child{grid-column:1/-1}.mobile-label{display:block;font-size:10px;color:var(--muted)}.catalog-actions{justify-content:flex-start}.row-menu{right:auto;left:0}.studio-grid,.preset-grid{grid-template-columns:minmax(0,1fr)}.studio-preview{position:static}.library-tools>input{flex:1 1 100%}}
</style>

<style scoped>
.studio-tabs{display:flex;gap:7px;align-items:center;margin-bottom:14px;border-bottom:1px solid var(--border);flex-wrap:wrap}
.studio-tabs button{background:none;border:0;border-bottom:2px solid transparent;padding:11px 14px;color:var(--muted);font-weight:600;font-size:13px}
.studio-tabs button.active{color:var(--primary);border-bottom-color:var(--primary)}
.studio-tabs button span{font-size:11px;padding:2px 6px;margin-left:4px;border-radius:10px;background:var(--surface-2)}
.library-intro{display:flex;gap:10px;margin:0 0 4px;flex-wrap:wrap}
.library-intro>span{display:flex;flex-direction:column;gap:2px;border-radius:8px;border:1px solid var(--border);padding:10px 13px;flex:1 1 180px}
.library-intro small{color:var(--muted)}
.preset-library-grid{grid-template-columns:repeat(3,minmax(0,1fr))}
.preset-library-grid .preset-card{align-content:stretch;grid-template-rows:auto auto minmax(2em,1fr) auto}
@media(max-width:1100px){.preset-library-grid{grid-template-columns:repeat(2,minmax(0,1fr))}}
@media(max-width:760px){.preset-library-grid{grid-template-columns:minmax(0,1fr)}.studio-tabs button{flex:1 1 auto;padding:10px 6px}}
</style>
