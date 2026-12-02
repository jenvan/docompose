<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { parseDocument } from 'yaml'
import { api, formatDate, type Deployment, type Stack, type StackService } from '../lib/api'
import LogsPanel from '../components/LogsPanel.vue'
import TerminalPanel from '../components/TerminalPanel.vue'
import { refreshStacks, stackByName, useWorkspace } from '../lib/workspace'

type Detail = Stack & { compose: string; env: string; env_masked: boolean; engine_available?: boolean }
type Revision = { id: number; reason: string; compose_checksum: string; env_checksum: string; created_at: string }
type StackFile = { name: string; size: number }
type FormEnv = { key: string; value: string }
type FormService = {
  name: string
  originalName: string
  image: string
  ports: string
  restart: string
  depends_on: string
  volumes: string
  command: string
  env: FormEnv[]
}

const route = useRoute()
const router = useRouter()
const { state } = useWorkspace()
const detail = ref<Detail | null>(null)
const revisions = ref<Revision[]>([])
const deployments = ref<Deployment[]>([])
const services = ref<StackService[]>([])
const tab = ref<'overview' | 'orchestration' | 'history' | 'logs' | 'terminal'>('overview')
const files = ref<StackFile[]>([])
const activeFile = ref('compose.yaml')
const fileContent = ref('')
const fileLoading = ref(false)
const fileSaving = ref(false)
const fileError = ref('')
const composeMode = ref<'form' | 'source'>('source')
const envMode = ref<'table' | 'source'>('source')
const envRows = ref<{ key: string; value: string }[]>([])
const formServices = ref<FormService[]>([])
const formError = ref('')
const autoRollback = ref(true)
const deployTimeout = ref(600)
const error = ref('')
const notice = ref('')
const saving = ref(false)
const deploying = ref(false)
const lifecycleBusy = ref('')
const isRunning = computed(() => !!stack.value && !['stopped', 'idle', 'failed'].includes(stack.value.status))
const deployNote = ref('')
const showDeployModal = ref(false)
const rollingBack = ref<number | null>(null)
const selectedService = ref('')
const diffTitle = ref('')
const diffCompose = ref('')
const diffEnv = ref('')
const diffLoading = ref(false)
const diffError = ref('')

type DiffLine = {
  kind: 'add' | 'del' | 'context' | 'hunk'
  oldNo: string
  newNo: string
  marker: string
  text: string
}

function serviceStateLabel(state: string) {
  if (state === 'running') return '运行中'
  if (state === 'stopped') return '已停止'
  if (state === 'not_deployed') return '未部署'
  if (state === 'unhealthy') return '不健康'
  if (state === 'exited') return '已退出'
  return state
}

function parseUnifiedDiff(raw: string): DiffLine[] {
  if (!raw.trim()) return []
  const lines = raw.split('\n')
  const out: DiffLine[] = []
  let oldNo = 0
  let newNo = 0
  let inHunk = false
  for (const line of lines) {
    if (!inHunk && (line.startsWith('--- ') || line.startsWith('+++ '))) continue
    if (line.startsWith('@@')) {
      const match = line.match(/^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/)
      if (match) {
        oldNo = Number(match[1])
        newNo = Number(match[2])
        inHunk = true
      }
      out.push({ kind: 'hunk', oldNo: '', newNo: '', marker: '@@', text: line })
      continue
    }
    if (!inHunk) continue
    if (line.startsWith('+')) {
      out.push({ kind: 'add', oldNo: '', newNo: String(newNo++), marker: '+', text: line.slice(1) })
    } else if (line.startsWith('-')) {
      out.push({ kind: 'del', oldNo: String(oldNo++), newNo: '', marker: '-', text: line.slice(1) })
    } else if (line.startsWith(' ')) {
      out.push({ kind: 'context', oldNo: String(oldNo++), newNo: String(newNo++), marker: ' ', text: line.slice(1) })
    } else if (line.startsWith('\\')) {
      out.push({ kind: 'context', oldNo: '', newNo: '', marker: '', text: line })
    }
  }
  return out
}

const composeDiffLines = computed(() => parseUnifiedDiff(diffCompose.value))
const envDiffLines = computed(() => parseUnifiedDiff(diffEnv.value))
function diffStats(lines: DiffLine[]) {
  let add = 0
  let del = 0
  for (const line of lines) {
    if (line.kind === 'add') add++
    if (line.kind === 'del') del++
  }
  return { add, del }
}
const tagInputs = reactive<Record<string, string>>({})
const tagDeploying = ref('')
const serviceBusy = ref('')
const scaling = ref('')
type HookExecutor = { id: number; name: string; kind: string; enabled: boolean }
type HookBinding = { id: number; executor_id: number; env_file: string; branch_filter: string; restart_services: string[]; enabled: boolean; webhook_url: string; secret?: string }
type HookRun = { id: number; status: string; branch: string; commit: string; error: string; started_at: string }
const hookExecutors = ref<HookExecutor[]>([])
const hookBinding = ref<HookBinding | null>(null)
const hookRuns = ref<HookRun[]>([])
const hookAvailable = ref(false)
const hookBusy = ref(false)
const hookSecret = ref('')
const hookError = ref('')
const hookServicesOpen = ref(false)
const hookNotice = ref('')
const hookForm = reactive({ executor_id: 0, env_file: '.hook.env', branch_filter: '', restart_services: [] as string[], enabled: true })

const name = computed(() => String(route.params.name || ''))
const stack = computed(() => stackByName(name.value) || detail.value || undefined)
const runningServices = computed(() => services.value.filter((s) => s.state === 'running').length)
const serviceNames = computed(() => services.value.map((s) => s.name))

async function loadStack() {
  error.value = ''
  try {
    if (!state.loaded) await refreshStacks()
    let s = stackByName(name.value)
    if (!s) {
      await refreshStacks()
      s = stackByName(name.value)
    }
    if (!s) throw new Error('应用不存在')
    const data = await api.get<{ stack: Detail }>(`/stacks/${s.id}?reveal_env=1`)
    detail.value = data.stack
    autoRollback.value = data.stack.auto_rollback
    deployTimeout.value = data.stack.deploy_timeout_seconds || 600
    const svc = await api.get<{ services: StackService[] }>(`/stacks/${s.id}/services`)
    services.value = svc.services || []
    if (!selectedService.value || !services.value.some((v) => v.name === selectedService.value)) {
      selectedService.value = services.value.find((v) => v.state === 'running')?.name || services.value[0]?.name || ''
    }
    await Promise.all([loadRevisions(s.id), loadDeployments(s.id)])
    await loadFiles(s.id)
    await loadHook(s.id)
  } catch (err) {
    error.value = (err as Error).message
  }
}

async function loadRevisions(id: number) {
  const data = await api.get<{ revisions: Revision[] }>(`/stacks/${id}/revisions?limit=20`)
  revisions.value = data.revisions || []
}
async function loadFiles(id: number) {
  const data = await api.get<{ files: StackFile[] }>(`/stacks/${id}/files`)
  files.value = data.files || []
  if (!files.value.some((f) => f.name === activeFile.value)) activeFile.value = files.value[0]?.name || ''
  await loadFileContent(activeFile.value)
}

async function loadFileContent(name: string) {
  if (!stack.value || !name) return
  fileContent.value = ''
  fileError.value = ''
  fileLoading.value = true
  try {
    const data = await api.get<{ file: { content: string } }>(`/stacks/${stack.value.id}/files/${encodeURIComponent(name)}`)
    fileContent.value = data.file.content
  } catch (err) {
    fileError.value = (err as Error).message
  } finally {
    fileLoading.value = false
  }
}

function parseFormFromCompose(content: string): FormService[] {
  const doc = parseDocument(content)
  if (doc.errors.length) throw new Error(doc.errors[0].message)
  const obj = doc.toJS() as { services?: Record<string, any> } | null
  return Object.entries(obj?.services || {}).map(([name, raw]: [string, any]) => {
    const env = raw?.environment
    const envRows: FormEnv[] = []
    if (env && typeof env === 'object' && !Array.isArray(env)) {
      for (const [key, value] of Object.entries(env)) envRows.push({ key, value: value == null ? '' : String(value) })
    } else if (Array.isArray(env)) {
      for (const item of env) {
        const text = String(item)
        const i = text.indexOf('=')
        envRows.push(i >= 0 ? { key: text.slice(0, i), value: text.slice(i + 1) } : { key: text, value: '' })
      }
    }
    const ports = Array.isArray(raw?.ports) ? raw.ports.map((p: any) => typeof p === 'string' ? p : `${p.published || ''}:${p.target || ''}`).join(', ') : ''
    const volumes = Array.isArray(raw?.volumes) ? raw.volumes.map((v: any) => typeof v === 'string' ? v : `${v.source || ''}:${v.target || ''}`).join('\n') : ''
    const depends = Array.isArray(raw?.depends_on) ? raw.depends_on.join(', ') : raw?.depends_on && typeof raw.depends_on === 'object' ? Object.keys(raw.depends_on).join(', ') : ''
    const command = Array.isArray(raw?.command) ? raw.command.join(' ') : raw?.command ? String(raw.command) : ''
    return { name, originalName: name, image: raw?.image || '', ports, restart: raw?.restart || 'unless-stopped', depends_on: depends, volumes, command, env: envRows }
  })
}

function parseEnvRows(content: string) {
  const rows: { key: string; value: string }[] = []
  for (const line of content.split('\n')) {
    const trimmed = line.trim()
    if (!trimmed || trimmed.startsWith('#')) continue
    const i = line.indexOf('=')
    if (i < 0) rows.push({ key: trimmed, value: '' })
    else rows.push({ key: line.slice(0, i).trim(), value: line.slice(i + 1) })
  }
  return rows
}

function buildEnvFromRows() {
  return envRows.value.filter((r) => r.key.trim()).map((r) => `${r.key.trim()}=${r.value}`).join('\n') + '\n'
}

function switchEnvMode(mode: 'table' | 'source') {
  if (mode === envMode.value) return
  if (mode === 'table') {
    envRows.value = parseEnvRows(fileContent.value)
    envMode.value = 'table'
  } else {
    fileContent.value = buildEnvFromRows()
    envMode.value = 'source'
  }
}

function addEnvVar() {
  envRows.value.push({ key: '', value: '' })
}

async function switchComposeMode(mode: 'form' | 'source') {
  formError.value = ''
  if (mode === composeMode.value) return
  if (mode === 'form') {
    try {
      formServices.value = parseFormFromCompose(fileContent.value)
      composeMode.value = 'form'
    } catch (err) {
      formError.value = (err as Error).message
    }
    return
  }
  try {
    fileContent.value = buildComposeFromForm()
    composeMode.value = 'source'
  } catch (err) {
    formError.value = (err as Error).message
  }
}

function addFormService() {
  let i = formServices.value.length + 1
  let name = `service${i}`
  while (formServices.value.some((s) => s.name === name)) name = `service${++i}`
  formServices.value.push({ name, originalName: '', image: '', ports: '', restart: 'unless-stopped', depends_on: '', volumes: '', command: '', env: [] })
}

function removeFormService(index: number) {
  formServices.value.splice(index, 1)
}

function addEnvRow(svc: FormService) {
  svc.env.push({ key: '', value: '' })
}

function buildComposeFromForm(): string {
  if (!formServices.value.length) throw new Error('至少保留一个 service')
  const doc = parseDocument(fileContent.value)
  if (doc.errors.length) throw new Error(doc.errors[0].message)
  const current = doc.toJS() as { services?: Record<string, any> } | null
  const names = new Set(formServices.value.map((s) => s.name))
  for (const name of Object.keys(current?.services || {})) {
    if (!names.has(name)) doc.deleteIn(['services', name])
  }
  for (const svc of formServices.value) {
    const name = svc.name.trim()
    if (!name) throw new Error('service 名称不能为空')
    doc.setIn(['services', name, 'image'], svc.image.trim())
    const ports = svc.ports.split(',').map((v) => v.trim()).filter(Boolean)
    if (ports.length) doc.setIn(['services', name, 'ports'], ports); else doc.deleteIn(['services', name, 'ports'])
    const env = Object.fromEntries(svc.env.filter((e) => e.key.trim()).map((e) => [e.key.trim(), e.value]))
    if (Object.keys(env).length) doc.setIn(['services', name, 'environment'], env); else doc.deleteIn(['services', name, 'environment'])
    const volumes = svc.volumes.split('\n').map((v) => v.trim()).filter(Boolean)
    if (volumes.length) doc.setIn(['services', name, 'volumes'], volumes); else doc.deleteIn(['services', name, 'volumes'])
    if (svc.restart) doc.setIn(['services', name, 'restart'], svc.restart); else doc.deleteIn(['services', name, 'restart'])
    const depends = svc.depends_on.split(',').map((v) => v.trim()).filter(Boolean)
    if (depends.length) doc.setIn(['services', name, 'depends_on'], depends); else doc.deleteIn(['services', name, 'depends_on'])
    if (svc.command.trim()) doc.setIn(['services', name, 'command'], svc.command.trim()); else doc.deleteIn(['services', name, 'command'])
  }
  return doc.toString()
}

async function selectFile(name: string) {
  if (name === activeFile.value) return
  activeFile.value = name
  if (name !== 'compose.yaml') composeMode.value = 'source'
  envMode.value = 'source'
  await loadFileContent(name)
}

async function saveActiveFile() {
  if (!stack.value || !activeFile.value) return
  fileError.value = ''
  fileSaving.value = true
  try {
    let content = fileContent.value
    if (activeFile.value === 'compose.yaml' && composeMode.value === 'form') {
      content = buildComposeFromForm()
      fileContent.value = content
    }
    if (activeFile.value === '.env' && envMode.value === 'table') {
      content = buildEnvFromRows()
      fileContent.value = content
    }
    await api.put(`/stacks/${stack.value.id}/files/${encodeURIComponent(activeFile.value)}`, { content })
    notice.value = `已保存 ${activeFile.value}`
    await loadFiles(stack.value.id)
    await refreshStacks()
  } catch (err) {
    fileError.value = (err as Error).message
  } finally {
    fileSaving.value = false
  }
}

async function loadDeployments(id: number) {
  const data = await api.get<{ deployments: Deployment[] }>(`/stacks/${id}/deployments?limit=30`)
  deployments.value = data.deployments || []
}

const cancelling = ref<number | null>(null)
async function cancelDeployment(d: Deployment) {
  if (!stack.value || !window.confirm(`取消部署 #${d.id}？`)) return
  cancelling.value = d.id
  try {
    await api.post(`/stacks/${stack.value.id}/deployments/${d.id}/cancel`, {})
    notice.value = '已请求取消部署'
    await loadDeployments(stack.value.id)
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    cancelling.value = null
  }
}

function imageDigests(d: Deployment): { service: string; digest: string }[] {
  try {
    const parsed = JSON.parse(d.image_digests || '{}') as Record<string, string>
    return Object.entries(parsed).map(([service, digest]) => ({ service, digest }))
  } catch {
    return []
  }
}

function imageMap(d: Deployment): Record<string, string> {
  try { return JSON.parse(d.image_digests || '{}') as Record<string, string> } catch { return {} }
}
function shortImage(v: string) {
  return v.replace(/^.*?@sha256:/, '@sha256:').slice(0, 28)
}
function imageChanges(d: Deployment, idx: number): string[] {
  const cur = imageMap(d)
  const older = deployments.value[idx + 1] ? imageMap(deployments.value[idx + 1]) : {}
  const names = new Set([...Object.keys(cur), ...Object.keys(older)])
  const out: string[] = []
  for (const name of names) {
    const before = older[name] || ''
    const after = cur[name] || ''
    if (before === after) continue
    if (!before) out.push(`+ ${name}: ${shortImage(after)}`)
    else if (!after) out.push(`- ${name}`)
    else out.push(`${name}: ${shortImage(before)} → ${shortImage(after)}`)
  }
  return out
}
function deploymentStatusLabel(status: string) {
  if (status === 'running') return '部署中'
  if (status === 'succeeded') return '成功'
  if (status === 'failed') return '失败'
  if (status === 'rolled_back') return '已回滚'
  if (status === 'rollback_failed') return '回滚失败'
  return status
}

function canRollback(d: Deployment) {
  return (d.status === 'succeeded' || d.status === 'rolled_back') && !!d.revision_id && deployments.value[0]?.id !== d.id
}
function resetDiff() {
  diffCompose.value = ''
  diffEnv.value = ''
  diffError.value = ''
}
async function showRevisionDiff(revisionID: number) {
  if (!stack.value) return
  diffTitle.value = `修订 #${revisionID} → 当前`
  resetDiff()
  diffLoading.value = true
  try {
    const data = await api.get<{ diff: { compose_diff: string; env_diff: string } }>(`/stacks/${stack.value.id}/revisions/${revisionID}/diff`)
    diffCompose.value = data.diff.compose_diff
    diffEnv.value = data.diff.env_diff
  } catch (err) {
    diffError.value = (err as Error).message
  } finally {
    diffLoading.value = false
  }
}
async function showDeploymentDiff(d: Deployment) {
  if (!stack.value) return
  diffTitle.value = `部署 #${d.id} 的变更`
  resetDiff()
  diffLoading.value = true
  try {
    const data = await api.get<{ diff: { compose_diff: string; env_diff: string } }>(`/stacks/${stack.value.id}/deployments/${d.id}/diff`)
    diffCompose.value = data.diff.compose_diff
    diffEnv.value = data.diff.env_diff
  } catch (err) {
    diffError.value = (err as Error).message
  } finally {
    diffLoading.value = false
  }
}

function openDeploy() {
  deployNote.value = ''
  showDeployModal.value = true
}

async function deploy() {
  if (!stack.value) return
  showDeployModal.value = false
  error.value = ''
  notice.value = ''
  deploying.value = true
  try {
    await api.post(`/stacks/${stack.value.id}/deploy`, { note: deployNote.value.trim() })
    notice.value = '部署已完成'
    deployNote.value = ''
    await loadStack()
    await refreshStacks()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    deploying.value = false
  }
}

async function deployServiceTag(svc: StackService) {
  if (!stack.value) return
  const tag = (tagInputs[svc.name] || '').trim()
  if (!tag) {
    error.value = `请填写 ${svc.name} 的新 tag`
    return
  }
  error.value = ''
  notice.value = ''
  tagDeploying.value = svc.name
  try {
    await api.post(`/stacks/${stack.value.id}/deploy`, { tags: { [svc.name]: tag } })
    notice.value = `已按 ${svc.name}:${tag} 部署`
    tagInputs[svc.name] = ''
    await loadStack()
    await refreshStacks()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    tagDeploying.value = ''
  }
}


async function rollback(d: Deployment) {
  if (!stack.value || !canRollback(d)) return
  const images = imageDigests(d).map((v) => `${v.service}: ${shortImage(v.digest)}`).join('\n') || '无镜像记录'
  const ok = window.confirm(`回滚到部署 #${d.id}？\n\n修订快照: #${d.revision_id}\n目标镜像:\n${images}\n\n将用该次部署的 compose.yaml + .env 覆盖当前文件，并重新部署；回滚前会先保存当前快照。`)
  if (!ok) return
  error.value = ''
  notice.value = ''
  rollingBack.value = d.id
  try {
    await api.post(`/stacks/${stack.value.id}/rollback`, { deployment_id: d.id })
    notice.value = `已回滚到部署 #${d.id}`
    await loadStack()
    await refreshStacks()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    rollingBack.value = null
  }
}

async function save() {
  if (!stack.value) return
  saving.value = true
  error.value = ''
  try {
    await api.put(`/stacks/${stack.value.id}`, { auto_rollback: autoRollback.value, deploy_timeout_seconds: Number(deployTimeout.value) || 600 })
    notice.value = '应用设置已保存'
    await refreshStacks()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    saving.value = false
  }
}

async function toggleLifecycle() {
  if (!stack.value || lifecycleBusy.value) return
  await lifecycle(isRunning.value ? 'stop' : 'start')
}

async function lifecycle(action: 'start' | 'stop') {
  if (!stack.value) return
  if (action === 'stop' && !window.confirm('停止当前应用的所有容器？')) return
  error.value = ''
  lifecycleBusy.value = action
  try {
    await api.post(`/stacks/${stack.value.id}/${action}`)
    notice.value = action === 'start' ? '应用已启动' : '应用已停止'
    await loadStack()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    lifecycleBusy.value = ''
  }
}

async function remove() {
  if (!stack.value) return
  const files = window.confirm('同时删除磁盘上的 compose.yaml/.env 目录？选“取消”只删除元数据。')
  if (!window.confirm(`确认删除应用「${stack.value.name}」？`)) return
  try {
    await api.del(`/stacks/${stack.value.id}?delete_files=${files}`)
    await refreshStacks()
    router.push('/stacks')
  } catch (err) {
    error.value = (err as Error).message
  }
}

async function serviceAction(svc: StackService, action: 'restart' | 'start' | 'stop') {
  if (!stack.value) return
  serviceBusy.value = `${svc.name}:${action}`
  notice.value = ''
  try {
    await api.post(`/stacks/${stack.value.id}/services/${encodeURIComponent(svc.name)}/${action}`, {})
    notice.value = `${svc.name} ${action === 'restart' ? '已重启' : action === 'start' ? '已启动' : '已停止'}`
    await loadStack()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    serviceBusy.value = ''
  }
}

async function scaleService(svc: StackService, delta: number) {
  if (!stack.value) return
  const next = Math.max(0, Math.min(100, (svc.replicas || 0) + delta))
  if (next === svc.replicas) return
  scaling.value = svc.name
  notice.value = ''
  try {
    await api.post(`/stacks/${stack.value.id}/services/${encodeURIComponent(svc.name)}/scale`, { replicas: next })
    notice.value = `${svc.name} 已调整为 ${next} 个副本`
    await loadStack()
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    scaling.value = ''
  }
}

async function loadHook(stackID: number) {
  hookError.value = ''
  try {
    const [ex, b, runs] = await Promise.all([
      api.get<{ executors: HookExecutor[] }>('/hook-executors'),
      api.get<{ binding: HookBinding | null }>(`/stacks/${stackID}/hook`),
      api.get<{ runs: HookRun[] }>(`/stacks/${stackID}/hook/runs`),
    ])
    hookExecutors.value = (ex.executors || []).filter((e) => e.enabled)
    hookBinding.value = b.binding
    hookRuns.value = runs.runs || []
    hookAvailable.value = true
    if (b.binding) Object.assign(hookForm, { executor_id: b.binding.executor_id, env_file: b.binding.env_file, branch_filter: b.binding.branch_filter, restart_services: b.binding.restart_services || [], enabled: b.binding.enabled })
  } catch {
    hookAvailable.value = false
  }
}

async function saveHook() {
  if (!stack.value) return
  hookError.value = ''; hookNotice.value = ''; hookBusy.value = true
  try {
    const data = await api.put<{ binding: HookBinding }>(`/stacks/${stack.value.id}/hook`, hookForm)
    hookBinding.value = data.binding
    if (data.binding.secret) hookSecret.value = data.binding.secret
    hookNotice.value = 'Webhook 配置已保存'
    await loadHook(stack.value.id)
    await loadFiles(stack.value.id)
  } catch (err) { hookError.value = (err as Error).message } finally { hookBusy.value = false }
}

async function regenerateHook() {
  if (!stack.value || !window.confirm('重新生成后旧 webhook 地址立即失效，继续？')) return
  hookBusy.value = true; hookError.value = ''
  try {
    const data = await api.post<{ binding: HookBinding }>(`/stacks/${stack.value.id}/hook/regenerate`, {})
    hookBinding.value = data.binding
    hookSecret.value = data.binding.secret || ''
    hookNotice.value = 'Webhook 地址和密钥已重新生成'
  } catch (err) { hookError.value = (err as Error).message } finally { hookBusy.value = false }
}

function hookURL() {
  return hookBinding.value?.webhook_url ? location.origin + hookBinding.value.webhook_url : ''
}

async function copyText(v: string) {
  if (!v) return
  try { await navigator.clipboard.writeText(v); hookNotice.value = '已复制' } catch { hookError.value = '复制失败，请手动选择' }
}

function editHookEnv() {
  tab.value = 'orchestration'
  activeFile.value = '.hook.env'
  envMode.value = 'source'
  loadFileContent('.hook.env').catch(() => {})
}

let deployPoll: number | undefined
onMounted(() => {
  loadStack()
  deployPoll = window.setInterval(() => {
    if (stack.value && deployments.value.some((d) => d.status === 'running')) {
      loadDeployments(stack.value.id).catch(() => {})
    }
  }, 3000)
})
onUnmounted(() => { if (deployPoll) window.clearInterval(deployPoll) })
watch(name, loadStack)
</script>

<template>
  <div>
    <div class="mb-6">
      <router-link to="/stacks" class="text-xs text-zinc-500 hover:text-accent">← 返回应用</router-link>
      <div class="mt-2 flex flex-wrap items-end justify-between gap-3">
        <div>
          <div class="flex flex-wrap items-center gap-2">
            <h1 class="font-mono text-2xl font-semibold text-white">{{ name }}</h1>
            <span class="chip">{{ stack?.status || 'unknown' }}</span>
            <span class="text-[10px]" :class="isRunning ? 'text-emerald-300' : 'text-zinc-500'">{{ isRunning ? '运行中' : '已停止' }}</span>
            <button type="button" role="switch" :aria-checked="isRunning" :title="isRunning ? '停止应用' : '启动应用'" :disabled="lifecycleBusy !== ''" class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors disabled:opacity-50" :class="isRunning ? 'bg-emerald-500/80' : 'bg-zinc-700'" @click="toggleLifecycle">
              <span class="inline-block h-4 w-4 transform rounded-full bg-white transition-transform" :class="isRunning ? 'translate-x-[1.1rem]' : 'translate-x-0.5'" />
            </button>
          </div>
        </div>
        <div class="sticky top-0 z-20 -mx-4 flex flex-wrap gap-2 bg-ink/95 px-4 py-2 backdrop-blur sm:-mx-5 sm:px-5 lg:static lg:mx-0 lg:bg-transparent lg:p-0 lg:backdrop-blur-none">
          <button class="btn-ghost" :disabled="deploying" @click="openDeploy">{{ deploying ? '部署中...' : '部署' }}</button>
          <button class="btn-danger" @click="remove">删除</button>
        </div>
      </div>
    </div>

    <p v-if="error" class="mb-4 rounded-lg border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ error }}</p>
    <p v-if="notice" class="mb-4 rounded-lg border border-emerald-900/60 bg-emerald-950/30 px-3 py-2 text-sm text-emerald-300">{{ notice }}</p>

    <div class="mb-5 flex gap-1 overflow-x-auto border-b border-edge">
      <button v-for="t in [['overview','概览'],['orchestration','编排'],['history','历史'],['logs','日志'],['terminal','终端']]" :key="t[0]" class="tab whitespace-nowrap" :class="{ active: tab === t[0] }" @click="tab = t[0] as any">{{ t[1] }}</button>
    </div>

    <div v-if="tab === 'overview'" class="grid gap-4 xl:grid-cols-[1.5fr_1fr]">
      <section class="card overflow-hidden">
        <div class="flex items-center justify-between border-b border-edge px-4 py-3">
          <div><h2 class="text-sm font-medium text-white">Services</h2><p class="mt-1 text-[10px] text-zinc-600">compose 声明与实际容器状态</p></div>
          <span class="chip">{{ services.length }}</span>
        </div>
        <div v-if="!services.length" class="px-4 py-10 text-center text-sm text-zinc-600">compose.yaml 中没有 service</div>
        <div v-else class="divide-y divide-edge">
          <div v-for="svc in services" :key="svc.name" class="px-4 py-4">
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div class="flex min-w-0 flex-wrap items-center gap-2">
                <span class="font-mono text-sm text-white">{{ svc.name }}</span>
                <span class="chip" :class="svc.state === 'running' ? 'border-emerald-900/60 text-emerald-300' : svc.state === 'unhealthy' ? 'border-red-900/60 text-red-300' : 'border-zinc-700 text-zinc-400'">{{ serviceStateLabel(svc.state) }}</span>
                <span v-if="svc.health" class="chip">{{ svc.health }}</span>
                <button type="button" role="switch" :aria-checked="svc.state === 'running'" :title="svc.state === 'running' ? '停止 service' : '启动 service'" :disabled="!!serviceBusy" class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors disabled:opacity-50" :class="svc.state === 'running' ? 'bg-emerald-500/80' : 'bg-zinc-700'" @click="serviceAction(svc, svc.state === 'running' ? 'stop' : 'start')">
                  <span class="inline-block h-4 w-4 transform rounded-full bg-white transition-transform" :class="svc.state === 'running' ? 'translate-x-[1.1rem]' : 'translate-x-0.5'" />
                </button>
                <button class="btn-ghost !px-2.5 !py-1.5 text-xs" :disabled="!!serviceBusy" @click="serviceAction(svc, 'restart')">{{ serviceBusy === `${svc.name}:restart` ? '重启中...' : '重启' }}</button>
              </div>
              <div class="ml-auto flex items-center gap-1">
                <button class="btn-ghost !px-2 !py-1 text-xs" :disabled="!!scaling || svc.replicas <= 0" @click="scaleService(svc, -1)">−</button>
                <span class="min-w-5 text-center font-mono text-xs text-zinc-300">{{ svc.replicas }}</span>
                <button class="btn-ghost !px-2 !py-1 text-xs" :disabled="!!scaling" @click="scaleService(svc, 1)">+</button>
              </div>
            </div>
            <p class="mt-1 truncate font-mono text-[10px] text-zinc-500">{{ svc.image || '未设置 image' }}</p>
            <div class="mt-2 flex flex-wrap gap-1.5">
              <span v-for="p in svc.ports" :key="`${p.published}-${p.target}-${p.protocol}`" class="chip font-mono">{{ p.published ? `${p.published}→${p.target}` : p.target }}/{{ p.protocol }}</span>
              <span v-for="c in svc.containers" :key="c.id" class="chip font-mono text-zinc-500">{{ c.name }}</span>
            </div>
            <div class="mt-3 flex flex-wrap items-center justify-end gap-2 border-t border-edge/60 pt-3">
              <input v-model="tagInputs[svc.name]" class="input max-w-xs !py-1.5 font-mono text-xs" placeholder="输入 tag 部署，如 v1.2.3" autocomplete="off" />
              <button class="btn-primary whitespace-nowrap !px-3 !py-1.5 text-xs" :disabled="tagDeploying !== ''" @click="deployServiceTag(svc)">{{ tagDeploying === svc.name ? '部署中...' : '部署' }}</button>
            </div>
          </div>
        </div>
      </section>

      <div class="flex flex-col gap-4">
        <section v-if="hookAvailable" class="order-3 card p-5">
          <div class="flex items-start justify-between gap-2">
            <div><h2 class="text-sm font-medium text-white">Webhook 部署</h2><p class="mt-1 text-[10px] text-zinc-500">执行器在系统中注册；应用只绑定执行器和重启范围。同一执行器串行执行。</p></div>
            <router-link to="/system/executors" class="text-[10px] text-accent hover:underline">管理执行器</router-link>
          </div>
          <div class="mt-3 space-y-2">
            <label class="block"><span class="label">执行器</span><select v-model.number="hookForm.executor_id" class="input"><option :value="0">选择执行器</option><option v-for="e in hookExecutors" :key="e.id" :value="e.id">{{ e.name }} · {{ e.kind }}</option></select></label>
            <div class="grid gap-2 sm:grid-cols-2">
              <label class="block"><span class="label">参数文件</span><input v-model="hookForm.env_file" class="input font-mono text-xs" placeholder=".hook.env" /></label>
              <label class="block"><span class="label">允许分支（逗号分隔）</span><input v-model="hookForm.branch_filter" class="input font-mono text-xs" placeholder="main, release/*" /></label>
            </div>
            <div class="relative">
              <span class="label">重启 service</span>
              <button type="button" class="input flex items-center justify-between text-left text-xs" @click="hookServicesOpen = !hookServicesOpen">
                <span class="truncate">{{ hookForm.restart_services.length ? hookForm.restart_services.join(', ') : '选择 service' }}</span><span class="text-zinc-500">▾</span>
              </button>
              <div v-if="hookServicesOpen" class="absolute left-0 right-0 z-20 mt-1 rounded-lg border border-edge bg-ink p-2 shadow-xl">
                <label v-for="svc in serviceNames" :key="svc" class="flex cursor-pointer items-center gap-2 rounded px-2 py-1.5 text-xs text-zinc-300 hover:bg-white/5"><input v-model="hookForm.restart_services" type="checkbox" :value="svc" class="h-3.5 w-3.5 rounded border-edge bg-ink" /> {{ svc }}</label>
                <button type="button" class="mt-1 w-full rounded px-2 py-1 text-left text-[10px] text-zinc-500 hover:bg-white/5" @click="hookForm.restart_services = []">清空选择</button>
              </div>
            </div>
            <label class="flex items-center gap-2 text-xs text-zinc-300"><input v-model="hookForm.enabled" type="checkbox" class="h-3.5 w-3.5 rounded border-edge bg-ink" /> 启用 Webhook</label>
            <div class="flex flex-wrap gap-2"><button class="btn-primary !px-3 !py-1.5 text-xs" :disabled="hookBusy || !hookForm.executor_id" @click="saveHook">{{ hookBusy ? '保存中...' : '保存 Webhook' }}</button><button class="btn-ghost !px-3 !py-1.5 text-xs" @click="editHookEnv">编辑 {{ hookForm.env_file || '.hook.env' }}</button></div>
            <p v-if="hookError" class="text-xs text-red-300">{{ hookError }}</p>
            <p v-if="hookNotice" class="text-xs text-emerald-300">{{ hookNotice }}</p>
            <div v-if="hookBinding" class="mt-3 space-y-2 border-t border-edge pt-3">
              <label class="block"><span class="label">Webhook URL</span><div class="flex gap-1"><input :value="hookURL()" readonly class="input font-mono text-[10px]" /><button class="btn-ghost !px-2 !py-1 text-xs" @click="copyText(hookURL())">复制</button></div></label>
              <div v-if="hookSecret" class="rounded-lg border border-amber-900/60 bg-amber-950/20 p-2"><p class="text-[10px] text-amber-200">Secret 只显示一次，请立即保存：</p><div class="mt-1 flex gap-1"><input :value="hookSecret" readonly class="input font-mono text-[10px]" /><button class="btn-ghost !px-2 !py-1 text-xs" @click="copyText(hookSecret)">复制</button></div></div>
              <div class="flex items-center justify-between"><span class="text-[10px] text-zinc-500">HMAC-SHA256 · 5 分钟防重放</span><button class="btn-ghost !px-2 !py-1 text-xs" @click="regenerateHook">重新生成地址/密钥</button></div>
              <div v-if="hookRuns.length" class="text-[10px] text-zinc-500">最近：{{ hookRuns[0].status }} · {{ hookRuns[0].branch || '—' }} · {{ hookRuns[0].commit?.slice(0, 8) || '—' }}</div>
            </div>
            <p v-if="!hookExecutors.length" class="text-[10px] text-amber-300">还没有启用的执行器，请先在系统 → 执行器中创建。</p>
          </div>
        </section>
        <section v-if="stack?.dirty" class="order-1 card border-amber-900/60 p-4">
          <div class="flex items-start justify-between gap-3">
            <div><h2 class="text-sm font-medium text-amber-200">有未部署修改</h2><p class="mt-1 text-xs text-amber-300/80">compose.yaml 或 .env 与最近成功部署不一致。</p></div>
            <button class="btn-primary whitespace-nowrap !px-3 !py-1.5 text-xs" :disabled="deploying" @click="openDeploy">立即部署</button>
          </div>
        </section>
        <section class="order-2 card p-5">
          <div class="flex items-start justify-between gap-2">
            <div><h2 class="text-sm font-medium text-white">应用设置</h2><p class="mt-1 text-[10px] text-zinc-500">只保存应用级配置，不保存编辑器里的文件。</p></div>
            <button class="btn-primary whitespace-nowrap !px-3 !py-1.5 text-xs" :disabled="saving" @click="save">{{ saving ? '保存中...' : '保存应用设置' }}</button>
          </div>
          <div class="mt-4 flex items-center justify-between gap-3 text-sm text-zinc-200"><span>自动回滚</span><button type="button" role="switch" :aria-checked="autoRollback" class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors" :class="autoRollback ? 'bg-emerald-500/80' : 'bg-zinc-700'" @click="autoRollback = !autoRollback"><span class="inline-block h-4 w-4 transform rounded-full bg-white transition-transform" :class="autoRollback ? 'translate-x-[1.1rem]' : 'translate-x-0.5'" /></button></div>
          <div class="mt-3 flex items-center justify-between gap-3 text-sm text-zinc-200"><span>部署超时</span><span class="flex items-center gap-2"><input v-model.number="deployTimeout" type="number" min="10" max="86400" class="input !w-24 !py-1.5 text-right font-mono text-xs" /><span class="text-[10px] text-zinc-500">秒</span></span></div>
          <dl class="mt-4 space-y-3 border-t border-edge pt-4 text-sm">
            <div class="flex items-start justify-between gap-3"><dt class="shrink-0 text-zinc-500">路径</dt><dd class="min-w-0 truncate text-right font-mono text-[10px] text-zinc-500" :title="stack?.path">{{ stack?.path }}</dd></div>
            <div class="flex justify-between"><dt class="text-zinc-500">来源</dt><dd class="text-zinc-200">{{ stack?.source }}</dd></div>
            <div class="flex justify-between"><dt class="text-zinc-500">创建时间</dt><dd class="text-zinc-400">{{ formatDate(stack?.created_at) }}</dd></div>
            <div class="flex justify-between"><dt class="text-zinc-500">更新时间</dt><dd class="text-zinc-400">{{ formatDate(stack?.updated_at) }}</dd></div>
          </dl>
        </section>
      </div>
    </div>

    <div v-else-if="tab === 'orchestration'" class="grid gap-4 lg:grid-cols-[220px_1fr]">
      <section class="card overflow-hidden">
        <div class="border-b border-edge px-4 py-3"><h2 class="text-sm font-medium text-white">文件</h2><p class="mt-1 text-[10px] text-zinc-600">compose 与 env 保存会生成修订</p></div>
        <div v-if="!files.length" class="px-4 py-8 text-center text-xs text-zinc-600">没有可编辑文件</div>
        <div v-else class="divide-y divide-edge">
          <button v-for="f in files" :key="f.name" class="flex w-full items-center justify-between gap-2 px-4 py-3 text-left text-xs" :class="activeFile === f.name ? 'bg-accent/10 text-accent' : 'text-zinc-300 hover:bg-white/5'" @click="selectFile(f.name)">
            <span class="font-mono">{{ f.name }}</span><span class="text-[10px] text-zinc-600">{{ f.size }} B</span>
          </button>
        </div>
      </section>
      <section class="card p-5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div><h2 class="font-mono text-sm font-medium text-white">{{ activeFile || '文件' }}</h2><p class="mt-1 text-[10px] text-zinc-500">{{ activeFile === '.env' ? '私密文件，明文存储 0600；API/UI 只对 admin 显示原值' : activeFile === 'compose.yaml' ? '保存会生成 manual_edit 修订；表单模式保留未知字段' : '文本文件' }}</p></div>
          <div class="flex items-center gap-2">
            <div v-if="activeFile === 'compose.yaml'" class="flex rounded-lg border border-edge p-0.5">
              <button type="button" class="rounded-md px-2.5 py-1 text-xs" :class="composeMode === 'form' ? 'bg-accent/15 text-accent' : 'text-zinc-500'" @click="switchComposeMode('form')">表单</button>
              <button type="button" class="rounded-md px-2.5 py-1 text-xs" :class="composeMode === 'source' ? 'bg-accent/15 text-accent' : 'text-zinc-500'" @click="switchComposeMode('source')">源码</button>
            </div>
            <div v-if="activeFile === '.env'" class="flex rounded-lg border border-edge p-0.5">
              <button type="button" class="rounded-md px-2.5 py-1 text-xs" :class="envMode === 'table' ? 'bg-accent/15 text-accent' : 'text-zinc-500'" @click="switchEnvMode('table')">表格</button>
              <button type="button" class="rounded-md px-2.5 py-1 text-xs" :class="envMode === 'source' ? 'bg-accent/15 text-accent' : 'text-zinc-500'" @click="switchEnvMode('source')">源码</button>
            </div>
            <button class="btn-primary !px-3 !py-1.5 text-xs" :disabled="fileSaving || fileLoading || !activeFile" @click="saveActiveFile">{{ fileSaving ? '保存中...' : '保存文件' }}</button>
          </div>
        </div>
        <p v-if="fileError" class="mt-3 rounded border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ fileError }}</p>
        <p v-if="formError" class="mt-3 rounded border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ formError }}</p>
        <p v-if="fileLoading" class="mt-3 text-sm text-zinc-500">读取中...</p>
        <div v-else-if="activeFile === 'compose.yaml' && composeMode === 'form'" class="mt-3 space-y-3">
          <div v-for="(svc, idx) in formServices" :key="idx" class="rounded-lg border border-edge bg-black/10 p-3">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex min-w-0 items-center gap-2">
                <input v-model="svc.name" class="input max-w-[10rem] !py-1.5 font-mono text-xs" :disabled="!!svc.originalName" placeholder="service 名称" />
                <span v-if="svc.originalName" class="text-[10px] text-zinc-600">已有 service</span>
              </div>
              <button type="button" class="btn-danger !px-2.5 !py-1.5 text-xs" @click="removeFormService(idx)">移除</button>
            </div>
            <div class="mt-2 grid gap-2 sm:grid-cols-2">
              <label class="block"><span class="mb-1 block text-[10px] text-zinc-500">镜像</span><input v-model="svc.image" class="input !py-1.5 font-mono text-xs" placeholder="nginx:alpine" /></label>
              <label class="block"><span class="mb-1 block text-[10px] text-zinc-500">重启策略</span><select v-model="svc.restart" class="input !py-1.5 text-xs"><option value="unless-stopped">unless-stopped</option><option value="always">always</option><option value="on-failure">on-failure</option><option value="no">no</option></select></label>
              <label class="block"><span class="mb-1 block text-[10px] text-zinc-500">端口（逗号分隔）</span><input v-model="svc.ports" class="input !py-1.5 font-mono text-xs" placeholder="8080:80, 443:443" /></label>
              <label class="block"><span class="mb-1 block text-[10px] text-zinc-500">依赖（逗号分隔）</span><input v-model="svc.depends_on" class="input !py-1.5 font-mono text-xs" placeholder="db, redis" /></label>
            </div>
            <div class="mt-2 grid gap-2 sm:grid-cols-2">
              <label class="block"><span class="mb-1 block text-[10px] text-zinc-500">volumes（每行一个）</span><textarea v-model="svc.volumes" class="input min-h-[64px] font-mono text-xs" placeholder="./data:/data" /></label>
              <label class="block"><span class="mb-1 block text-[10px] text-zinc-500">command</span><input v-model="svc.command" class="input !py-1.5 font-mono text-xs" placeholder="/bin/sh -c ..." /></label>
            </div>
            <div class="mt-2">
              <div class="flex items-center justify-between"><span class="text-[10px] text-zinc-500">环境变量</span><button type="button" class="text-[10px] text-accent" @click="addEnvRow(svc)">+ 添加</button></div>
              <div v-for="(env, ei) in svc.env" :key="ei" class="mt-1 flex gap-1"><input v-model="env.key" class="input !py-1.5 font-mono text-xs" placeholder="KEY" /><input v-model="env.value" class="input !py-1.5 font-mono text-xs" placeholder="value" /><button type="button" class="text-xs text-zinc-500" @click="svc.env.splice(ei, 1)">×</button></div>
            </div>
          </div>
          <button type="button" class="btn-ghost !px-3 !py-1.5 text-xs" @click="addFormService">+ 添加 service</button>
        </div>
        <div v-else-if="activeFile === '.env' && envMode === 'table'" class="mt-3 space-y-2">
          <p class="text-[10px] text-zinc-500">表格模式不保留注释；切换源码可保留注释。值只对 admin 显示。</p>
          <div v-for="(row, idx) in envRows" :key="idx" class="flex items-center gap-2">
            <input v-model="row.key" class="input !w-2/5 !py-1.5 font-mono text-xs" placeholder="KEY" />
            <input v-model="row.value" class="input flex-1 !py-1.5 font-mono text-xs" placeholder="value" />
            <button type="button" class="btn-ghost !px-2 !py-1 text-xs" @click="envRows.splice(idx, 1)">×</button>
          </div>
          <button type="button" class="btn-ghost !px-3 !py-1.5 text-xs" @click="addEnvVar">+ 添加变量</button>
        </div>
        <textarea v-else v-model="fileContent" class="input mt-3 min-h-[520px] font-mono text-xs leading-5" spellcheck="false" />
      </section>
    </div>

    <LogsPanel v-else-if="tab === 'logs'" :stack-id="stack?.id || 0" :services="serviceNames" @close="tab = 'overview'" />

    <TerminalPanel v-else-if="tab === 'terminal'" :stack-id="stack?.id || 0" :services="services" @close="tab = 'overview'" />

    <div v-else class="grid gap-4 xl:grid-cols-[1.5fr_1fr]">
      <section class="card overflow-hidden">
        <div class="border-b border-edge px-4 py-3"><h2 class="text-sm font-medium text-white">部署历史</h2><p class="mt-1 text-[10px] text-zinc-600">回滚到选中的成功部署；镜像 digest 会用于固定还原</p></div>
        <div v-if="!deployments.length" class="px-4 py-8 text-center text-sm text-zinc-600">暂无部署记录</div>
        <div v-else class="divide-y divide-edge">
          <div v-for="(d, idx) in deployments" :key="d.id" class="px-4 py-4">
            <div class="flex flex-wrap items-start justify-between gap-3">
              <div>
                <div class="flex flex-wrap items-center gap-2">
                  <span class="font-mono text-sm text-zinc-200">#{{ d.id }}</span>
                  <span class="chip" :class="d.status === 'succeeded' || d.status === 'rolled_back' ? 'border-emerald-900/60 text-emerald-300' : d.status === 'failed' || d.status === 'rollback_failed' ? 'border-red-900/60 text-red-300' : d.status === 'running' ? 'border-amber-900/60 text-amber-300' : ''">{{ deploymentStatusLabel(d.status) }}</span>
                  <span class="chip">{{ d.trigger_type }}</span>
                  <span v-if="idx === 0" class="chip border-accent/40 text-accent">当前</span>
                  <span v-if="d.rollback_of" class="chip">rollback of #{{ d.rollback_of }}</span>
                </div>
                <p class="mt-1 text-[10px] text-zinc-600">{{ formatDate(d.started_at) }} · {{ d.triggered_by || 'system' }}<span v-if="d.finished_at"> · {{ formatDate(d.finished_at) }}</span></p>
                <p v-if="d.status === 'running'" class="mt-1 text-[10px] text-amber-300">{{ d.cancel_requested ? '正在取消...' : (d.stage || '部署中') }}</p>
                <div class="mt-2 flex flex-wrap gap-1.5">
                  <span v-for="img in imageDigests(d)" :key="img.service" class="chip max-w-full truncate font-mono text-[10px]">{{ img.service }}: {{ img.digest }}</span>
                </div>
                <p v-if="d.note" class="mt-2 text-xs text-amber-300">{{ d.note }}</p>
                <p v-if="d.error" class="mt-2 text-xs text-red-300">{{ d.error }}</p>
              </div>
            </div>
            <div v-if="imageChanges(d, idx).length" class="mt-2 flex flex-wrap gap-1.5">
              <span v-for="change in imageChanges(d, idx)" :key="change" class="chip max-w-full truncate font-mono text-[10px]">{{ change }}</span>
            </div>
            <div class="mt-3 flex flex-wrap items-center justify-end gap-2 border-t border-edge/60 pt-3">
              <button v-if="d.status === 'running'" class="btn-danger !px-2.5 !py-1.5 text-xs" :disabled="cancelling === d.id || d.cancel_requested" @click="cancelDeployment(d)">{{ cancelling === d.id ? '取消中...' : '取消部署' }}</button>
              <button class="btn-ghost !px-2.5 !py-1.5 text-xs" @click="showDeploymentDiff(d)">查看变更</button>
              <button v-if="canRollback(d)" class="btn-ghost !px-2.5 !py-1.5 text-xs" :disabled="rollingBack !== null" @click="rollback(d)">{{ rollingBack === d.id ? '回滚中...' : '回滚到此版本' }}</button>
            </div>
          </div>
        </div>
      </section>
      <section class="card overflow-hidden">
        <div class="border-b border-edge px-4 py-3"><h2 class="text-sm font-medium text-white">修订快照</h2></div>
        <div v-if="!revisions.length" class="px-4 py-8 text-center text-sm text-zinc-600">暂无修订</div>
        <div v-else class="divide-y divide-edge">
          <div v-for="r in revisions" :key="r.id" class="px-4 py-3">
            <div class="flex items-start justify-between gap-2 text-xs"><span class="text-zinc-300">#{{ r.id }} · {{ r.reason }}</span><button class="text-[10px] text-accent hover:underline" @click="showRevisionDiff(r.id)">查看修改</button></div>
            <p class="mt-1 font-mono text-[10px] text-zinc-600">compose {{ r.compose_checksum.slice(0, 10) }} · env {{ r.env_checksum.slice(0, 10) }} · {{ formatDate(r.created_at) }}</p>
          </div>
        </div>
      </section>
    </div>
    <div v-if="diffTitle" class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4" @click.self="diffTitle = ''">
      <div class="card max-h-[85vh] w-full max-w-5xl overflow-hidden">
        <div class="flex items-center justify-between border-b border-edge px-4 py-3">
          <div><h2 class="text-sm font-medium text-white">{{ diffTitle }}</h2><p class="mt-1 text-[10px] text-zinc-500">内联 diff；左侧行号为变更前，右侧为变更后；.env 值已脱敏。</p></div>
          <button class="btn-ghost !px-3 !py-1.5 text-xs" @click="diffTitle = ''">关闭</button>
        </div>
        <p v-if="diffError" class="m-4 rounded border border-red-900/60 bg-red-950/30 px-3 py-2 text-sm text-red-300">{{ diffError }}</p>
        <p v-else-if="diffLoading" class="p-4 text-sm text-zinc-500">读取差异...</p>
        <div v-else class="max-h-[65vh] space-y-5 overflow-auto p-4">
          <section>
            <div class="mb-2 flex items-center justify-between gap-3">
              <p class="text-[10px] uppercase tracking-wide text-zinc-500">compose.yaml</p>
              <span class="font-mono text-[10px] text-zinc-500"><span class="text-emerald-400">+{{ diffStats(composeDiffLines).add }}</span> <span class="text-red-400">-{{ diffStats(composeDiffLines).del }}</span></span>
            </div>
            <div v-if="!composeDiffLines.length" class="rounded border border-edge bg-black/20 px-3 py-4 text-xs text-zinc-600">无变化</div>
            <div v-else class="overflow-hidden rounded border border-edge bg-black/20 font-mono text-[11px] leading-5">
              <template v-for="(line, idx) in composeDiffLines" :key="idx">
                <div v-if="line.kind === 'hunk'" class="diff-hunk">{{ line.text }}</div>
                <div v-else class="diff-line" :class="'diff-' + line.kind">
                  <span class="diff-no">{{ line.oldNo }}</span>
                  <span class="diff-no">{{ line.newNo }}</span>
                  <span class="diff-marker">{{ line.marker }}</span>
                  <span class="diff-code">{{ line.text || ' ' }}</span>
                </div>
              </template>
            </div>
          </section>
          <section>
            <div class="mb-2 flex items-center justify-between gap-3">
              <p class="text-[10px] uppercase tracking-wide text-zinc-500">.env（脱敏）</p>
              <span class="font-mono text-[10px] text-zinc-500"><span class="text-emerald-400">+{{ diffStats(envDiffLines).add }}</span> <span class="text-red-400">-{{ diffStats(envDiffLines).del }}</span></span>
            </div>
            <div v-if="!envDiffLines.length" class="rounded border border-edge bg-black/20 px-3 py-4 text-xs text-zinc-600">无变化</div>
            <div v-else class="overflow-hidden rounded border border-edge bg-black/20 font-mono text-[11px] leading-5">
              <template v-for="(line, idx) in envDiffLines" :key="idx">
                <div v-if="line.kind === 'hunk'" class="diff-hunk">{{ line.text }}</div>
                <div v-else class="diff-line" :class="'diff-' + line.kind">
                  <span class="diff-no">{{ line.oldNo }}</span>
                  <span class="diff-no">{{ line.newNo }}</span>
                  <span class="diff-marker">{{ line.marker }}</span>
                  <span class="diff-code">{{ line.text || ' ' }}</span>
                </div>
              </template>
            </div>
          </section>
        </div>
      </div>
    </div>

    <div v-if="showDeployModal" class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4" @click.self="showDeployModal = false">
      <div class="card w-full max-w-md p-5">
        <div class="flex items-start justify-between gap-3">
          <div><h2 class="text-sm font-medium text-white">部署 {{ stack?.name }}</h2><p class="mt-1 text-[10px] text-zinc-500">使用当前 compose.yaml 与 .env 创建新修订。</p></div>
          <button class="btn-ghost !px-2 text-base" @click="showDeployModal = false">×</button>
        </div>
        <label class="mt-4 block"><span class="label">部署备注（可选）</span><input v-model="deployNote" class="input" placeholder="记录本次部署原因" maxlength="200" autofocus /></label>
        <div class="mt-5 flex justify-end gap-2"><button class="btn-ghost" @click="showDeployModal = false">取消</button><button class="btn-primary" :disabled="deploying" @click="deploy">{{ deploying ? '部署中...' : '确认部署' }}</button></div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.tab { @apply border-b-2 border-transparent px-3 py-2 text-sm text-zinc-500 hover:text-zinc-200; }
.tab.active { @apply border-accent text-white; }
.diff-line { display: grid; grid-template-columns: 3rem 3rem 1.5rem minmax(0, 1fr); }
.diff-no { padding: 0 0.35rem; border-right: 1px solid rgba(63, 63, 70, 0.55); color: #71717a; text-align: right; user-select: none; }
.diff-marker { padding: 0 0.25rem; text-align: center; user-select: none; }
.diff-code { padding: 0 0.5rem; white-space: pre-wrap; overflow-wrap: anywhere; color: #d4d4d8; }
.diff-add { background: rgba(6, 78, 59, 0.35); }
.diff-add .diff-code { color: #a7f3d0; }
.diff-add .diff-marker, .diff-add .diff-no { color: #34d399; }
.diff-del { background: rgba(127, 29, 29, 0.32); }
.diff-del .diff-code { color: #fecaca; }
.diff-del .diff-marker, .diff-del .diff-no { color: #f87171; }
.diff-hunk { padding: 0.15rem 0.5rem; background: rgba(39, 39, 42, 0.8); color: #a1a1aa; }
</style>
