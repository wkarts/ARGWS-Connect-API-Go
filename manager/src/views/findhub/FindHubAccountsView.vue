<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import FindHubShell from '@/layouts/FindHubShell.vue'
import FindHubInstanceCard from '@/components/FindHubInstanceCard.vue'
import PageHeader from '@/components/PageHeader.vue'
import AppModal from '@/components/AppModal.vue'
import EmptyState from '@/components/EmptyState.vue'
import { connect } from '@/services/connect'
import { friendlyError } from '@/services/errors'
import { officialFindHubUrl } from '@/services/findhub-native-state'
import { featureEnabled, runtime } from '@/config/runtime'
import { normalizeNativeEmail, nativeEnrollmentSecure } from '@/services/findhub-native-enrollment'
import { isFindHub, findHubPath, FINDHUB_PROVIDER } from '@/services/findhub-channel'
import type { ConnectionItem } from '@/types/domain'
const router = useRouter()
const items = ref<ConnectionItem[]>([]), loading = ref(true), busy = ref(false), error = ref(''), open = ref(false), name = ref(''), email = ref('')
const search=ref(''), loadRevision=ref(0), creationError=ref('')
const filtered=computed(()=>items.value.filter(item=>item.name.toLowerCase().includes(search.value.trim().toLowerCase())))
const nativeEnabled = featureEnabled('findhubNative',false)
const externalEnabled = featureEnabled('findhubExternal',!nativeEnabled && featureEnabled('findhub',true))
const mode = ref<'native'|'external'>(nativeEnabled ? 'native' : 'external')
const secure = nativeEnrollmentSecure(window.location.href,runtime.apiBaseUrl)
const canCreate = computed(() => !busy.value && Boolean(name.value.trim()) && (mode.value === 'native' ? nativeEnabled && secure && Boolean(normalizeNativeEmail(email.value)) : externalEnabled))
function openCreate() {
  name.value=''; email.value=''; mode.value=nativeEnabled?'native':'external'; creationError.value=''; open.value=true
}
async function load() {
  loading.value = true; error.value = ''
  try { items.value = (await connect.connections()).filter(isFindHub); loadRevision.value++ }
  catch (e) { error.value = friendlyError(e) }
  finally { loading.value = false }
}
async function create() {
  if (!canCreate.value) return
  busy.value = true; creationError.value = ''
  try {
    const result = await connect.createConnection({
      instanceName: name.value.trim(), integration: FINDHUB_PROVIDER,
      ...(mode.value==='native' ? {findHubMode:'native',findHubEmail:normalizeNativeEmail(email.value)} : nativeEnabled ? {findHubMode:'external'} : {}),
    })
    open.value = false
    await router.push(findHubPath(String(result?.instance?.instanceId || name.value.trim())))
  } catch (e) { creationError.value = friendlyError(e) }
  finally { busy.value = false }
}
onMounted(load)
</script>
<template>
  <FindHubShell>
    <PageHeader title="Google Find Hub" description="Instâncias e catálogos autorizados. A localização pessoal é consultável no Find Hub oficial.">
      <button class="btn ghost" :disabled="loading" @click="load">Atualizar</button>
      <a class="btn ghost" :href="officialFindHubUrl" target="_blank" rel="noopener noreferrer" referrerpolicy="no-referrer">Abrir Find Hub oficial</a>
      <button class="btn primary" @click="openCreate">Adicionar conta</button>
    </PageHeader>
    <div v-if="error" class="alert error">{{ error }}</div>
    <div v-if="loading" class="cards-skeleton"></div>
    <EmptyState v-else-if="!items.length" icon="location" title="Nenhuma instância cadastrada" description="Crie uma instância local para utilizar um catálogo previamente autorizado. Criá-la não efetiva login no Google." />
    <template v-else>
      <div class="account-toolbar"><label class="field"><span>Buscar conta</span><input v-model="search" type="search" placeholder="Nome da conta"/></label><small class="muted">{{ filtered.length }} de {{ items.length }} contas</small></div>
      <EmptyState v-if="!filtered.length" icon="location" title="Nenhuma conta encontrada" description="Altere a busca para encontrar outra conta."/>
      <div v-else class="instance-grid"><FindHubInstanceCard v-for="item in filtered" :key="item.id+':'+loadRevision" :item="item" /></div>
    </template>
    <AppModal :open="open" title="Adicionar conta Google Find Hub" subtitle="Crie a instância e conclua o vínculo autorizado." :dismissible="!busy" @close="!busy && (open=false)">
      <form class="form-stack" @submit.prevent="create">
        <div v-if="creationError" class="alert error" role="alert">{{ creationError }}</div>
        <label class="field"><span>Nome da conta na Connect|API</span><input v-model="name" required maxlength="100" placeholder="Ex.: Dispositivos da equipe" /></label>
        <label v-if="nativeEnabled && externalEnabled" class="field"><span>Modo de operação</span><select v-model="mode" class="select"><option value="native">Catálogo nativo Go</option><option value="external">Serviço externo</option></select></label>
        <label v-if="mode==='native'" class="field"><span>E-mail da conta Google</span><input v-model="email" type="email" required maxlength="320" autocomplete="off" placeholder="conta@exemplo.com" :disabled="!secure"/><small>O e-mail será registrado na instância. Depois, conclua a autorização do catálogo.</small></label>
        <p v-if="mode==='native' && !secure" class="alert error">Abra o gerenciador por HTTPS na mesma origem ou por acesso local seguro.</p>
        <p>O modo nativo funciona no próprio Go, sem serviço extra; um adaptador externo somente é usado quando já configurado pelo administrador. Criar a instância não realiza autenticação Google nem ativa rastreamento.</p>
      </form>
      <template #footer><button class="btn ghost" :disabled="busy" @click="open=false">Cancelar</button><button class="btn primary" :disabled="!canCreate" @click="create">{{ busy ? 'Criando...' : 'Criar instância' }}</button></template>
    </AppModal>
  </FindHubShell>
</template>

<style scoped>.account-toolbar{display:flex;align-items:end;justify-content:space-between;gap:12px;margin-bottom:16px;flex-wrap:wrap}.account-toolbar .field{width:min(100%,360px)}@media(max-width:640px){.account-toolbar{align-items:stretch;flex-direction:column}.account-toolbar .field{width:100%}}</style>
