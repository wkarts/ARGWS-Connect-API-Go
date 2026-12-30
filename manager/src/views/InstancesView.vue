<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import AppShell from '@/layouts/AppShell.vue'
import FindHubInstanceCard from '@/components/FindHubInstanceCard.vue'
import { isFindHub, findHubPath } from '@/services/findhub-channel'
import PageHeader from '@/components/PageHeader.vue'
import AppIcon from '@/components/AppIcon.vue'
import StatusPill from '@/components/StatusPill.vue'
import EmptyState from '@/components/EmptyState.vue'
import AppModal from '@/components/AppModal.vue'
import TestMessageModal from '@/components/TestMessageModal.vue'
import InstanceToken from '@/components/InstanceToken.vue'
import { featureEnabled, runtime } from '@/config/runtime'
import { useSessionStore } from '@/stores/session'
import { connect } from '@/services/connect'
import { friendlyError } from '@/services/errors'
import { normalizeNativeEmail, nativeEnrollmentSecure } from '@/services/findhub-native-enrollment'
import type { ConnectionItem } from '@/types/domain'

const items = ref<ConnectionItem[]>([])
const query = ref('')
const error = ref('')
const feedback = ref('')
const loading = ref(true)
const creating = ref(false)
const createOpen = ref(false)
const router = useRouter()
const session = useSessionStore()
const testInstance = ref<ConnectionItem | null>(null)

const form = ref({ name: '', mode: 'WHATSAPP-WHATSMEOW', number: '', email: '' })

const filtered = computed(() => items.value.filter((i) =>
  `${i.name} ${i.profileName || ''} ${i.number || ''} ${i.providerLabel}`.toLowerCase().includes(query.value.toLowerCase()),
))

async function load() {
  loading.value = true
  error.value = ''
  try { items.value = await connect.connections() }
  catch (e) { error.value = friendlyError(e) }
  finally { loading.value = false }
}

function secureToken() {
  if (globalThis.crypto?.randomUUID) return globalThis.crypto.randomUUID().toUpperCase()
  const bytes = new Uint8Array(16)
  globalThis.crypto.getRandomValues(bytes)
  return Array.from(bytes).map((v) => v.toString(16).padStart(2, '0')).join('')
}

function openCreate() {
  feedback.value = ''
  form.value = { name: '', mode: 'WHATSAPP-WHATSMEOW', number: '', email: '' }
  createOpen.value = true
}

async function create() {
  feedback.value = ''
  if (!form.value.name.trim()) return
  if (form.value.mode === 'GOOGLE-FIND-HUB-NATIVE' && !nativeEnrollmentSecure(window.location.href, runtime.apiBaseUrl)) {
    feedback.value = 'Abra o gerenciador por HTTPS na mesma origem ou por acesso local seguro.'
    return
  }
  if (form.value.mode === 'GOOGLE-FIND-HUB-NATIVE' && !normalizeNativeEmail(form.value.email)) {
    feedback.value = 'Informe um e-mail válido da conta Google.'
    return
  }
  creating.value = true
  try {
    const result = await connect.createConnection({
      instanceName: form.value.name.trim(),
      integration: form.value.mode === 'GOOGLE-FIND-HUB-NATIVE' ? 'GOOGLE-FIND-HUB' : form.value.mode,
      ...(form.value.mode === 'GOOGLE-FIND-HUB-NATIVE' ? {findHubMode: 'native', findHubEmail: normalizeNativeEmail(form.value.email)} : form.value.mode === 'GOOGLE-FIND-HUB' ? {findHubMode: 'external'} : {}),
      token: secureToken(),
      number: form.value.number.replace(/\D/g, ''),
    })
    createOpen.value = false
    feedback.value = form.value.mode === 'GOOGLE-FIND-HUB-NATIVE' ? 'Instância criada com sucesso. Continue a autorização da conta.' : 'Instância criada com sucesso.'
    if (form.value.mode.startsWith('GOOGLE-FIND-HUB')) {
      await router.push(findHubPath(String(result?.instance?.instanceId || form.value.name.trim())))
      return
    }
    await load()
  } catch (e) {
    feedback.value = friendlyError(e)
  } finally {
    creating.value = false
  }
}

onMounted(load)
</script>

<template>
  <AppShell>
    <PageHeader title="Instâncias" description="Administre conexões de comunicação e contas dos canais de localização.">
      <button class="btn primary" @click="openCreate"><AppIcon name="plus" :size="17"/>Nova instância</button>
    </PageHeader>

    <div class="toolbar">
      <div class="search-box"><AppIcon name="search" :size="17"/><input v-model="query" placeholder="Buscar por nome, número ou provider..."/></div>
      <button class="btn ghost" @click="load"><AppIcon name="refresh" :size="17"/>Atualizar</button>
    </div>

    <div v-if="feedback" class="alert" :class="feedback.includes('sucesso') ? 'success' : 'error'">{{ feedback }}</div>
    <div v-if="error" class="alert error">{{ error }}</div>
    <div v-else-if="loading" class="cards-skeleton"></div>
    <EmptyState v-else-if="!filtered.length" icon="radio" title="Nenhuma instância encontrada" description="Quando houver conexões cadastradas, elas aparecerão aqui."/>

    <div v-else class="instance-grid">
      <template v-for="item in filtered" :key="item.id">
      <FindHubInstanceCard v-if="isFindHub(item)" :item="item" />
      <article v-else class="instance-card" @click="router.push(`/instancias/${encodeURIComponent(item.id)}`)">
        <div class="instance-card-head">
          <div class="instance-avatar"><img v-if="item.avatar" :src="item.avatar" alt=""/><AppIcon v-else name="radio"/></div>
          <div><strong>{{ item.name }}</strong><span>{{ item.profileName || item.number || 'Sem perfil conectado' }}</span></div>
          <StatusPill :status="item.status"/>
        </div>
        <div class="provider-row"><span>Provider</span><strong>{{ item.providerLabel }}</strong></div>
        <div class="instance-number">{{ item.number || 'Número não informado' }}</div>
        <InstanceToken :instance-id="item.id" :instance-name="item.name" />
        <div class="instance-stats">
          <div><b>{{ item.counts.contacts.toLocaleString('pt-BR') }}</b><span>Contatos</span></div>
          <div><b>{{ item.counts.conversations.toLocaleString('pt-BR') }}</b><span>Conversas</span></div>
          <div><b>{{ item.counts.messages.toLocaleString('pt-BR') }}</b><span>Mensagens</span></div>
        </div>
        <footer class="instance-card-actions" @click.stop>
          <button v-if="featureEnabled('instanceTestMessage', true) && session.hasPermission('messages.send')" type="button" class="card-link instance-card-action" :disabled="item.status !== 'connected' || !item.capabilities.messaging" aria-haspopup="dialog" @click.stop="testInstance = item">Enviar teste</button>
          <button type="button" class="card-link instance-card-action instance-card-open" @click.stop="router.push(`/instancias/${encodeURIComponent(item.id)}`)">Abrir <AppIcon name="arrow" :size="15"/></button>
        </footer>
      </article>
      </template>
    </div>

    <TestMessageModal v-if="testInstance" :key="testInstance.id" :instance-id="testInstance.id" :instance-name="testInstance.name" :provider="testInstance.provider" :connected="testInstance.status === 'connected'" @close="testInstance = null" />

    <AppModal :open="createOpen" title="Nova instância" subtitle="Escolha o provider e configure uma nova conexão." @close="createOpen=false">
      <form class="form-stack" @submit.prevent="create">
        <div v-if="feedback && !feedback.includes('sucesso')" class="alert error">{{ feedback }}</div>
        <label class="field"><span>Nome</span><input v-model="form.name" required autofocus placeholder="Ex.: Atendimento Comercial"/></label>
        <label class="field"><span>Provider</span>
          <select v-model="form.mode" class="select">
            <option value="WHATSAPP-WHATSMEOW">WhatsApp — WhatsMeow</option>
            <option v-if="featureEnabled('findhubExternal',featureEnabled('findhub',false))" value="GOOGLE-FIND-HUB">Google Find Hub (serviço externo)</option>
            <option v-if="featureEnabled('findhubNative',false)" value="GOOGLE-FIND-HUB-NATIVE">Google Find Hub (catálogo nativo experimental)</option>
          </select>
          <small v-if="form.mode.startsWith('GOOGLE-FIND-HUB')">A criação não autoriza automaticamente a conta Google.</small><small v-else>Conexão WhatsApp para mensagens, grupos, perfis e integrações disponíveis.</small>
        </label>
        <label v-if="form.mode==='GOOGLE-FIND-HUB-NATIVE'" class="field"><span>E-mail da conta Google</span><input v-model="form.email" type="email" required maxlength="320" autocomplete="off" placeholder="conta@exemplo.com"/><small>A autorização do catálogo será concluída na tela da instância.</small></label>
        <label v-if="!form.mode.startsWith('GOOGLE-FIND-HUB')" class="field"><span>Número</span><input v-model="form.number" inputmode="numeric" placeholder="5575999999999"/><small>Opcional. Informe DDI, DDD e número.</small></label>
      </form>
      <template #footer>
        <button class="btn ghost" :disabled="creating" @click="createOpen=false">Cancelar</button>
        <button class="btn primary" :disabled="creating || !form.name.trim() || (form.mode==='GOOGLE-FIND-HUB-NATIVE' && !normalizeNativeEmail(form.email))" @click="create">{{ creating ? 'Criando...' : 'Criar instância' }}</button>
      </template>
    </AppModal>
  </AppShell>
</template>

<style scoped>
.instance-card {
  display: flex;
  flex-direction: column;
}

.instance-card-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-top: auto;
  padding-top: 13px;
}

.instance-card-action {
  margin-top: 0;
  min-height: 24px;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: transparent;
  line-height: 1.4;
  white-space: nowrap;
}

.instance-card-open {
  margin-left: auto;
}

.instance-card-action:hover:not(:disabled) {
  text-decoration: underline;
  text-underline-offset: 3px;
}

.instance-card-action:focus-visible {
  outline: 2px solid var(--primary);
  outline-offset: 4px;
}

.instance-card-action:disabled {
  color: var(--muted);
  opacity: .65;
  cursor: not-allowed;
}
</style>
