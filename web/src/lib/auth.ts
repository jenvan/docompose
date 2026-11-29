import { reactive } from 'vue'
import { api, ApiError, setCSRF } from './api'

type User = { id: number; username: string; role: string }

const state = reactive<{
  user: User | null
  ready: boolean
  csrf: string
}>({ user: null, ready: false, csrf: '' })

let readyPromise: Promise<void> | null = null

export function useAuth() {
  return { state, ensureAuth, login, logout }
}

export async function ensureAuth(): Promise<void> {
  if (state.ready) return
  if (readyPromise) return readyPromise
  readyPromise = (async () => {
    try {
      const data = await api.get<{ user: User; csrf_token: string }>('/auth/session')
      state.user = data.user
      state.csrf = data.csrf_token
      setCSRF(data.csrf_token)
    } catch (err) {
      if (!(err instanceof ApiError) || err.status !== 401) console.warn(err)
      state.user = null
      state.csrf = ''
      setCSRF('')
    } finally {
      state.ready = true
    }
  })()
  return readyPromise
}

export async function login(username: string, password: string, totpCode = ''): Promise<boolean> {
  const data = await api.post<{ user: User; csrf_token: string; totp_required?: boolean }>('/auth/login', {
    username, password, totp_code: totpCode,
  })
  if (data.totp_required) return true
  state.user = data.user
  state.csrf = data.csrf_token
  state.ready = true
  setCSRF(data.csrf_token)
  return false
}

export async function logout(): Promise<void> {
  try {
    await api.post('/auth/logout')
  } finally {
    state.user = null
    state.csrf = ''
    setCSRF('')
  }
}

window.addEventListener('doco:unauthorized', () => {
  state.user = null
  state.csrf = ''
  setCSRF('')
})
