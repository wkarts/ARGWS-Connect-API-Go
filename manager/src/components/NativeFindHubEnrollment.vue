<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import PanelCard from '@/components/PanelCard.vue'
import { connect } from '@/services/connect'
import { runtime } from '@/config/runtime'
import { normalizeNativeEmail, nativeEnrollmentSecure, validNativeAndroidID, validNativeAccountToken, parseNativeEnrollmentChallenge, nativeCatalogueConfirmed, nativeEnrollmentFailure, type NativeEnrollmentChallenge } from '@/services/findhub-native-enrollment'

const props = defineProps<{ instanceId: string; initialEmail?: string; available: boolean; pending?: boolean; pendingUntil?: string }>()
const emit = defineEmits<{ updated: [] }>()
const email = ref(props.initialEmail || '')
const androidId = ref(''), accountToken = ref(''), authorized = ref(false)
const challenge = ref<NativeEnrollmentChallenge | null>(null)
const challengeEmail = ref('')
const busy = ref(false), feedback = ref(''), error = ref('')
const secure = nativeEnrollmentSecure(window.location.href, runtime.apiBaseUrl)
let generation = 0
let expiresTimer: ReturnType<typeof setTimeout> | undefined
function forget() {
  accountToken.value = ''; androidId.value = ''; authorized.value = false
  challenge.value = null; challengeEmail.value = ''
  if (expiresTimer !== undefined) clearTimeout(expiresTimer)
  expiresTimer = undefined
}
function invalidate() { generation++; forget(); busy.value = false }
function cancel() {
  invalidate(); error.value = ''
  feedback.value = 'Dados locais descartados. O desafio do servidor expira automaticamente; um novo desafio substitui o anterior.'
}
watch(() => props.instanceId, () => { invalidate(); email.value = props.initialEmail || ''; error.value = ''; feedback.value = '' })
watch(() => props.initialEmail, next => { if (!busy.value && !challenge.value) email.value = next || email.value })
watch(() => props.available, next => { if (!next && !busy.value) forget() })
onMounted(() => window.addEventListener('pagehide', invalidate))
onBeforeUnmount(() => { window.removeEventListener('pagehide', invalidate); invalidate() })

const canStart = computed(() => secure && props.available && !busy.value && Boolean(normalizeNativeEmail(email.value)))
const canImport = computed(() => secure && props.available && !busy.value && Boolean(challenge.value) &&
  validNativeAndroidID(androidId.value) && validNativeAccountToken(accountToken.value) && authorized.value)

async function start() {
  if (!canStart.value) return
  const current = ++generation
  const id = props.instanceId, normalized = normalizeNativeEmail(email.value)
  forget(); busy.value = true; error.value = ''; feedback.value = ''
  try {
    const result = await connect.findHubAuthStart(id, normalized)
    if (generation !== current || props.instanceId !== id) return
    const parsed = parseNativeEnrollmentChallenge(result)
    if (!parsed) { error.value = 'Resposta de autorização nativa não confirmada. Atualize o estado.'; emit('updated'); return }
    challenge.value = parsed; challengeEmail.value = normalized; email.value = normalized
    expiresTimer = setTimeout(() => {
      if (generation === current) { invalidate(); error.value = 'Desafio expirado. Inicie um novo vínculo.'; emit('updated') }
    }, Math.max(1, Date.parse(parsed.expiresAt) - Date.now()))
    feedback.value = 'Desafio iniciado. Informe apenas credenciais de conta previamente provisionadas por um fluxo autorizado.'
    emit('updated')
  } catch (e) {
    if (generation === current && props.instanceId === id) { error.value = nativeEnrollmentFailure(e); emit('updated') }
  } finally { if (generation === current) busy.value = false }
}

async function importAccount() {
  if (!canImport.value || !challenge.value) return
  if (Date.parse(challenge.value.expiresAt) <= Date.now()) {
    invalidate(); error.value = 'Desafio expirado. Inicie um novo vínculo.'; emit('updated'); return
  }
  const current = ++generation, id = props.instanceId
  const data = {
    sessionId: challenge.value.sessionId,
    bridgeToken: challenge.value.bridgeToken,
    email: challengeEmail.value,
    androidId: androidId.value,
    accountToken: accountToken.value,
    authorizedAccount: true,
  }
  // Clear form and one-use proof before sending; never retry automatically.
  forget(); busy.value = true; error.value = ''; feedback.value = ''
  try {
    const status = await connect.findHubImportCredentials(id, data)
    if (generation !== current || props.instanceId !== id) return
    if (nativeCatalogueConfirmed(status)) feedback.value = 'Conta autorizada e catálogo verificado pelo Google. Localização em tempo real ainda não está disponível neste modo.'
    else error.value = 'Vínculo ainda não confirmado. Atualize o estado da conta.'
    emit('updated')
  } catch (e) {
    if (generation === current && props.instanceId === id) { error.value = nativeEnrollmentFailure(e); emit('updated') }
  } finally {
    data.accountToken = ''; data.bridgeToken = ''; data.androidId = ''; data.sessionId = ''
    if (generation === current) busy.value = false
  }
}
</script>
<template>
  <PanelCard title="Vincular conta Google" description="Autorização do catálogo nativo com credencial previamente provisionada.">
    <div v-if="!secure" class="alert error" role="alert">Abra o gerenciador por HTTPS na mesma origem da API ou diretamente pelo endereço local seguro. Não informe credenciais nesta conexão.</div>
    <div v-if="error" class="alert error" role="alert">{{ error }}</div>
    <div v-if="feedback" class="alert" role="status">{{ feedback }}</div>
    <form v-if="secure" class="form-stack" @submit.prevent="challenge ? importAccount() : start()">
      <label class="field"><span>E-mail da conta Google</span><input v-model="email" type="email" maxlength="320" autocomplete="off" :disabled="busy || !!challenge" required placeholder="conta@exemplo.com"/></label>
      <p v-if="pending && !challenge && !busy" class="muted">Já existe um desafio no servidor<span v-if="pendingUntil">, válido até {{ new Date(pendingUntil).toLocaleTimeString('pt-BR') }}</span>. Inicie um novo para continuar nesta janela. O anterior deixará de valer.</p>
      <p v-if="!available && !busy" class="muted">A conta está vinculada ou há uma verificação em andamento. Atualize o estado antes de iniciar outra autorização.</p>
      <template v-if="challenge">
        <p class="muted">Desafio válido até {{ new Date(challenge.expiresAt).toLocaleTimeString('pt-BR') }}. Não compartilhe credenciais por mensagens.</p>
        <label class="field"><span>Android ID provisionado (decimal)</span><input v-model="androidId" inputmode="numeric" type="password" autocomplete="off" spellcheck="false" autocapitalize="none" maxlength="20" :disabled="busy" required/></label>
        <label class="field"><span>Credencial de conta autorizada (AAS)</span><input v-model="accountToken" type="password" autocomplete="new-password" spellcheck="false" autocapitalize="none" maxlength="16384" :disabled="busy" required/></label>
        <label class="field"><span><input v-model="authorized" type="checkbox" :disabled="busy" required/> Sou titular da conta ou tenho autorização expressa, e estas credenciais foram provisionadas por um fluxo autorizado.</span></label>
        <div class="toolbar"><button class="btn primary" :disabled="!canImport" type="submit">Verificar e vincular conta</button><button class="btn ghost" :disabled="busy" type="button" @click="cancel">Cancelar</button></div>
      </template>
      <template v-else><button class="btn primary" :disabled="!canStart" type="submit">{{ busy ? 'Verificando autorização…' : 'Iniciar vinculação' }}</button></template>
    </form>
    <p class="muted top-gap">Não informe senha Google, códigos de recuperação, cookies, chave de desbloqueio ou credencial de navegador. O gerenciador não gera a credencial AAS. Se você ainda não a possui por um fluxo autorizado, o catálogo continuará aguardando autorização. O login no Google Find Hub oficial, sozinho, não vincula esta instância.</p>
  </PanelCard>
</template>
