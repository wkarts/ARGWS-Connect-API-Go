<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import FindHubShell from '@/layouts/FindHubShell.vue'
import FindHubInstanceCard from '@/components/FindHubInstanceCard.vue'
import PageHeader from '@/components/PageHeader.vue'
import AppModal from '@/components/AppModal.vue'
import EmptyState from '@/components/EmptyState.vue'
import { connect } from '@/services/connect'
import { friendlyError } from '@/services/errors'
import { officialFindHubUrl } from '@/services/findhub-native-state'
import { isFindHub, findHubPath, FINDHUB_PROVIDER } from '@/services/findhub-channel'
import type { ConnectionItem } from '@/types/domain'
const router = useRouter()
const items = ref<ConnectionItem[]>([]), loading = ref(true), busy = ref(false), error = ref(''), open = ref(false), name = ref('')
async function load() {
  loading.value = true; error.value = ''
  try { items.value = (await connect.connections()).filter(isFindHub) }
  catch (e) { error.value = friendlyError(e) }
  finally { loading.value = false }
}
async function create() {
  if (busy.value || !name.value.trim()) return
  busy.value = true; error.value = ''
  try {
    const result = await connect.createConnection({ instanceName: name.value.trim(), integration: FINDHUB_PROVIDER })
    open.value = false
    await router.push(findHubPath(String(result?.instance?.instanceId || name.value.trim())))
  } catch (e) { error.value = friendlyError(e) }
  finally { busy.value = false }
}
onMounted(load)
</script>
<template>
  <FindHubShell>
    <PageHeader title="Google Find Hub" description="Instâncias e catálogos autorizados. A localização pessoal é consultável no Find Hub oficial.">
      <button class="btn ghost" :disabled="loading" @click="load">Atualizar</button>
      <a class="btn ghost" :href="officialFindHubUrl" target="_blank" rel="noopener noreferrer" referrerpolicy="no-referrer">Abrir Find Hub oficial</a>
      <button class="btn primary" @click="open=true">Adicionar instância</button>
    </PageHeader>
    <div v-if="error" class="alert error">{{ error }}</div>
    <div v-if="loading" class="cards-skeleton"></div>
    <EmptyState v-else-if="!items.length" icon="location" title="Nenhuma instância cadastrada" description="Crie uma instância local para utilizar um catálogo previamente autorizado. Criá-la não efetiva login no Google." />
    <div v-else class="instance-grid"><FindHubInstanceCard v-for="item in items" :key="item.id" :item="item" /></div>
    <AppModal :open="open" title="Adicionar instância Google Find Hub" subtitle="A instância local não representa uma conta vinculada." @close="open=false">
      <form class="form-stack" @submit.prevent="create"><label class="field"><span>Nome da conta na Connect|API</span><input v-model="name" required maxlength="100" placeholder="Ex.: Dispositivos da equipe" /></label><p>O modo nativo funciona no próprio Go, sem serviço extra; um adaptador externo somente é usado quando já configurado pelo administrador. Criar a instância não realiza autenticação Google. Nenhuma configuração de mensagens é aplicada.</p></form>
      <template #footer><button class="btn ghost" :disabled="busy" @click="open=false">Cancelar</button><button class="btn primary" :disabled="busy || !name.trim()" @click="create">{{ busy ? 'Criando...' : 'Criar instância' }}</button></template>
    </AppModal>
  </FindHubShell>
</template>
