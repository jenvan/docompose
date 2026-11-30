<script setup lang="ts">
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuth } from '../lib/auth'

const router = useRouter()
const route = useRoute()
const { login } = useAuth()
const username = ref('admin')
const password = ref('')
const error = ref('')
const loading = ref(false)
const totpRequired = ref(false)
const totpCode = ref('')

async function submit() {
  error.value = ''
  loading.value = true
  try {
    const needsTOTP = await login(username.value.trim(), password.value, totpCode.value.trim())
    if (needsTOTP) {
      totpRequired.value = true
      return
    }
    const next = typeof route.query.next === 'string' ? route.query.next : '/overview'
    await router.replace(next)
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="flex min-h-screen items-center justify-center bg-ink px-4">
    <div class="w-full max-w-sm">
      <div class="mb-8 flex items-center gap-3">
        <div class="flex h-11 w-11 items-center justify-center rounded-2xl bg-accent text-lg font-black text-zinc-950">D</div>
        <div>
          <h1 class="text-xl font-semibold tracking-tight text-white">Docompose</h1>
          <p class="text-xs text-zinc-500">Docker Compose 管理面板</p>
        </div>
      </div>
      <form class="card p-6" @submit.prevent="submit">
        <h2 class="text-base font-medium text-white">登录管理端</h2>
        <p class="mt-1 text-xs text-zinc-500">使用管理员账号进入控制台</p>
        <div class="mt-5 space-y-4">
          <label class="block">
            <span class="label">用户名</span>
            <input v-model="username" class="input" autocomplete="username" required />
          </label>
          <label class="block">
            <span class="label">密码</span>
            <input v-model="password" type="password" class="input" autocomplete="current-password" required autofocus />
          </label>
          <label v-if="totpRequired" class="block">
            <span class="label">TOTP 验证码</span>
            <input v-model="totpCode" inputmode="numeric" maxlength="6" class="input font-mono tracking-[0.3em]" autocomplete="one-time-code" required autofocus />
            <span class="mt-1 block text-[10px] text-zinc-500">打开验证器 App，输入当前 6 位数字。</span>
          </label>
        </div>
        <p v-if="error" class="mt-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-xs text-red-300">{{ error }}</p>
        <button class="btn-primary mt-5 w-full" :disabled="loading">
          {{ loading ? '登录中...' : '登录' }}
        </button>
        <p class="mt-5 text-center text-[10px] text-zinc-600">Docompose · 单实例 · 文件为源</p>
      </form>
    </div>
  </div>
</template>
