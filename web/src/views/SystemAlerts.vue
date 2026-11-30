<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { api } from '../lib/api'

const error = ref('')
const saved = ref('')
const loading = ref(false)
const testing = ref(false)
const configured = reactive({ headers: false, hmac: false })
const form = reactive({ url: '', enabled: false, timeout_ms: 10000, cooldown_seconds: 300, headers: '', hmac_secret: '' })
const eventInfo: Record<string, { title: string; note?: string }> = {
  'deploy.succeeded': { title: '部署成功' },
  'deploy.failed': { title: '部署失败' },
  'rollback.succeeded': { title: '自动/手动回滚成功' },
  'rollback.failed': { title: '回滚失败' },
  'container.unhealthy': { title: '容器 unhealthy，Stack 标记为 degraded' },
  'caddy.cert_failed': { title: 'Caddy 证书申请/续期失败（尽力检测）' },
  'caddy.push_failed': { title: 'Caddy 全量配置推送失败' },
  'certificate.expiring': { title: '手动证书临期或过期', note: '仅针对手动证书；30/7/1 天和过期各触发一次，轮换后重新计数。' },
}

async function load() {
  try {
    const data = await api.get<any>('/alerts')
    form.url = data.url
    form.enabled = data.enabled
    form.timeout_ms = data.timeout_ms
    form.cooldown_seconds = data.cooldown_seconds
    configured.headers = data.headers_configured
    configured.hmac = data.hmac_configured
  } catch (err) {
    error.value = (err as Error).message
  }
}

async function save() {
  error.value = ''
  saved.value = ''
  loading.value = true
  try {
    const payload: any = { url: form.url.trim(), enabled: form.enabled, timeout_ms: Number(form.timeout_ms), cooldown_seconds: Number(form.cooldown_seconds) }
    if (form.headers.trim()) {
      try { payload.headers = JSON.parse(form.headers) } catch { throw new Error('Headers 必须是合法 JSON 对象') }
    }
    if (form.hmac_secret) payload.hmac_secret = form.hmac_secret
    await api.put('/alerts', payload)
    saved.value = '已保存'
    form.headers = ''
    form.hmac_secret = ''
    await load()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    loading.value = false
  }
}

async function test() {
  error.value = ''
  saved.value = ''
  testing.value = true
  try {
    await api.post('/alerts/test')
    saved.value = '测试 Webhook 已发送'
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    testing.value = false
  }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="mb-7">
      <p class="text-[10px] uppercase tracking-[0.25em] text-zinc-600">System / Alerts</p>
      <h1 class="mt-1 text-2xl font-semibold tracking-tight text-white">告警</h1>
      <p class="mt-1 text-sm text-zinc-500">Webhook 通知与签名配置。</p>
    </div>

    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>
    <p v-if="saved" class="mb-4 rounded-lg border border-emerald-900/60 bg-emerald-950/30 px-3 py-2 text-sm text-emerald-300">{{ saved }}</p>

    <div class="grid gap-5 xl:grid-cols-[1.1fr_0.9fr]">
      <section class="card p-5">
        <h2 class="text-sm font-medium text-white">Webhook 设置</h2>
        <form class="mt-4 space-y-4" @submit.prevent="save">
          <label class="block"><span class="label">URL</span><input v-model="form.url" class="input font-mono" placeholder="https://hooks.example.com/hook" /></label>
          <div class="grid gap-4 sm:grid-cols-2">
            <label class="block"><span class="label">超时（毫秒）</span><input v-model.number="form.timeout_ms" type="number" min="1000" class="input" /></label>
            <label class="block"><span class="label">冷却（秒）</span><input v-model.number="form.cooldown_seconds" type="number" min="0" class="input" /></label>
          </div>
          <label class="block">
            <span class="label">额外 Headers（JSON，留空保留原值）</span>
            <textarea v-model="form.headers" class="input min-h-[90px] font-mono text-xs" placeholder='{"Authorization":"Bearer ..."}' />
            <span v-if="configured.headers" class="mt-1 block text-[10px] text-zinc-600">已配置 Headers；留空不会覆盖。</span>
          </label>
          <label class="block">
            <span class="label">HMAC Secret（留空保留原值）</span>
            <input v-model="form.hmac_secret" type="password" class="input" autocomplete="new-password" />
            <span v-if="configured.hmac" class="mt-1 block text-[10px] text-zinc-600">已配置 HMAC；留空不会覆盖。</span>
          </label>
          <div class="flex flex-wrap items-center justify-between gap-3 border-t border-edge pt-4">
            <label class="flex items-center gap-2 text-sm text-zinc-300"><input v-model="form.enabled" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> 启用告警</label>
            <div class="flex gap-2"><button type="button" class="btn-ghost" :disabled="testing" @click="test">{{ testing ? '发送中...' : '发送测试' }}</button><button class="btn-primary" :disabled="loading">{{ loading ? '保存中...' : '保存' }}</button></div>
          </div>
        </form>
      </section>

      <section class="card p-5">
        <h2 class="text-sm font-medium text-white">事件</h2>
        <p class="mt-1 text-xs text-zinc-500">Webhook 通过 HMAC 签名；去重键包含 target / event / dedupe_key。</p>
        <div class="mt-4 space-y-2">
          <div v-for="e in ['deploy.succeeded','deploy.failed','rollback.succeeded','rollback.failed','container.unhealthy','caddy.cert_failed','caddy.push_failed','certificate.expiring']" :key="e" class="rounded-lg border border-edge bg-ink px-3 py-2.5">
            <div class="flex items-start justify-between gap-3">
              <div class="min-w-0">
                <code class="font-mono text-[11px] text-zinc-300">{{ e }}</code>
                <p class="mt-1 text-xs text-zinc-500">{{ eventInfo[e]?.title }}</p>
                <p v-if="eventInfo[e]?.note" class="mt-1 text-[10px] leading-5 text-amber-300/90">{{ eventInfo[e].note }}</p>
              </div>
              <span v-if="e === 'certificate.expiring'" class="chip shrink-0 border-accent/30 text-accent">手动证书</span>
            </div>
          </div>
        </div>
        <p class="mt-4 text-xs text-zinc-600">签名头为 HMAC；具体协议见接口文档 <code class="font-mono">docs/API.md</code>。</p>
      </section>
    </div>
  </div>
</template>
