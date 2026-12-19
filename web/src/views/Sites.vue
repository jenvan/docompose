<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, formatDate, type Certificate, type Site, type StackService } from '../lib/api'
import { refreshSites, refreshStacks, useWorkspace } from '../lib/workspace'

const route = useRoute()
const router = useRouter()
const { state } = useWorkspace()
const error = ref('')
const saving = ref(false)
const form = reactive({ name: '', kind: 'exact' as 'exact' | 'wildcard', primary: '', aliases: '', include_root: false, upstream_type: 'service', upstream: '', stack_id: null as number | null, service_name: '', service_port: 0, enabled: true })
const services = ref<StackService[]>([])
const certs = ref<Certificate[]>([])
const portOptions = computed(() => {
  const svc = services.value.find((s) => s.name === form.service_name)
  return [...new Set([...(svc?.ports || []).map((p) => p.target), ...(svc?.expose || [])])]
})
const showNew = computed(() => route.query.new === '1')

watch(showNew, (v) => {
  if (v) {
    form.name = ''
    form.kind = 'exact'
    form.primary = ''
    form.aliases = ''
    form.upstream_type = 'service'
    form.upstream = ''
    form.stack_id = null
    form.service_name = ''
    form.service_port = 0
    form.enabled = true
    services.value = []
    error.value = ''
  }
}, { immediate: true })

onMounted(async () => {
  try {
    await Promise.all([refreshSites(), refreshStacks()])
    try { certs.value = (await api.get<{ certificates: Certificate[] }>('/certificates')).certificates || [] } catch { certs.value = [] }
  } catch (err) {
    error.value = (err as Error).message
  }
})

async function onStackChange() {
  form.service_name = ''
  form.service_port = 0
  services.value = []
  if (!form.stack_id) return
  try {
    const data = await api.get<{ services: StackService[] }>(`/stacks/${form.stack_id}/services`)
    services.value = data.services || []
    if (services.value.length) {
      form.service_name = services.value[0].name
      form.service_port = services.value[0].ports[0]?.target || 0
    }
  } catch {
    services.value = []
  }
}

function covers(domain: string, sans: string[]) {
  const d = domain.toLowerCase()
  return sans.some((san) => {
    san = san.toLowerCase()
    if (san === d) return true
    if (san.startsWith('*.')) {
      const suffix = san.slice(1)
      return d.endsWith(suffix) && d.split('.').length === suffix.split('.').length
    }
    return false
  })
}

function usesCert(s: Site) {
  return certs.value.some((c) => s.domains.some((d) => covers(d.domain, c.sans)))
}

function wildcardHost(s: Site) {
  const root = (s.primary_domain || '').replace(/^\*\./, '')
  if (!root) return ''
  const used = new Set(state.sites.flatMap((x) => x.domains.map((d) => d.domain.toLowerCase())))
  for (let i = 0; i < 20; i++) {
    const host = `doco-${Math.random().toString(36).slice(2, 7)}.${root}`.toLowerCase()
    if (!used.has(host)) return host
  }
  return `doco-${Date.now()}.${root}`.toLowerCase()
}

function openDomain(s: Site, domain: string) {
  const host = s.kind === 'wildcard' && domain.startsWith('*.') ? wildcardHost(s) : domain
  if (host) window.open(`https://${host}`, '_blank', 'noopener,noreferrer')
}

async function removeSite(s: Site) {
  if (!window.confirm(`删除站点「${s.name}」？Caddy 配置会同步更新。`)) return
  error.value = ''
  try {
    await api.del(`/sites/${s.id}`)
    await refreshSites()
  } catch (err) {
    error.value = (err as Error).message
  }
}

async function create() {
  if (form.upstream_type === 'service' && (!form.stack_id || !form.service_name || !form.service_port)) {
    error.value = '请选择应用、服务名称和端口'
    return
  }
  error.value = ''
  saving.value = true
  try {
    const aliases = form.aliases.split(/[\n,]/).map((v) => v.trim()).filter(Boolean)
    const wildcardRoot = form.primary.trim().replace(/^\*\./, '')
    const data = await api.post<{ site: Site }>('/sites', {
      name: form.name.trim(),
      kind: form.kind,
      primary_domain: form.primary.trim(),
      aliases: form.kind === 'wildcard' ? (form.include_root && wildcardRoot ? [wildcardRoot] : []) : aliases,
      upstream_type: form.upstream_type,
      upstream: form.upstream.trim(),
      stack_id: form.stack_id,
      service_name: form.service_name,
      service_port: form.service_port,
      enabled: form.enabled,
    })
    await refreshSites()
    router.push(`/sites/${data.site.id}`)
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    saving.value = false
  }
}

async function toggle(s: Site) {
  error.value = ''
  try {
    await api.put(`/sites/${s.id}`, {
      name: s.name, primary_domain: s.primary_domain, aliases: s.aliases,
      upstream_type: s.upstream_type, upstream: s.upstream, enabled: !s.enabled,
    })
    await Promise.all([refreshSites(), refreshStacks()])
    try { certs.value = (await api.get<{ certificates: Certificate[] }>('/certificates')).certificates || [] } catch { certs.value = [] }
  } catch (err) {
    error.value = (err as Error).message
  }
}

function statusClass(s: Site) {
  if (!s.enabled) return 'bg-zinc-600'
  if (s.last_push_error) return 'bg-amber-400'
  return 'bg-emerald-400'
}
</script>

<template>
  <div>
    <div class="mb-7 flex items-end justify-between">
      <div>
        <p class="text-[10px] uppercase tracking-[0.25em] text-zinc-600">Sites</p>
        <h1 class="mt-1 text-2xl font-semibold tracking-tight text-white">站点</h1>
        <p class="mt-1 text-sm text-zinc-500">域名入口与证书匹配。</p>
      </div>
      <router-link to="/sites?new=1" class="btn-primary">新建站点</router-link>
    </div>

    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>

    <section v-if="showNew" class="card mb-6 p-5">
      <div class="mb-4 flex items-center justify-between">
        <div><h2 class="text-sm font-medium text-white">新建站点</h2><p class="mt-1 text-xs text-zinc-500">主域名和别名不能与面板域名或其他站点重复。</p></div>
        <button class="btn-ghost" @click="router.replace('/sites')">取消</button>
      </div>
      <form class="grid gap-4 lg:grid-cols-2" @submit.prevent="create">
        <label class="block"><span class="label">名称</span><input v-model="form.name" class="input" placeholder="main-site" required /></label>
        <label class="block"><span class="label">类型</span><select v-model="form.kind" class="input"><option value="exact">精确域名</option><option value="wildcard">泛域名</option></select></label>
        <label class="block lg:col-span-2"><span class="label">{{ form.kind === 'wildcard' ? '泛域名（如 *.example.com）' : '主域名' }}</span><input v-model="form.primary" class="input font-mono" :placeholder="form.kind === 'wildcard' ? '*.example.com' : 'app1.example.com'" required /></label>
        <label v-if="form.kind === 'wildcard'" class="flex items-center gap-2 text-xs text-zinc-300 lg:col-span-2"><input v-model="form.include_root" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> 同时包含根域名 {{ form.primary.trim().replace(/^\*\./, '') || '（根域）' }}</label>
        <label v-if="form.kind === 'exact'" class="block lg:col-span-2"><span class="label">别名（每行一个，或用逗号分隔）</span><textarea v-model="form.aliases" class="input min-h-[90px] font-mono text-xs" placeholder="www.app1.example.com" /></label>
        <p v-else class="rounded-lg border border-amber-900/50 bg-amber-950/20 px-3 py-2 text-xs leading-5 text-amber-200 lg:col-span-2">泛域名只匹配一层前缀：*.example.com 匹配 foo.example.com；精确站点优先。</p>
        <label class="block"><span class="label">上游类型</span><select v-model="form.upstream_type" class="input"><option value="service">应用服务</option><option value="host">宿主机服务</option></select></label>
        <template v-if="form.upstream_type === 'service'">
          <label class="block"><span class="label">应用</span><select v-model="form.stack_id" class="input" @change="onStackChange"><option :value="null">选择应用</option><option v-for="st in state.stacks" :key="st.id" :value="st.id">{{ st.name }}</option></select></label>
          <label class="block"><span class="label">服务</span><select v-model="form.service_name" class="input"><option value="">选择服务</option><option v-for="svc in services" :key="svc.name" :value="svc.name">{{ svc.name }}</option></select></label>
          <label class="block"><span class="label">容器端口</span><select v-if="portOptions.length" v-model.number="form.service_port" class="input"><option :value="0">选择端口</option><option v-for="p in portOptions" :key="p" :value="p">{{ p }}</option></select><input v-else v-model.number="form.service_port" type="number" min="1" max="65535" class="input font-mono" placeholder="8080" /></label>
          <p class="text-[10px] text-zinc-500 lg:col-span-2">Caddy 直接通过应用网络访问容器端口，不需要发布到宿主机。</p>
        </template>
        <label v-else class="block"><span class="label">上游地址</span><input v-model="form.upstream" class="input font-mono" placeholder="127.0.0.1:8080" required /></label>
        <label class="flex items-center gap-2 text-sm text-zinc-300"><input v-model="form.enabled" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> 启用</label>
        <div class="flex justify-end gap-2 lg:col-span-2"><button type="button" class="btn-ghost" @click="router.replace('/sites')">取消</button><button class="btn-primary" :disabled="saving">{{ saving ? '创建中...' : '创建' }}</button></div>
      </form>
    </section>

    <section class="card overflow-hidden">
      <div class="flex items-center justify-between border-b border-edge px-4 py-3"><h2 class="text-sm font-medium text-white">全部站点</h2><span class="chip">{{ state.sites.length }}</span></div>
      <div v-if="!state.sites.length" class="px-4 py-16 text-center">
        <p class="text-sm text-zinc-400">还没有站点</p>
        <p class="mt-1 text-xs text-zinc-600">添加后会推送给 Caddy。</p>
        <router-link to="/sites?new=1" class="btn-primary mt-5">新建站点</router-link>
      </div>
      <div v-else class="divide-y divide-edge">
        <div v-for="s in state.sites" :key="s.id" class="px-4 py-4 hover:bg-zinc-900/40">
          <div class="flex flex-wrap items-center gap-3">
            <span class="h-2.5 w-2.5 shrink-0 rounded-full" :class="statusClass(s)" />
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-2">
                <router-link :to="`/sites/${s.id}`" class="text-sm text-white hover:text-accent">{{ s.name }}</router-link>
                <span class="chip">{{ s.kind === 'wildcard' ? '泛域名' : '精确域名' }}</span>
                <span class="chip">{{ s.upstream_type === 'service' ? '应用服务' : '宿主服务' }}</span>
                <span class="chip whitespace-nowrap" :class="usesCert(s) ? 'border-accent/40 text-accent' : 'border-zinc-700 text-zinc-400'">{{ usesCert(s) ? '证书池' : '自动 HTTPS' }}</span>
              </div>
              <div class="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1">
                <button v-for="d in s.domains" :key="d.id" type="button" class="font-mono text-xs transition-colors hover:text-accent" :class="d.is_primary ? 'text-accent' : 'text-zinc-400'" :title="s.kind === 'wildcard' ? '打开一个未占用的一级域名' : `打开 ${d.domain}`" @click="openDomain(s, d.domain)">{{ d.domain }}<span v-if="d.is_primary" class="ml-1 font-sans text-[9px] text-zinc-600">primary</span></button>
              </div>
              <p v-if="s.last_push_error" class="mt-1 truncate text-[10px] text-amber-300">推送失败：{{ s.last_push_error }}</p>
            </div>
            <div class="flex shrink-0 flex-col items-end gap-2">
              <p class="text-[10px] text-zinc-600">最近推送 {{ formatDate(s.last_push_at) }}</p>
              <div class="flex items-center gap-2">
                <span class="text-[10px]" :class="s.enabled ? 'text-emerald-300' : 'text-zinc-500'">{{ s.enabled ? '已启用' : '已停用' }}</span>
                <button type="button" role="switch" :aria-checked="s.enabled" :title="s.enabled ? '停用站点' : '启用站点'" class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors" :class="s.enabled ? 'bg-emerald-500/80' : 'bg-zinc-700'" @click="toggle(s)">
                  <span class="inline-block h-4 w-4 transform rounded-full bg-white transition-transform" :class="s.enabled ? 'translate-x-[1.1rem]' : 'translate-x-0.5'" />
                </button>
                <router-link :to="`/sites/${s.id}`" class="btn-ghost !px-2.5 !py-1.5 text-xs">编辑</router-link>
                <button class="btn-danger !px-2.5 !py-1.5 text-xs" @click="removeSite(s)">删除</button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>
