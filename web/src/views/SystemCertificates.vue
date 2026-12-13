<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api, formatDate, getCSRF, relativeDays, type Certificate, type CertificateJob, type DNSCredentials } from '../lib/api'

const certs = ref<Certificate[]>([])
const caddyCerts = ref<{ domains: string[]; issuer: string; not_before: string; not_after: string; status: string; path: string }[]>([])
const caddyError = ref('')
const error = ref('')
const saving = ref(false)
const showForm = ref(false)
const rotateTarget = ref<Certificate | null>(null)
const certFile = ref<File | null>(null)
const keyFile = ref<File | null>(null)
const form = reactive({ name: '' })
const jobs = ref<CertificateJob[]>([])
const jobError = ref('')
const jobNotice = ref('')
const jobSaving = ref(false)
const showJobForm = ref(false)
const jobForm = reactive({
  name: '', root_domain: '', provider: 'alidns', email: '', enabled: true, renew_before_days: 30,
  credentials: {} as DNSCredentials,
})
const editJobID = ref<number | null>(null)
const editJobName = ref('')
const editJobEnabled = ref(true)
const editJobSaving = ref(false)
const renameTarget = ref<Certificate | null>(null)
const renameName = ref('')
const renameSaving = ref(false)
const certTab = ref<'pool' | 'caddy' | 'activity'>('pool')
const auditLogs = ref<{ id: number; created_at: string; actor: string; action: string; target: string; result: string }[]>([])
const viewTarget = ref<Certificate | null>(null)
const certPEM = ref('')
const certViewLoading = ref(false)
const certViewError = ref('')
const totpEnabled = ref(false)
const privateForm = reactive({ password: '', totp_code: '', passphrase: '' })
const privateBusy = ref(false)
const privateError = ref('')
const privateNotice = ref('')
const visibleCerts = computed(() => certs.value.filter((c) => c.source !== 'caddy'))

async function load() {
  try {
    const [certsResp, jobsResp] = await Promise.all([
      api.get<{ certificates: Certificate[] }>('/certificates'),
      api.get<{ jobs: CertificateJob[] }>('/certificate-jobs'),
    ])
    certs.value = certsResp.certificates || []
    jobs.value = jobsResp.jobs || []
  } catch (err) {
    error.value = (err as Error).message
  }
  caddyError.value = ''
  try {
    caddyCerts.value = (await api.get<{ certificates: any[] }>('/system/caddy/certificates')).certificates || []
  } catch (err) {
    caddyCerts.value = []
    caddyError.value = (err as Error).message
  }
}

function openJobForm() {
  jobError.value = ''
  jobNotice.value = ''
  jobForm.name = ''
  jobForm.root_domain = ''
  jobForm.provider = 'alidns'
  jobForm.email = ''
  jobForm.enabled = true
  jobForm.renew_before_days = 30
  jobForm.credentials = {}
  showJobForm.value = true
}

async function createJob() {
  jobError.value = ''
  jobNotice.value = ''
  jobSaving.value = true
  try {
    await api.post('/certificate-jobs', {
      name: jobForm.name.trim(), root_domain: jobForm.root_domain.trim(), provider: jobForm.provider,
      email: jobForm.email.trim(), enabled: jobForm.enabled, renew_before_days: Number(jobForm.renew_before_days),
      credentials: jobForm.credentials,
    })
    showJobForm.value = false
    jobNotice.value = '自动证书任务已创建'
    await load()
  } catch (err) {
    jobError.value = (err as Error).message
  } finally {
    jobSaving.value = false
  }
}

async function runJob(j: CertificateJob) {
  jobError.value = ''
  jobNotice.value = ''
  try {
    await api.post(`/certificate-jobs/${j.id}/run`)
    jobNotice.value = `已触发「${j.name}」；DNS 传播和证书签发可能需要几分钟`
    setTimeout(load, 1500)
  } catch (err) {
    jobError.value = (err as Error).message
  }
}

function beginEditJob(j: CertificateJob) {
  editJobID.value = j.id
  editJobName.value = j.name
  editJobEnabled.value = j.enabled
}
function cancelEditJob() {
  editJobID.value = null
}
async function saveEditJob(j: CertificateJob) {
  jobError.value = ''
  jobNotice.value = ''
  editJobSaving.value = true
  try {
    await api.put(`/certificate-jobs/${j.id}`, {
      name: editJobName.value.trim(), root_domain: j.root_domain, provider: j.provider,
      email: j.email, enabled: editJobEnabled.value, renew_before_days: j.renew_before_days, credentials: {},
    })
    editJobID.value = null
    jobNotice.value = '任务已更新；仅修改名称不会重置下次执行时间'
    await load()
  } catch (err) {
    jobError.value = (err as Error).message
  } finally {
    editJobSaving.value = false
  }
}

async function deleteJob(j: CertificateJob) {
  if (!window.confirm(`删除自动证书任务「${j.name}」？已签发的证书不会被自动删除。`)) return
  try {
    await api.del(`/certificate-jobs/${j.id}`)
    await load()
  } catch (err) {
    jobError.value = (err as Error).message
  }
}

function openCreate() {
  rotateTarget.value = null
  form.name = ''
  certFile.value = null
  keyFile.value = null
  showForm.value = true
  error.value = ''
}
function openRename(c: Certificate) {
  renameTarget.value = c
  renameName.value = c.name
  error.value = ''
}
async function saveRename() {
  if (!renameTarget.value) return
  error.value = ''
  renameSaving.value = true
  try {
    await api.patch(`/certificates/${renameTarget.value.id}`, { name: renameName.value.trim() })
    renameTarget.value = null
    await load()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    renameSaving.value = false
  }
}
function sourceLabel(source: string) {
  if (source === 'lego') return '自动 lego'
  if (source === 'api') return 'API 上传'
  return '手动上传'
}
async function viewCertificate(c: Certificate) {
  certViewError.value = ''
  privateError.value = ''
  privateNotice.value = ''
  privateForm.password = ''
  privateForm.totp_code = ''
  privateForm.passphrase = ''
  certPEM.value = ''
  certViewLoading.value = true
  viewTarget.value = c
  try {
    const resp = await fetch(`/api/v1/certificates/${c.id}/pem`, { credentials: 'same-origin' })
    if (!resp.ok) throw new Error(`读取失败 (${resp.status})`)
    certPEM.value = await resp.text()
    const status = await api.get<{ enabled: boolean }>('/auth/totp')
    totpEnabled.value = status.enabled
  } catch (err) {
    certViewError.value = (err as Error).message
  } finally {
    certViewLoading.value = false
  }
}

async function exportPrivate(c: Certificate) {
  privateError.value = ''
  privateNotice.value = ''
  if (!totpEnabled.value) {
    privateError.value = '请先启用 TOTP 再导出私钥'
    return
  }
  if (privateForm.passphrase.length < 8) {
    privateError.value = 'ZIP 加密口令至少 8 位'
    return
  }
  privateBusy.value = true
  try {
    const resp = await fetch(`/api/v1/certificates/${c.id}/export`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': getCSRF() },
      body: JSON.stringify(privateForm),
    })
    if (!resp.ok) {
      const body = await resp.json().catch(() => ({}))
      throw new Error(body?.error?.message || `导出失败 (${resp.status})`)
    }
    const blob = await resp.blob()
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `${c.name}-private.zip`
    document.body.appendChild(a)
    a.click()
    a.remove()
    URL.revokeObjectURL(url)
    privateForm.password = ''
    privateForm.totp_code = ''
    privateForm.passphrase = ''
    privateNotice.value = '私钥 ZIP 已下载；请妥善保存口令'
  } catch (err) {
    privateError.value = (err as Error).message
  } finally {
    privateBusy.value = false
  }
}
function openRotate(c: Certificate) {
  rotateTarget.value = c
  form.name = c.name
  certFile.value = null
  keyFile.value = null
  showForm.value = true
  error.value = ''
}
function pickCert(e: Event) { certFile.value = (e.target as HTMLInputElement).files?.[0] || null }
function pickKey(e: Event) { keyFile.value = (e.target as HTMLInputElement).files?.[0] || null }

async function submit() {
  error.value = ''
  if (!certFile.value || !keyFile.value) {
    error.value = '请选择 cert.pem 和 key.pem'
    return
  }
  saving.value = true
  try {
    const fd = new FormData()
    fd.append('name', form.name)
    fd.append('cert', certFile.value)
    fd.append('key', keyFile.value)
    if (rotateTarget.value) await api.uploadPut(`/certificates/${rotateTarget.value.id}`, fd)
    else await api.upload('/certificates', fd)
    showForm.value = false
    await load()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    saving.value = false
  }
}

async function remove(c: Certificate) {
  if (!window.confirm(`删除手动证书「${c.name}」？匹配域名将恢复 Caddy 自动 HTTPS。`)) return
  try {
    await api.del(`/certificates/${c.id}`)
    await load()
  } catch (err) {
    error.value = (err as Error).message
  }
}

function statusClass(s: string) {
  return s === 'expired' ? 'border-red-900/60 text-red-300' : s === 'expiring' ? 'border-amber-900/60 text-amber-300' : 'border-emerald-900/60 text-emerald-300'
}

onMounted(load)
</script>

<template>
  <div>
    <div class="mb-7 flex flex-wrap items-end justify-between gap-3">
      <div>
        <p class="text-[10px] uppercase tracking-[0.25em] text-zinc-600">System / Certificates</p>
        <h1 class="mt-1 text-2xl font-semibold tracking-tight text-white">证书</h1>
        <p class="mt-1 max-w-2xl text-sm text-zinc-500">管理证书与自动续期；自动申请的证书在独立区域展示。私钥需 TOTP 验证后导出加密 ZIP。</p>
      </div>
    </div>

    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>

    <div class="mb-5 flex gap-1 overflow-x-auto border-b border-edge">
      <button v-for="t in [['pool','证书池'],['caddy','自动证书'],['activity','操作记录']]" :key="t[0]" class="tab whitespace-nowrap" :class="{ active: certTab === t[0] }" @click="certTab = t[0] as any">{{ t[1] }}</button>
    </div>

    <section v-if="certTab === 'pool'" class="card mb-6 overflow-hidden">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-edge px-4 py-3">
        <div>
          <h2 class="text-sm font-medium text-white">自动泛域名证书</h2>
          <p class="mt-1 text-xs text-zinc-500">定时运行官方 goacme/lego，通过 DNS-01 签发 wildcard；只匹配一个 DNS label，精确站点优先。</p>
        </div>
        <button class="btn-primary !px-3 !py-1.5 text-xs" @click="openJobForm">新建任务</button>
      </div>
      <p v-if="jobError" class="mx-4 mt-3 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ jobError }}</p>
      <p v-if="jobNotice" class="mx-4 mt-3 rounded-lg border border-emerald-900/60 bg-emerald-950/30 px-3 py-2 text-sm text-emerald-300">{{ jobNotice }}</p>
      <div v-if="showJobForm" class="border-b border-edge p-4">
        <form class="grid gap-4 lg:grid-cols-2" @submit.prevent="createJob">
          <label class="block"><span class="label">任务名称</span><input v-model="jobForm.name" class="input" placeholder="wildcard-example" required /></label>
          <label class="block"><span class="label">根域（不要填 *）</span><input v-model="jobForm.root_domain" class="input font-mono" placeholder="example.com" required /></label>
          <label class="block"><span class="label">DNS Provider</span><select v-model="jobForm.provider" class="input"><option value="alidns">阿里云 AliDNS</option><option value="tencentcloud">腾讯云 DNSPod</option><option value="cloudflare">Cloudflare</option><option value="godaddy">GoDaddy</option></select></label>
          <label class="block"><span class="label">ACME 邮箱</span><input v-model="jobForm.email" type="email" class="input" placeholder="ops@example.com" /></label>
          <p v-if="jobForm.provider === 'tencentcloud'" class="text-[10px] leading-5 text-amber-300/90 lg:col-span-2">腾讯云 SecretId 所属子用户需要 <code class="font-mono">QcloudDNSPodFullAccess</code>，或在 DNSPod 中给该域名授予 CAM 读写权限。仅有只读权限无法创建 TXT 记录。</p>
          <p v-else-if="jobForm.provider === 'alidns'" class="text-[10px] leading-5 text-amber-300/90 lg:col-span-2">阿里云 AccessKey 所属 RAM 用户需要 DNS 读写权限（如 <code class="font-mono">AliyunDNSFullAccess</code>），或该域名的解析读写权限。</p>
          <template v-if="jobForm.provider === 'alidns'">
            <label class="block"><span class="label">AccessKey ID</span><input v-model="jobForm.credentials.access_key_id" class="input font-mono" autocomplete="off" required /></label>
            <label class="block"><span class="label">AccessKey Secret</span><input v-model="jobForm.credentials.access_key_secret" type="password" class="input font-mono" autocomplete="new-password" required /></label>
          </template>
          <template v-else-if="jobForm.provider === 'tencentcloud'">
            <label class="block"><span class="label">SecretId</span><input v-model="jobForm.credentials.secret_id" class="input font-mono" autocomplete="off" required /></label>
            <label class="block"><span class="label">SecretKey</span><input v-model="jobForm.credentials.secret_key" type="password" class="input font-mono" autocomplete="new-password" required /></label>
          </template>
          <template v-else-if="jobForm.provider === 'cloudflare'">
            <label class="block lg:col-span-2"><span class="label">API Token（Zone.DNS:Edit）</span><input v-model="jobForm.credentials.api_token" type="password" class="input font-mono" autocomplete="new-password" required /></label>
          </template>
          <template v-else>
            <label class="block"><span class="label">API Key</span><input v-model="jobForm.credentials.api_key" class="input font-mono" autocomplete="off" required /></label>
            <label class="block"><span class="label">API Secret</span><input v-model="jobForm.credentials.api_secret" type="password" class="input font-mono" autocomplete="new-password" required /></label>
          </template>
          <label class="block"><span class="label">提前续期天数</span><input v-model.number="jobForm.renew_before_days" type="number" min="1" max="90" class="input" /></label>
          <label class="flex items-center gap-2 text-sm text-zinc-300"><input v-model="jobForm.enabled" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> 启用任务</label>
          <p class="text-[10px] leading-5 text-zinc-500 lg:col-span-2">凭据使用 APP_SECRET_KEY 派生密钥 AES-GCM 加密存入 SQLite；API/UI 不回显。任务使用官方 <code class="font-mono">goacme/lego</code> 镜像，通过环境变量注入凭据。签发时会同时申请 <code class="font-mono">*.root</code> 和根域名。</p>
          <div class="flex justify-end gap-2 lg:col-span-2"><button type="button" class="btn-ghost" @click="showJobForm = false">取消</button><button class="btn-primary" :disabled="jobSaving">{{ jobSaving ? '创建中...' : '创建任务' }}</button></div>
        </form>
      </div>
      <div v-if="!jobs.length" class="px-4 py-8 text-center text-sm text-zinc-500">还没有自动证书任务。创建后由后台定时运行 lego。</div>
      <div v-else class="divide-y divide-edge">
        <div v-for="j in jobs" :key="j.id" class="px-4 py-4">
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div class="min-w-0">
              <div class="flex flex-wrap items-center gap-2"><span class="text-sm text-white">{{ j.name }}</span><span class="chip font-mono">{{ j.pattern }}</span><span class="chip font-mono">{{ j.root_domain }}</span><span class="chip">{{ j.provider }}</span><span class="chip" :class="j.last_status === 'succeeded' ? 'border-emerald-900/60 text-emerald-300' : j.last_status === 'failed' ? 'border-red-900/60 text-red-300' : 'border-amber-900/60 text-amber-300'">{{ j.last_status }}</span><span v-if="!j.enabled" class="chip">已暂停</span></div>
              <p class="mt-1 text-[10px] text-zinc-500">根域 {{ j.root_domain }} · 上次 {{ formatDate(j.last_run_at) }} · 下次 {{ formatDate(j.next_run_at) }}<span v-if="j.certificate_id"> · 证书 #{{ j.certificate_id }}</span></p>
              <p v-if="j.last_error" class="mt-1 text-xs text-red-300">{{ j.last_error }}</p>
            </div>
            <div class="flex flex-wrap justify-end gap-1"><button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="beginEditJob(j)">编辑</button><button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="runJob(j)">立即签发</button><button class="btn-danger !px-2.5 !py-1.5 text-xs" @click="deleteJob(j)">删除</button></div>
          </div>
          <div v-if="editJobID === j.id" class="mt-3 flex flex-wrap items-end gap-3 rounded-lg border border-edge bg-ink/40 p-3">
            <label class="block min-w-[12rem] flex-1"><span class="label">任务名称</span><input v-model="editJobName" class="input" /></label>
            <label class="flex items-center gap-2 pb-2 text-sm text-zinc-300"><input v-model="editJobEnabled" type="checkbox" class="h-4 w-4 rounded border-edge bg-ink" /> 启用自动更新</label>
            <div class="flex gap-2 pb-0.5"><button class="btn-ghost !px-3 !py-1.5 text-xs" @click="cancelEditJob">取消</button><button class="btn-primary !px-3 !py-1.5 text-xs" :disabled="editJobSaving" @click="saveEditJob(j)">{{ editJobSaving ? '保存中...' : '保存' }}</button></div>
            <p class="basis-full text-[10px] text-zinc-500">仅修改名称或启用状态不会重置已有下次执行时间；暂停后重新启用会重新进入调度。凭据不会改变。</p>
          </div>
        </div>
      </div>
    </section>

    <section v-if="showForm && certTab === 'pool'" class="card mb-6 p-5">
      <div class="flex items-center justify-between">
        <div><h2 class="text-sm font-medium text-white">{{ rotateTarget ? '轮换证书' : '上传证书' }}</h2><p class="mt-1 text-xs text-amber-300">上传会覆盖匹配域名的自动证书；请确认 SAN 范围。</p></div>
        <button class="btn-ghost" @click="showForm = false">取消</button>
      </div>
      <form class="mt-4 grid gap-4 sm:grid-cols-2" @submit.prevent="submit">
        <label class="block sm:col-span-2"><span class="label">名称</span><input v-model="form.name" class="input" placeholder="wildcard-example" required :disabled="!!rotateTarget" /></label>
        <label class="block"><span class="label">cert.pem（完整链）</span><input type="file" accept=".pem,.crt,.cer" class="input file:mr-3 file:rounded file:border-0 file:bg-zinc-800 file:px-2 file:py-1 file:text-xs file:text-zinc-200" @change="pickCert" /></label>
        <label class="block"><span class="label">key.pem（未加密）</span><input type="file" accept=".pem,.key" class="input file:mr-3 file:rounded file:border-0 file:bg-zinc-800 file:px-2 file:py-1 file:text-xs file:text-zinc-200" @change="pickKey" /></label>
        <div class="sm:col-span-2 flex justify-end"><button class="btn-primary" :disabled="saving">{{ saving ? '上传中...' : rotateTarget ? '轮换' : '上传' }}</button></div>
      </form>
    </section>

    <section v-if="renameTarget && certTab === 'pool'" class="card mb-6 p-5">
      <div class="flex items-center justify-between">
        <div><h2 class="text-sm font-medium text-white">重命名证书</h2><p class="mt-1 text-xs text-zinc-500">只修改显示名称，不影响证书指纹、SAN 或 Caddy 配置。</p></div>
        <button class="btn-ghost" @click="renameTarget = null">取消</button>
      </div>
      <form class="mt-4 flex flex-wrap items-end gap-3" @submit.prevent="saveRename">
        <label class="block min-w-[16rem] flex-1"><span class="label">名称</span><input v-model="renameName" class="input" required /></label>
        <button class="btn-primary" :disabled="renameSaving">{{ renameSaving ? '保存中...' : '保存' }}</button>
      </form>
    </section>

    <section v-if="viewTarget && certTab === 'pool'" class="card mb-6 overflow-hidden">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-edge px-4 py-3">
        <div><h2 class="text-sm font-medium text-white">查看证书 · {{ viewTarget.name }}</h2><p class="mt-1 text-xs text-zinc-500">展示公钥证书链；私钥仅在下方通过加密 ZIP 导出。</p></div>
        <div class="flex gap-2"><button class="btn-ghost !px-3 !py-1.5 text-xs" @click="viewTarget = null; certPEM = ''">关闭</button></div>
      </div>
      <p v-if="certViewError" class="m-4 rounded border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ certViewError }}</p>
      <p v-else-if="certViewLoading" class="m-4 text-sm text-zinc-500">读取中...</p>
      <div v-else class="grid gap-0 lg:grid-cols-[1.25fr_0.75fr]">
        <div class="p-4"><h3 class="mb-2 text-xs font-medium text-white">公钥 PEM</h3><pre class="max-h-[30rem] overflow-auto rounded-lg bg-black/30 p-3 font-mono text-[11px] leading-5 text-zinc-300">{{ certPEM }}</pre></div>
        <div class="border-t border-edge p-4 lg:border-l lg:border-t-0">
          <h3 class="text-xs font-medium text-white">证书信息</h3>
          <dl class="mt-3 space-y-3 text-xs">
            <div class="flex justify-between gap-3"><dt class="text-zinc-500">名称</dt><dd class="text-right text-zinc-200">{{ viewTarget.name }}</dd></div>
            <div class="flex justify-between gap-3"><dt class="text-zinc-500">状态</dt><dd><span class="chip" :class="statusClass(viewTarget.status)">{{ viewTarget.status }}</span></dd></div>
            <div class="flex justify-between gap-3"><dt class="text-zinc-500">来源</dt><dd class="text-zinc-300">{{ sourceLabel(viewTarget.source) }}</dd></div>
            <div class="flex justify-between gap-3"><dt class="text-zinc-500">到期</dt><dd class="text-right text-zinc-300">{{ formatDate(viewTarget.not_after) }}<span class="block text-[10px] text-zinc-500">{{ relativeDays(viewTarget.not_after) }}</span></dd></div>
            <div class="flex justify-between gap-3"><dt class="text-zinc-500">覆盖站点</dt><dd class="text-zinc-300">{{ viewTarget.covered_sites }} 个 · v{{ viewTarget.current_version }}</dd></div>
            <div><dt class="text-zinc-500">签发者</dt><dd class="mt-1 break-words text-zinc-300">{{ viewTarget.issuer }}</dd></div>
            <div><dt class="text-zinc-500">指纹</dt><dd class="mt-1 break-all font-mono text-[10px] text-zinc-400">{{ viewTarget.fingerprint }}</dd></div>
            <div><dt class="text-zinc-500">覆盖域名（{{ viewTarget.sans.length }}）</dt><dd class="mt-1 flex flex-wrap gap-1.5"><span v-for="s in viewTarget.sans" :key="s" class="chip font-mono">{{ s }}</span></dd></div>
          </dl>
        </div>
      </div>
      <div class="border-t border-edge p-4">
        <div class="flex flex-wrap items-center justify-between gap-2"><h3 class="text-xs font-medium text-white">导出私钥 ZIP</h3><span class="chip" :class="totpEnabled ? 'border-emerald-900/60 text-emerald-300' : 'border-amber-900/60 text-amber-300'">{{ totpEnabled ? 'AES-256 ZIP' : '需要 TOTP' }}</span></div>
        <p class="mt-1 text-[10px] text-zinc-500">包含 cert.pem 和 key.pem，使用 AES-256 加密；需要当前密码和 TOTP。口令不会保存。</p>
        <div class="mt-3 grid gap-2 sm:grid-cols-3">
          <input v-model="privateForm.password" type="password" class="input !py-1.5 text-xs" placeholder="当前密码" autocomplete="current-password" />
          <input v-model="privateForm.totp_code" inputmode="numeric" maxlength="6" class="input !py-1.5 font-mono text-xs" placeholder="TOTP 验证码" />
          <input v-model="privateForm.passphrase" type="password" class="input !py-1.5 text-xs" placeholder="ZIP 加密口令（至少 8 位）" autocomplete="new-password" />
        </div>
        <div class="mt-2 flex items-center justify-between gap-2"><p class="text-[10px] text-zinc-500">私钥不会在页面显示。</p><button class="btn-primary !px-3 !py-1.5 text-xs" :disabled="privateBusy || !totpEnabled" @click="exportPrivate(viewTarget)">{{ privateBusy ? '生成中...' : '导出加密 ZIP' }}</button></div>
        <p v-if="privateError" class="mt-2 text-xs text-red-300">{{ privateError }}</p>
        <p v-if="privateNotice" class="mt-2 text-xs text-emerald-300">{{ privateNotice }}</p>
      </div>
    </section>

    <section v-if="certTab === 'caddy'" class="card mb-6 overflow-hidden">
      <div class="flex items-center justify-between border-b border-edge px-4 py-3">
        <div><h2 class="text-sm font-medium text-white">自动证书</h2><p class="mt-1 text-xs text-zinc-500">由边缘代理自动申请和续期，只读。</p></div>
        <div class="flex items-center gap-2"><span class="chip">{{ caddyCerts.length }}</span><button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="load">刷新</button></div>
      </div>
      <p v-if="caddyError" class="m-4 rounded border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ caddyError }}</p>
      <div v-else-if="!caddyCerts.length" class="px-4 py-10 text-center text-sm text-zinc-500">暂无自动证书</div>
      <div v-else class="divide-y divide-edge">
        <div v-for="(c, idx) in caddyCerts" :key="idx" class="flex flex-wrap items-center gap-3 px-4 py-3">
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap gap-1.5"><span v-for="d in c.domains" :key="d" class="chip font-mono">{{ d }}</span></div>
            <p class="mt-1 truncate text-[10px] text-zinc-500">{{ c.issuer }} · {{ c.path }}</p>
          </div>
          <div class="text-right text-[10px]"><p :class="c.status === 'expired' ? 'text-red-300' : c.status === 'expiring' ? 'text-amber-300' : 'text-emerald-300'">{{ c.status }}</p><p class="text-zinc-500">{{ formatDate(c.not_after) }}</p></div>
        </div>
      </div>
    </section>

    <section v-if="certTab === 'activity'" class="card overflow-hidden">
      <div class="border-b border-edge px-4 py-3"><h2 class="text-sm font-medium text-white">证书操作记录</h2><p class="mt-1 text-xs text-zinc-500">来自审计日志；包含上传、轮换、删除、改名和私钥导出。</p></div>
      <div v-if="!auditLogs.length" class="px-4 py-10 text-center text-sm text-zinc-500">暂无证书操作记录</div>
      <div v-else class="divide-y divide-edge">
        <div v-for="a in auditLogs" :key="a.id" class="flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-xs">
          <div><span class="font-mono text-zinc-300">{{ a.action }}</span><p class="mt-1 text-[10px] text-zinc-500">{{ a.actor }} · {{ formatDate(a.created_at) }}</p></div>
          <span class="chip" :class="a.result === 'success' ? 'border-emerald-900/60 text-emerald-300' : 'border-red-900/60 text-red-300'">{{ a.result }}</span>
        </div>
      </div>
    </section>

    <section v-if="certTab === 'pool'" class="card overflow-hidden">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-edge px-4 py-3">
        <div><h2 class="text-sm font-medium text-white">证书池</h2><p class="mt-1 text-xs text-zinc-500">手动上传 + 自动 lego 签发；自动申请的证书在独立区域展示。</p></div>
        <div class="flex items-center gap-2"><span class="chip">{{ visibleCerts.length }}</span><button class="btn-primary !px-3 !py-1.5 text-xs" @click="openCreate">上传证书</button></div>
      </div>
      <div v-if="!visibleCerts.length" class="px-4 py-14 text-center">
        <p class="text-sm text-zinc-500">还没有证书</p>
        <p class="mt-1 text-xs text-zinc-500">上传外部证书，或创建自动 lego 任务；自动申请的证书在独立区域展示。</p>
        <button class="btn-primary mt-5" @click="openCreate">上传证书</button>
      </div>
      <div v-else class="divide-y divide-edge">
        <div v-for="c in visibleCerts" :key="c.id" class="px-4 py-4">
          <div class="flex flex-wrap items-center gap-3">
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-2"><span class="text-sm text-white">{{ c.name }}</span><span class="chip" :class="statusClass(c.status)">{{ c.status }}</span><span class="chip">{{ sourceLabel(c.source) }}</span></div>
              <p class="mt-1 truncate font-mono text-[10px] text-zinc-600">{{ c.fingerprint.slice(0, 24) }}…</p>
            </div>
            <div class="text-right text-[10px] text-zinc-500"><p>{{ relativeDays(c.not_after) }} · {{ formatDate(c.not_after) }}</p><p>覆盖 {{ c.covered_sites }} 个站点 · v{{ c.current_version }}</p></div>
            <div class="flex flex-wrap justify-end gap-1"><button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="viewCertificate(c)">查看</button><button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="openRename(c)">重命名</button><button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="openRotate(c)">轮换</button><button class="btn-danger !px-2.5 !py-1.5 text-xs" @click="remove(c)">删除</button></div>
          </div>
          <div class="mt-3 flex flex-wrap items-center gap-1.5"><span class="text-[10px] text-zinc-500">覆盖域名 {{ c.sans.length }} 个</span><span v-for="s in c.sans" :key="s" class="chip">{{ s }}</span></div>
          <p class="mt-2 text-[10px] text-zinc-600">签发者 {{ c.issuer }} · 查看公钥；私钥需 TOTP 验证后导出加密 ZIP</p>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.tab { @apply border-b-2 border-transparent px-3 py-2 text-sm text-zinc-500 hover:text-zinc-200; }
.tab.active { @apply border-accent text-white; }
</style>
