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

async function changePassword() {
  error.value = ''
  notice.value = ''
  try {
    await api.post('/auth/password', { old_password: password.old_password, new_password: password.new_password })
    password.old_password = ''
    password.new_password = ''
    notice.value = '密码已修改并立即生效；其他会话已失效，当前会话保留；无需重启'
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
      <p class="mt-1 text-sm text-zinc-500">启动基础设施只读；低频高级项集中在这里。</p>
    </div>

    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>
    <p v-if="notice" class="mb-4 rounded-lg border border-emerald-900/60 bg-emerald-950/30 px-3 py-2 text-sm text-emerald-300">{{ notice }}</p>

    <div class="grid gap-5 xl:grid-cols-2">
      <section class="card p-5">
        <h2 class="text-sm font-medium text-white">实例</h2>
        <dl class="mt-4 space-y-3 text-sm">
          <div class="flex justify-between gap-4"><dt class="text-zinc-500">版本</dt><dd class="font-mono text-zinc-200">{{ info?.version }}</dd></div>
          <div class="flex justify-between gap-4"><dt class="text-zinc-500">运行时长</dt><dd class="text-zinc-200">{{ info ? duration(info.uptime_seconds) : '—' }}</dd></div>
          <div class="flex justify-between gap-4"><dt class="text-zinc-500">面板域名</dt><dd class="font-mono text-zinc-200">{{ info?.panel_host || '未配置' }}</dd></div>
          <div class="flex justify-between gap-4"><dt class="text-zinc-500">面板上游</dt><dd class="font-mono text-zinc-200">{{ info?.panel_upstream }}</dd></div>
          <div class="flex justify-between gap-4"><dt class="text-zinc-500">部署并发</dt><dd class="text-zinc-200">{{ info?.global_concurrency }}</dd></div>
          <div class="flex justify-between gap-4"><dt class="text-zinc-500">默认自动回滚</dt><dd class="text-zinc-200">{{ info?.auto_rollback_default ? '开启' : '关闭' }}</dd></div>
        </dl>
      </section>

      <section class="card p-5">
        <div class="flex items-center justify-between"><h2 class="text-sm font-medium text-white">Caddy</h2><span class="chip" :class="info?.caddy_status === 'online' ? 'border-emerald-900/60 text-emerald-300' : 'border-amber-900/60 text-amber-300'">{{ info?.caddy_status }}</span></div>
        <p class="mt-4 font-mono text-xs text-zinc-500">{{ info?.caddy_socket }}</p>
        <p class="mt-2 text-xs text-zinc-500">容器 {{ info?.caddy_container }} · {{ info?.caddy_container_status }}</p>
        <p class="mt-2 text-xs text-zinc-600">面板路由只读；Caddy 不可达时管理面仍可通过 127.0.0.1:8080 break-glass 访问。</p>
        <div class="mt-4 flex flex-wrap gap-2"><button class="btn-ghost" :disabled="pushing" @click="pushCaddy">{{ pushing ? '推送中...' : '重新推送配置' }}</button><button class="btn-ghost" :disabled="caddyBusy" @click="caddyAction('start')">启动 Caddy</button><button class="btn-danger" :disabled="caddyBusy" @click="caddyAction('stop')">停止 Caddy</button></div>
      </section>

      <section class="card p-5">
        <h2 class="text-sm font-medium text-white">路径</h2>
        <p class="mt-2 text-xs text-zinc-500">宿主机运行数据都在 <code class="font-mono text-zinc-300">DOCOMPOSE_ROOT</code> 的子目录；容器内路径是挂载后的映射。</p>
        <dl class="mt-4 space-y-3 text-xs">
          <div><dt class="text-zinc-500">DOCOMPOSE_ROOT</dt><dd class="mt-1 break-all font-mono text-accent">{{ info?.host_root || '未设置 DOCOMPOSE_ROOT' }}</dd></div>
          <div><dt class="text-zinc-500">宿主机 data</dt><dd class="mt-1 break-all font-mono text-zinc-300">{{ info?.host_data_dir || '—' }}</dd></div>
          <div><dt class="text-zinc-500">宿主机 stacks</dt><dd class="mt-1 break-all font-mono text-zinc-300">{{ info?.host_stacks_root || info?.stacks_root }}</dd></div>
          <div><dt class="text-zinc-500">宿主机 caddy</dt><dd class="mt-1 break-all font-mono text-zinc-300">{{ info?.host_caddy_root || '—' }}</dd></div>
          <div><dt class="text-zinc-500">宿主机 admin socket</dt><dd class="mt-1 break-all font-mono text-zinc-300">{{ info?.host_caddy_admin || '—' }}</dd></div>
          <div class="border-t border-edge pt-3"><dt class="text-zinc-500">容器内 data / SQLite</dt><dd class="mt-1 break-all font-mono text-zinc-400">{{ info?.data_dir }} · {{ info?.db_path }}</dd></div>
          <div><dt class="text-zinc-500">容器内 certs / admin socket</dt><dd class="mt-1 break-all font-mono text-zinc-400">{{ info?.certs_dir }} · {{ info?.caddy_socket }}</dd></div>
        </dl>
        <p class="mt-4 rounded-lg border border-edge bg-ink px-3 py-2 text-[10px] leading-5 text-zinc-500">部署用的 <code class="font-mono">.env</code> / <code class="font-mono">config.yaml</code> 与 <code class="font-mono">compose.yaml</code> 同目录，不属于运行数据目录；它们不会被打包进镜像。</p>
      </section>

      <section class="card p-5">
        <h2 class="text-sm font-medium text-white">修改密码</h2>
        <p class="mt-2 text-xs leading-5 text-zinc-500">密码只保存为 Argon2id 哈希，位于 SQLite 的 <code class="font-mono text-zinc-300">admin_users.password_hash</code>（宿主机 <code class="font-mono text-zinc-300">{{ info?.host_data_dir || 'data' }}/docompose.db</code>）。修改后立即生效，不需要也不会自动重启服务；其他浏览器会话失效，当前会话保留。</p>
        <form class="mt-4 space-y-3" @submit.prevent="changePassword">
          <label class="block"><span class="label">当前密码</span><input v-model="password.old_password" type="password" class="input" autocomplete="current-password" required /></label>
          <label class="block"><span class="label">新密码（至少 8 位）</span><input v-model="password.new_password" type="password" class="input" autocomplete="new-password" minlength="8" required /></label>
          <button class="btn-primary">更新密码</button>
        </form>
      </section>
    </div>

    <section class="card mt-5 p-5">
      <h2 class="text-sm font-medium text-white">备份检查清单</h2>
      <div class="mt-3 grid gap-2 text-xs text-zinc-400 sm:grid-cols-2">
        <p>□ 备份 data/（SQLite 使用 .backup）</p><p>□ 备份 stacks/ 与修订快照</p>
        <p>□ 备份 caddy/（证书、autosave）</p><p>□ 单独安全保存 .env / APP_SECRET_KEY</p>
        <p>□ 恢复前停止 Docompose 与 Caddy</p><p>□ 备份介质加密或访问受控</p>
      </div>
    </section>
  </div>
</template>
