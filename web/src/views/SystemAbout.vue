<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { api, formatDate } from '../lib/api'

type UpgradeInfo = {
  current_version: string
  pending: boolean
  requested_version: string
  systemd_available?: boolean
  latest_version?: string
  latest_image?: string
  latest_image_digest?: string
  latest_release_url?: string
  latest_error?: string
  last?: {
    id?: string
    status?: string
    step?: string
    target_image?: string
    old_image?: string
    rollback_image?: string
    data_backup?: string
    started_at?: string
    updated_at?: string
    finished_at?: string
    error?: string
  }
}

type SystemInfo = {
  version: string
  uptime_seconds: number
  panel_host: string
  caddy_status: string
  engine_available: boolean
  data_dir: string
  stacks_root: string
  certs_dir: string
  host_root?: string
  host_data_dir?: string
  host_stacks_root?: string
  host_caddy_root?: string
  host_caddy_admin?: string
}

const info = ref<SystemInfo | null>(null)
const error = ref('')
const notice = ref('')
const totpEnabled = ref(false)
const ACR_IMAGE_BASE = 'crpi-mvl2ekt92j8iofou.cn-shenzhen.personal.cr.aliyuncs.com/jenvan/docompose'
const upgradeInfo = ref<UpgradeInfo | null>(null)
const upgradeForm = reactive({ version: '', password: '', totp_code: '' })
const upgradeBusy = ref(false)
const upgradeError = ref('')
const upgradeNotice = ref('')
let upgradePollTimer: number | undefined
const upgradeTargetVersion = computed(() => upgradeForm.version.trim() || upgradeInfo.value?.latest_version || upgradeInfo.value?.current_version || info.value?.version || 'vX.Y.Z')
const composeUpgradeCommand = computed(() => `# 常规 Compose 升级（不包含自动备份与回滚）
cd /data/docompose
export DOCOMPOSE_IMAGE=${ACR_IMAGE_BASE}:${upgradeTargetVersion.value}
docker compose pull docompose
docker compose up -d --no-deps docompose`)
const upgradeCommand = computed(() => `# 宿主机脚本（推荐，带备份、健康检查和回滚）
sudo /usr/local/sbin/docompose-upgrade apply ${upgradeTargetVersion.value}
sudo /usr/local/sbin/docompose-upgrade rollback
sudo /usr/local/sbin/docompose-upgrade status`)

async function load() {
  try {
    info.value = await api.get<SystemInfo>('/system')
    try {
      const totp = await api.get<{ enabled: boolean }>('/auth/totp')
      totpEnabled.value = totp.enabled
    } catch {
      totpEnabled.value = false
    }
    await loadUpgrade()
  } catch (err) {
    error.value = (err as Error).message
  }
}

async function loadUpgrade(light = false) {
  try {
    const previous = upgradeInfo.value
    const next = await api.get<UpgradeInfo>(light ? '/system/upgrade?light=1' : '/system/upgrade')
    if (light && previous) {
      next.latest_version = previous.latest_version
      next.latest_image = previous.latest_image
      next.latest_image_digest = previous.latest_image_digest
      next.latest_release_url = previous.latest_release_url
    }
    upgradeInfo.value = next
    if (next.latest_version && !upgradeForm.version) upgradeForm.version = next.latest_version
  } catch {
    if (!light) upgradeInfo.value = null
  }
}

function stopUpgradePoll() {
  if (upgradePollTimer !== undefined) {
    window.clearInterval(upgradePollTimer)
    upgradePollTimer = undefined
  }
}

function startUpgradePoll(target: string) {
  stopUpgradePoll()
  const deadline = Date.now() + 10 * 60 * 1000
  upgradePollTimer = window.setInterval(async () => {
    if (Date.now() > deadline) {
      stopUpgradePoll()
      upgradeError.value = '升级状态检查超时，请刷新页面或查看宿主机日志'
      return
    }
    try {
      await loadUpgrade(true)
    } catch {
      return
    }
    const last = upgradeInfo.value?.last
    if (!last || !last.target_image || !last.target_image.endsWith(':' + target)) return
    if (!['succeeded', 'rolled_back', 'recovery_required', 'failed'].includes(last.status || '')) return
    stopUpgradePoll()
    if (last.status === 'succeeded') upgradeNotice.value = `升级成功：${target}`
    else upgradeError.value = `升级未完成（${last.status}${last.error ? '：' + last.error : ''}）`
    await loadUpgrade()
  }, 3000)
}

onUnmounted(stopUpgradePoll)

async function copyCommand(value: string, label: string) {
  try {
    await navigator.clipboard.writeText(value)
    notice.value = `${label}已复制`
  } catch {
    error.value = '浏览器不允许访问剪贴板，请手动复制命令'
  }
}

async function submitUpgrade() {
  upgradeError.value = ''
  upgradeNotice.value = ''
  upgradeBusy.value = true
  try {
    await api.post('/system/upgrade', {
      version: upgradeForm.version.trim(),
      password: upgradeForm.password,
      totp_code: upgradeForm.totp_code.trim(),
    })
    upgradeNotice.value = '升级请求已提交。systemd 将执行宿主机升级脚本，管理页面会短暂不可用。'
    const target = upgradeForm.version.trim()
    upgradeForm.version = ''
    upgradeForm.password = ''
    upgradeForm.totp_code = ''
    await loadUpgrade()
    startUpgradePoll(target)
  } catch (err) {
    upgradeError.value = (err as Error).message
  } finally {
    upgradeBusy.value = false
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
      <p class="text-[10px] uppercase tracking-[0.25em] text-zinc-600">System / About</p>
      <h1 class="mt-1 text-2xl font-semibold tracking-tight text-white">关于</h1>
      <p class="mt-1 text-sm text-zinc-500">实例信息、运行路径与软件升级。</p>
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

    <section class="card mb-5 p-4">
      <h2 class="text-sm font-medium text-white">运行路径</h2>
      <p class="mt-1 text-xs text-zinc-500">宿主机与容器内路径映射。</p>
      <dl class="mt-3 grid gap-3 text-xs sm:grid-cols-2">
        <div><dt class="text-zinc-500">部署根目录</dt><dd class="mt-1 break-all font-mono text-zinc-300">{{ info?.host_root || '—' }}</dd></div>
        <div><dt class="text-zinc-500">数据目录</dt><dd class="mt-1 break-all font-mono text-zinc-300">{{ info?.host_data_dir || info?.data_dir || '—' }}</dd></div>
        <div><dt class="text-zinc-500">应用目录</dt><dd class="mt-1 break-all font-mono text-zinc-300">{{ info?.host_stacks_root || info?.stacks_root }}</dd></div>
        <div><dt class="text-zinc-500">Caddy 数据 / Admin</dt><dd class="mt-1 break-all font-mono text-zinc-300">{{ info?.host_caddy_root || '—' }} · {{ info?.host_caddy_admin || '—' }}</dd></div>
        <div class="border-t border-edge pt-2"><dt class="text-zinc-500">容器内数据 / 证书</dt><dd class="mt-1 break-all font-mono text-zinc-400">{{ info?.data_dir }} · {{ info?.certs_dir }}</dd></div>
      </dl>
    </section>

    <section class="card p-5">
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 class="text-sm font-medium text-white">软件升级</h2>
          <p class="mt-2 text-xs leading-5 text-zinc-500">当前版本：<span class="font-mono text-zinc-300">{{ upgradeInfo?.current_version || info?.version || '—' }}</span>。升级会停止旧容器，管理页面短暂不可用。</p>
          <p class="mt-1 text-xs leading-5 text-zinc-500">线上最新：<span v-if="upgradeInfo?.latest_version" class="font-mono text-emerald-300">{{ upgradeInfo.latest_version }}</span><span v-else class="text-zinc-500">{{ upgradeInfo?.latest_error || '读取中...' }}</span><span v-if="upgradeInfo?.latest_image_digest" class="ml-2 font-mono text-[10px] text-zinc-600">{{ upgradeInfo.latest_image_digest.slice(0, 19) }}…</span></p>
          <p v-if="upgradeInfo?.last" class="mt-1 text-[10px] leading-5 text-zinc-500">最近升级：<span class="font-mono text-zinc-300">{{ upgradeInfo.last.status || '—' }}</span><span v-if="upgradeInfo.last.step"> · {{ upgradeInfo.last.step }}</span><span v-if="upgradeInfo.last.finished_at"> · {{ formatDate(upgradeInfo.last.finished_at) }}</span><span v-if="upgradeInfo.last.error" class="text-red-300"> · {{ upgradeInfo.last.error }}</span></p>
        </div>
        <span class="chip">宿主机升级</span>
      </div>
      <p class="mt-3 text-[10px] leading-5 text-zinc-500">最新版本记录在 GitHub 的 release-meta 分支；<a class="text-accent hover:underline" :href="upgradeInfo?.latest_release_url || 'https://github.com/jenvan/docompose/releases/latest'" target="_blank" rel="noopener">{{ upgradeInfo?.latest_version || 'releases/latest' }}</a>。镜像由同版本 tag 发布到阿里云 ACR。</p>

      <div class="mt-4 grid gap-4 lg:grid-cols-2">
        <div class="rounded-lg border border-edge p-4">
          <h3 class="text-xs font-medium text-white">常规 Compose 升级</h3>
          <p class="mt-1 text-[10px] leading-5 text-zinc-500">手动替换镜像，不包含自动备份、健康检查和回滚。生产建议优先使用右侧脚本方式。</p>
          <pre class="mt-3 max-h-52 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-black/30 p-3 font-mono text-[10px] leading-5 text-zinc-300">{{ composeUpgradeCommand }}</pre>
          <div class="mt-2 flex justify-end"><button class="btn-ghost !px-3 !py-1.5 text-xs" @click="copyCommand(composeUpgradeCommand, 'Compose 升级命令')">复制命令</button></div>
        </div>

        <div class="rounded-lg border border-edge p-4">
          <h3 class="text-xs font-medium text-white">systemd 服务升级</h3>
          <p class="mt-1 text-[10px] leading-5 text-zinc-500">由宿主机 systemd path 执行升级脚本：停止旧容器、备份 data、拉取 ACR 镜像、健康检查并在失败时回滚。</p>
          <p v-if="upgradeInfo?.pending" class="mt-3 rounded border border-amber-900/60 bg-amber-950/20 p-2 text-xs text-amber-200">已有待处理升级请求：{{ upgradeInfo.requested_version }}</p>
          <form class="mt-3 space-y-3" @submit.prevent="submitUpgrade">
            <label class="block"><span class="label">目标版本（v*）</span><input v-model="upgradeForm.version" class="input font-mono" placeholder="v0.2.56" required pattern="v[0-9]+\.[0-9]+\.[0-9]+" /></label>
            <div class="grid gap-3 sm:grid-cols-2">
              <label class="block"><span class="label">当前密码</span><input v-model="upgradeForm.password" type="password" class="input" autocomplete="current-password" required /></label>
              <label class="block"><span class="label">TOTP 验证码</span><input v-model="upgradeForm.totp_code" inputmode="numeric" maxlength="6" class="input font-mono" required /></label>
            </div>
            <p v-if="!totpEnabled" class="text-[10px] text-amber-300">需先在安全设置中启用 TOTP，升级请求才会被接受。</p>
            <p v-if="upgradeInfo && upgradeInfo.systemd_available === false" class="text-[10px] text-amber-300">宿主机 systemd 升级单元不可用；请先在宿主机执行安装脚本。</p>
            <p v-if="upgradeError" class="text-xs text-red-300">{{ upgradeError }}</p>
            <p v-if="upgradeNotice" class="text-xs text-emerald-300">{{ upgradeNotice }}</p>
            <div class="flex justify-end"><button class="btn-primary !px-3 !py-1.5 text-xs" :disabled="upgradeBusy || !totpEnabled || upgradeInfo?.systemd_available === false">{{ upgradeBusy ? '提交中...' : '提交 systemd 升级请求' }}</button></div>
          </form>
          <details class="mt-3 border-t border-edge pt-2">
            <summary class="cursor-pointer text-[10px] text-zinc-500">手动执行宿主机脚本</summary>
            <pre class="mt-2 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-black/30 p-3 font-mono text-[10px] leading-5 text-zinc-300">{{ upgradeCommand }}</pre>
            <div class="mt-2 flex justify-end"><button class="btn-ghost !px-3 !py-1.5 text-xs" @click="copyCommand(upgradeCommand, '宿主机命令')">复制命令</button></div>
          </details>
        </div>
      </div>
      <p class="mt-3 text-[10px] leading-5 text-zinc-500">升级脚本和 systemd 单元需要通过 <code class="font-mono">scripts/install-docompose-upgrade.sh</code> 安装在宿主机；生产部署使用 <code class="font-mono">DOCOMPOSE_IMAGE</code>，并提前完成 ACR <code class="font-mono">docker login</code>。</p>
    </section>
  </div>
</template>
