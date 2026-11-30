<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref } from 'vue'

type LogLine = { seq: number; container: string; service: string; stream: string; text: string; at: string; gap?: boolean }

const props = defineProps<{ stackId: number; services?: string[] }>()
const emit = defineEmits<{ close: [] }>()
const lines = ref<LogLine[]>([])
const status = ref('connecting')
const paused = ref(false)
const active = ref('')
const visibleLines = computed(() => active.value ? lines.value.filter((l) => l.service === active.value) : lines.value)
const box = ref<HTMLElement | null>(null)
let source: EventSource | null = null

function connect() {
  source?.close()
  lines.value = []
  status.value = 'connecting'
  source = new EventSource(`/api/v1/stacks/${props.stackId}/logs?tail=200`)
  source.onopen = () => { status.value = 'live' }
  source.onerror = () => { status.value = 'reconnecting' }
  source.addEventListener('log', (ev) => {
    if (paused.value) return
    try {
      const line = JSON.parse((ev as MessageEvent).data) as LogLine
      lines.value.push(line)
      if (lines.value.length > 2000) lines.value.splice(0, lines.value.length - 2000)
      nextTick(() => { if (box.value) box.value.scrollTop = box.value.scrollHeight })
    } catch { /* ignore malformed line */ }
  })
}

function clear() { lines.value = [] }
onMounted(connect)
onUnmounted(() => source?.close())
</script>

<template>
  <section class="card overflow-hidden max-lg:fixed max-lg:inset-0 max-lg:z-40 max-lg:rounded-none max-lg:border-0 max-lg:bg-ink">
    <div class="flex flex-wrap items-center justify-between gap-2 border-b border-edge px-4 py-3">
      <div class="flex items-center gap-2">
        <button class="btn-ghost !px-2 text-base lg:hidden" @click="emit('close')">×</button>
        <h2 class="text-sm font-medium text-white">实时日志</h2>
        <span class="chip" :class="status === 'live' ? 'border-emerald-900/60 text-emerald-300' : 'border-amber-900/60 text-amber-300'">{{ status }}</span>
      </div>
      <div class="flex flex-wrap gap-2">
        <button class="btn-ghost !px-2.5 !py-1.5 text-xs" :class="active === '' ? '!text-white' : ''" @click="active = ''">全部</button>
        <button v-for="s in props.services || []" :key="s" class="btn-ghost !px-2.5 !py-1.5 text-xs" :class="active === s ? '!text-white' : ''" @click="active = s">{{ s }}</button>
        <button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="paused = !paused">{{ paused ? '继续' : '暂停' }}</button>
        <button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="clear">清屏</button>
        <button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="connect">重连</button>
      </div>
    </div>
    <div ref="box" class="h-[480px] overflow-auto bg-[#07090c] p-3 font-mono text-[11px] leading-5 max-lg:h-[calc(100dvh-7.5rem)]">
      <p v-if="!visibleLines.length" class="text-zinc-600">等待容器日志…</p>
      <div v-for="l in visibleLines" :key="l.seq" class="whitespace-pre-wrap break-all" :class="l.stream === 'stderr' ? 'text-red-300' : 'text-zinc-300'">
        <span class="mr-2 select-none text-zinc-700">{{ l.seq }}</span><span class="mr-2 text-accent/80">{{ l.service || l.container }}</span>{{ l.text }}
      </div>
    </div>
    <div class="border-t border-edge px-4 py-2 text-[10px] text-zinc-600">SSE · Last-Event-ID 续传 · 环形缓冲最多 2000 行 · 仅内存</div>
  </section>
</template>
