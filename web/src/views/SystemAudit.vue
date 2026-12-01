<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, formatDate } from '../lib/api'

type Audit = {
  id: number
  created_at: string
  actor: string
  via_token: boolean
  action: string
  target: string
  result: string
  ip: string
  request_id: string
  details: string
}

const logs = ref<Audit[]>([])
const error = ref('')

async function load() {
  error.value = ''
  try {
    logs.value = (await api.get<{ audit: Audit[] }>('/audit?limit=200')).audit || []
  } catch (err) {
    error.value = (err as Error).message
  }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="mb-7 flex flex-wrap items-end justify-between gap-3">
      <div>
        <p class="text-[10px] uppercase tracking-[0.25em] text-zinc-600">System / Audit</p>
        <h1 class="mt-1 text-2xl font-semibold tracking-tight text-white">审计日志</h1>
        <p class="mt-1 text-sm text-zinc-500">记录状态变更和敏感操作；不记录请求体和私钥。</p>
      </div>
      <button class="btn-ghost" @click="load">刷新</button>
    </div>
    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>
    <section class="card overflow-hidden">
      <div class="border-b border-edge px-4 py-3 text-xs text-zinc-500">最近 200 条</div>
      <div v-if="!logs.length" class="px-4 py-10 text-center text-sm text-zinc-600">暂无审计记录</div>
      <div v-else class="overflow-x-auto">
        <table class="w-full min-w-[900px] text-left text-xs">
          <thead class="border-b border-edge text-zinc-600"><tr><th class="px-4 py-2">时间</th><th class="px-4 py-2">操作者</th><th class="px-4 py-2">动作</th><th class="px-4 py-2">对象</th><th class="px-4 py-2">结果</th><th class="px-4 py-2">IP</th><th class="px-4 py-2">Request ID</th></tr></thead>
          <tbody class="divide-y divide-edge">
            <tr v-for="row in logs" :key="row.id">
              <td class="whitespace-nowrap px-4 py-2 text-zinc-500">{{ formatDate(row.created_at) }}</td>
              <td class="px-4 py-2 text-zinc-300">{{ row.actor }}{{ row.via_token ? ' (Token)' : '' }}</td>
              <td class="px-4 py-2 font-mono text-zinc-300">{{ row.action }}</td>
              <td class="max-w-[18rem] truncate px-4 py-2 font-mono text-zinc-500">{{ row.target }}</td>
              <td class="px-4 py-2" :class="row.result === 'success' ? 'text-emerald-300' : 'text-red-300'">{{ row.result }}</td>
              <td class="px-4 py-2 font-mono text-zinc-500">{{ row.ip }}</td>
              <td class="max-w-[14rem] truncate px-4 py-2 font-mono text-zinc-600" :title="row.request_id">{{ row.request_id }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>
