<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, formatDate, type Certificate, type Site, type SiteOptions, type Stack, type StackService } from '../lib/api'
import { refreshSites, refreshStacks, siteById, useWorkspace } from '../lib/workspace'

const route = useRoute()
const router = useRouter()
const { state } = useWorkspace()
const site = ref<Site | null>(null)
const certs = ref<Certificate[]>([])
const services = ref<StackService[]>([])
const error = ref('')
const saving = ref(false)
const upstreamsText = ref('')
const ipAllowText = ref('')
const ipDenyText = ref('')
const requestHeadersText = ref('')
const responseHeadersText = ref('')
const basicUsers = ref<{ username: string; password: string }[]>([])
const tab = ref<'overview' | 'options'>('overview')

const defaultOptions: SiteOptions = {
  tls_mode: 'auto', http_redirect: true, hsts: false, www_redirect: false, streaming: true,
  connect_timeout: '', response_header_timeout: '', max_body_bytes: 0, compression: 'none',
  security_headers: false, upstreams: [], load_balance: 'round_robin', basic_auth: [],
  ip_allow: [], ip_deny: [], request_headers: {}, response_headers: {}, forward_auth: '',
}

const form = reactive({
  name: '', kind: 'exact' as 'exact' | 'wildcard', primary: '', aliases: '', upstream_type: 'service', upstream: '',
  stack_id: null as number | null, service_name: '', service_port: 0,
  enabled: true, include_root: false, options: { ...defaultOptions } as SiteOptions,
})
const id = computed(() => Number(route.params.id))
const coveringCerts = computed(() => certs.value.filter((c) => coversSite(c, site.value)))
const selectedService = computed(() => services.value.find((s) => s.name === form.service_name))
const portOptions = computed(() => {
  const out = new Set<number>()
  for (const p of selectedService.value?.ports || []) out.add(p.target)
  for (const p of selectedService.value?.expose || []) out.add(p)
  return [...out]
})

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
function coversSite(c: Certificate, s: Site | null) {
  if (!s) return false
  return s.domains.some((d) => covers(d.domain, c.sans))
}

async function stackServices(stackID: number | null) {
  if (!stackID) { services.value = []; return }
  try {
    const data = await api.get<{ services: StackService[] }>(`/stacks/${stackID}/services`)
    services.value = data.services || []
  } catch {
    services.value = []
  }
}

async function load() {
  error.value = ''
  try {
    if (!state.loaded) await refreshStacks()
    let s = siteById(id.value)
    if (!s) { await refreshSites(); s = siteById(id.value) }
    if (!s) throw new Error('站点不存在')
    site.value = s
    form.name = s.name
    form.kind = s.kind || 'exact'
    form.primary = s.primary_domain
    const wildcardRoot = (s.primary_domain || '').replace(/^\*\./, '')
    form.include_root = s.kind === 'wildcard' && s.aliases.some((a) => a.toLowerCase() === wildcardRoot.toLowerCase())
    form.aliases = s.kind === 'wildcard' ? '' : s.aliases.join('\n')
    form.upstream_type = s.upstream_type
    form.upstream = s.upstream
    form.stack_id = s.stack_id || null
    form.service_name = s.service_name || ''
    form.service_port = s.service_port || 0
    form.enabled = s.enabled
    form.options = { ...defaultOptions, ...(s.options || {}) }
    upstreamsText.value = (form.options.upstreams || []).join('\n')
    ipAllowText.value = (form.options.ip_allow || []).join(', ')
    ipDenyText.value = (form.options.ip_deny || []).join(', ')
    requestHeadersText.value = Object.entries(form.options.request_headers || {}).map(([k, v]) => `${k}: ${v}`).join('\n')
    responseHeadersText.value = Object.entries(form.options.response_headers || {}).map(([k, v]) => `${k}: ${v}`).join('\n')
    basicUsers.value = (form.options.basic_auth || []).map((u) => ({ username: u.username, password: '' }))
    await stackServices(form.stack_id)
    if (!form.service_name && services.value.length) {
      form.service_name = services.value[0].name
    }
    if (!form.service_port) {
      form.service_port = selectedService.value?.ports[0]?.target || 0
    }
    try {
      certs.value = (await api.get<{ certificates: Certificate[] }>('/certificates')).certificates || []
    } catch {
      certs.value = []
    }
  } catch (err) {
    error.value = (err as Error).message
  }
}

async function onStackChange() {
  form.service_name = ''
  form.service_port = 0
  await stackServices(form.stack_id)
  if (services.value.length) {
    form.service_name = services.value[0].name
    form.service_port = services.value[0].ports[0]?.target || 0
  }
}

function addBasicUser() { basicUsers.value.push({ username: '', password: '' }) }

async function save() {
  if (!site.value) return
  if (form.upstream_type === 'service' && (!form.stack_id || !form.service_name || !form.service_port)) {
    error.value = '应用服务上游必须选择应用、服务名称和端口'
    return
  }
  saving.value = true
  error.value = ''
  try {
    const aliases = form.aliases.split(/[\n,]/).map((v) => v.trim()).filter(Boolean)
    const wildcardRoot = form.primary.trim().replace(/^\*\./, '')
    const lines = (v: string) => v.split(/[\n,]/).map((x) => x.trim()).filter(Boolean)
    const headers = (v: string) => Object.fromEntries(v.split('\n').map((line) => {
      const i = line.indexOf(':')
      return i > 0 ? [line.slice(0, i).trim(), line.slice(i + 1).trim()] : null
    }).filter((x): x is [string, string] => !!x))
    const options = { ...form.options, upstreams: lines(upstreamsText.value), ip_allow: lines(ipAllowText.value), ip_deny: lines(ipDenyText.value), request_headers: headers(requestHeadersText.value), response_headers: headers(responseHeadersText.value) }
    await api.put(`/sites/${site.value.id}`, {
      name: form.name.trim(), kind: form.kind, primary_domain: form.primary.trim(), aliases: form.kind === 'wildcard' ? (form.include_root && wildcardRoot ? [wildcardRoot] : []) : aliases,
      upstream_type: form.upstream_type, upstream: form.upstream.trim(),
      stack_id: form.stack_id, service_name: form.service_name, service_port: form.service_port,
      options, basic_auth_users: basicUsers.value, enabled: form.enabled,
    })
    await refreshSites()
    await load()
  } catch (err) {
    error.value = (err as Error).message
    if (site.value) form.enabled = site.value.enabled
  } finally {
    saving.value = false
  }
}

async function toggleSite() {
  if (!site.value || saving.value) return
  form.enabled = !site.value.enabled
  await save()
}

function openDomain(domain: string) {
  const host = domain.startsWith('*.') ? wildcardHost() : domain
  if (host) window.open(`https://${host}`, '_blank', 'noopener,noreferrer')
}

function wildcardHost() {
  const root = (site.value?.primary_domain || '').replace(/^\*\./, '')
  if (!root) return ''
  const used = new Set(state.sites.flatMap((x) => x.domains.map((d) => d.domain.toLowerCase())))
  for (let i = 0; i < 20; i++) {
    const label = `doco-${Math.random().toString(36).slice(2, 7)}`
    const host = `${label}.${root}`.toLowerCase()
    if (!used.has(host)) return host
  }
  return `doco-${Date.now()}.${root}`.toLowerCase()
}

async function remove() {
  if (!site.value || !window.confirm(`删除站点「${site.value.name}」？Caddy 配置会同步更新。`)) return
  try {
    await api.del(`/sites/${site.value.id}`)
    await refreshSites()
    router.push('/sites')
  } catch (err) {
    error.value = (err as Error).message
  }
}

onMounted(load)
watch(id, load)
</script>

<template>
  <div>
    <div class="sticky top-0 z-20 -mx-4 mb-6 border-b border-edge/60 bg-ink/95 px-4 py-3 backdrop-blur sm:-mx-5 sm:px-5">
      <router-link to="/sites" class="text-xs text-zinc-500 hover:text-accent">← 返回站点</router-link>
      <div class="mt-2 flex flex-wrap items-end justify-between gap-3">
        <div>
          <div class="flex flex-wrap items-center gap-2">
            <h1 class="text-2xl font-semibold text-white">{{ site?.name }}</h1>
            <span class="chip">{{ site?.enabled ? '已启用' : '已停用' }}</span>
            <button type="button" role="switch" :aria-checked="!!site?.enabled" :title="site?.enabled ? '停用站点' : '启用站点'" :disabled="saving" class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors disabled:opacity-50" :class="site?.enabled ? 'bg-emerald-500/80' : 'bg-zinc-700'" @click="toggleSite">
              <span class="inline-block h-4 w-4 transform rounded-full bg-white transition-transform" :class="site?.enabled ? 'translate-x-[1.1rem]' : 'translate-x-0.5'" />
            </button>
          </div>
          <p class="mt-1 font-mono text-xs text-zinc-500">{{ site?.primary_domain }}</p>
        </div>
        <div class="flex gap-2">
          <button class="btn-primary" :disabled="saving" @click="save">{{ saving ? '保存中...' : '保存' }}</button>
          <button class="btn-danger" @click="remove">删除</button>
        </div>
      </div>
    </div>

    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>

    <div class="mb-5 flex gap-1 border-b border-edge">
      <button v-for="t in [['overview','概览'],['options','选项']]" :key="t[0]" class="tab" :class="{ active: tab === t[0] }" @click="tab = t[0] as any">{{ t[1] }}</button>
    </div>

    <div v-if="tab === 'overview'" class="grid gap-5 lg:grid-cols-[1.1fr_0.9fr]">
      <section class="card p-5">
        <h2 class="text-sm font-medium text-white">站点配置</h2>
        <form class="mt-4 space-y-4" @submit.prevent="save">
          <div class="grid gap-4 sm:grid-cols-2">
            <label class="block"><span class="label">名称</span><input v-model="form.name" class="input" required /></label>
            <label class="block"><span class="label">类型</span><select v-model="form.kind" class="input"><option value="exact">精确域名</option><option value="wildcard">泛域名</option></select></label>
          </div>
          <label class="block"><span class="label">{{ form.kind === 'wildcard' ? '泛域名（如 *.example.com）' : '主域名' }}</span><input v-model="form.primary" class="input font-mono" :placeholder="form.kind === 'wildcard' ? '*.example.com' : 'app.example.com'" required /></label>
          <label v-if="form.kind === 'wildcard'" class="flex items-center gap-2 text-xs text-zinc-300"><input v-model="form.include_root" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> 同时包含根域名 {{ form.primary.trim().replace(/^\*\./, '') || '（根域）' }}</label>
          <label v-if="form.kind === 'exact'" class="block"><span class="label">别名（每行一个）</span><textarea v-model="form.aliases" class="input min-h-[96px] font-mono text-xs" /></label>
          <p v-else class="rounded-lg border border-amber-900/50 bg-amber-950/20 px-3 py-2 text-xs leading-5 text-amber-200">泛域名只匹配一层前缀：*.example.com 匹配 foo.example.com；精确站点优先。</p>
          <div class="rounded-lg border border-edge bg-ink p-3">
            <span class="label">上游</span>
            <div class="mt-2 grid gap-3 sm:grid-cols-2">
              <label class="block"><span class="mb-1 block text-[10px] text-zinc-500">类型</span><select v-model="form.upstream_type" class="input"><option value="service">应用服务</option><option value="host">宿主机服务</option></select></label>
              <label v-if="form.upstream_type === 'service'" class="block"><span class="mb-1 block text-[10px] text-zinc-500">应用</span><select v-model="form.stack_id" class="input" @change="onStackChange"><option :value="null">选择应用</option><option v-for="st in state.stacks" :key="st.id" :value="st.id">{{ st.name }}</option></select></label>
              <label v-else class="block"><span class="mb-1 block text-[10px] text-zinc-500">地址</span><input v-model="form.upstream" class="input font-mono" placeholder="127.0.0.1:8080" /></label>
              <label v-if="form.upstream_type === 'service'" class="block"><span class="mb-1 block text-[10px] text-zinc-500">服务</span><select v-model="form.service_name" class="input"><option value="">选择服务</option><option v-for="svc in services" :key="svc.name" :value="svc.name">{{ svc.name }}</option></select></label>
              <label v-if="form.upstream_type === 'service'" class="block"><span class="mb-1 block text-[10px] text-zinc-500">容器端口</span><select v-if="portOptions.length" v-model.number="form.service_port" class="input"><option :value="0">选择端口</option><option v-for="p in portOptions" :key="p" :value="p">{{ p }}</option></select><input v-else v-model.number="form.service_port" type="number" min="1" max="65535" class="input font-mono" placeholder="8080" /></label>
            </div>
            <p v-if="form.upstream_type === 'service'" class="mt-2 text-[10px] text-zinc-500">实际上游：<span class="font-mono text-zinc-300">{{ form.service_name || '—' }}:{{ form.service_port || '—' }}</span>（Caddy 直接通过应用网络访问容器端口，无需发布到宿主机）</p>
          </div>
        </form>
      </section>

      <div class="space-y-5">
        <section class="card p-5">
          <h2 class="text-sm font-medium text-white">域名</h2>
          <div class="mt-3 flex flex-wrap gap-1.5">
            <button v-for="d in site?.domains || []" :key="d.id" type="button" class="chip font-mono hover:border-accent/60 hover:text-accent" :class="d.is_primary ? 'border-accent/40 text-accent' : ''" @click="openDomain(d.domain)">{{ d.domain }}<span v-if="d.is_primary" class="ml-1 text-[9px] text-zinc-600">primary</span></button>
          </div>
          <p class="mt-3 text-xs text-zinc-600">所有域名必须精确、全局唯一，且不能与面板域名相同。</p>
        </section>
        <section class="card p-5">
          <h2 class="text-sm font-medium text-white">证书覆盖</h2>
          <p v-if="!coveringCerts.length" class="mt-3 text-sm text-zinc-500">没有手动证书覆盖；使用 Caddy 自动 HTTPS。</p>
          <div v-else class="mt-3 space-y-2">
            <div v-for="c in coveringCerts" :key="c.id" class="rounded-lg border border-edge bg-ink p-3">
              <div class="flex items-center justify-between"><span class="text-sm text-zinc-200">{{ c.name }}</span><span class="text-[10px]" :class="c.status === 'expired' ? 'text-red-300' : c.status === 'expiring' ? 'text-amber-300' : 'text-emerald-300'">{{ c.status }}</span></div>
              <p class="mt-1 text-xs text-zinc-600">到期 {{ formatDate(c.not_after) }} · {{ c.covered_sites }} 个站点</p>
            </div>
          </div>
          <router-link to="/system/certificates" class="mt-3 inline-block text-xs text-accent hover:underline">管理证书 →</router-link>
        </section>
        <section class="card p-5">
          <h2 class="text-sm font-medium text-white">推送状态</h2>
          <p class="mt-3 text-xs text-zinc-500">最近推送：{{ formatDate(site?.last_push_at) }}</p>
          <p v-if="site?.last_push_error" class="mt-2 rounded-lg border border-amber-900/50 bg-amber-950/20 px-3 py-2 text-xs text-amber-200">{{ site.last_push_error }}</p>
          <p v-else class="mt-2 text-xs text-emerald-300">最近一次推送成功</p>
          <p v-if="site?.last_cert_event" class="mt-2 text-xs text-zinc-500">最近证书事件：{{ site.last_cert_event }}</p>
        </section>
      </div>
    </div>

    <div v-else-if="tab === 'options'" class="grid gap-5 lg:grid-cols-2">
      <section class="card p-5">
        <h2 class="text-sm font-medium text-white">TLS</h2>
        <div class="mt-4 space-y-4">
          <label class="block"><span class="label">TLS 模式</span><select v-model="form.options.tls_mode" class="input"><option value="auto">Let's Encrypt / 自动</option><option value="internal">Caddy internal CA</option><option value="off">HTTP only</option></select></label>
          <label class="flex items-center gap-2 text-sm text-zinc-300"><input v-model="form.options.http_redirect" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" :disabled="form.options.tls_mode === 'off'" /> HTTP 自动跳转 HTTPS</label>
          <label class="flex items-center gap-2 text-sm text-zinc-300"><input v-model="form.options.hsts" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" :disabled="form.options.tls_mode === 'off'" /> HSTS</label>
          <label class="flex items-center gap-2 text-sm text-zinc-300"><input v-model="form.options.www_redirect" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> 将 www 变体跳转到主域名</label>
        </div>
      </section>
      <section class="card p-5">
        <h2 class="text-sm font-medium text-white">代理行为</h2>
        <div class="mt-4 space-y-4">
          <label class="flex items-center gap-2 text-sm text-zinc-300"><input v-model="form.options.streaming" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> 流式响应（SSE / WebSocket）</label>
          <label class="flex items-center gap-2 text-sm text-zinc-300"><input v-model="form.options.security_headers" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> 基础安全响应头</label>
          <div class="grid gap-3 sm:grid-cols-2">
            <label class="block"><span class="label">压缩</span><select v-model="form.options.compression" class="input"><option value="none">关闭</option><option value="gzip">gzip</option><option value="zstd">zstd</option></select></label>
            <label class="block"><span class="label">最大请求体（字节，0 不限制）</span><input v-model.number="form.options.max_body_bytes" type="number" min="0" class="input font-mono" /></label>
            <label class="block"><span class="label">连接超时</span><input v-model="form.options.connect_timeout" class="input font-mono" placeholder="5s" /></label>
            <label class="block"><span class="label">响应头超时</span><input v-model="form.options.response_header_timeout" class="input font-mono" placeholder="30s" /></label>
          </div>
          <p class="text-[10px] text-zinc-500">超时格式如 <code class="font-mono">5s</code>、<code class="font-mono">1m</code>；修改后保存会重新推送 Caddy 配置。</p>
        </div>
      </section>

      <section class="card p-5 lg:col-span-2">
        <h2 class="text-sm font-medium text-white">上游与访问控制</h2>
        <p class="mt-1 text-[10px] text-zinc-500">额外 upstream 每行一个；IP 支持单个地址或 CIDR。Basic Auth 密码留空表示保留原密码。</p>
        <div class="mt-4 grid gap-4 lg:grid-cols-2">
          <label class="flex h-full flex-col"><span class="label">额外 upstream（每行一个）</span><textarea v-model="upstreamsText" class="input min-h-[80px] flex-1 font-mono text-xs" placeholder="api:8080" /></label>
          <div class="space-y-3">
            <label class="block"><span class="label">负载均衡</span><select v-model="form.options.load_balance" class="input"><option value="round_robin">轮询 · round_robin</option><option value="least_conn">最少连接 · least_conn</option><option value="random">随机 · random</option><option value="first">首个可用 · first</option><option value="ip_hash">客户端 IP 哈希 · ip_hash</option><option value="uri_hash">URI 哈希 · uri_hash</option></select></label>
            <label class="block"><span class="label">Forward Auth URI（可空）</span><input v-model="form.options.forward_auth" class="input font-mono text-xs" placeholder="http://auth:9091" /><span class="mt-1 block text-[10px] leading-4 text-zinc-500">认证子请求地址；2xx 放行，其他状态拒绝，通常填 Authelia/oauth2-proxy 的验证端点。</span></label>
          </div>
          <label class="block"><span class="label">请求 headers（每行 Key: Value）</span><textarea v-model="requestHeadersText" class="input min-h-[80px] font-mono text-xs" placeholder="X-Real-IP: {remote_host}" /></label>
          <label class="block"><span class="label">响应 headers（每行 Key: Value）</span><textarea v-model="responseHeadersText" class="input min-h-[80px] font-mono text-xs" placeholder="X-Content-Type-Options: nosniff" /></label>
          <label class="block"><span class="label">IP allow（逗号/换行分隔）</span><textarea v-model="ipAllowText" class="input min-h-[64px] font-mono text-xs" placeholder="10.0.0.0/8" /></label>
          <label class="block"><span class="label">IP deny（逗号/换行分隔）</span><textarea v-model="ipDenyText" class="input min-h-[64px] font-mono text-xs" placeholder="192.0.2.0/24" /></label>
        </div>
        <div class="mt-4 border-t border-edge pt-4">
          <div class="flex items-center justify-between"><h3 class="text-xs font-medium text-white">Basic Auth</h3><button type="button" class="text-xs text-accent" @click="addBasicUser">+ 添加用户</button></div>
          <div v-for="(u, i) in basicUsers" :key="i" class="mt-2 grid gap-2 sm:grid-cols-[1fr_1fr_auto]">
            <input v-model="u.username" class="input !py-1.5 font-mono text-xs" placeholder="username" />
            <input v-model="u.password" type="password" class="input !py-1.5 text-xs" placeholder="密码（留空保留）" autocomplete="new-password" />
            <button type="button" class="btn-ghost !px-2 !py-1 text-xs" @click="basicUsers.splice(i, 1)">×</button>
          </div>
        </div>
      </section>
    </div>

  </div>
</template>

<style scoped>
.tab { @apply border-b-2 border-transparent px-3 py-2 text-sm text-zinc-500 hover:text-zinc-200; }
.tab.active { @apply border-accent text-white; }
</style>
