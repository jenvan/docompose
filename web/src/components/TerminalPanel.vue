<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'

const props = defineProps<{ stackId: number; services?: { name: string; state: string }[] }>()
const emit = defineEmits<{ close: [] }>()
const service = ref(props.services?.[0]?.name || '')
const status = ref('disconnected')
const termEl = ref<HTMLElement | null>(null)
let term: Terminal | null = null
let fit: FitAddon | null = null
let ws: WebSocket | null = null
let observer: ResizeObserver | null = null

watch(() => props.services, (list) => {
  if (!service.value && list?.length) service.value = list[0].name
}, { immediate: true })

function ensureTerminal() {
  if (term || !termEl.value) return
  term = new Terminal({
    cursorBlink: true,
    fontFamily: 'ui-monospace, SFMono-Regular, Menlo, monospace',
    fontSize: 12,
    lineHeight: 1.25,
    scrollback: 5000,
    theme: {
      background: '#07090c',
      foreground: '#d4d4d8',
      cursor: '#5eead4',
      selectionBackground: '#334155',
    },
  })
  fit = new FitAddon()
  term.loadAddon(fit)
  term.open(termEl.value)
  fit.fit()
  term.focus()
  term.onData((data) => {
    if (ws?.readyState === WebSocket.OPEN) ws.send(data)
  })
  term.onResize(({ cols, rows }) => sendResize(cols, rows))
  observer = new ResizeObserver(() => {
    if (!fit) return
    try { fit.fit() } catch { /* hidden tab */ }
  })
  observer.observe(termEl.value)
}

function sendResize(cols: number, rows: number) {
  if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: 'resize', cols, rows }))
}

function connect() {
  disconnect()
  ensureTerminal()
  if (!props.stackId || !service.value.trim() || !term) return
  const proto = location.protocol === 'https:' ? 'wss' : 'ws'
  const url = `${proto}://${location.host}/api/v1/stacks/${props.stackId}/services/${encodeURIComponent(service.value.trim())}/terminal`
  status.value = 'connecting'
  term.writeln(`\x1b[38;5;245mconnecting to ${service.value.trim()}...\x1b[0m`)
  ws = new WebSocket(url)
  ws.binaryType = 'arraybuffer'
  ws.onopen = () => {
    status.value = 'connected'
    term?.focus()
    nextTick(() => {
      try { fit?.fit() } catch { /* ignore */ }
      if (term) sendResize(term.cols, term.rows)
    })
  }
  ws.onclose = () => {
    status.value = 'disconnected'
    term?.writeln('\r\n\x1b[38;5;245m[disconnected]\x1b[0m')
  }
  ws.onerror = () => {
    status.value = 'error'
    term?.writeln('\r\n\x1b[31m[websocket error]\x1b[0m')
  }
  ws.onmessage = (ev) => {
    if (!term) return
    if (typeof ev.data === 'string') term.write(ev.data)
    else term.write(new Uint8Array(ev.data))
  }
}

function disconnect() {
  ws?.close()
  ws = null
  status.value = 'disconnected'
}

function clear() {
  term?.clear()
}

onMounted(() => {
  ensureTerminal()
  nextTick(() => { try { fit?.fit() } catch { /* ignore */ } })
})
onUnmounted(() => {
  disconnect()
  observer?.disconnect()
  observer = null
  term?.dispose()
  term = null
})
</script>

<template>
  <section class="card overflow-hidden max-lg:fixed max-lg:inset-0 max-lg:z-40 max-lg:rounded-none max-lg:border-0 max-lg:bg-ink">
    <div class="flex flex-wrap items-center justify-between gap-2 border-b border-edge px-4 py-3">
      <div class="flex items-center gap-2">
        <button class="btn-ghost !px-2 text-base lg:hidden" @click="emit('close')">×</button>
        <h2 class="text-sm font-medium text-white">终端</h2>
        <span class="chip" :class="status === 'connected' ? 'border-emerald-900/60 text-emerald-300' : 'border-zinc-700 text-zinc-400'">{{ status }}</span>
        <span class="hidden text-[10px] text-zinc-600 sm:inline">xterm.js · 仅 admin · 15 分钟超时</span>
      </div>
      <div class="flex items-center gap-2">
        <select v-model="service" class="input !w-36 !py-1.5 font-mono text-xs" :disabled="!props.services?.length">
          <option v-if="!props.services?.length" value="">无 service</option>
          <option v-for="s in props.services || []" :key="s.name" :value="s.name">{{ s.name }} · {{ s.state }}</option>
        </select>
        <button class="btn-ghost !px-2.5 !py-1.5 text-xs" :disabled="!service" @click="connect">{{ status === 'connected' ? '重连' : '连接' }}</button>
        <button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="disconnect">断开</button>
        <button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="clear">清屏</button>
      </div>
    </div>
    <div ref="termEl" class="h-[480px] w-full bg-[#07090c] px-2 py-2 max-lg:h-[calc(100dvh-7.5rem)]" />
    <div class="flex items-center justify-between border-t border-edge px-4 py-2 text-[10px] text-zinc-600">
      <span>输入直接发送到容器 TTY；支持 ANSI、窗口自适应。</span>
      <span>{{ status === 'connected' ? '已连接' : '未连接' }}</span>
    </div>
  </section>
</template>
