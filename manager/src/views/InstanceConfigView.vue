<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AppShell from '@/layouts/AppShell.vue'
import PageHeader from '@/components/PageHeader.vue'
import PanelCard from '@/components/PanelCard.vue'
import AppIcon from '@/components/AppIcon.vue'
import { connect } from '@/services/connect'
import { eventOptions, instanceConfigDefinitions } from '@/services/integration-definitions'
import { friendlyError } from '@/services/errors'
import { MAX_WEBHOOKS, clampWebhookTab, webhookTabAfterRemoval, webhookTabOnKey, webhookTabLabel, parseWebhookHeaders } from '@/services/webhook-tabs'
import { featureEnabled } from '@/config/runtime'
import type { InstanceConfigKey } from '@/types/domain'

const route = useRoute()
const router = useRouter()
const instanceId = String(route.params.id)
const instance = ref<any>(null)
const selected = ref<InstanceConfigKey>('settings')
const value = ref<Record<string, any>>({})
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const feedback = ref('')
const headersText = ref('{}')
const targetHeaders = ref<string[]>([])
const phoneNumbersText = ref('')
const targetPhoneNumbers = ref<string[]>([])
const parsePhoneNumbers = (raw:string) => raw.split(/\r?\n|,/).map(v=>v.trim()).filter(Boolean)
const ignoreText = ref('')
const webhookTab = ref(0)
const webhookTabList = ref<HTMLElement | null>(null)
const activeTargetIndex = computed(() => webhookTab.value - 1)
const activeTarget = computed(() => value.value.additionalTargets?.[activeTargetIndex.value])
const webhookTabs = computed(() => [value.value, ...(value.value.additionalTargets || [])])
const invalidWebhookTab = computed(() => {
  if (selected.value !== 'webhook') return null
  return webhookTabs.value.findIndex(target => target.enabled && !validWebhookUrl(target.url))
})

const keys = computed(() => (Object.keys(instanceConfigDefinitions) as InstanceConfigKey[])
  .filter((key) => !['pusher', 'sqs'].includes(key) || featureEnabled(key, false)))
const selectedDefinition = computed(() => instanceConfigDefinitions[selected.value])
const isEvent = computed(() => ['webhook','websocket','rabbitmq','sqs','pusher'].includes(selected.value))
const missingRequirement = computed(() => {
  const v = value.value || {}
  if (selected.value === 'webhook') {
    const index = invalidWebhookTab.value
    if (index !== null && index >= 0) return `Informe uma URL HTTP ou HTTPS válida para o Webhook ${index + 1}.`
  }
  if (selected.value === 'proxy' && (!String(v.host || '').trim() || !String(v.port || '').trim() || !String(v.protocol || '').trim())) return 'Informe servidor, porta e protocolo antes de salvar o Proxy.'
  if (selected.value === 'pusher' && (!String(v.appId || '').trim() || !String(v.key || '').trim() || !String(v.secret || '').trim() || !String(v.cluster || '').trim())) return 'Informe App ID, chave, segredo e cluster antes de salvar o Pusher.'
  if (selected.value === 'connecthub' && v.enabled && (!validWebhookUrl(v.url) || !String(v.accountId || '').trim() || (!String(v.token || '').trim() && !v.tokenConfigured) || (!v.webhookSecretConfigured && String(v.webhookSecret || '').length < 16))) return 'Informe URL, ID da conta, token e segredo do webhook (mínimo 16 caracteres) do Connect HUB.'
  return ''
})

function defaults(key: InstanceConfigKey) {
  if (key === 'settings') return { rejectCall:false, groupsIgnore:true, alwaysOnline:false, readMessages:false, readStatus:false, syncFullHistory:false, msgCall:'', voipMaxConcurrentCalls:undefined, voipMaxConcurrentCallsLimit:4 }
  if (key === 'proxy') return { enabled:false, host:'', port:'', protocol:'http', username:'', password:'' }
  if (key === 'webhook') return { enabled:false, url:'', headers:{}, byEvents:false, base64:false, events:[], phoneNumbers:[], additionalTargets:[] }
  if (['websocket','rabbitmq','sqs'].includes(key)) return { enabled:false, events:[] }
  if (key === 'pusher') return { enabled:false, appId:'', key:'', secret:'', cluster:'', useTLS:true, events:[] }
  if (key === 'connecthub') return { enabled:false, url:'', accountId:'', token:'', webhookSecret:'', inboxId:'', nameInbox:'', signMsg:false, signDelimiter:'', reopenConversation:false, conversationPending:false, autoCreate:false, importContacts:false, mergeBrazilContacts:false, importMessages:false, daysLimitImportMessages:0, ignoreJids:[] }
  return {}
}

function normalizeLoaded(key: InstanceConfigKey, raw: any) {
  const data = raw?.[key] ?? raw ?? {}
  if (key === 'webhook') return {
    ...defaults(key), ...data,
    byEvents: data.webhookByEvents ?? data.byEvents ?? false,
    base64: data.webhookBase64 ?? data.base64 ?? false,
    additionalTargets: Array.isArray(data.additionalTargets) ? data.additionalTargets : [],
  }
  return { ...defaults(key), ...(data || {}) }
}

function validWebhookUrl(raw: unknown) {
  try { return ['http:', 'https:'].includes(new URL(String(raw || '')).protocol) }
  catch { return false }
}

async function chooseWebhookTab(index: number, focus = false) {
  webhookTab.value = clampWebhookTab(index, value.value.additionalTargets?.length || 0)
  await nextTick()
  const button = webhookTabList.value?.querySelector<HTMLElement>(`#webhook-tab-${webhookTab.value}`)
  button?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  if (focus) button?.focus({ preventScroll: true })
}

function navigateWebhookTab(event: KeyboardEvent) {
  const index = webhookTabOnKey(webhookTab.value, value.value.additionalTargets?.length || 0, event.key)
  if (index === null) return
  event.preventDefault()
  void chooseWebhookTab(index, true)
}

function addTarget() {
  if (!Array.isArray(value.value.additionalTargets)) value.value.additionalTargets = []
  if (value.value.additionalTargets.length >= MAX_WEBHOOKS - 1) return
  value.value.additionalTargets.push({ name:'', enabled:false, url:'', headers:{}, byEvents:false, events:value.value.events?.length ? [...value.value.events] : eventOptions.map(([key]) => key) })
  targetHeaders.value.push('{}')
  targetPhoneNumbers.value.push('')
  void chooseWebhookTab(value.value.additionalTargets.length, true)
}

function removeTarget(index: number) {
  value.value.additionalTargets.splice(index, 1)
  targetHeaders.value.splice(index, 1)
  targetPhoneNumbers.value.splice(index, 1)
  void chooseWebhookTab(webhookTabAfterRemoval(webhookTab.value, index + 1, value.value.additionalTargets.length), true)
}

function toggleTargetEvent(index: number, eventName: string) {
  const target = value.value.additionalTargets[index]
  const current = new Set(Array.isArray(target.events) ? target.events : [])
  if (current.has(eventName)) current.delete(eventName)
  else current.add(eventName)
  target.events = [...current]
}

async function load() {
  loading.value = true
  error.value = ''
  feedback.value = ''
  try {
    if (!instance.value) instance.value = await connect.connection(instanceId)
    value.value = normalizeLoaded(selected.value, await connect.loadInstanceConfig(instanceId, selected.value))
    if (selected.value === 'webhook') {
      headersText.value = JSON.stringify(value.value.headers || {}, null, 2)
      targetHeaders.value = value.value.additionalTargets.map((target: any) => JSON.stringify(target.headers || {}, null, 2))
      phoneNumbersText.value = (Array.isArray(value.value.phoneNumbers) ? value.value.phoneNumbers : []).join('\n')
      targetPhoneNumbers.value = value.value.additionalTargets.map((target:any)=>(Array.isArray(target.phoneNumbers) ? target.phoneNumbers : []).join('\n'))
      webhookTab.value = clampWebhookTab(webhookTab.value, value.value.additionalTargets.length)
    }
    if (selected.value === 'connecthub') ignoreText.value = Array.isArray(value.value.ignoreJids) ? value.value.ignoreJids.join('\n') : ''
  } catch (e) { error.value = friendlyError(e) }
  finally { loading.value = false }
}

async function choose(key: InstanceConfigKey) {
  if (selected.value === key || loading.value || saving.value) return
  selected.value = key
  if (key === 'webhook') webhookTab.value = 0
  await load()
}

function toggleEvent(eventName: string) {
  const current = new Set(Array.isArray(value.value.events) ? value.value.events : [])
  if (current.has(eventName)) current.delete(eventName)
  else current.add(eventName)
  value.value.events = [...current]
}

function selectAllEvents() { value.value.events = eventOptions.map(([key]) => key) }
function clearEvents() { value.value.events = [] }

async function save() {
  error.value = ''
  feedback.value = ''
  if (missingRequirement.value) {
    error.value = missingRequirement.value
    return
  }
  saving.value = true
  try {
    if (selected.value === 'webhook') {
      const parseAt = (raw: string, index: number) => {
        try { return parseWebhookHeaders(raw, index) }
        catch (e) { void chooseWebhookTab(index, true); throw e }
      }
      const headers = parseAt(headersText.value, 0)
      const additional = value.value.additionalTargets.map((target: any, index: number) => ({
        name:target.name, enabled:target.enabled, url:target.url.trim(), headers:parseAt(targetHeaders.value[index] || '{}', index + 1), byEvents:target.byEvents, events:target.events, phoneNumbers:parsePhoneNumbers(targetPhoneNumbers.value[index] || ''),
      }))
      value.value.headers = headers
      value.value.additionalTargets = additional
    }
    if (selected.value === 'connecthub') value.value.ignoreJids = ignoreText.value.split(/\r?\n|,/).map((entry) => entry.trim()).filter(Boolean)
    const payload: Record<string, any> = selected.value === 'webhook'
      ? { enabled:value.value.enabled, url:value.value.url, headers:value.value.headers, byEvents:value.value.byEvents, base64:value.value.base64, events:value.value.events, phoneNumbers:parsePhoneNumbers(phoneNumbersText.value), additionalTargets:value.value.additionalTargets }
      : { ...value.value }
    delete payload.voipMaxConcurrentCallsLimit
    if (selected.value === 'connecthub') {
      for (const key of ['tokenConfigured','webhookSecretConfigured','webhook_url','nativeWebhookConfigured']) delete payload[key]
    }
    if (selected.value === 'settings') {
      if (
        payload.voipMaxConcurrentCalls === '' ||
        payload.voipMaxConcurrentCalls === null ||
        payload.voipMaxConcurrentCalls === undefined
      ) {
        delete payload.voipMaxConcurrentCalls
      } else {
        payload.voipMaxConcurrentCalls = Number(payload.voipMaxConcurrentCalls)
      }
    }
    await connect.saveInstanceConfig(instanceId, selected.value, payload)
    await load()
    if (selected.value === 'webhook') await chooseWebhookTab(webhookTab.value)
    feedback.value = 'Configuração salva com sucesso.'
  } catch (e) { error.value = friendlyError(e) }
  finally { saving.value = false }
}

onMounted(load)
</script>

<template>
  <AppShell>
    <PageHeader title="Configurações da instância" :description="instance ? `${instance.name || instance.instanceName} · ${instance.providerLabel}` : 'Conexões, eventos e comportamento.'">
      <button class="btn ghost" @click="router.push(`/instancias/${encodeURIComponent(instanceId)}`)">Voltar</button>
      <button class="btn primary" :disabled="saving || loading || Boolean(missingRequirement)" @click="save"><AppIcon name="check" :size="16"/>{{ saving ? 'Salvando...' : 'Salvar' }}</button>
    </PageHeader>

    <div class="config-layout">
      <aside class="config-nav">
        <button v-for="key in keys" :key="key" :class="['config-nav-item', {active:selected===key}]" :disabled="loading || saving" @click="choose(key)">
          <span><AppIcon :name="key==='webhook' ? 'workflow' : key==='connecthub' ? 'chat' : key==='proxy' ? 'channels' : 'settings'" :size="17"/></span>
          <div><strong>{{ instanceConfigDefinitions[key].label }}</strong><small>{{ instanceConfigDefinitions[key].description }}</small></div>
        </button>
      </aside>

      <section class="config-workspace">
        <div v-if="feedback" class="alert success">{{ feedback }}</div>
        <div v-if="error" class="alert error">{{ error }}</div>
        <div v-if="loading" class="cards-skeleton"></div>

        <PanelCard v-else :title="selectedDefinition.label" :description="selectedDefinition.description">
          <div class="form-stack">
            <div v-if="missingRequirement" class="config-ready-note"><AppIcon name="warning" :size="17"/><span>{{ missingRequirement }} O recurso permanece disponível para configuração.</span><button v-if="invalidWebhookTab !== null && invalidWebhookTab >= 0 && webhookTab !== invalidWebhookTab" class="btn ghost compact" type="button" @click="chooseWebhookTab(invalidWebhookTab, true)">Abrir webhook</button></div>
            <template v-if="selected==='settings'">
              <label class="toggle-field"><input v-model="value.rejectCall" type="checkbox"/><span><strong>Rejeitar chamadas recebidas</strong><small>Quando ativado, chamadas recebidas são recusadas automaticamente.</small></span></label>
              <label class="field"><span>Mensagem ao rejeitar</span><input v-model="value.msgCall" placeholder="Mensagem opcional"/></label>
              <label class="field">
                <span>Chamadas simultâneas nesta instância</span>
                <input
                  v-model.number="value.voipMaxConcurrentCalls"
                  type="number"
                  min="1"
                  :max="value.voipMaxConcurrentCallsLimit || 4"
                  :placeholder="`Máximo ${value.voipMaxConcurrentCallsLimit || 4}`"
                />
                <small>Limite da instância. O máximo permitido pela instalação é {{ value.voipMaxConcurrentCallsLimit || 4 }}.</small>
              </label>
              <label class="toggle-field"><input v-model="value.groupsIgnore" type="checkbox"/><span><strong>Ignorar grupos</strong></span></label>
              <label class="toggle-field"><input v-model="value.alwaysOnline" type="checkbox"/><span><strong>Manter presença online</strong></span></label>
              <label class="toggle-field"><input v-model="value.readMessages" type="checkbox"/><span><strong>Marcar mensagens como lidas</strong></span></label>
              <label class="toggle-field"><input v-model="value.readStatus" type="checkbox"/><span><strong>Ler atualizações de Status</strong></span></label>
              <label class="toggle-field"><input v-model="value.syncFullHistory" type="checkbox"/><span><strong>Sincronizar histórico completo</strong></span></label>
            </template>

            <template v-else-if="selected==='proxy'">
              <label class="toggle-field"><input v-model="value.enabled" type="checkbox"/><span><strong>Usar proxy nesta instância</strong></span></label>
              <div class="field-grid two"><label class="field"><span>Servidor</span><input v-model="value.host"/></label><label class="field"><span>Porta</span><input v-model="value.port" inputmode="numeric"/></label></div>
              <div class="field-grid two"><label class="field"><span>Protocolo</span><select v-model="value.protocol" class="select"><option value="http">HTTP</option><option value="https">HTTPS</option><option value="socks5">SOCKS5</option></select></label><label class="field"><span>Usuário</span><input v-model="value.username"/></label></div>
              <label class="field"><span>Senha</span><input v-model="value.password" type="password" autocomplete="new-password"/></label>
            </template>

            <template v-else-if="selected==='webhook'">
              <div class="webhook-section-head">
                <div><strong>Destinos de webhook</strong><small>{{ webhookTabs.length }} de {{ MAX_WEBHOOKS }} · Cada destino tem sua URL, cabeçalhos, filtros e eventos.</small></div>
                <button class="btn primary compact" type="button" :disabled="webhookTabs.length >= MAX_WEBHOOKS || saving" @click="addTarget"><AppIcon name="plus" :size="15"/>Adicionar webhook</button>
              </div>
              <div ref="webhookTabList" class="webhook-tabs" role="tablist" aria-label="Destinos de webhook" @keydown="navigateWebhookTab">
                <button v-for="(target,index) in webhookTabs" :id="`webhook-tab-${index}`" :key="index" type="button" role="tab" :aria-selected="webhookTab===index" :tabindex="webhookTab===index ? 0 : -1" aria-controls="webhook-panel" :class="['webhook-tab', {active:webhookTab===index}]" :title="webhookTabLabel(index,target.name)" @click="chooseWebhookTab(index)">
                  <span :class="['webhook-tab-status', {enabled:target.enabled}]" :aria-label="target.enabled ? 'Ativo' : 'Inativo'"></span>
                  <span>{{ webhookTabLabel(index,target.name) }}</span>
                </button>
              </div>
              <label v-if="webhookTabs.length > 5" class="field webhook-jump"><span>Ir para webhook</span><select class="select" :value="webhookTab" @change="chooseWebhookTab(Number(($event.target as HTMLSelectElement).value))"><option v-for="(target,index) in webhookTabs" :key="index" :value="index">{{ webhookTabLabel(index,target.name) }}</option></select></label>
              <div id="webhook-panel" class="webhook-target-card" role="tabpanel" :aria-labelledby="`webhook-tab-${webhookTab}`">
                <template v-if="webhookTab===0">
                  <div class="webhook-section-head"><div><strong>Webhook 1 · Principal</strong><small>Destino principal do contrato original. Pode ser desativado sem afetar os adicionais.</small></div></div>
                  <label class="toggle-field"><input v-model="value.enabled" type="checkbox"/><span><strong>Ativar este webhook</strong><small>Você pode configurar a URL mesmo antes de ativar o envio.</small></span></label>
                  <label class="field"><span>URL</span><input v-model="value.url" type="url" placeholder="https://..."/></label>
                  <label class="toggle-field"><input v-model="value.byEvents" type="checkbox"/><span><strong>Adicionar evento à URL</strong><small>Use apenas quando o receptor possuir rotas como /messages-upsert.</small></span></label>
                  <label class="field"><span>Cabeçalhos adicionais</span><textarea v-model="headersText" rows="4" spellcheck="false"></textarea><small>Objeto JSON com os cabeçalhos enviados nas requisições.</small></label>
                  <label class="field"><span>Filtrar por números (opcional)</span><textarea v-model="phoneNumbersText" rows="3" placeholder="+5511999990000"></textarea><small>Um número internacional por linha ou vírgula. Vazio encaminha os eventos normalmente; preenchido limita a mensagens individuais desses números.</small></label>
                </template>
                <template v-else-if="activeTarget">
                  <div class="webhook-section-head"><div><strong>{{ webhookTabLabel(webhookTab,activeTarget.name) }}</strong><small>Configuração independente deste destino.</small></div><button class="btn ghost compact webhook-remove" type="button" :disabled="saving" @click="removeTarget(activeTargetIndex)">Remover webhook</button></div>
                  <label class="toggle-field"><input v-model="activeTarget.enabled" type="checkbox"/><span><strong>Ativar este webhook</strong></span></label>
                  <div class="field-grid two"><label class="field"><span>Nome</span><input v-model="activeTarget.name" maxlength="80" placeholder="Ex.: sistema alternativo"/></label><label class="field"><span>URL</span><input v-model="activeTarget.url" type="url" placeholder="https://..."/></label></div>
                  <label class="toggle-field"><input v-model="activeTarget.byEvents" type="checkbox"/><span><strong>Adicionar evento à URL deste destino</strong></span></label>
                  <label class="field"><span>Cabeçalhos adicionais</span><textarea v-model="targetHeaders[activeTargetIndex]" rows="4" spellcheck="false"></textarea><small>Objeto JSON com os cabeçalhos enviados nas requisições.</small></label>
                  <label class="field"><span>Filtrar por números (opcional)</span><textarea v-model="targetPhoneNumbers[activeTargetIndex]" rows="3" placeholder="+5511999990000"></textarea><small>Vazio: sem filtro. Um número por linha ou vírgula.</small></label>
                </template>
                <div class="webhook-target-events">
                  <div class="webhook-section-head"><div><strong>Eventos deste webhook</strong><small>Sem seleção significa todos os eventos quando ativo.</small></div><div class="page-actions"><button class="btn ghost compact" type="button" @click="webhookTab===0 ? selectAllEvents() : activeTarget.events = eventOptions.map(([key]) => key)">Selecionar todos</button><button class="btn ghost compact" type="button" @click="webhookTab===0 ? clearEvents() : activeTarget.events = []">Padrão (todos)</button></div></div>
                  <div class="event-grid"><label v-for="([eventName,label]) in eventOptions" :key="eventName" :class="['event-option', {active:((webhookTab===0 ? value.events : activeTarget?.events) || []).includes(eventName)}]"><input type="checkbox" :checked="((webhookTab===0 ? value.events : activeTarget?.events) || []).includes(eventName)" @change="webhookTab===0 ? toggleEvent(eventName) : toggleTargetEvent(activeTargetIndex,eventName)"/><span>{{ label }}</span></label></div>
                </div>
              </div>
              <label class="toggle-field"><input v-model="value.base64" type="checkbox"/><span><strong>Enviar mídia codificada</strong><small>Configuração comum a todos os webhooks desta instância.</small></span></label>
              <small class="webhook-save-note">As inclusões, remoções e alterações só são aplicadas ao clicar em Salvar. Cada destino recebe seus próprios eventos; o volume de entregas aumenta conforme os destinos ativos.</small>
            </template>

            <template v-else-if="selected==='pusher'">
              <label class="toggle-field"><input v-model="value.enabled" type="checkbox"/><span><strong>Ativar Pusher</strong></span></label>
              <div class="field-grid two"><label class="field"><span>App ID</span><input v-model="value.appId"/></label><label class="field"><span>Chave</span><input v-model="value.key"/></label></div>
              <div class="field-grid two"><label class="field"><span>Segredo</span><input v-model="value.secret" type="password"/></label><label class="field"><span>Cluster</span><input v-model="value.cluster"/></label></div>
              <label class="toggle-field"><input v-model="value.useTLS" type="checkbox"/><span><strong>Conexão segura</strong></span></label>
            </template>

            <template v-else-if="isEvent">
              <label class="toggle-field"><input v-model="value.enabled" type="checkbox"/><span><strong>Ativar {{ selectedDefinition.label }}</strong><small>Os eventos selecionados serão encaminhados quando a integração estiver ativa.</small></span></label>
            </template>

            <template v-else-if="selected==='connecthub'">
              <div class="notice"><strong>Connect HUB nativo</strong><p>Para o canal WhatsApp Connect|API no HUB, vincule esta instância pelo endereço da API e token da instância. A compatibilidade Graph interna e os webhooks nativos já estão disponíveis, sem integração externa Meta. Não habilite a ponte abaixo para o mesmo canal.</p><small>{{ value.nativeWebhookConfigured ? 'Webhook Graph interno configurado.' : 'Nenhum webhook Graph configurado nesta instância.' }}</small></div>
              <label class="toggle-field"><input v-model="value.enabled" type="checkbox"/><span><strong>Ativar ponte de caixa API do Connect HUB</strong><small>Use somente uma caixa API existente, com webhook autenticado por gateway autorizado.</small></span></label>
              <label class="field"><span>URL</span><input v-model="value.url" type="url" placeholder="https://..."/></label>
              <div class="field-grid two"><label class="field"><span>Account ID</span><input v-model="value.accountId"/></label><label class="field"><span>Token da conta</span><input v-model="value.token" type="password" :placeholder="value.tokenConfigured ? 'Configurado; deixe vazio para manter' : 'Token do HUB'"/></label></div>
              <div class="field-grid two"><label class="field"><span>ID da caixa API</span><input v-model="value.inboxId"/></label><label class="field"><span>Nome da caixa API (alternativo ao ID)</span><input v-model="value.nameInbox"/></label></div>
              <label class="field"><span>Segredo do webhook</span><input v-model="value.webhookSecret" type="password" :placeholder="value.webhookSecretConfigured ? 'Configurado; deixe vazio para manter' : 'Mínimo 16 caracteres'"/></label>
              <label v-if="value.webhook_url" class="field"><span>URL de retorno do webhook</span><input :value="value.webhook_url" readonly/></label>
              <div class="toggle-grid">
                <label class="toggle-field"><input v-model="value.signMsg" type="checkbox"/><span><strong>Assinar mensagens</strong></span></label>
                <label class="toggle-field"><input v-model="value.reopenConversation" type="checkbox"/><span><strong>Reabrir conversa</strong></span></label>
                <label class="toggle-field"><input v-model="value.conversationPending" type="checkbox"/><span><strong>Criar como pendente</strong></span></label>
              </div>
              <div class="field-grid two"><label class="field"><span>Delimitador da assinatura</span><input v-model="value.signDelimiter"/></label></div>
              <label class="field"><span>Contatos ignorados</span><textarea v-model="ignoreText" rows="5" placeholder="Um identificador por linha"></textarea></label>
            </template>

            <div v-if="isEvent && selected!=='webhook'" class="event-selector">
              <div class="event-selector-head"><div><strong>Eventos</strong><small>Sem seleção, todos os eventos são enviados quando ativo.</small></div><div class="page-actions"><button class="btn ghost compact" @click="selectAllEvents">Selecionar todos</button><button class="btn ghost compact" @click="clearEvents">Limpar</button></div></div>
              <div class="event-grid">
                <label v-for="([eventName,label]) in eventOptions" :key="eventName" :class="['event-option', {active:(value.events || []).includes(eventName)}]"><input type="checkbox" :checked="(value.events || []).includes(eventName)" @change="toggleEvent(eventName)"/><span>{{ label }}</span></label>
              </div>
            </div>
          </div>
        </PanelCard>
      </section>
    </div>
  </AppShell>
</template>

<style scoped>
.webhook-tabs{display:flex;gap:6px;overflow-x:auto;padding:4px 2px 8px;max-width:100%;min-width:0;border-bottom:1px solid var(--border);scrollbar-width:thin}
.webhook-tab{display:flex;align-items:center;gap:8px;flex:0 0 auto;max-width:240px;padding:10px 13px;background:var(--surface);color:var(--muted);border:1px solid var(--border);border-radius:9px 9px 3px 3px;cursor:pointer;font-weight:600;white-space:nowrap}
.webhook-tab span:last-child{overflow:hidden;text-overflow:ellipsis}
.webhook-tab.active{color:var(--primary);border-color:var(--primary);background:var(--surface);box-shadow:inset 0 -3px var(--primary)}
.webhook-tab:focus-visible{outline:2px solid var(--primary);outline-offset:2px}
.webhook-tab-status{width:8px;height:8px;border-radius:50%;background:var(--muted);flex:none}
.webhook-tab-status.enabled{background:#16a34a}
.webhook-jump{max-width:360px}
.webhook-remove{color:var(--danger,#b91c1c)}
.webhook-save-note{color:var(--muted);font-size:12px}
.config-workspace{min-width:0}
.webhook-section-head{display:flex;justify-content:space-between;align-items:center;gap:12px;flex-wrap:wrap}
.webhook-section-head>div{display:grid;gap:3px}
.webhook-section-head strong{font-size:14px}
.webhook-section-head small,.webhook-target-events>small{color:var(--muted);font-size:12px}
.webhook-target-card{display:grid;gap:14px;padding:18px;border:1px solid var(--border);border-radius:14px;background:var(--surface)}
.webhook-target-events{display:grid;gap:10px;padding-top:12px;border-top:1px solid var(--border)}
@media (max-width: 760px){.webhook-target-card{padding:12px}.webhook-target-card .field-grid.two,.webhook-target-card .event-grid{grid-template-columns:1fr}.webhook-section-head .page-actions{flex-wrap:wrap}}
</style>
