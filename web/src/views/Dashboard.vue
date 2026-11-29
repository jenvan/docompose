<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, formatDate, type Deployment, type Site } from '../lib/api'

type Counts = {
  stacks_total: number
  stacks_running: number
  stacks_unhealthy: number
  sites_total: number
  sites_enabled: number
  certificates_total: number
  certificates_expiring: number
  certificates_expired: number
  deployments_today: number
  deployments_failed_today: number
}
type Attention = { type: string; severity: string; title: string; detail: string; target: string }
type Dashboard = {
  counts: Counts
  sites: Site[]
  caddy: { status: string; panel_host: string }
  engine_available: boolean
  queue: number
  attention: Attention[]
  recent_deployments: (Deployment & { stack_name: string })[]
  certificates: { total: number; expiring: number; expired: number }
  generated_at: string
}

const data = ref<Dashboard | null>(null)
const error = ref('')
const loading = ref(true)
let timer: number | undefined

const counts = computed(() => data.value?.counts)
const attention = computed(() => data.value?.attention || [])
const recent = computed(() => data.value?.recent_deployments || [])

async function refresh() {
  try {
    data.value = await api.get<Dashboard>('/dashboard')
    error.value = ''
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  refresh()
  timer = window.setInterval(refresh, 15000)
})
onUnmounted(() => {
  if (timer) window.clearInterval(timer)
})

function statusLabel(s: string) {
  return s === 'healthy' ? '运行中' : s === 'degraded' ? '异常' : s === 'deploying' ? '部署中' : s
}
function deploymentStatus(s: string) {
  if (s === 'succeeded') return 'text-emerald-300'
  if (s === 'failed' || s === 'rollback_failed') return 'text-red-300'
  if (s === 'running' || s === 'deploying') return 'text-amber-300'
  return 'text-zinc-400'
}
</script>

<template>
  <div>
    <div class="mb-7 flex items-end justify-between">
      <div>
        <p class="text-[10px] uppercase tracking-[0.25em] text-zinc-600">Overview</p>
        <h1 class="mt-1 text-2xl font-semibold tracking-tight text-white">概览</h1>
        <p class="mt-1 text-sm text-zinc-500">当前实例的运行摘要，只读，15 秒刷新。</p>
      </div>
      <button class="btn-ghost" :disabled="loading" @click="refresh">{{ loading ? '刷新中...' : '刷新' }}</button>
    </div>

    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>

    <div v-if="counts" class="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <div class="card p-4">
        <div class="flex items-center justify-between text-xs text-zinc-500"><span>Stacks</span><span class="font-mono text-zinc-600">stack</span></div>
        <p class="mt-3 text-3xl font-semibold text-white">{{ counts.stacks_running }}<span class="text-base text-zinc-600"> / {{ counts.stacks_total }}</span></p>
        <p class="mt-1 text-xs" :class="counts.stacks_unhealthy ? 'text-red-300' : 'text-zinc-500'">{{ counts.stacks_unhealthy }} 个异常</p>
      </div>
      <div class="card p-4">
        <div class="flex items-center justify-between text-xs text-zinc-500"><span>站点</span><span class="font-mono text-zinc-600">site</span></div>
        <p class="mt-3 text-3xl font-semibold text-white">{{ counts.sites_enabled }}<span class="text-base text-zinc-600"> / {{ counts.sites_total }}</span></p>
        <p class="mt-1 text-xs text-zinc-500">已启用站点</p>
      </div>
      <div class="card p-4">
        <div class="flex items-center justify-between text-xs text-zinc-500"><span>部署队列</span><span class="font-mono text-zinc-600">queue</span></div>
        <p class="mt-3 text-3xl font-semibold text-white">{{ data?.queue ?? 0 }}</p>
        <p class="mt-1 text-xs text-zinc-500">今日部署 {{ counts.deployments_today }} 次</p>
      </div>
      <div class="card p-4">
        <div class="flex items-center justify-between text-xs text-zinc-500"><span>Caddy</span><span class="font-mono text-zinc-600">edge</span></div>
        <p class="mt-3 flex items-center gap-2 text-2xl font-semibold" :class="data?.caddy.status === 'online' ? 'text-emerald-300' : 'text-amber-300'">
          <span class="h-2.5 w-2.5 rounded-full" :class="data?.caddy.status === 'online' ? 'bg-emerald-400' : 'bg-amber-400'" />
          {{ data?.caddy.status === 'online' ? '在线' : '不可达' }}
        </p>
        <p class="mt-1 truncate text-xs text-zinc-500">{{ data?.caddy.panel_host || '未配置面板域名' }}</p>
      </div>
    </div>

    <div class="mt-6 grid gap-6 xl:grid-cols-[1.2fr_0.8fr]">
      <section class="card overflow-hidden">
        <div class="flex items-center justify-between border-b border-edge px-4 py-3">
          <h2 class="text-sm font-medium text-white">需要关注</h2>
          <span class="chip">{{ attention.length }}</span>
        </div>
        <div v-if="!attention.length" class="px-4 py-10 text-center text-sm text-zinc-600">没有需要处理的事项</div>
        <ul v-else class="divide-y divide-edge">
          <li v-for="(a, i) in attention" :key="i" class="flex gap-3 px-4 py-3">
            <span class="mt-1.5 h-2 w-2 shrink-0 rounded-full" :class="a.severity === 'critical' ? 'bg-red-400' : 'bg-amber-400'" />
            <div class="min-w-0 flex-1">
              <p class="text-sm text-zinc-200">{{ a.title }}</p>
              <p class="mt-0.5 text-xs text-zinc-500">{{ a.detail }}</p>
            </div>
            <router-link :to="a.target" class="text-xs text-accent hover:underline">查看</router-link>
          </li>
        </ul>
      </section>

      <section class="card overflow-hidden">
        <div class="flex items-center justify-between border-b border-edge px-4 py-3">
          <h2 class="text-sm font-medium text-white">快捷操作</h2>
        </div>
        <div class="grid gap-2 p-4">
          <router-link to="/stacks?new=1" class="btn-ghost justify-between"><span>新建 Stack</span><span class="text-zinc-600">→</span></router-link>
          <router-link to="/sites?new=1" class="btn-ghost justify-between"><span>新建站点</span><span class="text-zinc-600">→</span></router-link>
          <router-link to="/system/certificates" class="btn-ghost justify-between"><span>管理证书</span><span class="text-zinc-600">→</span></router-link>
          <router-link to="/system/tokens" class="btn-ghost justify-between"><span>创建 API Token</span><span class="text-zinc-600">→</span></router-link>
        </div>
      </section>
    </div>

    <section class="card mt-6 overflow-hidden">
      <div class="flex items-center justify-between border-b border-edge px-4 py-3">
        <h2 class="text-sm font-medium text-white">最近部署</h2>
        <span class="text-xs text-zinc-600">{{ data ? formatDate(data.generated_at) : '' }}</span>
      </div>
      <div v-if="!recent.length" class="px-4 py-10 text-center text-sm text-zinc-600">还没有部署记录</div>
      <table v-else class="w-full text-left text-sm">
        <thead class="border-b border-edge text-[10px] uppercase tracking-wide text-zinc-600">
          <tr><th class="px-4 py-2 font-medium">Stack</th><th class="px-4 py-2 font-medium">状态</th><th class="px-4 py-2 font-medium">触发</th><th class="px-4 py-2 font-medium">时间</th></tr>
        </thead>
        <tbody class="divide-y divide-edge">
          <tr v-for="d in recent" :key="d.id">
            <td class="px-4 py-3 font-mono text-xs text-zinc-200">{{ d.stack_name }}</td>
            <td class="px-4 py-3 text-xs" :class="deploymentStatus(d.status)">{{ d.status }}</td>
            <td class="px-4 py-3 text-xs text-zinc-500">{{ d.trigger_type }}</td>
            <td class="px-4 py-3 text-xs text-zinc-500">{{ formatDate(d.started_at) }}</td>
          </tr>
        </tbody>
      </table>
    </section>

    <div class="mt-6 grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <div class="card p-4"><p class="text-xs text-zinc-500">证书</p><p class="mt-2 text-xl text-white">{{ data?.certificates.total }}</p><p class="text-xs text-zinc-600">{{ data?.certificates.expiring }} 临期 · {{ data?.certificates.expired }} 过期</p></div>
      <div class="card p-4"><p class="text-xs text-zinc-500">今日失败</p><p class="mt-2 text-xl text-white">{{ counts?.deployments_failed_today }}</p><p class="text-xs text-zinc-600">部署失败/回滚失败</p></div>
      <div class="card p-4">
        <p class="text-xs text-zinc-500">容器部署引擎</p>
        <p class="mt-2 flex items-center gap-2 text-lg font-medium" :class="data?.engine_available ? 'text-emerald-300' : 'text-amber-300'"><span class="h-2 w-2 rounded-full" :class="data?.engine_available ? 'bg-emerald-400' : 'bg-amber-400'" />{{ data?.engine_available ? 'Docker 可用' : 'Docker 不可用' }}</p>
        <p class="mt-1 text-xs text-zinc-600">Compose SDK · 所有 Stack 共享</p>
      </div>
      <div class="card p-4"><p class="text-xs text-zinc-500">运行摘要</p><p class="mt-2 text-sm text-zinc-300">{{ statusLabel(counts?.stacks_running ? 'healthy' : 'degraded') }} · 只读视图</p><p class="text-xs text-zinc-600">详情请进入对应模块</p></div>
    </div>
  </div>
</template>
