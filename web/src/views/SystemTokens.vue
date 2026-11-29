<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { api, formatDate } from '../lib/api'

type Token = { id: number; name: string; role: string; stack_scope: string; token_prefix: string; expires_at?: string; last_used_at?: string; paused_at?: string; created_at: string }

const tokens = ref<Token[]>([])
const error = ref('')
const created = ref('')
const saving = ref(false)
const form = reactive({ name: '', role: 'admin', expires: '' })

async function load() {
  try {
    tokens.value = (await api.get<{ tokens: Token[] }>('/tokens')).tokens || []
  } catch (err) {
    error.value = (err as Error).message
  }
}

async function create() {
  error.value = ''
  created.value = ''
  saving.value = true
  try {
    const data = await api.post<{ token: string }>('/tokens', {
      name: form.name.trim(), role: form.role, stack_scope: [],
      expires_at: form.expires ? new Date(form.expires).toISOString() : '',
    })
    created.value = data.token
    form.name = ''
    form.expires = ''
    await load()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    saving.value = false
  }
}

async function pause(t: Token) {
  if (!window.confirm(`暂停 Token「${t.name}」？暂停期间使用它的 CI/外部系统会收到 401；之后可以恢复。`)) return
  try {
    await api.post(`/tokens/${t.id}/pause`)
    await load()
  } catch (err) {
    error.value = (err as Error).message
  }
}

async function resume(t: Token) {
  try {
    await api.post(`/tokens/${t.id}/resume`)
    await load()
  } catch (err) {
    error.value = (err as Error).message
  }
}

async function remove(t: Token) {
  if (!window.confirm(`永久删除 Token「${t.name}」？删除后不能恢复，使用它的 CI/外部系统会立即失效。`)) return
  try {
    await api.del(`/tokens/${t.id}`)
    await load()
  } catch (err) {
    error.value = (err as Error).message
  }
}

async function copy() {
  await navigator.clipboard.writeText(created.value)
}

onMounted(load)
</script>

<template>
  <div>
    <div class="mb-7">
      <p class="text-[10px] uppercase tracking-[0.25em] text-zinc-600">System / Tokens</p>
      <h1 class="mt-1 text-2xl font-semibold tracking-tight text-white">API Token</h1>
      <p class="mt-1 text-sm text-zinc-500">外部系统使用 Bearer Token；Token 只显示一次，服务端只存哈希。CI 接口文档见仓库 <code class="font-mono">docs/API.md</code>。</p>
    </div>

    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>
    <div v-if="created" class="mb-5 rounded-xl border border-emerald-900/60 bg-emerald-950/30 p-4">
      <p class="text-xs text-emerald-300">Token 已创建，只显示这一次：</p>
      <div class="mt-2 flex gap-2"><code class="min-w-0 flex-1 break-all rounded-lg border border-emerald-900/50 bg-ink px-3 py-2 font-mono text-xs text-emerald-100">{{ created }}</code><button class="btn-ghost" @click="copy">复制</button></div>
      <button class="mt-2 text-xs text-emerald-400 underline" @click="created = ''">我已保存，关闭</button>
    </div>

    <div class="grid gap-5 xl:grid-cols-[0.8fr_1.2fr]">
      <section class="card p-5">
        <h2 class="text-sm font-medium text-white">创建 Token</h2>
        <form class="mt-4 space-y-4" @submit.prevent="create">
          <label class="block"><span class="label">名称</span><input v-model="form.name" class="input" placeholder="github-actions" required /></label>
          <label class="block"><span class="label">角色</span><select v-model="form.role" class="input"><option value="admin">admin</option><option value="deployer">deployer</option><option value="viewer">viewer</option></select></label>
          <label class="block"><span class="label">过期时间（可选）</span><input v-model="form.expires" type="datetime-local" class="input" /></label>
          <p class="text-xs text-zinc-600">证书 API 目前仅允许 admin；外部证书系统请使用 admin Token。</p>
          <button class="btn-primary w-full" :disabled="saving">{{ saving ? '创建中...' : '创建 Token' }}</button>
        </form>
      </section>

      <section class="card overflow-hidden">
        <div class="flex items-center justify-between border-b border-edge px-4 py-3"><h2 class="text-sm font-medium text-white">已有 Token</h2><span class="chip">{{ tokens.length }}</span></div>
        <div v-if="!tokens.length" class="px-4 py-10 text-center text-sm text-zinc-600">还没有 Token</div>
        <div v-else class="divide-y divide-edge">
          <div v-for="t in tokens" :key="t.id" class="flex flex-wrap items-center gap-3 px-4 py-3">
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-2"><span class="text-sm text-zinc-200">{{ t.name }}</span><span class="chip">{{ t.role }}</span><span v-if="t.paused_at" class="chip border-amber-900/60 text-amber-300">已暂停</span></div>
              <p class="mt-1 font-mono text-[10px] text-zinc-600">{{ t.token_prefix }}… · 创建 {{ formatDate(t.created_at) }}<span v-if="t.expires_at"> · 到期 {{ formatDate(t.expires_at) }}</span></p>
            </div>
            <button v-if="t.paused_at" class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="resume(t)">恢复</button>
            <button v-else class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="pause(t)">暂停</button>
            <button class="btn-danger !px-2.5 !py-1.5 text-xs" @click="remove(t)">删除</button>
          </div>
        </div>
      </section>
    </div>
  </div>
</template>
