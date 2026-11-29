<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, formatDate, type Site, type StackService } from '../lib/api'
import { refreshSites, refreshStacks, useWorkspace } from '../lib/workspace'

const route = useRoute()
const router = useRouter()
const { state } = useWorkspace()
const error = ref('')
const saving = ref(false)
const form = reactive({ name: '', kind: 'exact' as 'exact' | 'wildcard', primary: '', aliases: '', upstream_type: 'service', upstream: '', stack_id: null as number | null, service_name: '', service_port: 0, enabled: true })
const services = ref<StackService[]>([])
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

async function create() {
  if (form.upstream_type === 'service' && (!form.stack_id || !form.service_name || !form.service_port)) {
    error.value = '请选择 Stack、Service 和端口'
    return
  }
  error.value = ''
  saving.value = true
  try {
    const aliases = form.aliases.split(/[\n,]/).map((v) => v.trim()).filter(Boolean)
    const data = await api.post<{ site: Site }>('/sites', {
      name: form.name.trim(),
      kind: form.kind,
      primary_domain: form.primary.trim(),
      aliases: form.kind === 'wildcard' ? [] : aliases,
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
        <p class="mt-1 text-sm text-zinc-500">一个主域名 + 多个精确别名；Caddy 按 host 自动签发或使用手动证书。</p>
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
        <label v-if="form.kind === 'exact'" class="block lg:col-span-2"><span class="label">别名（每行一个，或用逗号分隔）</span><textarea v-model="form.aliases" class="input min-h-[90px] font-mono text-xs" placeholder="www.app1.example.com" /></label>
        <p v-else class="rounded-lg border border-amber-900/50 bg-amber-950/20 px-3 py-2 text-xs leading-5 text-amber-200 lg:col-span-2">泛域名只匹配一个 DNS label（例如 *.test.zhuli.net 匹配 foo.test.zhuli.net）；精确站点优先；一个根域只能有一个泛域名 site。</p>
        <label class="block"><span class="label">上游类型</span><select v-model="form.upstream_type" class="input"><option value="service">Stack 服务</option><option value="host">宿主机服务</option></select></label>
        <template v-if="form.upstream_type === 'service'">
          <label class="block"><span class="label">Stack</span><select v-model="form.stack_id" class="input" @change="onStackChange"><option :value="null">选择 Stack</option><option v-for="st in state.stacks" :key="st.id" :value="st.id">{{ st.name }}</option></select></label>
          <label class="block"><span class="label">Service</span><select v-model="form.service_name" class="input"><option value="">选择 Service</option><option v-for="svc in services" :key="svc.name" :value="svc.name">{{ svc.name }}</option></select></label>
          <label class="block"><span class="label">容器端口</span><select v-if="portOptions.length" v-model.number="form.service_port" class="input"><option :value="0">选择端口</option><option v-for="p in portOptions" :key="p" :value="p">{{ p }}</option></select><input v-else v-model.number="form.service_port" type="number" min="1" max="65535" class="input font-mono" placeholder="8080" /></label>
          <p class="text-[10px] text-zinc-500 lg:col-span-2">Caddy 直接通过 Stack 网络访问容器端口，不需要发布到宿主机。</p>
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
        <p class="mt-1 text-xs text-zinc-600">添加一个精确域名，Docompose 会把它推给 Caddy。</p>
        <router-link to="/sites?new=1" class="btn-primary mt-5">新建站点</router-link>
      </div>
      <div v-else class="divide-y divide-edge">
        <div v-for="s in state.sites" :key="s.id" class="px-4 py-4 hover:bg-zinc-900/40">
          <div class="flex flex-wrap items-center gap-3">
            <span class="h-2.5 w-2.5 shrink-0 rounded-full" :class="statusClass(s)" />
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-2"><router-link :to="`/sites/${s.id}`" class="text-sm text-white hover:text-accent">{{ s.name }}</router-link><span class="chip">{{ s.kind === 'wildcard' ? '泛域名' : s.upstream_type }}</span></div>
              <p class="mt-1 font-mono text-xs text-zinc-400">{{ s.primary_domain }}<span v-if="s.aliases.length" class="text-zinc-600"> +{{ s.aliases.length }} aliases</span></p>
              <p v-if="s.last_push_error" class="mt-1 truncate text-[10px] text-amber-300">推送失败：{{ s.last_push_error }}</p>
            </div>
            <div class="text-right text-[10px] text-zinc-600"><p>{{ s.enabled ? '已启用' : '已停用' }}</p><p>最近推送 {{ formatDate(s.last_push_at) }}</p></div>
            <div class="flex gap-1">
              <button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="toggle(s)">{{ s.enabled ? '停用' : '启用' }}</button>
              <router-link :to="`/sites/${s.id}`" class="btn-ghost !px-2.5 !py-1.5 text-xs">编辑</router-link>
              <a :href="`https://${s.primary_domain}`" target="_blank" rel="noreferrer" class="btn-ghost !px-2.5 !py-1.5 text-xs">打开</a>
            </div>
          </div>
          <div class="mt-3 flex flex-wrap gap-1.5 pl-5">
            <span v-for="d in s.domains" :key="d.id" class="chip" :class="d.is_primary ? 'border-accent/30 text-accent' : ''">{{ d.domain }}</span>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>
