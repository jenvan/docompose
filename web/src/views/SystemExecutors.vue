<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { api } from '../lib/api'

type Executor = {
  id: number; name: string; kind: string; stack_id: number; service_name: string; script_path: string
  required_params: string; timeout_seconds: number; enabled: boolean
}
type Stack = { id: number; name: string }
type Service = { name: string }
const executors = ref<Executor[]>([])
const stacks = ref<Stack[]>([])
const services = ref<Service[]>([])
const error = ref('')
const notice = ref('')
const saving = ref(false)
const editID = ref<number | null>(null)
const form = reactive({ name: '', kind: 'hook', stack_id: 0, service_name: '', script_path: '', required_params: '', timeout_seconds: 600, enabled: true })

async function load() {
  error.value = ''
  try {
    const [ex, st] = await Promise.all([api.get<{ executors: Executor[] }>('/hook-executors'), api.get<{ stacks: Stack[] }>('/stacks')])
    executors.value = ex.executors || []
    stacks.value = st.stacks || []
  } catch (err) { error.value = (err as Error).message }
}
function reset() {
  editID.value = null
  Object.assign(form, { name: '', kind: 'hook', stack_id: 0, service_name: '', script_path: '', required_params: '', timeout_seconds: 600, enabled: true })
  services.value = []
}
async function loadServices(stackID: number) {
  services.value = []
  form.service_name = ''
  if (!stackID) return
  try {
    const data = await api.get<{ services: Service[] }>(`/stacks/${stackID}/services`)
    services.value = data.services || []
    if (services.value.length && !form.service_name) form.service_name = services.value[0].name
  } catch { services.value = [] }
}
async function edit(e: Executor) {
  editID.value = e.id
  Object.assign(form, e)
  await loadServices(e.stack_id)
}
function stackName(id: number) { return stacks.value.find((s) => s.id === id)?.name || `#${id}` }
async function save() {
  error.value = ''; notice.value = ''; saving.value = true
  try {
    if (editID.value) await api.put(`/hook-executors/${editID.value}`, form)
    else await api.post('/hook-executors', form)
    notice.value = '执行器已保存'
    reset(); await load()
  } catch (err) { error.value = (err as Error).message } finally { saving.value = false }
}
async function remove(e: Executor) {
  if (!window.confirm(`删除执行器「${e.name}」？`)) return
  try { await api.del(`/hook-executors/${e.id}`); await load() } catch (err) { error.value = (err as Error).message }
}
onMounted(load)
</script>

<template>
  <div>
    <div class="mb-7">
      <p class="text-[10px] uppercase tracking-[0.25em] text-zinc-600">System / Executors</p>
      <h1 class="mt-1 text-2xl font-semibold tracking-tight text-white">执行器</h1>
      <p class="mt-1 text-sm text-zinc-500">注册 Hook / Build Runner 容器；应用在概览中绑定执行器。</p>
    </div>
    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>
    <p v-if="notice" class="mb-4 rounded-lg border border-emerald-900/60 bg-emerald-950/30 px-3 py-2 text-sm text-emerald-300">{{ notice }}</p>

    <section class="card mb-6 p-5">
      <div class="flex items-center justify-between"><h2 class="text-sm font-medium text-white">{{ editID ? '编辑执行器' : '新建执行器' }}</h2><button v-if="editID" class="btn-ghost" @click="reset">取消编辑</button></div>
      <form class="mt-4 grid gap-3 lg:grid-cols-2" @submit.prevent="save">
        <label class="block"><span class="label">名称</span><input v-model="form.name" class="input" placeholder="php-generic" required /></label>
        <label class="block"><span class="label">类型</span><select v-model="form.kind" class="input"><option value="hook">Hook Runner</option><option value="build">Build Runner</option></select></label>
        <label class="block"><span class="label">应用</span><select v-model.number="form.stack_id" class="input" required @change="loadServices(form.stack_id)"><option :value="0">选择应用</option><option v-for="st in stacks" :key="st.id" :value="st.id">{{ st.name }}</option></select></label>
        <label class="block"><span class="label">服务</span><select v-model="form.service_name" class="input" required :disabled="!form.stack_id"><option value="">选择 service</option><option v-for="svc in services" :key="svc.name" :value="svc.name">{{ svc.name }}</option></select></label>
        <label class="block"><span class="label">固定脚本路径</span><input v-model="form.script_path" class="input font-mono" placeholder="/opt/hooks/php-deploy.sh" required /></label>
        <label class="block"><span class="label">必填参数（逗号分隔）</span><input v-model="form.required_params" class="input font-mono" placeholder="APP_DIR,COMPOSER_MODE" /></label>
        <label class="block"><span class="label">超时（秒）</span><input v-model.number="form.timeout_seconds" type="number" min="10" max="3600" class="input font-mono" /></label>
        <label class="flex items-center gap-2 text-sm text-zinc-300"><input v-model="form.enabled" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> 启用</label>
        <div class="flex justify-end lg:col-span-2"><button class="btn-primary" :disabled="saving">{{ saving ? '保存中...' : '保存执行器' }}</button></div>
      </form>
      <p class="mt-3 text-[10px] text-zinc-500">Runner 容器由用户预先创建并挂载代码目录；Docompose 只通过 Docker exec 执行固定脚本，不执行 webhook 传入的命令。</p>
    </section>

    <section class="card overflow-hidden">
      <div class="border-b border-edge px-4 py-3"><h2 class="text-sm font-medium text-white">执行器列表</h2></div>
      <div v-if="!executors.length" class="px-4 py-10 text-center text-sm text-zinc-500">还没有执行器</div>
      <div v-else class="divide-y divide-edge">
        <div v-for="e in executors" :key="e.id" class="flex flex-wrap items-center gap-3 px-4 py-4">
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-2"><span class="text-sm text-white">{{ e.name }}</span><span class="chip">{{ e.kind }}</span><span class="chip" :class="e.enabled ? 'border-emerald-900/60 text-emerald-300' : ''">{{ e.enabled ? '启用' : '停用' }}</span></div>
            <p class="mt-1 truncate font-mono text-[10px] text-zinc-500">{{ stackName(e.stack_id) }} / {{ e.service_name }} · {{ e.script_path }}</p>
            <p class="mt-0.5 text-[10px] text-zinc-600">必填参数：{{ e.required_params || '无' }} · 超时 {{ e.timeout_seconds }}s</p>
          </div>
          <button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="edit(e)">编辑</button>
          <button class="btn-danger !px-2.5 !py-1.5 text-xs" @click="remove(e)">删除</button>
        </div>
      </div>
    </section>
  </div>
</template>
