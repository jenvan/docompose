<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { api } from '../lib/api'

type SystemInfo = {
  version: string
  uptime_seconds: number
  panel_host: string
  panel_upstream: string
  caddy_socket: string
  caddy_status: string
  engine_available: boolean
  caddy_container: string
  caddy_container_status: string
  data_dir: string
  db_path: string
  stacks_root: string
  certs_dir: string
  host_root?: string
  host_data_dir?: string
  host_stacks_root?: string
  host_caddy_root?: string
  host_caddy_admin?: string
  host_caddy_certs?: string
  global_concurrency: number
  auto_rollback_default: boolean
}

const info = ref<SystemInfo | null>(null)
const error = ref('')
const notice = ref('')
const pushing = ref(false)
const caddyBusy = ref(false)
const password = reactive({ old_password: '', new_password: '' })
const upgradeCommand = `# 在包含 compose.yaml 的部署目录执行
# 将 v0.1.1 替换为目标版本
DOCOMPOSE_VERSION=v0.1.1 docker compose build --pull docompose
docker compose up -d --no-deps docompose`

async function load() {
  try {
    info.value = await api.get<SystemInfo>('/system')
  } catch (err) {
    error.value = (err as Error).message
  }
}

async function pushCaddy() {
  pushing.value = true
  error.value = ''
  notice.value = ''
  try {
    await api.post('/system/caddy/push')
    notice.value = 'Caddy 配置已推送'
    await load()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    pushing.value = false
  }
}

async function caddyAction(action: 'start' | 'stop') {
  caddyBusy.value = true
  error.value = ''
  notice.value = ''
  try {
    await api.post(`/system/caddy/${action}`)
    notice.value = action === 'start' ? 'Caddy 已启动并推送配置' : 'Caddy 已停止；请使用 127.0.0.1:8080 break-glass 继续管理'
    await load()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    caddyBusy.value = false
  }
}

async function copyUpgradeCommand() {
  try {
    await navigator.clipboard.writeText(upgradeCommand)
    notice.value = '升级命令已复制'
  } catch {
    error.value = '浏览器不允许访问剪贴板，请手动复制命令'
  }
}

async function changePassword() {
  error.value = ''
  notice.value = ''
  try {
    await api.post('/auth/password', { old_password: password.old_password, new_password: password.new_password })
    password.old_password = ''
    password.new_password = ''
    notice.value = '密码已更新，其他会话已退出'
  } catch (err) {
    error.value = (err as Error).message
  }
}

function duration(seconds: number) {
  if (!seconds) return '0m'
  const d = Math.floor(seconds / 86400)
  const h = Math.floor((seconds % 86400) / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  return [d ? `${d}d` : '', h ? `${h}h` : '', `${m}m`].filter(Boolean).join(' ')
}

onMounted(load)
</script>

<template>
  <div>
    <div class="mb-7">
      <p class="text-[10px] uppercase tracking-[0.25em] text-zinc-600">System / Settings</p>
      <h1 class="mt-1 text-2xl font-semibold tracking-tight text-white">系统设置</h1>
      <p class="mt-1 text-sm text-zinc-500">实例、入口与运行路径。</p>
    </div>

    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>
    <p v-if="notice" class="mb-4 rounded-lg border border-emerald-900/60 bg-emerald-950/30 px-3 py-2 text-sm text-emerald-300">{{ notice }}</p>

    <section class="card mb-5 p-4">
      <div class="grid gap-4 sm:grid-cols-2 xl:grid-cols-5">
        <div><p class="text-[10px] uppercase tracking-wide text-zinc-600">版本</p><p class="mt-1 font-mono text-sm text-zinc-200">{{ info?.version || '—' }}</p></div>
        <div><p class="text-[10px] uppercase tracking-wide text-zinc-600">运行时长</p><p class="mt-1 text-sm text-zinc-200">{{ info ? duration(info.uptime_seconds) : '—' }}</p></div>
        <div><p class="text-[10px] uppercase tracking-wide text-zinc-600">面板域名</p><p class="mt-1 truncate font-mono text-sm text-zinc-200">{{ info?.panel_host || '未配置' }}</p></div>
        <div><p class="text-[10px] uppercase tracking-wide text-zinc-600">Caddy</p><p class="mt-1 flex items-center gap-2 text-sm" :class="info?.caddy_status === 'online' ? 'text-emerald-300' : 'text-amber-300'"><span class="h-2 w-2 rounded-full" :class="info?.caddy_status === 'online' ? 'bg-emerald-400' : 'bg-amber-400'" />{{ info?.caddy_status === 'online' ? '在线' : '不可达' }}</p></div>
        <div><p class="text-[10px] uppercase tracking-wide text-zinc-600">容器引擎</p><p class="mt-1 flex items-center gap-2 text-sm" :class="info?.engine_available ? 'text-emerald-300' : 'text-amber-300'"><span class="h-2 w-2 rounded-full" :class="info?.engine_available ? 'bg-emerald-400' : 'bg-amber-400'" />{{ info?.engine_available ? '可用' : '不可用' }}</p></div>
      </div>
    </section>

    <div class="grid gap-5 xl:grid-cols-2">
      <section class="card p-5">
        <div class="flex items-center justify-between"><h2 class="text-sm font-medium text-white">入口与 Caddy</h2><span class="chip" :class="info?.caddy_status === 'online' ? 'border-emerald-900/60 text-emerald-300' : 'border-amber-900/60 text-amber-300'">{{ info?.caddy_status === 'online' ? '在线' : '不可达' }}</span></div>
        <dl class="mt-4 space-y-3 text-sm">
          <div class="flex justify-between gap-4"><dt class="text-zinc-500">面板域名</dt><dd class="truncate font-mono text-zinc-200">{{ info?.panel_host || '未配置' }}</dd></div>
          <div class="flex justify-between gap-4"><dt class="text-zinc-500">Admin socket</dt><dd class="truncate font-mono text-zinc-400">{{ info?.caddy_socket || '—' }}</dd></div>
        </dl>
        <p class="mt-3 text-xs leading-5 text-zinc-500">面板路由只读；Caddy 不可达时可用本机 8080 继续管理。</p>
        <div class="mt-4 flex flex-wrap gap-2"><button class="btn-ghost" :disabled="pushing" @click="pushCaddy">{{ pushing ? '推送中...' : '重新推送配置' }}</button><button class="btn-ghost" :disabled="caddyBusy" @click="caddyAction('start')">启动</button><button class="btn-danger" :disabled="caddyBusy" @click="caddyAction('stop')">停止</button></div>
      </section>

      <section class="card p-5">
        <h2 class="text-sm font-medium text-white">安全</h2>
        <p class="mt-2 text-xs leading-5 text-zinc-500">修改密码。保存后立即生效，其他浏览器会话将退出。</p>
        <form class="mt-4 space-y-3" @submit.prevent="changePassword">
          <label class="block"><span class="label">当前密码</span><input v-model="password.old_password" type="password" class="input" autocomplete="current-password" required /></label>
          <label class="block"><span class="label">新密码（至少 8 位）</span><input v-model="password.new_password" type="password" class="input" autocomplete="new-password" minlength="8" required /></label>
          <button class="btn-primary">更新密码</button>
        </form>
      </section>

      <section class="card p-5">
        <h2 class="text-sm font-medium text-white">运行路径</h2>
        <p class="mt-2 text-xs text-zinc-500">宿主机与容器内路径映射。</p>
        <details class="mt-4">
          <summary class="cursor-pointer text-xs text-accent">查看路径</summary>
          <dl class="mt-3 space-y-2 text-xs">
            <div><dt class="text-zinc-500">部署根目录</dt><dd class="mt-1 break-all font-mono text-zinc-300">{{ info?.host_root || '—' }}</dd></div>
            <div><dt class="text-zinc-500">数据目录</dt><dd class="mt-1 break-all font-mono text-zinc-300">{{ info?.host_data_dir || info?.data_dir || '—' }}</dd></div>
            <div><dt class="text-zinc-500">Stack 目录</dt><dd class="mt-1 break-all font-mono text-zinc-300">{{ info?.host_stacks_root || info?.stacks_root }}</dd></div>
            <div><dt class="text-zinc-500">Caddy 数据 / Admin</dt><dd class="mt-1 break-all font-mono text-zinc-300">{{ info?.host_caddy_root || '—' }} · {{ info?.host_caddy_admin || '—' }}</dd></div>
            <div class="border-t border-edge pt-2"><dt class="text-zinc-500">容器内数据 / 证书</dt><dd class="mt-1 break-all font-mono text-zinc-400">{{ info?.data_dir }} · {{ info?.certs_dir }}</dd></div>
          </dl>
        </details>
      </section>

      <section class="card p-5">
        <h2 class="text-sm font-medium text-white">备份</h2>
        <p class="mt-2 text-xs text-zinc-500">恢复前停止管理服务与 Caddy。</p>
        <ul class="mt-4 grid gap-2 text-xs text-zinc-400 sm:grid-cols-2">
          <li>□ 备份 data/ 与 SQLite</li>
          <li>□ 备份 stacks/ 与修订快照</li>
          <li>□ 备份 caddy/ 与证书</li>
          <li>□ 单独保存 .env 与密钥</li>
        </ul>
      </section>
    </div>

    <section class="card mt-5 p-5">
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 class="text-sm font-medium text-white">软件升级</h2>
          <p class="mt-2 text-xs leading-5 text-zinc-500">升级由宿主机执行，面板不替换自身容器。当前版本：<span class="font-mono text-zinc-300">{{ info?.version || '—' }}</span>。</p>
        </div>
        <span class="chip">外部执行</span>
      </div>
      <pre class="mt-4 overflow-auto rounded-lg border border-edge bg-black/30 p-3 font-mono text-[11px] leading-5 text-zinc-300">{{ upgradeCommand }}</pre>
      <div class="mt-3 flex flex-wrap items-center justify-between gap-2">
        <p class="text-[10px] leading-5 text-zinc-500">当前 compose 使用本地构建；也可以在 <code class="font-mono">.env</code> 中设置 <code class="font-mono">DOCOMPOSE_VERSION</code>。如果已改为 GHCR 镜像，可将前两行替换为 <code class="font-mono">docker compose pull docompose</code>。面板内自升级（B-lite）已列入二期。</p>
        <button class="btn-ghost !px-3 !py-1.5 text-xs" @click="copyUpgradeCommand">复制命令</button>
      </div>
    </section>
  </div>
</template>
