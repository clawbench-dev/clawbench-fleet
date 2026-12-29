import { reactive, ref } from 'vue'
import { api, errorMessage } from '../../api'
import { toast } from '../../stores/toast'
import type { CertificateInfo, ConfigEntry, Job, Settings, SSHStatus } from '../../types'
import { groupByKey, groups, type GroupKey } from './groups'

export interface SettingsMeta {
  ssh_status: SSHStatus
}

// blankSettings is the shape the form binds to before the first load. Keeping
// the form a real object (instead of null) means every group's template can
// bind fields directly without null checks.
function blankSettings(): Settings {
  return {
    port_start: 0,
    port_end: 0,
    ports_per_tenant: 0,
    uid_start: 0,
    uid_end: 0,
    default_cpu_quota: '',
    default_memory_max: '',
    default_tasks_max: 0,
    disk_warn_gb: 0,
    default_disk_quota_gb: 0,
    metrics_retention_days: 0,
    backup_enabled: false,
    backup_hour: 0,
    backup_retention_days: 0,
    npm_auto_enabled: false,
    npm_auto_weekly: false,
    npm_auto_hour: 0,
    npm_auto_apply: false,
    trash_retention_days: 0,
    audit_retention_days: 0,
    allow_port_forward: false,
    public_host: '',
    guest_enabled: false,
    guest_notice: '',
    guest_help: '',
    ssh_enabled: false,
    tls_enabled: false,
    tls_cert_dir: '',
    host_config_center: false,
    config_center_public_url: '',
    tenant_config_center_url: '',
  }
}

// The groups share one copy of the data, so an edit in one group survives
// switching to another and back.
export const form = ref<Settings>(blankSettings())
// saved holds the last state the server confirmed. The dirty dot and the save
// button compare against it, which is what makes "has this been saved" visible
// per group instead of per page.
export const saved = ref<Settings>(blankSettings())
export const loaded = ref(false)
export const tenantConfig = ref<ConfigEntry[]>([])
export const savedConfig = ref<ConfigEntry[]>([])
export const cert = ref<CertificateInfo | null>(null)
export const meta = ref<SettingsMeta | null>(null)
export const loading = ref(true)
export const loadError = ref('')
// savingGroups holds the groups currently being written, so only their own
// buttons spin. A Set (not a single key) because two groups can be saved
// back-to-back while the first request is still in flight.
export const savingGroups = ref<GroupKey[]>([])
// jobs keeps the running apply/push task outside the dialog: closing the dialog
// must not stop the polling, and reopening shows live progress.
export const jobs = reactive<{ quota: Job | null; config: Job | null }>({ quota: null, config: null })

export function fieldChanged(key: keyof Settings): boolean {
  return String(form.value[key] ?? '') !== String(saved.value[key] ?? '')
}

function cleanedConfig(entries: ConfigEntry[]): ConfigEntry[] {
  return entries.filter((e) => e.key.trim() || e.value.trim())
}

// configSignature makes the comparison ignore blank rows and stray spaces
// around keys, which the server trims away anyway.
function configSignature(entries: ConfigEntry[]): string {
  return entries
    .filter((e) => e.key.trim() || e.value.trim())
    .map((e) => `${e.key.trim()}\u0000${e.value}`)
    .join('\u0001')
}

export function configDirty(): boolean {
  return configSignature(tenantConfig.value) !== configSignature(savedConfig.value)
}

export function groupDirty(key: GroupKey): boolean {
  const g = groupByKey(key)
  if (g.fields) return g.fields.some(fieldChanged)
  if (key === 'config') return configDirty()
  return false
}

export function anyDirty(): boolean {
  return groups.some((g) => groupDirty(g.key))
}

export async function loadSettings() {
  // Remember what the operator has typed but not saved: a reload must not throw
  // that away. Only the groups still in sync with the server are refreshed.
  const dirtyFields = new Set<keyof Settings>()
  let keepConfig = false
  if (loaded.value) {
    for (const g of groups) {
      if (!g.fields) continue
      for (const f of g.fields) if (fieldChanged(f)) dirtyFields.add(f)
    }
    keepConfig = configDirty()
  }

  loading.value = true
  // Clear the latch first: a reload that fails must fall back to the error card
  // instead of leaving the previous form on screen for the operator to edit
  // against a server state nobody knows.
  loaded.value = false
  try {
    const res = await api.get<{
      settings: Settings
      mode: string
      public_host: string
      install_dir: string
      current_version: string
      fleet_version: string
      ssh_status: SSHStatus
      certificate: CertificateInfo
      tenant_config: ConfigEntry[]
    }>('/settings')
    const next = { ...res.settings } as unknown as Record<string, unknown>
    for (const f of dirtyFields) next[f] = form.value[f]
    form.value = next as unknown as Settings
    saved.value = { ...res.settings }
    if (!keepConfig) tenantConfig.value = (res.tenant_config || []).map((e) => ({ ...e }))
    savedConfig.value = (res.tenant_config || []).map((e) => ({ ...e }))
    cert.value = res.certificate
    meta.value = { ssh_status: res.ssh_status }
    loaded.value = true
    loadError.value = ''
  } catch (e) {
    loadError.value = errorMessage(e, '加载失败')
    toast(loadError.value, 'error')
  } finally {
    loading.value = false
  }
}

// saveGroup writes only the fields the group owns. The reply carries the whole
// settings object, but copying it back wholesale would overwrite edits pending
// in other groups, so only this group's fields are taken from it.
export async function saveGroup(key: GroupKey, opts: { quiet?: boolean } = {}): Promise<string> {
  const g = groupByKey(key)
  if (key === 'config') return saveConfig(opts)
  if (!g.fields) return ''
  savingGroups.value = [...savingGroups.value, key]
  try {
    const payload: Record<string, unknown> = {}
    for (const f of g.fields) payload[f] = form.value[f]
    const res = await api.patch<{ settings: Settings }>('/settings', payload)
    for (const f of g.fields) {
      const got = res.settings[f]
      // Only take the value back when the field still holds what was sent: a
      // field the operator kept typing in while the request was in flight must
      // not be snapped back to the saved value.
      const form_ = form.value as unknown as Record<string, unknown>
      if (String(form_[f] ?? '') === String(payload[f] ?? '')) form_[f] = got
      ;(saved.value as unknown as Record<string, unknown>)[f] = got
    }
    if (!opts.quiet) toast(g.saved, 'success')
    return ''
  } catch (e) {
    return errorMessage(e, '保存失败')
  } finally {
    savingGroups.value = savingGroups.value.filter((k) => k !== key)
  }
}

async function saveConfig(opts: { quiet?: boolean }): Promise<string> {
  savingGroups.value = [...savingGroups.value, 'config']
  const sent = cleanedConfig(tenantConfig.value).map((e) => ({ ...e }))
  try {
    const res = await api.put<{ tenant_config: ConfigEntry[] }>('/settings/tenant-config', {
      entries: sent,
    })
    const got = (res.tenant_config || []).map((e) => ({ ...e }))
    // Same rule as saveGroup: keep the rows the operator is still editing.
    if (configSignature(tenantConfig.value) === configSignature(sent)) tenantConfig.value = got
    savedConfig.value = got
    if (!opts.quiet) toast(groupByKey('config').saved, 'success')
    return ''
  } catch (e) {
    return errorMessage(e, '统一配置保存失败')
  } finally {
    savingGroups.value = savingGroups.value.filter((k) => k !== 'config')
  }
}

export async function regenerateCert(): Promise<string> {
  try {
    const res = await api.post<{ certificate: CertificateInfo }>('/settings/cert/regenerate')
    cert.value = res.certificate
    toast('已重新生成证书，还需下发到实例才会生效', 'success')
    return ''
  } catch (e) {
    return errorMessage(e, '生成证书失败')
  }
}

// --- push jobs ---

let quotaTimer = 0
let configTimer = 0

export function jobDone(job: Job | null): boolean {
  return !!job && ['succeeded', 'failed', 'partial'].includes(job.status)
}

export function jobRunning(job: Job | null): boolean {
  return !!job && !jobDone(job)
}

export function jobProgress(job: Job | null): number {
  if (!job || !job.total) return 0
  return Math.round((job.done / job.total) * 100)
}

export function jobSummary(job: Job | null): string {
  if (!job) return ''
  if (!jobDone(job)) return '处理中'
  if (job.status === 'succeeded') return '已完成'
  if (job.status === 'partial') return '部分失败'
  return '失败'
}

export function jobItemLabel(status: string): string {
  switch (status) {
    case 'pending':
      return '排队中'
    case 'running':
      return '处理中'
    case 'succeeded':
      return '已应用'
    case 'failed':
      return '失败'
    default:
      return status
  }
}

export function jobItemBadge(status: string): string {
  if (status === 'succeeded') return 'badge-ok'
  if (status === 'failed') return 'badge-failed'
  return 'badge-neutral'
}

export function stopTimers() {
  window.clearInterval(quotaTimer)
  window.clearInterval(configTimer)
  quotaTimer = 0
  configTimer = 0
}

// clearJob drops a finished job so the dialog goes back to its confirm screen
// on the next open. Without this the module-level `jobs` entry would keep a
// completed job forever and the second push could never be started.
export function clearJob(kind: 'quota' | 'config') {
  if (jobDone(jobs[kind])) jobs[kind] = null
}

export async function startJob(kind: 'quota' | 'config') {
  // A second push while one is still running would restart every instance
  // twice; the operator only gets one at a time.
  if (jobRunning(jobs[kind])) return
  const path = kind === 'quota' ? '/settings/apply-quota' : '/settings/apply-config'
  const res = await api.post<{ job: Job }>(path)
  jobs[kind] = res.job
  pollJob(kind)
}

// resumeJobs restarts the polling of a push that was still running when the
// operator left the settings page. The job keeps going on the server, so coming
// back only has to pick its progress up again instead of showing a frozen
// "处理中" forever.
export function resumeJobs() {
  for (const kind of ['quota', 'config'] as const) {
    if (jobRunning(jobs[kind])) pollJob(kind)
  }
}

function pollJob(kind: 'quota' | 'config') {
  const verb = kind === 'quota' ? '应用' : '下发'
  window.clearInterval(kind === 'quota' ? quotaTimer : configTimer)
  const timer = window.setInterval(async () => {
    const current = jobs[kind]
    if (!current) return
    try {
      const res = await api.get<{ job: Job }>(`/jobs/${current.id}`)
      jobs[kind] = res.job
      if (jobDone(res.job)) {
        window.clearInterval(timer)
        const ok = res.job.done - res.job.failed
        if (res.job.status === 'succeeded') toast(`已${verb}到 ${ok} 个实例`, 'success')
        else toast(`${verb}结束：成功 ${ok} 个，失败 ${res.job.failed} 个`, 'error')
      }
    } catch (e) {
      // Dropping the poll silently would leave the button reading "处理中"
      // forever and block the next push, so say what happened and clear the
      // job: the server side keeps running and the operator can retry.
      window.clearInterval(timer)
      jobs[kind] = null
      toast(`${verb}进度读取失败：${errorMessage(e, '请稍后重试')}`, 'error')
    }
  }, 1000)
  if (kind === 'quota') quotaTimer = timer
  else configTimer = timer
}
