<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import draggable from 'vuedraggable'
import { api, type Site, type Stack } from '../lib/api'
import { useAuth } from '../lib/auth'
import { load, useWorkspace } from '../lib/workspace'
import Icon from './Icon.vue'

const route = useRoute()
const router = useRouter()
const { state: auth, logout } = useAuth()
const { state } = useWorkspace()
const search = ref('')
const message = ref('')
const mobilePanel = ref(false)

const section = computed(() => {
  if (route.path.startsWith('/stacks')) return 'stacks'
  if (route.path.startsWith('/sites')) return 'sites'
  if (route.path.startsWith('/system')) return 'system'
  return 'overview'
})

const filteredStacks = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return state.stacks
  return state.stacks.filter((s) => s.name.toLowerCase().includes(q))
})

const filteredSites = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return state.sites
  return state.sites.filter((s) => s.name.toLowerCase().includes(q) || s.primary_domain.toLowerCase().includes(q))
})

onMounted(async () => {
  try {
    await load()
  } catch (err) {
    message.value = (err as Error).message
  }
})

function goStacks() {
  search.value = ''
  router.push('/stacks')
}
function goSites() {
  search.value = ''
  router.push('/sites')
}
function mobileGo(target: 'overview' | 'stacks' | 'sites' | 'system') {
  if (target === 'overview') {
    mobilePanel.value = false
    router.push('/overview')
    return
  }
  if (target === 'stacks') router.push('/stacks')
  if (target === 'sites') router.push('/sites')
  if (target === 'system') router.push('/system/settings')
  mobilePanel.value = true
}
function newStack() {
  router.push('/stacks?new=1')
}
function newSite() {
  router.push('/sites?new=1')
}
function stackStatus(s: Stack) {
  if (s.status === 'healthy') return 'bg-emerald-400'
  if (s.status === 'degraded' || s.status === 'failed') return 'bg-red-400'
  if (s.status === 'deploying' || s.status === 'rolling_back') return 'bg-amber-400'
  return 'bg-zinc-600'
}
function stackStatusLabel(s: string) {
  if (s === 'healthy') return '运行中'
  if (s === 'degraded') return '异常'
  if (s === 'failed') return '失败'
  if (s === 'deploying') return '部署中'
  if (s === 'rolling_back') return '回滚中'
  if (s === 'stopped') return '已停止'
  return '未部署'
}
function siteStatus(s: Site) {
  if (!s.enabled) return 'bg-zinc-600'
  if (s.last_push_error) return 'bg-amber-400'
  return 'bg-emerald-400'
}
async function reorder(kind: 'stacks' | 'sites') {
  const ids = (kind === 'stacks' ? state.stacks : state.sites).map((s) => s.id)
  try {
    await api.put(`/${kind}/order`, { ids })
  } catch (err) {
    message.value = (err as Error).message
    await load()
  }
}
async function doLogout() {
  await logout()
  router.push('/login')
}
</script>

<template>
  <div class="flex h-full min-h-screen bg-ink text-zinc-100">
    <aside class="hidden w-16 shrink-0 flex-col items-center border-r border-edge bg-[#0e1115] py-4 lg:flex">
      <button class="mb-6 flex h-9 w-9 items-center justify-center rounded-xl bg-accent font-black text-zinc-950" title="Docompose" @click="router.push('/overview')">D</button>
      <nav class="flex flex-1 flex-col gap-2">
        <button class="rail-btn" :class="{ active: section === 'overview' }" title="概览" @click="router.push('/overview')"><Icon name="overview" /></button>
        <button class="rail-btn" :class="{ active: section === 'stacks' }" title="应用" @click="goStacks"><Icon name="stacks" /></button>
        <button class="rail-btn" :class="{ active: section === 'sites' }" title="站点" @click="goSites"><Icon name="sites" /></button>
        <button class="rail-btn" :class="{ active: section === 'system' }" title="系统" @click="router.push('/system/settings')"><Icon name="system" /></button>
      </nav>
      <button class="rail-btn" title="退出登录" @click="doLogout"><Icon name="logout" /></button>
    </aside>

    <div v-if="mobilePanel" class="fixed inset-0 z-30 bg-black/60 lg:hidden" @click="mobilePanel = false"></div>
    <aside v-if="section !== 'overview'" :class="mobilePanel ? 'fixed inset-y-0 left-0 z-40 flex w-[280px] flex-col border-r border-edge bg-panel' : 'hidden w-[280px] shrink-0 flex-col border-r border-edge bg-panel/80 lg:flex'">
      <div class="border-b border-edge px-4 py-4">
        <div class="flex items-center justify-between">
          <div>
            <p class="text-[10px] uppercase tracking-[0.2em] text-zinc-600">{{ section === 'system' ? 'SYSTEM' : section === 'stacks' ? 'STACKS' : 'SITES' }}</p>
            <h1 class="mt-1 text-lg font-semibold text-white">{{ section === 'system' ? '系统' : section === 'stacks' ? '应用' : '站点' }}</h1>
          </div>
          <div class="flex items-center gap-1">
            <button v-if="section === 'stacks'" class="btn-ghost !px-2" title="新建应用" @click="newStack"><Icon name="plus" :size="16" /></button>
            <button v-if="section === 'sites'" class="btn-ghost !px-2" title="新建站点" @click="newSite"><Icon name="plus" :size="16" /></button>
            <button class="btn-ghost !px-2 text-base lg:hidden" title="关闭" @click="mobilePanel = false">×</button>
          </div>
        </div>
        <div v-if="section !== 'system'" class="relative mt-3">
          <span class="pointer-events-none absolute left-2.5 top-2.5 text-zinc-600"><Icon name="search" :size="14" /></span>
          <input v-model="search" class="input !pl-8" placeholder="搜索..." />
        </div>
      </div>

      <div v-if="section === 'stacks'" class="flex-1 overflow-y-auto p-2">
        <draggable :list="filteredStacks" item-key="id" :disabled="!!search" class="space-y-1" ghost-class="opacity-40" @end="reorder('stacks')">
          <template #item="{ element }">
            <router-link :to="`/stacks/${element.name}`" class="context-item" @click="mobilePanel = false" :class="{ active: route.params.name === element.name }">
              <span class="h-2 w-2 shrink-0 rounded-full" :class="stackStatus(element)" />
              <span class="min-w-0 flex-1">
                <span class="block truncate text-sm text-zinc-200">{{ element.name }}</span>
                <span class="block truncate font-mono text-[10px] text-zinc-600">{{ stackStatusLabel(element.status) }}</span>
              </span>
              <Icon name="chevron" :size="14" class="text-zinc-600" />
            </router-link>
          </template>
        </draggable>
        <div v-if="!filteredStacks.length" class="px-3 py-8 text-center text-xs text-zinc-600">还没有应用</div>
      </div>

      <div v-if="section === 'sites'" class="flex-1 overflow-y-auto p-2">
        <draggable :list="filteredSites" item-key="id" :disabled="!!search" class="space-y-1" ghost-class="opacity-40" @end="reorder('sites')">
          <template #item="{ element }">
            <router-link :to="`/sites/${element.id}`" class="context-item" @click="mobilePanel = false" :class="{ active: route.params.id === String(element.id) }">
              <span class="h-2 w-2 shrink-0 rounded-full" :class="siteStatus(element)" />
              <span class="min-w-0 flex-1">
                <span class="block truncate text-sm text-zinc-200">{{ element.name }}</span>
                <span class="block truncate font-mono text-[10px] text-zinc-600">{{ element.primary_domain }}<span v-if="element.aliases.length"> +{{ element.aliases.length }}</span></span>
              </span>
            </router-link>
          </template>
        </draggable>
        <div v-if="!filteredSites.length" class="px-3 py-8 text-center text-xs text-zinc-600">还没有站点</div>
      </div>

      <div v-if="section === 'system'" class="flex-1 space-y-1 p-2">
        <router-link to="/system/tokens" class="context-item" @click="mobilePanel = false" :class="{ active: route.path === '/system/tokens' }"><Icon name="key" :size="16" /><span class="text-sm">API Token</span></router-link>
        <router-link to="/system/automation" class="context-item" @click="mobilePanel = false" :class="{ active: route.path === '/system/automation' }"><Icon name="automation" :size="16" /><span class="text-sm">自动化</span></router-link>
        <router-link to="/system/alerts" class="context-item" @click="mobilePanel = false" :class="{ active: route.path === '/system/alerts' }"><Icon name="bell" :size="16" /><span class="text-sm">告警</span></router-link>
        <router-link to="/system/certificates" class="context-item" @click="mobilePanel = false" :class="{ active: route.path === '/system/certificates' }"><Icon name="shield" :size="16" /><span class="text-sm">证书</span></router-link>
        <router-link to="/system/backup" class="context-item" @click="mobilePanel = false" :class="{ active: route.path === '/system/backup' }"><Icon name="system" :size="16" /><span class="text-sm">备份</span></router-link>
        <router-link to="/system/audit" class="context-item" @click="mobilePanel = false" :class="{ active: route.path === '/system/audit' }"><Icon name="shield" :size="16" /><span class="text-sm">审计</span></router-link>
        <router-link to="/system/settings" class="context-item" @click="mobilePanel = false" :class="{ active: route.path === '/system/settings' }"><Icon name="system" :size="16" /><span class="text-sm">设置</span></router-link>
        <router-link to="/system/about" class="context-item" @click="mobilePanel = false" :class="{ active: route.path === '/system/about' }"><Icon name="info" :size="16" /><span class="text-sm">关于</span></router-link>
      </div>

      <div class="border-t border-edge p-3">
        <div class="flex items-center gap-2 rounded-lg px-2 py-2">
          <span class="flex h-7 w-7 items-center justify-center rounded-full bg-zinc-800 text-xs font-semibold text-accent">{{ auth.user?.username?.slice(0, 1).toUpperCase() }}</span>
          <div class="min-w-0 flex-1">
            <p class="truncate text-xs text-zinc-300">{{ auth.user?.username }}</p>
            <p class="text-[10px] text-zinc-600">{{ auth.user?.role }}</p>
          </div>
          <button class="btn-ghost !px-2 !py-1 text-[10px] lg:hidden" @click="doLogout">退出</button>
        </div>
      </div>
    </aside>

    <main class="min-w-0 flex-1 overflow-y-auto pb-20 lg:pb-0">
      <div class="mx-auto max-w-[1440px] p-4 sm:p-5 lg:p-8">
        <div v-if="message" class="mb-4 rounded-lg border border-amber-900/60 bg-amber-950/30 px-3 py-2 text-sm text-amber-200">
          {{ message }}
          <button class="ml-2 text-amber-400 underline" @click="message = ''">关闭</button>
        </div>
        <slot />
      </div>
    </main>
    <nav class="fixed inset-x-0 bottom-0 z-30 grid grid-cols-4 border-t border-edge bg-[#0e1115]/95 pb-[env(safe-area-inset-bottom)] backdrop-blur lg:hidden">
      <button class="flex flex-col items-center gap-1 py-2 text-[10px]" :class="section === 'overview' ? 'text-accent' : 'text-zinc-500'" @click="mobileGo('overview')"><Icon name="overview" :size="18" />概览</button>
      <button class="flex flex-col items-center gap-1 py-2 text-[10px]" :class="section === 'stacks' ? 'text-accent' : 'text-zinc-500'" @click="mobileGo('stacks')"><Icon name="stacks" :size="18" />应用</button>
      <button class="flex flex-col items-center gap-1 py-2 text-[10px]" :class="section === 'sites' ? 'text-accent' : 'text-zinc-500'" @click="mobileGo('sites')"><Icon name="sites" :size="18" />站点</button>
      <button class="flex flex-col items-center gap-1 py-2 text-[10px]" :class="section === 'system' ? 'text-accent' : 'text-zinc-500'" @click="mobileGo('system')"><Icon name="system" :size="18" />系统</button>
    </nav>
  </div>
</template>

<style scoped>
.rail-btn {
  @apply flex h-10 w-10 items-center justify-center rounded-xl text-zinc-500 transition-colors hover:bg-zinc-800 hover:text-white;
}
.rail-btn.active {
  @apply bg-accent/10 text-accent ring-1 ring-accent/20;
}
.context-item {
  @apply flex items-center gap-2 rounded-lg px-2.5 py-2 text-zinc-400 transition-colors hover:bg-zinc-800/70 hover:text-white;
}
.context-item.active {
  @apply bg-zinc-800 text-white;
}
</style>
