<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { getCSRF } from '../lib/api'
import { api } from '../lib/api'

const totpEnabled = ref(false)
const error = ref('')
const notice = ref('')
const busy = ref(false)
const form = reactive({ password: '', totp_code: '', passphrase: '' })

async function loadStatus() {
  try {
    const data = await api.get<{ enabled: boolean }>('/auth/totp')
    totpEnabled.value = data.enabled
  } catch (err) {
    error.value = (err as Error).message
  }
}

async function exportBackup() {
  error.value = ''
  notice.value = ''
  if (!totpEnabled.value) {
    error.value = '请先启用 TOTP，再导出包含私钥和 .env 的备份'
    return
  }
  if (form.passphrase.length < 12) {
    error.value = '备份口令至少 12 个字符'
    return
  }
  busy.value = true
  try {
    const resp = await fetch('/api/v1/system/backup/export', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': getCSRF() },
      body: JSON.stringify(form),
    })
    if (!resp.ok) {
      const body = await resp.json().catch(() => ({}))
      throw new Error(body?.error?.message || `导出失败 (${resp.status})`)
    }
    const blob = await resp.blob()
    const disposition = resp.headers.get('Content-Disposition') || ''
    const match = disposition.match(/filename="([^"]+)"/)
    const name = match?.[1] || 'docompose-backup.tar.gz.age'
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = name
    document.body.appendChild(a)
    a.click()
    a.remove()
    URL.revokeObjectURL(url)
    form.password = ''
    form.totp_code = ''
    notice.value = '加密备份已下载；请同时保存备份口令'
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    busy.value = false
  }
}

onMounted(loadStatus)
</script>

<template>
  <div>
    <div class="mb-7">
      <p class="text-[10px] uppercase tracking-[0.25em] text-zinc-600">System / Backup</p>
      <h1 class="mt-1 text-2xl font-semibold tracking-tight text-white">备份</h1>
      <p class="mt-1 text-sm text-zinc-500">导出加密归档；还原通过宿主机 CLI 执行。</p>
    </div>

    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>
    <p v-if="notice" class="mb-4 rounded-lg border border-emerald-900/60 bg-emerald-950/30 px-3 py-2 text-sm text-emerald-300">{{ notice }}</p>

    <div class="grid gap-5 xl:grid-cols-[1fr_0.9fr]">
      <section class="card p-5">
        <div class="flex items-center justify-between"><h2 class="text-sm font-medium text-white">立即备份</h2><span class="chip" :class="totpEnabled ? 'border-emerald-900/60 text-emerald-300' : 'border-amber-900/60 text-amber-300'">{{ totpEnabled ? 'TOTP 已启用' : '需要 TOTP' }}</span></div>
        <p class="mt-2 text-xs leading-5 text-zinc-500">归档包含 SQLite、stacks、Caddy 证书/配置、根 compose/.env；使用口令加密后下载。</p>
        <div class="mt-4 space-y-3">
          <label class="block"><span class="label">当前密码</span><input v-model="form.password" type="password" class="input" autocomplete="current-password" /></label>
          <label class="block"><span class="label">TOTP 验证码</span><input v-model="form.totp_code" inputmode="numeric" maxlength="6" class="input font-mono" /></label>
          <label class="block"><span class="label">备份加密口令（至少 12 位，需自行保存）</span><input v-model="form.passphrase" type="password" class="input" autocomplete="new-password" /></label>
          <button class="btn-primary" :disabled="busy || !totpEnabled" @click="exportBackup">{{ busy ? '生成中...' : '生成并下载加密备份' }}</button>
        </div>
        <p v-if="!totpEnabled" class="mt-3 text-[10px] text-amber-300">请先在系统设置中启用 TOTP。备份口令不会保存，丢失后无法还原。</p>
      </section>

      <section class="card p-5">
        <h2 class="text-sm font-medium text-white">CLI 还原</h2>
        <p class="mt-2 text-xs leading-5 text-zinc-500">还原会替换 data/stacks/caddy 和根配置。先在宿主机停止 Docompose 与 Caddy。</p>
        <pre class="mt-4 overflow-auto rounded-lg border border-edge bg-black/30 p-3 font-mono text-[11px] leading-5 text-zinc-300">docompose restore \
  --archive /path/to/backup.tar.gz.age \
  --root /opt/docompose</pre>
        <p class="mt-3 text-[10px] leading-5 text-zinc-600">口令可通过 DOCOMPOSE_BACKUP_PASSPHRASE 传入，未设置时命令会提示输入。对象存储定时备份在二期。</p>
      </section>
    </div>
  </div>
</template>
