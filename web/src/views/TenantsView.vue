<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  ChevronLeft,
  ChevronRight,
  Download,
  Gauge,
  KeyRound,
  LoaderCircle,
  Play,
  Plus,
  RefreshCw,
  RotateCw,
  ScanSearch,
  Search,
  Square,
  Upload,
} from 'lucide-vue-next'
import { downloadFile } from '../api'
import { api, errorMessage } from '../api'
import EmptyState from '../components/EmptyState.vue'
import LoadingState from '../components/LoadingState.vue'
import Modal from '../components/Modal.vue'
import TenantTable from '../components/TenantTable.vue'
import { toast } from '../stores/toast'
import type { AdoptCandidate, Job, Page, Tenant } from '../types'

const items = ref<Tenant[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 200
const q = ref('')
const status = ref('')
const loading = ref(false)
// refreshing：后台静默刷新（每 5 秒一次），不遮挡已有内容，只在表格上方显示一条细进度条。
const refreshing = ref(false)
// rowBusy / bulkBusy：启停一个实例要等健康检查，批量操作要等任务创建，
// 几秒内按钮没有任何反馈时用户会重复点，所以都记下来在对应位置显示。
const rowBusy = ref<Record<number, string>>({})
const bulkBusy = ref('')
const selected = ref<number[]>([])

const scanOpen = ref(false)
const scanning = ref(false)
const adoptStarting = ref(false)
const candidates = ref<AdoptCandidate[]>([])
const scanPicked = ref<string[]>([])
const scanError = ref('')
const adoptJob = ref<Job | null>(null)

let pollTimer = 0
let searchTimer = 0
let jobTimer = 0
let adoptTimer = 0

async function load(silent = false) {
  if (!silent) loading.value = true
  else refreshing.value = true
  try {
    const params = new URLSearchParams({ page: String(page.value), page_size: String(pageSize) })
    if (q.value.trim()) params.set('q', q.value.trim())
    if (status.value) params.set('status', status.value)
    const res = await api.get<Page<Tenant>>('/tenants?' + params.toString())
    items.value = res.items
    total.value = res.total
    selected.value = selected.value.filter((id) => res.items.some((t) => t.id === id))
  } catch (e) {
    if (!silent) toast(errorMessage(e, '加载失败'), 'error')
  } finally {
    if (!silent) loading.value = false
    else refreshing.value = false
  }
}

onMounted(() => {
  load()
  pollTimer = window.setInterval(() => load(true), 5000)
})

onBeforeUnmount(() => {
  window.clearInterval(pollTimer)
  window.clearInterval(searchTimer)
  window.clearInterval(jobTimer)
  window.clearInterval(adoptTimer)
  window.clearInterval(resetTimer)
})

watch([q, status], () => {
  page.value = 1
  window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(() => load(), 300)
})

watch(page, () => load())

const totalPages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))
const allChecked = computed(() => items.value.length > 0 && items.value.every((t) => selected.value.includes(t.id)))

function toggleAll() {
  selected.value = allChecked.value ? [] : items.value.map((t) => t.id)
}

function toggle(id: number) {
  if (selected.value.includes(id)) {
    selected.value = selected.value.filter((x) => x !== id)
  } else {
    selected.value = [...selected.value, id]
  }
}

async function act(t: Tenant, action: 'start' | 'stop' | 'restart') {
  const labels = { start: '启动', stop: '停止', restart: '重启' }
  if (rowBusy.value[t.id]) return
  rowBusy.value = { ...rowBusy.value, [t.id]: action }
  try {
    await api.post(`/tenants/${t.id}/${action}`)
    toast(`${t.username} ${labels[action]}成功`, 'success')
    load(true)
  } catch (e) {
    toast(errorMessage(e, `${labels[action]}失败`), 'error')
    load(true)
  } finally {
    const next = { ...rowBusy.value }
    delete next[t.id]
    rowBusy.value = next
  }
}

async function bulk(action: 'start' | 'stop' | 'restart') {
  if (!selected.value.length || bulkBusy.value) return
  bulkBusy.value = action
  try {
    const res = await api.post<{ job: Job }>('/tenants/bulk', { action, ids: selected.value })
    toast(`批量任务已开始（${selected.value.length} 个）`, 'success')
    selected.value = []
    watchJob(res.job.id)
    load(true)
  } catch (e) {
    toast(errorMessage(e, '批量操作失败'), 'error')
  } finally {
    bulkBusy.value = ''
  }
}

const quotaOpen = ref(false)
const quotaBusy = ref(false)
const quotaError = ref('')
const quotaDraft = ref({ cpu_quota: '200%', memory_max: '4G', tasks_max: 512, disk_quota_gb: 0 })

function openQuota() {
  quotaError.value = ''
  quotaOpen.value = true
}

async function submitQuota() {
  quotaError.value = ''
  quotaBusy.value = true
  try {
    const res = await api.post<{ job: Job }>('/tenants/bulk', {
      action: 'quota',
      ids: selected.value,
      ...quotaDraft.value,
    })
    quotaOpen.value = false
    toast(`已开始给 ${selected.value.length} 个实例改配额`, 'success')
    selected.value = []
    watchJob(res.job.id)
    load(true)
  } catch (e) {
    quotaError.value = errorMessage(e, '改配额失败')
  } finally {
    quotaBusy.value = false
  }
}

const resetOpen = ref(false)
const resetBusy = ref(false)
const resetError = ref('')
const resetDone = ref<Job | null>(null)

function openReset() {
  resetError.value = ''
  resetDone.value = null
  resetOpen.value = true
}

async function submitReset() {
  resetError.value = ''
  resetBusy.value = true
  try {
    const res = await api.post<{ job: Job }>('/tenants/bulk', {
      action: 'reset-password',
      ids: selected.value,
    })
    toast(`已开始重置 ${selected.value.length} 个账号的密码`, 'success')
    selected.value = []
    resetDone.value = res.job
    pollReset(res.job.id)
  } catch (e) {
    resetError.value = errorMessage(e, '重置密码失败')
  } finally {
    resetBusy.value = false
  }
}

let resetTimer = 0
function pollReset(id: number) {
  window.clearInterval(resetTimer)
  resetTimer = window.setInterval(async () => {
    try {
      const res = await api.get<{ job: Job }>(`/jobs/${id}`)
      resetDone.value = res.job
      if (['succeeded', 'failed', 'partial'].includes(res.job.status)) {
        window.clearInterval(resetTimer)
        load(true)
      }
    } catch {
      window.clearInterval(resetTimer)
    }
  }, 1000)
}

function downloadPasswords(job: Job) {
  downloadFile(`/jobs/${job.id}/artifacts/passwords.csv`, `新密码-${job.id}.csv`).catch((e) =>
    toast(errorMessage(e, '下载失败'), 'error'),
  )
}

function watchJob(id: number) {
  window.clearInterval(jobTimer)
  jobTimer = window.setInterval(async () => {
    try {
      const res = await api.get<{ job: Job }>(`/jobs/${id}`)
      const job = res.job
      if (['succeeded', 'failed', 'partial'].includes(job.status)) {
        window.clearInterval(jobTimer)
        if (job.status === 'succeeded') {
          toast('批量任务完成', 'success')
        } else {
          toast(`批量任务结束：成功 ${job.done - job.failed}，失败 ${job.failed}`, 'error')
        }
        load(true)
      }
    } catch {
      window.clearInterval(jobTimer)
    }
  }, 1000)
}

async function openScan() {
  scanOpen.value = true
  candidates.value = []
  scanPicked.value = []
  scanError.value = ''
  adoptJob.value = null
  window.clearInterval(adoptTimer)
  scanning.value = true
  try {
    const res = await api.get<{ items: AdoptCandidate[] }>('/tenants/scan')
    candidates.value = res.items || []
    if (!candidates.value.length) scanError.value = '没有扫描到可以纳入的实例。'
  } catch (e) {
    scanError.value = errorMessage(e, '扫描失败')
  } finally {
    scanning.value = false
  }
}

function closeScan() {
  if (adoptRunning.value) {
    toast('纳入在后台继续，完成后列表会自动刷新', 'info')
  }
  window.clearInterval(adoptTimer)
  scanOpen.value = false
  adoptJob.value = null
}

function scanSelectable(c: AdoptCandidate) {
  return !c.blocked
}

const scanAllChecked = computed(
  () =>
    candidates.value.some(scanSelectable) &&
    candidates.value.filter(scanSelectable).every((c) => scanPicked.value.includes(c.username)),
)

function toggleScanAll() {
  scanPicked.value = scanAllChecked.value
    ? []
    : candidates.value.filter(scanSelectable).map((c) => c.username)
}

function toggleScan(username: string) {
  if (scanPicked.value.includes(username)) {
    scanPicked.value = scanPicked.value.filter((x) => x !== username)
  } else {
    scanPicked.value = [...scanPicked.value, username]
  }
}

async function adoptPicked() {
  if (!scanPicked.value.length || adoptRunning.value) return
  adoptStarting.value = true
  try {
    const res = await api.post<{ job: Job }>('/tenants/adopt', {
      usernames: scanPicked.value,
    })
    adoptJob.value = res.job
    pollAdoptJob()
  } catch (e) {
    toast(errorMessage(e, '纳入失败'), 'error')
  } finally {
    adoptStarting.value = false
  }
}

function pollAdoptJob() {
  window.clearInterval(adoptTimer)
  adoptTimer = window.setInterval(async () => {
    if (!adoptJob.value) return
    try {
      const res = await api.get<{ job: Job }>(`/jobs/${adoptJob.value.id}`)
      adoptJob.value = res.job
      if (adoptDone.value) {
        window.clearInterval(adoptTimer)
        const ok = res.job.done - res.job.failed
        if (res.job.status === 'succeeded') {
          toast(`已纳入 ${ok} 个已有实例`, 'success')
        } else {
          toast(`纳入结束：成功 ${ok} 个，失败 ${res.job.failed} 个`, 'error')
        }
        load(true)
      }
    } catch {
      window.clearInterval(adoptTimer)
    }
  }, 800)
}

const adoptProgress = computed(() => {
  if (!adoptJob.value || !adoptJob.value.total) return 0
  return Math.round((adoptJob.value.done / adoptJob.value.total) * 100)
})
const adoptDone = computed(
  () => !!adoptJob.value && ['succeeded', 'failed', 'partial'].includes(adoptJob.value.status),
)
const adoptRunning = computed(() => !!adoptJob.value && !adoptDone.value)
const adoptSummary = computed(() => {
  if (!adoptJob.value) return ''
  if (!adoptDone.value) return '纳入中'
  if (adoptJob.value.status === 'succeeded') return '已完成'
  if (adoptJob.value.status === 'partial') return '部分失败'
  return '失败'
})

function jobItemLabel(status: string) {
  switch (status) {
    case 'pending':
      return '排队中'
    case 'running':
      return '处理中'
    case 'succeeded':
      return '已纳入'
    case 'failed':
      return '失败'
    default:
      return status
  }
}

function jobItemBadge(status: string) {
  if (status === 'succeeded') return 'badge-ok'
  if (status === 'failed') return 'badge-failed'
  return 'badge-neutral'
}

function bulkLabel(action: string) {
  return { start: '启动', stop: '停止', restart: '重启' }[action] || action
}

function rowBusyLabel(action: string) {
  return { start: '启动中…', stop: '停止中…', restart: '重启中…' }[action] || '处理中…'
}

function scanStatus(c: AdoptCandidate) {
  if (c.already_managed) return '已纳管'
  if (c.health_ok) return '运行中'
  if (c.service_active) return '服务在跑但不健康'
  if (c.port && !c.unit_exists) return '手动运行/已停止'
  return '已停止'
}
</script>

<template>
  <div>
    <div class="card">
      <div class="row-between" style="flex-wrap: wrap; gap: 12px">
        <div class="row" style="flex: 1; min-width: 260px">
          <div style="position: relative; flex: 1">
            <Search :size="15" style="position: absolute; left: 11px; top: 11px; color: var(--muted-2)" />
            <input v-model="q" class="input" style="padding-left: 33px" placeholder="搜索登录名、显示名、备注" />
          </div>
          <select v-model="status" class="select" style="width: 140px">
            <option value="">全部状态</option>
            <option value="running">运行中</option>
            <option value="stopped">已停止</option>
            <option value="error">异常</option>
            <option value="creating">创建中</option>
          </select>
        </div>
        <div class="btn-row">
          <button class="btn" type="button" :disabled="loading" @click="load()">
            <RefreshCw :size="15" :class="{ spin: loading }" />
            {{ loading ? '刷新中…' : '刷新' }}
          </button>
          <button class="btn" type="button" @click="openScan">
            <ScanSearch :size="15" />
            扫描已有实例
          </button>
          <router-link class="btn" to="/import"><Upload :size="15" /> 批量导入</router-link>
          <router-link class="btn btn-primary" to="/tenants/new"><Plus :size="15" /> 新建租户</router-link>
        </div>
      </div>
    </div>

    <div v-if="selected.length" class="card" style="margin-top: 12px; padding: 12px 16px">
      <div class="row-between" style="flex-wrap: wrap">
        <div class="row">
          <span class="badge badge-neutral">已选 {{ selected.length }} 个</span>
          <button class="btn btn-sm" type="button" :disabled="!!bulkBusy" @click="bulk('start')"><Play :size="13" /> 启动</button>
          <button class="btn btn-sm" type="button" :disabled="!!bulkBusy" @click="bulk('stop')"><Square :size="13" /> 停止</button>
          <button class="btn btn-sm" type="button" :disabled="!!bulkBusy" @click="bulk('restart')"><RotateCw :size="13" /> 重启</button>
          <button class="btn btn-sm" type="button" :disabled="!!bulkBusy" @click="openQuota"><Gauge :size="13" /> 改配额</button>
          <button class="btn btn-sm" type="button" :disabled="!!bulkBusy" @click="openReset"><KeyRound :size="13" /> 重置密码</button>
        </div>
        <button class="btn btn-ghost btn-sm" type="button" :disabled="!!bulkBusy" @click="selected = []">取消选择</button>
      </div>
      <div v-if="bulkBusy" class="row small" style="margin-top: 10px; color: var(--accent)">
        <LoaderCircle :size="14" class="spin" />
        <span>正在为 {{ selected.length }} 个实例提交「{{ bulkLabel(bulkBusy) }}」，马上就会显示任务进度…</span>
      </div>
    </div>

    <Modal v-if="quotaOpen" title="批量修改资源上限" @close="quotaOpen = false">
      <p class="muted small" style="margin-top: 0">
        将给选中的 {{ selected.length }} 个实例设置同一套上限。运行中的实例会重启一次，状态和结果可以在任务进度里看。
      </p>
      <div class="form-grid">
        <div class="field"><label>CPU 上限</label><input v-model="quotaDraft.cpu_quota" class="input mono" placeholder="200%" /></div>
        <div class="field"><label>内存上限</label><input v-model="quotaDraft.memory_max" class="input mono" placeholder="4G" /></div>
        <div class="field"><label>进程数上限</label><input v-model.number="quotaDraft.tasks_max" class="input mono" type="number" min="1" /></div>
        <div class="field">
          <label>磁盘上限（GB，0 = 不限制）</label>
          <input v-model.number="quotaDraft.disk_quota_gb" class="input mono" type="number" min="0" />
        </div>
      </div>
      <div v-if="quotaError" class="small" style="color: var(--red); margin-top: 8px">{{ quotaError }}</div>
      <template #footer>
        <button class="btn" type="button" @click="quotaOpen = false">取消</button>
        <button class="btn btn-primary" type="button" :disabled="quotaBusy" @click="submitQuota">
          {{ quotaBusy ? '提交中…' : '开始修改' }}
        </button>
      </template>
    </Modal>

    <Modal v-if="resetOpen" title="批量重置密码" @close="resetOpen = false">
      <p class="muted small" style="margin-top: 0">
        将给选中的 {{ selected.length }} 个账号各生成一个新密码，旧密码立即失效。开启 SSH 的账号，网页和 SSH 都用新密码。
      </p>
      <p class="small muted-2">
        密码只存在于这次任务的下载文件里，平台不会保存。任务结束后请立刻下载，关闭或过期后就找不回来了。
      </p>
      <div v-if="resetDone" class="card" style="padding: 12px; margin-top: 10px">
        <div class="row-between">
          <span class="small">
            进度 {{ resetDone.done }} / {{ resetDone.total }}
            <span v-if="resetDone.failed"> · 失败 {{ resetDone.failed }}</span>
          </span>
          <button
            class="btn btn-sm btn-primary"
            type="button"
            :disabled="!['succeeded', 'partial'].includes(resetDone.status)"
            @click="downloadPasswords(resetDone)"
          >
            <Download :size="13" /> 下载新密码
          </button>
        </div>
      </div>
      <div v-if="resetError" class="small" style="color: var(--red); margin-top: 8px">{{ resetError }}</div>
      <template #footer>
        <button class="btn" type="button" @click="resetOpen = false">{{ resetDone ? '完成' : '取消' }}</button>
        <button
          v-if="!resetDone"
          class="btn btn-danger"
          type="button"
          :disabled="resetBusy"
          @click="submitReset"
        >
          {{ resetBusy ? '提交中…' : '确认重置' }}
        </button>
      </template>
    </Modal>

    <div v-if="refreshing" class="refreshing-bar" style="margin-top: 12px"><span /></div>

    <TenantTable
      v-if="items.length || !loading"
      :items="items"
      admin
      :selected="selected"
      style="margin-top: 12px"
      @toggle="toggle"
      @toggle-all="toggleAll"
    >
      <template #actions="{ row: t }">
        <span v-if="rowBusy[t.id]" class="row small" style="gap: 6px; color: var(--accent)">
          <LoaderCircle :size="14" class="spin" />
          {{ rowBusyLabel(rowBusy[t.id]) }}
        </span>
        <template v-else>
          <button
            v-if="t.status === 'running'"
            class="btn btn-ghost btn-sm btn-icon"
            type="button"
            title="停止"
            @click="act(t as Tenant, 'stop')"
          >
            <Square :size="14" />
          </button>
          <button
            v-else
            class="btn btn-ghost btn-sm btn-icon"
            type="button"
            title="启动"
            @click="act(t as Tenant, 'start')"
          >
            <Play :size="14" />
          </button>
          <button class="btn btn-ghost btn-sm btn-icon" type="button" title="重启" @click="act(t as Tenant, 'restart')">
            <RotateCw :size="14" />
          </button>
        </template>
      </template>
    </TenantTable>

    <div v-else-if="loading" style="margin-top: 12px">
      <LoadingState text="正在读取租户列表…" />
    </div>

    <div v-else style="margin-top: 12px">
      <EmptyState title="没有找到租户" hint="换个搜索词，或者创建第一个实例。">
        <router-link class="btn btn-primary" to="/tenants/new"><Plus :size="15" /> 新建租户</router-link>
      </EmptyState>
    </div>

    <div v-if="total > pageSize" class="row-between" style="margin-top: 14px">
      <span class="small muted-2">共 {{ total }} 个，第 {{ page }} / {{ totalPages }} 页</span>
      <div class="btn-row">
        <button class="btn btn-sm" type="button" :disabled="page <= 1" @click="page--">
          <ChevronLeft :size="14" /> 上一页
        </button>
        <button class="btn btn-sm" type="button" :disabled="page >= totalPages" @click="page++">
          下一页 <ChevronRight :size="14" />
        </button>
      </div>
    </div>

    <Modal v-if="scanOpen" title="扫描机器上已有的实例" wide @close="closeScan">
      <p class="muted small" style="margin-top: 0">
        平台会检查本机每个用户的家目录，发现 Clawbench 数据目录的账号就列出来。勾选后会把它的服务改成平台统一管理，会重启一次、中断几秒；员工原来的密码不变。多个账号会并行处理（最多 3 个），下面能看到每一个的进度。
      </p>
      <div v-if="scanning" class="row muted" style="padding: 20px 0; gap: 8px">
        <LoaderCircle :size="16" class="spin" />
        <span>正在逐个检查本机的用户账号和实例状态，账号多时要等十几秒…</span>
      </div>
      <div v-else-if="scanError" class="muted" style="padding: 20px 0">{{ scanError }}</div>
      <div v-else-if="adoptJob">
        <div class="row-between" style="margin-bottom: 10px; flex-wrap: wrap; gap: 8px">
          <span class="small muted-2">
            {{ adoptJob.done }} / {{ adoptJob.total }}
            <span v-if="adoptJob.failed" style="color: var(--red)"> · 失败 {{ adoptJob.failed }}</span>
          </span>
          <span
            class="badge"
            :class="adoptDone ? (adoptJob.status === 'succeeded' ? 'badge-ok' : adoptJob.status === 'partial' ? 'badge-neutral' : 'badge-failed') : 'badge-neutral'"
          >
            {{ adoptSummary }}
          </span>
        </div>
        <div class="progress" style="margin-bottom: 14px"><span :style="{ width: adoptProgress + '%' }" /></div>
        <div class="table-wrap" style="max-height: 46vh; overflow: auto">
          <table class="table">
            <thead>
              <tr>
                <th>用户</th>
                <th>状态</th>
                <th>说明</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in adoptJob.items || []" :key="item.id">
                <td class="mono small">{{ item.name }}</td>
                <td>
                  <span class="badge" :class="jobItemBadge(item.status)">{{ jobItemLabel(item.status) }}</span>
                </td>
                <td class="small" :style="item.error ? 'color: var(--red)' : ''">{{ item.error || '—' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
      <div v-else class="table-wrap" style="max-height: 52vh; overflow: auto">
        <table class="table">
          <thead>
            <tr>
              <th style="width: 36px">
                <input class="checkbox" type="checkbox" :checked="scanAllChecked" @change="toggleScanAll" />
              </th>
              <th>用户</th>
              <th>端口</th>
              <th>现状</th>
              <th>版本</th>
              <th>说明</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="c in candidates" :key="c.username">
              <td>
                <input
                  class="checkbox"
                  type="checkbox"
                  :disabled="!scanSelectable(c)"
                  :checked="scanPicked.includes(c.username)"
                  @change="toggleScan(c.username)"
                />
              </td>
              <td>
                <span class="mono">{{ c.username }}</span>
                <span v-if="c.protected" class="badge badge-neutral" style="margin-left: 6px">系统账号</span>
                <div class="small muted-2">{{ c.home_dir }}</div>
              </td>
              <td>
                <span class="mono small">{{ c.port || '—' }}</span>
                <div v-if="c.port" class="small muted-2">{{ c.port_source }}</div>
              </td>
              <td class="small">{{ scanStatus(c) }}</td>
              <td class="mono small">{{ c.version || '—' }}</td>
              <td class="small">
                <div v-if="c.blocked" style="color: var(--red)">{{ c.blocked }}</div>
                <div v-for="w in c.warnings" :key="w" class="muted-2">{{ w }}</div>
                <div v-if="!c.blocked && !c.warnings.length" class="muted-2">可以直接纳入</div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <template #footer>
        <button v-if="!adoptJob" class="btn" type="button" @click="closeScan">取消</button>
        <button v-if="!adoptJob" class="btn" type="button" :disabled="scanning || adoptStarting" @click="openScan">
          重新扫描
        </button>
        <button
          v-if="!adoptJob"
          class="btn btn-primary"
          type="button"
          :disabled="adoptStarting || !scanPicked.length"
          @click="adoptPicked"
        >
          {{ adoptStarting ? '开始中…' : `纳入所选（${scanPicked.length}）` }}
        </button>
        <button v-if="adoptRunning" class="btn btn-primary" type="button" disabled>
          纳入中… {{ adoptJob?.done }}/{{ adoptJob?.total }}
        </button>
        <button v-if="adoptDone" class="btn btn-primary" type="button" @click="closeScan">关闭</button>
      </template>
    </Modal>
  </div>
</template>

<style scoped>
.spin {
  animation: spin 0.9s linear infinite;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
</style>
