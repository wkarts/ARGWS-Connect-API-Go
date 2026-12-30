<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import BrandMark from '@/components/BrandMark.vue'
import AppIcon from '@/components/AppIcon.vue'
import { useSessionStore } from '@/stores/session'
import { useUiStore } from '@/stores/ui'
import { applicationVersionLabel, featureEnabled } from '@/config/runtime'

const route = useRoute(), router = useRouter(), session = useSessionStore(), ui = useUiStore()
const sidebarNav = ref<HTMLElement | null>(null)
const compactBrandSource = '/manager/assets/images/argws-connect-compact-symbol.png'
let restoringSidebarScroll = false

function restoreSidebarScroll() {
  const nav = sidebarNav.value
  if (!nav) return
  restoringSidebarScroll = true
  const scrollTop = ui.sidebarScrollTop
  nav.scrollTop = scrollTop
  requestAnimationFrame(() => {
    nav.scrollTop = scrollTop
    requestAnimationFrame(() => {
      nav.scrollTop = scrollTop
      restoringSidebarScroll = false
    })
  })
}

function rememberSidebarScroll(event: Event) {
  if (restoringSidebarScroll) return
  const nav = event.currentTarget as HTMLElement | null
  if (nav) ui.rememberSidebarScrollTop(nav.scrollTop)
}

function handleSidebarClick(event: MouseEvent) {
  // Pointer navigation should not leave focus on the link that is recreated
  // by the next view; Chromium would otherwise scroll the new sidebar to it.
  if (event.detail > 0 && event.currentTarget instanceof HTMLElement) event.currentTarget.blur()
  ui.closeSidebar()
}

onMounted(() => { ui.applyTheme(); restoreSidebarScroll() })
const props = defineProps<{ navigationGroups?: Array<{ title: string; items: Array<{ label: string; to: string; icon: string; permission?: string; feature?: string }> }> }>()
const groups = [
  { title: 'PRINCIPAL', items: [{ label:'Visão Geral', to:'/', icon:'home' }] },
  { title: 'COMUNICAÇÃO', items: [
    { label:'Instâncias', to:'/instancias', icon:'radio', permission:'instances.read' },
    { label:'Canais', to:'/canais', icon:'channels', permission:'instances.read' },
    { label:'Conversas', to:'/conversas', icon:'chat', permission:'messages.read', feature:'conversations' },
    { label:'Mensagens', to:'/mensagens', icon:'mail', permission:'messages.read', feature:'messages' },
    { label:'Status', to:'/status', icon:'radio', permission:'messages.read' },
    { label:'Contatos', to:'/contatos', icon:'users', permission:'messages.read', feature:'contacts' },
  ]},
  { title: 'LOCALIZAÇÃO', items: [
    { label:'Google Find Hub', to:'/findhub', icon:'location', permission:'instances.read', feature:'findhub' },
  ] },
  { title: 'VOZ', items: [
    { label:'Chamadas', to:'/chamadas', icon:'phone', permission:'pbx.read', feature:'voice' },
    { label:'Ramais', to:'/ramais', icon:'hash', permission:'pbx.read', feature:'voiceExtensions' },
    { label:'Filas', to:'/filas', icon:'list', permission:'pbx.read', feature:'voiceQueues' },
  ]},
  { title: 'AUTOMAÇÃO', items: [
    { label:'Integrações', to:'/integracoes', icon:'workflow', permission:'instances.read' },
    { label:'Fluxos', to:'/fluxos', icon:'workflow', permission:'studio.read', feature:'flows' },
    { label:'Automações', to:'/automacoes', icon:'automation', permission:'studio.read', feature:'automations' },
  ]},
  { title: 'ADMINISTRAÇÃO', items: [
    { label:'Usuários', to:'/usuarios', icon:'users', permission:'users.read', feature:'users' },
    { label:'Permissões', to:'/permissoes', icon:'key', permission:'users.read', feature:'permissions' },
    { label:'Auditoria', to:'/auditoria', icon:'audit', permission:'audit.read', feature:'audit' },
    { label:'Segurança da conta', to:'/seguranca', icon:'shield', feature:'security' },
  ]},
  { title: 'SISTEMA', items: [
    { label:'Documentação', to:'/documentacao', icon:'list', feature:'docs' },
    { label:'Saúde', to:'/saude', icon:'heart' },
    { label:'Diagnóstico', to:'/diagnostico', icon:'audit', permission:'audit.read' },
    { label:'Backup e restauração', to:'/backup', icon:'database', permission:'audit.read', feature:'backup' },
    { label:'Armazenamento', to:'/armazenamento', icon:'database', permission:'audit.read', feature:'storage' },
    { label:'Transcrição de áudio', to:'/transcricoes', icon:'mic', permission:'audit.read', feature:'transcription' },
    { label:'Atualizações', to:'/atualizacoes', icon:'refresh', feature:'updates' },
    { label:'Configurações', to:'/configuracoes', icon:'settings', feature:'settings' },
  ]},
]
const visibleGroups = computed(() => (props.navigationGroups || groups)
  .map(g => ({...g, items:g.items.filter((i:any)=>(!i.permission || session.hasPermission(i.permission)) && (!i.feature || featureEnabled(i.feature, false)))}))
  .filter(g=>g.items.length))
async function logout(){ await session.logout(); router.push('/login') }
</script>
<template>
  <div class="app-shell" :class="{ 'sidebar-open': ui.sidebarOpen, 'sidebar-collapsed': ui.sidebarCollapsed }">
    <aside id="connect-sidebar" class="sidebar">
      <RouterLink to="/" class="sidebar-brand" aria-label="Connect|API — Visão Geral" @click="ui.closeSidebar"><span class="sidebar-full-brand"><BrandMark :inverse="true" /></span><img class="sidebar-compact-brand"  :src="compactBrandSource" alt="" /></RouterLink>
      <nav ref="sidebarNav" class="sidebar-nav" @scroll="rememberSidebarScroll">
        <section v-for="group in visibleGroups" :key="group.title" class="nav-group">
          <h4>{{ group.title }}</h4>
          <RouterLink v-for="item in group.items" :key="item.to" :to="item.to" class="nav-link" :title="item.label" :aria-label="item.label" @click="handleSidebarClick"><AppIcon :name="item.icon" :size="18"/><span>{{ item.label }}</span></RouterLink>
        </section>
      </nav>
      <div class="sidebar-version" aria-label="Versão instalada"><span class="sidebar-version-name">Connect|API </span><strong>{{ applicationVersionLabel() }}</strong></div>
    </aside>
    <button class="sidebar-scrim" aria-label="Fechar menu" @click="ui.closeSidebar"></button>
    <div class="workspace">
      <header class="topbar">
        <button type="button" class="icon-button sidebar-toggle-mobile" aria-controls="connect-sidebar" :aria-expanded="ui.sidebarOpen" :aria-label="ui.sidebarOpen ? 'Fechar menu' : 'Abrir menu'" @click="ui.toggleSidebar"><AppIcon name="list" /></button>
        <button type="button" class="icon-button sidebar-toggle-desktop" aria-controls="connect-sidebar" :aria-expanded="!ui.sidebarCollapsed" :aria-label="ui.sidebarCollapsed ? 'Expandir menu lateral' : 'Recolher menu lateral'" :title="ui.sidebarCollapsed ? 'Expandir menu lateral' : 'Recolher menu lateral'" @click="ui.toggleSidebarCollapsed"><AppIcon name="list" /></button>
        <div class="top-search"><AppIcon name="search" :size="18"/><input v-model="ui.query" placeholder="Buscar no sistema..." /></div>
        <div class="top-actions">
          <button class="icon-button" aria-label="Notificações"><AppIcon name="bell" /></button>
          <button class="icon-button" :aria-label="ui.theme === 'dark' ? 'Usar modo claro' : 'Usar modo escuro'" @click="ui.toggleTheme"><AppIcon :name="ui.theme === 'dark' ? 'sun' : 'moon'" /></button>
          <div class="profile-block"><span class="avatar">{{ session.account?.name?.slice(0,1)?.toUpperCase() || 'A' }}</span><div><strong>{{ session.account?.name || 'Administrador' }}</strong><small>{{ session.account?.roleLabel || 'Administração' }}</small></div></div>
          <button class="btn ghost compact" @click="logout">Sair</button>
        </div>
      </header>
      <main class="content"><slot /></main>
    </div>
  </div>
</template>
<style scoped>
.sidebar{display:flex;flex-direction:column;overflow:hidden}
.sidebar-brand{height:var(--topbar);min-height:var(--topbar);flex:0 0 var(--topbar);justify-content:center}
.sidebar-full-brand{width:min(188px,100%);min-width:0;display:flex;justify-content:center}
.sidebar-full-brand :deep(.brand-mark){width:100%;min-width:0}
.sidebar-full-brand :deep(.brand-mark img){width:100%;height:auto;max-width:100%;max-height:58px;object-fit:contain}
.sidebar-compact-brand{display:none;width:34px;height:34px;object-fit:contain}
.sidebar-toggle-desktop,.sidebar-toggle-mobile{flex:0 0 38px}
.sidebar-toggle-mobile{display:none}
.sidebar-toggle-desktop:focus-visible,.sidebar-toggle-mobile:focus-visible,.nav-link:focus-visible,.sidebar-brand:focus-visible{outline:2px solid #5bc0ff;outline-offset:-2px}
@media(min-width:901px){
  .app-shell.sidebar-collapsed{--sidebar-width:72px}
  .sidebar-collapsed .sidebar-brand{justify-content:center;padding:0}
  .sidebar-collapsed .sidebar-full-brand{display:none}
  .sidebar-collapsed .sidebar-compact-brand{display:block}
  .sidebar-collapsed .sidebar-nav{padding:12px 7px 20px}
  .sidebar-collapsed .nav-group{padding-bottom:10px;margin-bottom:10px;border-bottom:1px solid rgba(255,255,255,.08)}
  .sidebar-collapsed .nav-group:last-child{border-bottom:0}
  .sidebar-collapsed .nav-group h4,.sidebar-collapsed .nav-link span,.sidebar-collapsed .sidebar-version-name{display:none}
  .sidebar-collapsed .nav-link{justify-content:center;padding:0;gap:0;width:100%;height:42px}
  .sidebar-collapsed .nav-link svg{flex:none}
  .sidebar-collapsed .sidebar-version{padding:12px 2px;font-size:10px;overflow-wrap:anywhere}
}
@media(max-width:900px){
  .sidebar-toggle-mobile{display:grid}
  .sidebar-toggle-desktop{display:none}
}
.sidebar-nav{flex:1;overflow:auto;scrollbar-width:thin;scrollbar-color:transparent transparent;scrollbar-gutter:stable}
.sidebar-nav:hover,.sidebar-nav:focus-within{scrollbar-color:rgba(140,165,190,.24) transparent}
.sidebar-nav::-webkit-scrollbar{width:4px;height:4px}
.sidebar-nav::-webkit-scrollbar-track{background:transparent}
.sidebar-nav::-webkit-scrollbar-thumb{background:transparent;border-radius:8px}
.sidebar-nav:hover::-webkit-scrollbar-thumb,.sidebar-nav:focus-within::-webkit-scrollbar-thumb{background:rgba(140,165,190,.24)}
@media(forced-colors:active){.sidebar-nav{scrollbar-color:auto;scrollbar-width:auto}}

.sidebar-version{flex:0 0 auto;padding:12px 16px 14px;border-top:1px solid rgba(255,255,255,.08);background:var(--sidebar-2);color:#89a2bf;text-align:center;font-size:11px;letter-spacing:.01em}
.sidebar-version strong{color:#c8d7e8;font-weight:700}
</style>
