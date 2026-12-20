<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api, formatDate } from '../lib/api'

type HookParam = { key: string; type: string; required: boolean; default: string; values: any; description: string }
type Runner = { id: number; name: string; stack_id: number; service_name: string; script_path: string; required_params: string; params: HookParam[]; timeout_seconds: number; enabled: boolean }
type Stack = { id: number; name: string }
type Service = { name: string }
type Webhook = { id: number; name: string; stack_id: number; executor_id: number; override_params: Record<string, string>; restart_services: string[]; params: Record<string, string>; verify_signature: boolean; enabled: boolean; webhook_url: string; secret?: string }
type Run = { id: number; webhook_id: number; webhook_name?: string; status: string; branch: string; commit: string; output: string; error: string; started_at: string; finished_at?: string }

const tab = ref<'runners' | 'webhooks' | 'logs'>('runners')
const runners = ref<Runner[]>([])
const stacks = ref<Stack[]>([])
const services = ref<Service[]>([])
const webhooks = ref<Webhook[]>([])
const logs = ref<Run[]>([])
const logsLoading = ref(false)
const logWebhookID = ref(0)
const error = ref('')
const notice = ref('')
const saving = ref(false)

const runnerForm = reactive({ name: '', stack_id: 0, service_name: '', script_path: '', required_params: '', params: [] as HookParam[], timeout_seconds: 600, enabled: true })
const editRunnerID = ref<number | null>(null)

const webhookForm = reactive({ name: '', stack_id: 0, executor_id: 0, override_params: {} as Record<string, string>, restart_services: [] as string[], params: {} as Record<string, string>, verify_signature: true, enabled: true })
const editWebhookID = ref<number | null>(null)
const webhookSecret = ref('')
const servicesOpen = ref(false)
const runnerTargets = ref<{ stack_id: number; stack_name: string; service: string }[]>([])
const runnerTargetKey = ref('')
const webhookGroups = ref<{ stack_id: number; stack_name: string; services: string[] }[]>([])
const runnerModal = ref(false)
const webhookModal = ref(false)
const serviceOptions = computed(() => [...new Set(webhookForm.restart_services)])
const selectedRunner = computed(() => runners.value.find((r) => r.id === webhookForm.executor_id))
const requiredKeys = computed(() => (selectedRunner.value?.params || []).filter((p) => p.required).map((p) => p.key))
const configKeys = computed(() => selectedRunner.value?.params || [])
function appName(id: number) { return stacks.value.find((s) => s.id === id)?.name || `#${id}` }
function runnerName(id: number) { return runners.value.find((r) => r.id === id)?.name || `#${id}` }

async function load() {
  error.value = ''
  try {
    const [r, s, w] = await Promise.all([
      api.get<{ executors: Runner[] }>('/hook-executors'),
      api.get<{ stacks: Stack[] }>('/stacks'),
      api.get<{ webhooks: Webhook[] }>('/hook-webhooks'),
    ])
    runners.value = r.executors || []
    stacks.value = s.stacks || []
    webhooks.value = w.webhooks || []
  } catch (err) { error.value = (err as Error).message }
}
async function loadRunnerTargets() {
  runnerTargets.value = []
  for (const st of stacks.value) {
    try {
      const data = await api.get<{ services: Service[] }>(`/stacks/${st.id}/services`)
      for (const svc of data.services || []) runnerTargets.value.push({ stack_id: st.id, stack_name: st.name, service: svc.name })
    } catch { /* app may have no readable services */ }
  }
  const current = runnerTargets.value.find((t) => t.stack_id === runnerForm.stack_id && t.service === runnerForm.service_name)
  runnerTargetKey.value = current ? `${current.stack_id}:${current.service}` : ''
}

function applyRunnerTarget() {
  const [sid, ...rest] = runnerTargetKey.value.split(':')
  runnerForm.stack_id = Number(sid) || 0
  runnerForm.service_name = rest.join(':')
}

async function loadWebhookGroups() {
  webhookGroups.value = []
  for (const st of stacks.value) {
    try {
      const data = await api.get<{ services: Service[] }>(`/stacks/${st.id}/services`)
      webhookGroups.value.push({ stack_id: st.id, stack_name: st.name, services: (data.services || []).map((x) => x.name) })
    } catch { /* ignore unavailable apps */ }
  }
  if (webhookForm.stack_id) {
    const group = webhookGroups.value.find((g) => g.stack_id === webhookForm.stack_id)
    if (group) for (const s of webhookForm.restart_services) if (!group.services.includes(s)) group.services.push(s)
  }
}
function toggleWebhookService(stackID: number, service: string) {
  if (webhookForm.stack_id !== stackID) {
    webhookForm.stack_id = stackID
    webhookForm.restart_services = []
  }
  const i = webhookForm.restart_services.indexOf(service)
  if (i >= 0) webhookForm.restart_services.splice(i, 1)
  else webhookForm.restart_services.push(service)
  servicesOpen.value = false
}

async function loadServices(stackID: number, preserve?: string) {
  services.value = []
  if (!stackID) return
  try { services.value = (await api.get<{ services: Service[] }>(`/stacks/${stackID}/services`)).services || [] } catch { services.value = [] }
  if (preserve) runnerForm.service_name = preserve
  else if (!runnerForm.service_name && services.value.length) runnerForm.service_name = services.value[0].name
}
function addParam() { runnerForm.params.push({ key: '', type: 'string', required: true, default: '', values: '', description: '' }) }

function resetRunner() {
  editRunnerID.value = null
  runnerModal.value = false
  Object.assign(runnerForm, { name: '', stack_id: 0, service_name: '', script_path: '', required_params: '', params: [], timeout_seconds: 600, enabled: true })
  services.value = []
}
async function openRunnerModal() { resetRunner(); runnerModal.value = true; await loadRunnerTargets() }
async function openWebhookModal() { resetWebhook(); webhookModal.value = true; await loadWebhookGroups(); const r = runners.value.find((x) => x.id === webhookForm.executor_id); if (!webhookForm.stack_id && r) webhookForm.stack_id = r.stack_id }
async function editRunner(e: Runner) {
  editRunnerID.value = e.id
  runnerModal.value = true
  Object.assign(runnerForm, e, { params: (e.params || []).map((p) => ({ ...p, values: (p.values || []).join(', ') })) })
  await loadRunnerTargets()
}
async function saveRunner() {
  error.value = ''; notice.value = ''; saving.value = true
  try {
    const payload = { ...runnerForm, kind: 'hook', required_params: '', params: runnerForm.params.map((p) => ({ ...p, values: String(p.values || '').split(',').map((v) => v.trim()).filter(Boolean) })) }
    if (editRunnerID.value) await api.put(`/hook-executors/${editRunnerID.value}`, payload)
    else await api.post('/hook-executors', payload)
    notice.value = 'Runner 已保存'; resetRunner(); await load()
  } catch (err) { error.value = (err as Error).message } finally { saving.value = false }
}
async function removeRunner(e: Runner) {
  if (!window.confirm(`删除 Runner「${e.name}」？`)) return
  try { await api.del(`/hook-executors/${e.id}`); await load() } catch (err) { error.value = (err as Error).message }
}

function resetWebhook() {
  editWebhookID.value = null; webhookSecret.value = ''
  webhookModal.value = false
  Object.assign(webhookForm, { name: '', stack_id: 0, executor_id: 0, override_params: {}, restart_services: [], params: {}, verify_signature: true, enabled: true })
  services.value = []
}
async function editWebhook(w: Webhook) {
  editWebhookID.value = w.id; webhookSecret.value = ''
  webhookModal.value = true
  Object.assign(webhookForm, { name: w.name, stack_id: w.stack_id, executor_id: w.executor_id, override_params: { ...(w.override_params || {}) }, restart_services: [...(w.restart_services || [])], params: { ...(w.params || {}) }, verify_signature: w.verify_signature, enabled: w.enabled })
  await loadWebhookGroups()
}
async function saveWebhook() {
  error.value = ''; notice.value = ''; saving.value = true
  try {
    if (!webhookForm.stack_id) webhookForm.stack_id = selectedRunner.value?.stack_id || 0
    let data: { webhook: Webhook }
    if (editWebhookID.value) data = await api.put(`/hook-webhooks/${editWebhookID.value}`, webhookForm)
    else data = await api.post('/hook-webhooks', webhookForm)
    webhookSecret.value = data.webhook.secret || webhookSecret.value
    notice.value = editWebhookID.value ? 'Webhook 已更新' : 'Webhook 已创建'
    await load()
    if (!editWebhookID.value) editWebhookID.value = data.webhook.id
  } catch (err) { error.value = (err as Error).message } finally { saving.value = false }
}
async function removeWebhook(w: Webhook) {
  if (!window.confirm(`删除 Webhook「${w.name}」？`)) return
  try { await api.del(`/hook-webhooks/${w.id}`); await load(); if (editWebhookID.value === w.id) resetWebhook() } catch (err) { error.value = (err as Error).message }
}
async function toggleWebhook(w: Webhook) {
  error.value = ''
  try {
    const data = await api.put<{ webhook: Webhook }>(`/hook-webhooks/${w.id}`, { name: w.name, stack_id: w.stack_id, executor_id: w.executor_id, override_params: w.override_params, restart_services: w.restart_services, params: w.params, verify_signature: w.verify_signature, enabled: !w.enabled })
    const i = webhooks.value.findIndex((x) => x.id === w.id)
    if (i >= 0) webhooks.value[i] = data.webhook
  } catch (err) { error.value = (err as Error).message }
}

async function toggleVerify(w: Webhook) {
  error.value = ''
  try {
    const data = await api.put<{ webhook: Webhook }>(`/hook-webhooks/${w.id}`, { name: w.name, stack_id: w.stack_id, executor_id: w.executor_id, override_params: w.override_params, restart_services: w.restart_services, params: w.params, verify_signature: !w.verify_signature, enabled: w.enabled })
    const i = webhooks.value.findIndex((x) => x.id === w.id)
    if (i >= 0) webhooks.value[i] = data.webhook
  } catch (err) { error.value = (err as Error).message }
}

async function regenerate(w: Webhook) {
  if (!window.confirm('重新生成后旧地址立即失效，继续？')) return
  try { const data = await api.post<{ webhook: Webhook }>(`/hook-webhooks/${w.id}/regenerate`, {}); webhookSecret.value = data.webhook.secret || ''; editWebhookID.value = w.id; const i = webhooks.value.findIndex((x) => x.id === w.id); if (i >= 0) webhooks.value[i] = data.webhook; notice.value = '地址和密钥已重新生成' } catch (err) { error.value = (err as Error).message }
}
async function loadLogs() {
  logsLoading.value = true
  try {
    const qs = new URLSearchParams({ limit: '200' })
    if (logWebhookID.value) qs.set('webhook_id', String(logWebhookID.value))
    logs.value = (await api.get<{ runs: Run[] }>(`/hook-runs?${qs.toString()}`)).runs || []
  } catch (err) {
    logs.value = []
    error.value = (err as Error).message
  } finally {
    logsLoading.value = false
  }
}
function openLogs() {
  tab.value = 'logs'
  loadLogs()
}
function canOverride(key: string) {
  return !/(SECRET|TOKEN|PASSWORD|KEY)/i.test(key)
}
function toggleOverride(key: string, event: Event) {
  const checked = (event.target as HTMLInputElement).checked
  if (checked) webhookForm.override_params[key] = key
  else delete webhookForm.override_params[key]
}
function durationOf(r: Run) {
  if (!r.finished_at) return '—'
  const ms = new Date(r.finished_at).getTime() - new Date(r.started_at).getTime()
  if (!Number.isFinite(ms) || ms < 0) return '—'
  return ms < 1000 ? `${ms}ms` : `${(ms / 1000).toFixed(1)}s`
}
function copy(v: string) { navigator.clipboard.writeText(v).then(() => notice.value = '已复制').catch(() => error.value = '复制失败') }
function fullURL(v: string) { return v ? location.origin + v : '' }
onMounted(load)
</script>

<template>
  <div>
    <div class="mb-7">
      <p class="text-[10px] uppercase tracking-[0.25em] text-zinc-600">System / Automation</p>
      <h1 class="mt-1 text-2xl font-semibold tracking-tight text-white">自动化</h1>
      <p class="mt-1 text-sm text-zinc-500">Runner 提供执行环境，Webhook 是独立的自动化规则。</p>
    </div>
    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>
    <p v-if="notice" class="mb-4 rounded-lg border border-emerald-900/60 bg-emerald-950/30 px-3 py-2 text-sm text-emerald-300">{{ notice }}</p>
    <div class="mb-5 flex items-center justify-between border-b border-edge">
      <div class="flex gap-1"><button class="tab" :class="{ active: tab === 'runners' }" @click="tab = 'runners'">Runner</button><button class="tab" :class="{ active: tab === 'webhooks' }" @click="tab = 'webhooks'">Webhook</button><button class="tab" :class="{ active: tab === 'logs' }" @click="openLogs">执行日志</button></div>
      <button v-if="tab === 'runners'" class="btn-primary !px-3 !py-1.5 text-xs" @click="openRunnerModal">新建 Runner</button>
      <button v-else-if="tab === 'webhooks'" class="btn-primary !px-3 !py-1.5 text-xs" @click="openWebhookModal">新建 Webhook</button>
      <button v-else class="btn-ghost !px-3 !py-1.5 text-xs" :disabled="logsLoading" @click="loadLogs">{{ logsLoading ? '刷新中...' : '刷新日志' }}</button>
    </div>

    <template v-if="tab === 'runners'">
      <div v-if="runnerModal" class="fixed inset-0 z-50 overflow-auto bg-black/60 p-4">
      <section class="card mx-auto my-8 w-full max-w-4xl p-5">
        <div class="flex items-center justify-between"><h2 class="text-sm font-medium text-white">{{ editRunnerID ? '编辑 Runner' : '新建 Runner' }}</h2><button type="button" class="btn-ghost !px-2 !py-1 text-lg leading-none" title="关闭" @click="resetRunner">×</button></div>
        <form class="mt-4 grid gap-3 lg:grid-cols-2" @submit.prevent="saveRunner">
          <label class="block"><span class="label">名称</span><input v-model="runnerForm.name" class="input" placeholder="php-runner" required /></label>
          <label class="block lg:col-span-2"><span class="label">运行目标（应用 / 服务）</span><select v-model="runnerTargetKey" class="input" required @change="applyRunnerTarget"><option value="">选择应用和服务</option><optgroup v-for="st in stacks" :key="st.id" :label="st.name"><option v-for="t in runnerTargets.filter(x => x.stack_id === st.id)" :key="t.service" :value="`${t.stack_id}:${t.service}`">{{ t.service }}</option></optgroup></select></label>
          <label class="block"><span class="label">固定脚本路径</span><input v-model="runnerForm.script_path" class="input font-mono" placeholder="/opt/hooks/php-deploy.sh" required /></label>
          <label class="block"><span class="label">超时（秒）</span><input v-model.number="runnerForm.timeout_seconds" type="number" min="10" max="3600" class="input font-mono" /></label>
          <div class="lg:col-span-2">
            <div class="flex items-center justify-between"><span class="label">参数定义</span><button type="button" class="text-xs text-accent" @click="addParam">+ 添加参数</button></div>
            <div v-for="(p, i) in runnerForm.params" :key="i" class="mt-2 rounded-lg border border-edge p-2">
              <div class="grid gap-2 sm:grid-cols-3">
                <input v-model="p.key" class="input !py-1.5 font-mono text-xs" placeholder="KEY" />
                <select v-model="p.type" class="input !py-1.5 text-xs"><option value="string">string</option><option value="number">number</option><option value="bool">bool</option><option value="enum">enum</option></select>
                <input v-if="p.type === 'enum'" v-model="p.values" class="input !py-1.5 font-mono text-xs" placeholder="枚举值，逗号分隔" />
                <div v-else />
              </div>
              <div class="mt-2 grid gap-2 sm:grid-cols-3">
                <input v-model="p.description" class="input !py-1.5 text-xs" placeholder="说明" />
                <input v-model="p.default" class="input !py-1.5 font-mono text-xs" placeholder="默认值（可空）" />
                <div class="flex items-center justify-end gap-2"><label class="flex items-center gap-1 text-[10px] text-zinc-400"><input v-model="p.required" type="checkbox" class="h-3.5 w-3.5 rounded border-edge bg-ink" /> 必填</label><button type="button" class="btn-ghost !px-2 !py-1 text-xs" @click="runnerForm.params.splice(i, 1)">移除</button></div>
              </div>
            </div>
            <p class="mt-2 text-[10px] text-zinc-500">Runner 定义需要的参数；Webhook 设置参数值，并可勾选“允许 HTTP 覆盖”后填写请求 JSON 路径。</p>
          </div>
          <div class="flex items-center justify-between lg:col-span-2"><label class="flex items-center gap-2 text-sm text-zinc-300"><input v-model="runnerForm.enabled" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> 启用</label><button class="btn-primary" :disabled="saving">{{ saving ? '保存中...' : '保存 Runner' }}</button></div>
        </form>
        <p class="mt-3 text-[10px] text-zinc-500">Runner 容器由用户预先创建并挂载代码目录；Docompose 只执行固定脚本，不执行 webhook 传入的命令。同一 Runner 串行执行。代码库/分支等约束请作为必填参数（如 REPO、BRANCH）定义，由脚本自行校验。</p>
      </section>
      </div>
      <section class="card overflow-hidden">
        <div class="border-b border-edge px-4 py-3"><h2 class="text-sm font-medium text-white">Runner 列表</h2></div>
        <div v-if="!runners.length" class="px-4 py-10 text-center text-sm text-zinc-500">还没有 Runner</div>
        <div v-else class="divide-y divide-edge">
          <div v-for="r in runners" :key="r.id" class="flex flex-wrap items-center gap-3 px-4 py-4">
            <div class="min-w-0 flex-1"><div class="flex items-center gap-2"><span class="text-sm text-white">{{ r.name }}</span><span class="chip">{{ appName(r.stack_id) }} / {{ r.service_name }}</span></div><p class="mt-1 truncate font-mono text-[10px] text-zinc-500">{{ r.script_path }}</p><p class="mt-0.5 text-[10px] text-zinc-600">必填参数：{{ r.required_params || '无' }} · 超时 {{ r.timeout_seconds }}s</p></div>
            <button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="editRunner(r)">编辑</button><button class="btn-danger !px-2.5 !py-1.5 text-xs" @click="removeRunner(r)">删除</button>
          </div>
        </div>
      </section>
    </template>

    <template v-else-if="tab === 'webhooks'">
      <div v-if="webhookModal" class="fixed inset-0 z-50 overflow-auto bg-black/60 p-4">
      <section class="card mx-auto my-8 w-full max-w-4xl p-5">
        <div class="flex items-center justify-between"><h2 class="text-sm font-medium text-white">{{ editWebhookID ? '编辑 Webhook' : '新建 Webhook' }}</h2><button type="button" class="btn-ghost !px-2 !py-1 text-lg leading-none" title="关闭" @click="resetWebhook">×</button></div>
        <form class="mt-4 grid gap-3 lg:grid-cols-2" @submit.prevent="saveWebhook">
          <label class="block"><span class="label">名称</span><input v-model="webhookForm.name" class="input" placeholder="demo-main" required /></label>
          <label class="block"><span class="label">Runner</span><select v-model.number="webhookForm.executor_id" class="input" required><option :value="0">选择 Runner</option><option v-for="r in runners.filter(x => x.enabled)" :key="r.id" :value="r.id">{{ r.name }}</option></select></label>
          <div class="relative block lg:col-span-2">
            <span class="label">重启 service</span>
            <button type="button" class="input flex items-center justify-between text-left text-xs" @click="servicesOpen = !servicesOpen"><span class="truncate">{{ webhookForm.restart_services.length ? webhookForm.restart_services.join(', ') : '选择 service' }}</span><span class="text-zinc-500">▾</span></button>
            <div v-if="servicesOpen" class="absolute left-0 right-0 z-20 mt-1 max-h-72 overflow-auto rounded-lg border border-edge bg-ink p-2 shadow-xl"><template v-for="g in webhookGroups" :key="g.stack_id"><p class="mt-1 px-2 py-1 text-[10px] uppercase tracking-wide text-zinc-600">{{ g.stack_name }}</p><label v-for="s in g.services" :key="s" class="flex cursor-pointer items-center gap-2 rounded px-2 py-1.5 text-xs text-zinc-300 hover:bg-white/5"><input type="checkbox" :checked="webhookForm.stack_id === g.stack_id && webhookForm.restart_services.includes(s)" class="h-3.5 w-3.5 rounded border-edge bg-ink" @change="toggleWebhookService(g.stack_id, s)" /> {{ s }}</label></template><button type="button" class="mt-1 w-full rounded px-2 py-1 text-left text-[10px] text-zinc-500 hover:bg-white/5" @click="webhookForm.restart_services = []">清空选择</button><p v-if="!webhookGroups.length" class="px-2 py-1 text-xs text-zinc-500">暂无可选 service</p></div>
          </div>
          <div v-for="p in configKeys" :key="p.key" class="rounded-lg border border-edge p-2 lg:col-span-2">
            <div class="flex items-start justify-between gap-3">
              <div class="min-w-0"><span class="label !m-0">{{ p.key }}</span><p v-if="p.description" class="mt-1 text-[10px] normal-case tracking-normal text-zinc-500">{{ p.description }}</p></div>
              <label v-if="canOverride(p.key)" class="ml-auto flex shrink-0 items-center gap-1 text-[10px] text-zinc-400"><input type="checkbox" :checked="p.key in webhookForm.override_params" class="h-3.5 w-3.5 rounded border-edge bg-ink" @change="toggleOverride(p.key, $event)" /> 允许 HTTP 覆盖</label>
              <span v-else class="ml-auto shrink-0 text-[10px] text-zinc-600">敏感参数不可覆盖</span>
            </div>
            <div class="mt-2 grid gap-2" :class="{ 'sm:grid-cols-2': p.key in webhookForm.override_params }">
              <input v-model="webhookForm.params[p.key]" class="input font-mono text-xs" :required="p.required" :placeholder="p.default" />
              <input v-if="p.key in webhookForm.override_params" v-model="webhookForm.override_params[p.key]" aria-label="HTTP JSON 路径" class="input font-mono text-xs" placeholder="请求 JSON 路径，如 ref" />
            </div>
          </div>
          <div class="flex flex-wrap items-center justify-between gap-4 lg:col-span-2"><div class="flex flex-wrap items-center gap-4"><label class="flex items-center gap-2 text-sm text-zinc-300"><input v-model="webhookForm.verify_signature" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> 校验 HMAC 签名（推荐）</label><label class="flex items-center gap-2 text-sm text-zinc-300"><input v-model="webhookForm.enabled" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> 启用 Webhook</label></div><button class="btn-primary !px-3 !py-1.5 text-xs" :disabled="saving">{{ saving ? '保存中...' : '保存 Webhook' }}</button></div>
        </form>
      </section>
      </div>
      <section class="card overflow-hidden">
        <div class="border-b border-edge px-4 py-3"><h2 class="text-sm font-medium text-white">Webhook 列表</h2></div>
        <div v-if="!webhooks.length" class="px-4 py-10 text-center text-sm text-zinc-500">还没有 Webhook</div>
        <div v-else class="divide-y divide-edge">
          <div v-for="w in webhooks" :key="w.id" class="px-4 py-4">
            <div class="flex flex-wrap items-center gap-3">
              <div class="min-w-0 flex-1"><div class="flex flex-wrap items-center gap-2"><span class="text-sm text-white">{{ w.name }}</span><span class="chip">{{ appName(w.stack_id) }}</span><span class="chip">{{ runnerName(w.executor_id) }}</span></div><p class="mt-1 truncate font-mono text-[10px] text-zinc-500">重启 {{ w.restart_services.join(', ') || '无' }} · 参数 {{ Object.keys(w.params).length }} 个</p><div class="mt-2 flex flex-wrap items-center gap-x-3 gap-y-2"><div class="flex min-w-[260px] flex-1 items-center rounded-lg border border-edge bg-ink px-2 focus-within:border-accent"><input :value="fullURL(w.webhook_url)" readonly class="min-w-0 flex-1 border-0 bg-transparent py-1.5 font-mono text-[10px] text-zinc-300 outline-none" /><button type="button" class="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-zinc-500 transition-colors hover:bg-white/5 hover:text-zinc-200" title="复制 Webhook URL" aria-label="复制 Webhook URL" @click="copy(fullURL(w.webhook_url))"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" class="h-4 w-4"><rect x="9" y="9" width="11" height="11" rx="2" /><path d="M5 15V6a2 2 0 0 1 2-2h9" /></svg></button><button type="button" class="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-zinc-500 transition-colors hover:bg-white/5 hover:text-zinc-200" title="重新生成 Webhook URL" aria-label="重新生成 Webhook URL" @click="regenerate(w)"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" class="h-4 w-4"><path d="M20 11a8 8 0 0 0-14.9-3M4 5v4h4M4 13a8 8 0 0 0 14.9 3M20 19v-4h-4" /></svg></button></div><label class="flex shrink-0 items-center gap-1 text-[10px] text-zinc-500">启用<button type="button" role="switch" :aria-checked="w.enabled" :title="w.enabled ? '停用 Webhook' : '启用 Webhook'" class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors" :class="w.enabled ? 'bg-emerald-500/80' : 'bg-zinc-700'" @click="toggleWebhook(w)"><span class="inline-block h-4 w-4 transform rounded-full bg-white transition-transform" :class="w.enabled ? 'translate-x-[1.1rem]' : 'translate-x-0.5'" /></button></label><label class="flex shrink-0 items-center gap-1 text-[10px] text-zinc-500">校验<button type="button" role="switch" :aria-checked="w.verify_signature" :title="w.verify_signature ? '关闭签名校验' : '开启签名校验'" class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors" :class="w.verify_signature ? 'bg-emerald-500/80' : 'bg-amber-500/70'" @click="toggleVerify(w)"><span class="inline-block h-4 w-4 transform rounded-full bg-white transition-transform" :class="w.verify_signature ? 'translate-x-[1.1rem]' : 'translate-x-0.5'" /></button></label></div></div>
              <div class="flex flex-wrap items-center justify-end gap-2"><button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="editWebhook(w)">编辑</button><button class="btn-danger !px-2.5 !py-1.5 text-xs" @click="removeWebhook(w)">删除</button></div>
            </div>
            <div v-if="webhookSecret && editWebhookID === w.id" class="mt-2 rounded-lg border border-amber-900/60 bg-amber-950/20 p-2"><p class="text-[10px] text-amber-200">Secret 只显示一次：</p><div class="mt-1 flex gap-1"><input :value="webhookSecret" readonly class="input font-mono text-[10px]" /><button class="btn-ghost shrink-0 whitespace-nowrap !px-2 !py-1 text-xs" @click="copy(webhookSecret)">复制</button></div></div>
          </div>
        </div>
      </section>
    </template>
    <template v-if="tab === 'logs'">
      <section class="card overflow-hidden">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-edge px-4 py-3">
          <h2 class="text-sm font-medium text-white">执行日志</h2>
          <select v-model.number="logWebhookID" class="input !w-auto !py-1 text-xs" @change="loadLogs"><option :value="0">全部 Webhook</option><option v-for="w in webhooks" :key="w.id" :value="w.id">{{ w.name }}</option></select>
        </div>
        <div v-if="logsLoading" class="px-4 py-10 text-center text-sm text-zinc-500">读取中...</div>
        <div v-else-if="!logs.length" class="px-4 py-10 text-center text-sm text-zinc-500">暂无执行记录</div>
        <div v-else class="divide-y divide-edge">
          <div v-for="r in logs" :key="r.id" class="px-4 py-4">
            <div class="flex flex-wrap items-start gap-3">
              <span class="mt-1 h-2 w-2 shrink-0 rounded-full" :class="r.status === 'succeeded' ? 'bg-emerald-400' : r.status === 'skipped' ? 'bg-zinc-500' : r.status === 'running' ? 'bg-amber-400' : 'bg-red-400'" />
              <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center gap-2"><span class="text-sm text-white">{{ r.webhook_name || '已删除 Webhook' }}</span><span class="chip" :class="r.status === 'succeeded' ? 'text-emerald-300' : r.status === 'skipped' ? 'text-zinc-400' : 'text-red-300'">{{ r.status }}</span><span class="chip font-mono">#{{ r.id }}</span></div>
                <p class="mt-1 text-[10px] text-zinc-500">{{ r.branch || '—' }} · {{ r.commit?.slice(0, 12) || '—' }} · 开始 {{ formatDate(r.started_at) }} · 结束 {{ formatDate(r.finished_at) }} · 耗时 {{ durationOf(r) }}</p>
                <p v-if="r.error" class="mt-1 text-xs text-red-300">{{ r.error }}</p>
                <details class="mt-2"><summary class="cursor-pointer text-[10px] text-zinc-500">查看输出</summary><pre class="mt-2 max-h-80 overflow-auto whitespace-pre-wrap rounded-lg bg-black/30 p-3 font-mono text-[10px] leading-5 text-zinc-300">{{ r.output || '（无输出）' }}</pre></details>
              </div>
            </div>
          </div>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.tab { @apply border-b-2 border-transparent px-3 py-2 text-sm text-zinc-500 hover:text-zinc-200; }
.tab.active { @apply border-accent text-white; }
</style>
