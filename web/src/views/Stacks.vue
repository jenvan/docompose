<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, formatDate, type Stack } from '../lib/api'
import { refreshStacks, useWorkspace } from '../lib/workspace'

const route = useRoute()
const router = useRouter()
const { state } = useWorkspace()
const error = ref('')
const saving = ref(false)
const scanning = ref(false)
const lifecycleBusy = ref<number | null>(null)
const notice = ref('')
const form = reactive({ name: '', compose: '', env: '', auto_rollback: true })
const createMode = ref<'form' | 'source'>('form')
const composeForm = reactive({ service: 'web', image: 'nginx:alpine', ports: '8080:80', restart: 'unless-stopped' })
const showNew = computed(() => route.query.new === '1')

const defaultCompose = (name: string) => `services:\n  ${name || 'app'}:\n    image: nginx:alpine\n    restart: unless-stopped\n    ports:\n      - "8080"\n`

watch(showNew, (v) => {
  if (v) {
    form.name = ''
    form.compose = defaultCompose('app')
    form.env = ''
    form.auto_rollback = true
    createMode.value = 'form'
    composeForm.service = 'web'
    composeForm.image = 'nginx:alpine'
    composeForm.ports = '8080:80'
    composeForm.restart = 'unless-stopped'
    error.value = ''
  }
}, { immediate: true })

onMounted(async () => {
  try {
    await refreshStacks()
  } catch (err) {
    error.value = (err as Error).message
  }
})

async function scan() {
  scanning.value = true
  error.value = ''
  notice.value = ''
  try {
    const data = await api.post<{ adopted: Stack[] }>('/stacks/scan')
    await refreshStacks()
    notice.value = data.adopted.length ? `已接管 ${data.adopted.length} 个已有目录` : '没有发现新的应用目录'
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    scanning.value = false
  }
}

function composeFromForm() {
  const service = composeForm.service.trim() || 'web'
  const lines = ['services:', `  ${service}:`, `    image: ${composeForm.image.trim() || 'nginx:alpine'}`]
  if (composeForm.restart) lines.push(`    restart: ${composeForm.restart}`)
  const ports = composeForm.ports.split(',').map((v) => v.trim()).filter(Boolean)
  if (ports.length) {
    lines.push('    ports:')
    for (const port of ports) lines.push(`      - "${port}"`)
  }
  return lines.join('\n') + '\n'
}

async function create() {
  error.value = ''
  saving.value = true
  try {
    const compose = createMode.value === 'form' ? composeFromForm() : form.compose
    if (!compose.trim()) throw new Error('compose.yaml 不能为空')
    const data = await api.post<{ stack: any }>('/stacks', {
      name: form.name.trim(),
      compose,
      env: form.env,
      auto_rollback: form.auto_rollback,
    })
    await refreshStacks()
    router.push(`/stacks/${data.stack.name}`)
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    saving.value = false
  }
}

function isRunning(s: Stack) {
  return !['stopped', 'idle', 'failed'].includes(s.status)
}

async function toggleStack(s: Stack) {
  if (lifecycleBusy.value !== null) return
  if (isRunning(s) && !window.confirm(`停止应用「${s.name}」的所有容器？`)) return
  lifecycleBusy.value = s.id
  error.value = ''
  try {
    await api.post(`/stacks/${s.id}/${isRunning(s) ? 'stop' : 'start'}`)
    await refreshStacks()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    lifecycleBusy.value = null
  }
}

async function remove(s: Stack) {
  if (!window.confirm(`删除应用「${s.name}」的元数据？文件默认保留。`)) return
  try {
    await api.del(`/stacks/${s.id}`)
    await refreshStacks()
  } catch (err) {
    error.value = (err as Error).message
  }
}

function statusLabel(s: string) {
  if (s === 'healthy') return '运行中'
  if (s === 'degraded') return '异常'
  if (s === 'failed') return '失败'
  if (s === 'deploying') return '部署中'
  if (s === 'rolling_back') return '回滚中'
  if (s === 'stopped') return '已停止'
  return '未部署'
}
function statusClass(s: string) {
  return s === 'healthy' ? 'text-emerald-300' : s === 'degraded' || s === 'failed' ? 'text-red-300' : 'text-zinc-500'
}
</script>

<template>
  <div>
    <div class="mb-7 flex items-end justify-between">
      <div>
        <p class="text-[10px] uppercase tracking-[0.25em] text-zinc-600">STACKS</p>
        <h1 class="mt-1 text-2xl font-semibold tracking-tight text-white">应用</h1>
        <p class="mt-1 text-sm text-zinc-500">管理 Compose 应用、修订与部署。</p>
      </div>
      <div class="flex gap-2"><button class="btn-ghost" :disabled="scanning" @click="scan">{{ scanning ? '扫描中...' : '扫描目录' }}</button><router-link to="/stacks?new=1" class="btn-primary">新建应用</router-link></div>
    </div>

    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>
    <p v-if="notice" class="mb-4 rounded-lg border border-emerald-900/60 bg-emerald-950/30 px-3 py-2 text-sm text-emerald-300">{{ notice }}</p>

    <section v-if="showNew" class="card mb-6 p-5">
      <div class="mb-4 flex items-center justify-between">
        <div><h2 class="text-sm font-medium text-white">新建应用</h2><p class="mt-1 text-xs text-zinc-500">目录名、Compose project name 与应用名保持一致。</p></div>
        <button class="btn-ghost" @click="router.replace('/stacks')">取消</button>
      </div>
      <form class="space-y-4" @submit.prevent="create">
        <div class="flex items-center justify-between">
          <span class="label !m-0">创建方式</span>
          <div class="inline-flex rounded-lg border border-edge p-0.5">
            <button type="button" class="btn-ghost !px-3 !py-1 text-xs" :class="createMode === 'form' ? '!bg-white/10 !text-white' : ''" @click="createMode = 'form'">表单</button>
            <button type="button" class="btn-ghost !px-3 !py-1 text-xs" :class="createMode === 'source' ? '!bg-white/10 !text-white' : ''" @click="createMode = 'source'">粘贴 compose/.env</button>
          </div>
        </div>
        <label class="block"><span class="label">名称</span><input v-model="form.name" class="input" placeholder="my-stack" required pattern="[a-z0-9][a-z0-9_-]*" /></label>
        <div v-if="createMode === 'form'" class="grid gap-4 sm:grid-cols-2">
          <label class="block"><span class="label">service 名称</span><input v-model="composeForm.service" class="input font-mono" placeholder="web" /></label>
          <label class="block"><span class="label">镜像</span><input v-model="composeForm.image" class="input font-mono" placeholder="nginx:alpine" /></label>
          <label class="block"><span class="label">端口（逗号分隔，可空）</span><input v-model="composeForm.ports" class="input font-mono" placeholder="8080:80" /></label>
          <label class="block"><span class="label">重启策略</span><select v-model="composeForm.restart" class="input"><option value="unless-stopped">unless-stopped</option><option value="always">always</option><option value="on-failure">on-failure</option><option value="no">no</option></select></label>
          <p class="text-[10px] text-zinc-500 sm:col-span-2">创建后可在编排页继续用表单或源码编辑；表单模式只覆盖常用字段。</p>
        </div>
        <div v-if="createMode === 'source'" class="grid gap-4 lg:grid-cols-2">
          <label class="block"><span class="label">compose.yaml</span><textarea v-model="form.compose" class="input min-h-[320px] font-mono text-xs" spellcheck="false" /></label>
          <label class="block"><span class="label">.env（明文 0600，API 默认脱敏）</span><textarea v-model="form.env" class="input min-h-[320px] font-mono text-xs" spellcheck="false" placeholder="KEY=value" /></label>
        </div>
        <label class="flex items-center gap-2 text-sm text-zinc-300"><input v-model="form.auto_rollback" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> API/CI 部署失败时自动回滚</label>
        <div class="flex justify-end gap-2"><button type="button" class="btn-ghost" @click="router.replace('/stacks')">取消</button><button class="btn-primary" :disabled="saving">{{ saving ? '创建中...' : '创建' }}</button></div>
      </form>
    </section>

    <section class="card overflow-hidden">
      <div class="flex items-center justify-between border-b border-edge px-4 py-3">
        <h2 class="text-sm font-medium text-white">全部应用</h2>
        <span class="chip">{{ state.stacks.length }}</span>
      </div>
      <div v-if="!state.stacks.length" class="px-4 py-16 text-center">
        <p class="text-sm text-zinc-400">还没有应用</p>
        <p class="mt-1 text-xs text-zinc-600">创建第一个 Compose 编排，或后续从已有目录扫描接管。</p>
        <router-link to="/stacks?new=1" class="btn-primary mt-5">新建应用</router-link>
      </div>
      <div v-else class="divide-y divide-edge">
        <div v-for="s in state.stacks" :key="s.id" class="flex flex-wrap items-center gap-4 px-4 py-4 hover:bg-zinc-900/40">
          <span class="h-2.5 w-2.5 shrink-0 rounded-full" :class="s.status === 'healthy' ? 'bg-emerald-400' : s.status === 'degraded' || s.status === 'failed' ? 'bg-red-400' : 'bg-zinc-600'" />
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-2">
              <router-link :to="`/stacks/${s.name}`" class="font-mono text-sm text-white hover:text-accent">{{ s.name }}</router-link>
              <span v-if="s.dirty" class="chip border-amber-900/60 text-amber-300">有未部署修改</span>
              <span class="chip">{{ s.auto_rollback ? '自动回滚' : '手动回滚' }}</span>
            </div>
            <p class="mt-1 text-[10px] text-zinc-500">{{ s.service_count ?? 0 }} 个服务 · {{ s.source === 'adopted' ? '已接管' : '已创建' }}</p>
            <p v-if="s.images?.length" class="mt-0.5 truncate font-mono text-[10px] text-zinc-500">{{ s.images.join(' · ') }}</p>
            <p class="mt-0.5 truncate font-mono text-[10px] text-zinc-600">{{ s.path }}</p>
          </div>
          <div class="flex shrink-0 flex-col items-end gap-2">
            <div class="text-right text-[10px] text-zinc-600">
              <p>更新 {{ formatDate(s.updated_at) }}</p>
            </div>
            <div class="flex items-center gap-2">
              <span class="text-[10px]" :class="statusClass(s.status)">{{ statusLabel(s.status) }}</span>
              <button type="button" role="switch" :aria-checked="isRunning(s)" :title="isRunning(s) ? '停止应用' : '启动应用'" :disabled="lifecycleBusy !== null" class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors disabled:opacity-50" :class="isRunning(s) ? 'bg-emerald-500/80' : 'bg-zinc-700'" @click="toggleStack(s)">
                <span class="inline-block h-4 w-4 transform rounded-full bg-white transition-transform" :class="isRunning(s) ? 'translate-x-[1.1rem]' : 'translate-x-0.5'" />
              </button>
              <router-link :to="`/stacks/${s.name}`" class="btn-ghost !px-2.5 !py-1.5 text-xs">编辑</router-link>
              <button class="btn-danger !px-2.5 !py-1.5 text-xs" @click="remove(s)">删除</button>
            </div>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>
