export class ApiError extends Error {
  status: number
  code: string
  details: Record<string, unknown>
  requestId: string
  constructor(status: number, code: string, message: string, details: Record<string, unknown> = {}, requestId = '') {
    super(message)
    this.status = status
    this.code = code
    this.details = details
    this.requestId = requestId
  }
}

type APIEnvelope<T> = {
  data: T
  error: null | {
    code: string
    message: string
    details?: Record<string, unknown>
  }
}

let csrf = ''

export function setCSRF(token: string) {
  csrf = token || ''
}

export function getCSRF() {
  return csrf
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers)
  const method = (init.method || 'GET').toUpperCase()
  if (!(init.body instanceof FormData)) headers.set('Content-Type', 'application/json')
  if (!['GET', 'HEAD', 'OPTIONS'].includes(method) && csrf) headers.set('X-CSRF-Token', csrf)
  const resp = await fetch(`/api/v1${path}`, { ...init, headers, credentials: 'same-origin' })
  const requestId = resp.headers.get('X-Request-ID') || ''
  if (resp.status === 401) {
    window.dispatchEvent(new CustomEvent('doco:unauthorized'))
    throw new ApiError(401, 'unauthorized', '登录已失效，请重新登录', {}, requestId)
  }
  const text = await resp.text()
  const payload = text ? parseJSON(text) : null
  if (!resp.ok) {
    const err = (payload as any)?.error || {}
    throw new ApiError(resp.status, err.code || 'request_failed', err.message || `请求失败 (${resp.status})`, err.details || {}, requestId)
  }
  if (resp.status === 204 || payload === null) return undefined as T
  return (payload as APIEnvelope<T>).data
}

function parseJSON(text: string) {
  try {
    return JSON.parse(text)
  } catch {
    return { raw: text }
  }
}

export const api = {
  get: <T>(path: string) => request<T>(path),
  post: <T>(path: string, body?: unknown) => request<T>(path, { method: 'POST', body: body === undefined ? undefined : JSON.stringify(body) }),
  put: <T>(path: string, body?: unknown) => request<T>(path, { method: 'PUT', body: body === undefined ? undefined : JSON.stringify(body) }),
  patch: <T>(path: string, body?: unknown) => request<T>(path, { method: 'PATCH', body: body === undefined ? undefined : JSON.stringify(body) }),
  del: <T>(path: string) => request<T>(path, { method: 'DELETE' }),
  upload: <T>(path: string, form: FormData) => request<T>(path, { method: 'POST', body: form }),
  uploadPut: <T>(path: string, form: FormData) => request<T>(path, { method: 'PUT', body: form }),
}

export function formatDate(v?: string | null) {
  if (!v) return '—'
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  return d.toLocaleString('zh-CN', { hour12: false })
}

export function relativeDays(v?: string | null) {
  if (!v) return '—'
  const d = new Date(v).getTime()
  if (Number.isNaN(d)) return '—'
  const days = Math.ceil((d - Date.now()) / 86400000)
  if (days < 0) return `已过期 ${Math.abs(days)} 天`
  if (days === 0) return '今天到期'
  return `${days} 天后`
}

export type SiteOptions = {
  tls_mode: 'auto' | 'internal' | 'off'
  http_redirect: boolean
  hsts: boolean
  www_redirect: boolean
  streaming: boolean
  connect_timeout: string
  response_header_timeout: string
  max_body_bytes: number
  compression: 'none' | 'gzip' | 'zstd'
  security_headers: boolean
  upstreams?: string[]
  load_balance?: string
  basic_auth?: { username: string }[]
  ip_allow?: string[]
  ip_deny?: string[]
  request_headers?: Record<string, string>
  response_headers?: Record<string, string>
  forward_auth?: string
}

export type Site = {
  id: number
  name: string
  kind: 'exact' | 'wildcard'
  root_domain?: string
  upstream_type: string
  upstream: string
  stack_id?: number | null
  service_name?: string
  service_port?: number
  options: SiteOptions
  enabled: boolean
  sort_order: number
  last_push_at?: string | null
  last_push_error: string
  last_cert_event: string
  created_at: string
  updated_at: string
  domains: { id: number; site_id: number; domain: string; is_primary: boolean; created_at: string }[]
  primary_domain: string
  aliases: string[]
}

export type Stack = {
  id: number
  name: string
  path: string
  status: string
  source: string
  auto_rollback: boolean
  deploy_timeout_seconds: number
  sort_order: number
  service_count?: number
  images?: string[]
  dirty?: boolean
  created_at: string
  updated_at: string
}

export type Certificate = {
  id: number
  name: string
  fingerprint: string
  sans: string[]
  issuer: string
  not_before: string
  not_after: string
  source: string
  current_version: number
  status: 'active' | 'expiring' | 'expired'
  covered_sites: number
  created_at: string
  updated_at: string
}

export type Deployment = {
  id: number
  stack_id: number
  stack_name?: string
  revision_id?: number | null
  rollback_of?: number | null
  status: string
  stage?: string
  cancel_requested?: boolean
  trigger_type: string
  triggered_by: string
  image_digests: string
  started_at: string
  finished_at?: string | null
  error: string
  note?: string
}

export type StackService = {
  name: string
  image: string
  declared_image?: string
  state: string
  health?: string
  replicas: number
  ports: { target: number; published?: number; protocol: string }[]
  expose?: number[]
  containers: { id: string; name: string; state: string; health?: string }[]
}

export type CertificateJob = {
  id: number
  name: string
  root_domain: string
  pattern: string
  provider: string
  email: string
  enabled: boolean
  renew_before_days: number
  last_run_at?: string | null
  last_status: string
  last_error: string
  next_run_at?: string | null
  certificate_id?: number | null
  credentials_configured: boolean
  created_at: string
  updated_at: string
}

export type DNSCredentials = {
  access_key_id?: string
  access_key_secret?: string
  security_token?: string
  secret_id?: string
  secret_key?: string
  api_token?: string
  api_key?: string
  api_secret?: string
}
