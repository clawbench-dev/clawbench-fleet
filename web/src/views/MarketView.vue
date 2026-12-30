<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  ChevronDown,
  ChevronUp,
  Download,
  LoaderCircle,
  RefreshCw,
  Trash2,
  UploadCloud,
} from 'lucide-vue-next'
import { api, downloadFile, errorMessage } from '../api'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import CopyField from '../components/CopyField.vue'
import EmptyState from '../components/EmptyState.vue'
import LoadingState from '../components/LoadingState.vue'
import { toast } from '../stores/toast'
import type { MarketInfo, MarketItem, MarketVersion } from '../types'
import { formatBytes, formatTime } from '../utils'

type Kind = 'apps' | 'skills' | 'mcp'

const kinds: { value: Kind; label: string; hint: string }[] = [
  { value: 'apps', label: '应用', hint: '上传应用压缩包（里面要有 manifest.json），租户实例的应用中心会显示为“企业市场”里的条目。' },
  { value: 'skills', label: 'Skill', hint: '上传技能压缩包（里面要有 SKILL.md），版本号留空时读取 SKILL.md 里的 version，没有则用 1.0.0。' },
  { value: 'mcp', label: 'MCP', hint: '粘贴一份 server.json 定义，租户实例的 MCP 设置页会显示为“企业市场”里的条目。' },
]

const active = ref<Kind>('apps')
const items = ref<MarketItem[]>([])
const loading = ref(false)
const info = ref<MarketInfo | null>(null)
const uploading = ref(false)
const file = ref<File | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)
const skillVersion = ref('')
const mcpJSON = ref('')
const expanded = ref('')
const details = ref<Record<string, MarketVersion[]>>({})
const detailLoading = ref('')
const deleteTarget = ref<MarketItem | null>(null)
const deleting = ref(false)
const applyConfirm = ref(false)
const applying = ref(false)

const currentKind = computed(() => kinds.find((k) => k.value === active.value) || kinds[0])

function keyOf(item: MarketItem) {
  return `${item.kind}:${item.id}`
}

async function loadInfo() {
  try {
    info.value = await api.get<MarketInfo>('/market/info')
  } catch (e) {
    toast(errorMessage(e, '读取市场地址失败'), 'error')
  }
}

let itemsSeq = 0

async function loadItems() {
  const seq = ++itemsSeq
  const kind = active.value
  loading.value = true
  try {
    const res = await api.get<{ items: MarketItem[] }>(`/market/items?kind=${kind}`)
    // A slower response from a previously selected tab must not overwrite the
    // list of the tab the user is looking at now.
    if (seq !== itemsSeq || kind !== active.value) return
    items.value = res.items || []
    expanded.value = ''
    details.value = {}
  } catch (e) {
    if (seq === itemsSeq && kind === active.value) toast(errorMessage(e, '加载失败'), 'error')
  } finally {
    if (seq === itemsSeq) loading.value = false
  }
}

function clearFile() {
  file.value = null
  if (fileInput.value) fileInput.value.value = ''
}

function switchKind(kind: Kind) {
  if (active.value === kind) return
  active.value = kind
  clearFile()
  skillVersion.value = ''
  mcpJSON.value = ''
  loadItems()
}

onMounted(() => {
  loadInfo()
  loadItems()
})

function chooseFile(event: Event) {
  const f = (event.target as HTMLInputElement).files?.[0]
  file.value = f || null
}

async function uploadPackage() {
  if (!file.value) {
    toast('请先选择压缩包', 'error')
    return
  }
  uploading.value = true
  try {
    const fields: Record<string, string> = {}
    if (active.value === 'skills' && skillVersion.value.trim()) {
      fields.version = skillVersion.value.trim()
    }
    const res = await api.upload<{ item: MarketItem }>(`/market/upload?kind=${active.value}`, file.value, fields)
    toast(`已上传 ${res.item.name} ${res.item.version}`, 'success')
    clearFile()
    skillVersion.value = ''
    await loadItems()
  } catch (e) {
    toast(errorMessage(e, '上传失败'), 'error')
  } finally {
    uploading.value = false
  }
}

async function saveMCP() {
  if (!mcpJSON.value.trim()) {
    toast('请先粘贴 MCP 定义', 'error')
    return
  }
  let parsed: unknown
  try {
    parsed = JSON.parse(mcpJSON.value)
  } catch {
    toast('MCP 定义不是合法的 JSON', 'error')
    return
  }
  uploading.value = true
  try {
    const res = await api.post<{ item: MarketItem }>('/market/mcp', parsed)
    toast(`已保存 ${res.item.name} ${res.item.version}`, 'success')
    mcpJSON.value = ''
    await loadItems()
  } catch (e) {
    toast(errorMessage(e, '保存失败'), 'error')
  } finally {
    uploading.value = false
  }
}

let detailSeq = 0

async function toggleVersions(item: MarketItem) {
  const key = keyOf(item)
  if (expanded.value === key) {
    expanded.value = ''
    return
  }
  expanded.value = key
  if (details.value[key]) return
  const seq = ++detailSeq
  detailLoading.value = key
  try {
    const res = await api.get<{ item: MarketItem }>(`/market/item?kind=${encodeURIComponent(item.kind)}&id=${encodeURIComponent(item.id)}`)
    if (seq !== detailSeq || expanded.value !== key) return
    details.value = { ...details.value, [key]: res.item.versions || [] }
  } catch (e) {
    if (seq === detailSeq && expanded.value === key) toast(errorMessage(e, '读取版本失败'), 'error')
  } finally {
    // Only clear the spinner if this request is still the latest one.
    if (seq === detailSeq) detailLoading.value = ''
  }
}

function downloadVersion(item: MarketItem, version: string) {
  const ext = item.kind === 'mcp' ? 'json' : 'zip'
  const safeId = item.id.replaceAll('/', '_')
  const path = `/market/item/download?kind=${encodeURIComponent(item.kind)}&id=${encodeURIComponent(item.id)}&version=${encodeURIComponent(version)}`
  downloadFile(path, `${safeId}-${version}.${ext}`).catch((e) => toast(errorMessage(e, '下载失败'), 'error'))
}

async function doDelete() {
  if (!deleteTarget.value) return
  const target = deleteTarget.value
  deleting.value = true
  try {
    await api.del(`/market/item?kind=${encodeURIComponent(target.kind)}&id=${encodeURIComponent(target.id)}`)
    deleteTarget.value = null
    toast('已删除', 'success')
    await loadItems()
  } catch (e) {
    toast(errorMessage(e, '删除失败'), 'error')
  } finally {
    deleting.value = false
  }
}

async function applySources() {
  applying.value = true
  try {
    await api.post('/settings/apply-config-center')
    applyConfirm.value = false
    toast('已开始重写节点启动参数并重启，节点启动后会重新拉取企业配置（含市场来源）', 'success')
  } catch (e) {
    toast(errorMessage(e, '下发失败'), 'error')
  } finally {
    applying.value = false
  }
}
</script>

<template>
  <div>
    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">企业市场来源</div>
          <div class="card-sub">租户实例通过本机地址读取这里的资源；市场来源随企业配置中心下发，已有租户重启或手动同步后生效</div>
        </div>
        <button class="btn btn-primary btn-sm" type="button" @click="applyConfirm = true">
          重启所有租户
        </button>
      </div>
      <div v-if="info" class="stack">
        <div class="row small muted">市场地址：<span class="mono">{{ info.base_url }}</span></div>
        <div class="stack" style="gap: 8px">
          <div v-for="k in kinds" :key="k.value">
            <div class="small muted" style="margin-bottom: 4px">{{ k.label }} 来源（{{ info.source_types[k.value] }}）</div>
            <CopyField :value="info.sources[k.value] || ''" />
          </div>
        </div>
      </div>
    </div>

    <div class="card" style="margin-top: 16px">
      <div class="tabs">
        <button
          v-for="k in kinds"
          :key="k.value"
          class="tab"
          :class="{ active: active === k.value }"
          type="button"
          @click="switchKind(k.value)"
        >
          {{ k.label }}
        </button>
      </div>

      <div class="card-sub" style="margin-bottom: 14px">{{ currentKind.hint }}</div>

      <div v-if="active !== 'mcp'" class="row" style="gap: 10px; align-items: flex-end; flex-wrap: wrap">
        <div class="field" style="margin: 0; min-width: 240px">
          <label>压缩包（.zip）</label>
          <input ref="fileInput" class="input" type="file" accept=".zip,application/zip" @change="chooseFile" />
        </div>
        <div v-if="active === 'skills'" class="field" style="margin: 0; width: 160px">
          <label>版本号（可留空）</label>
          <input v-model="skillVersion" class="input" placeholder="1.0.0" />
        </div>
        <button class="btn btn-primary" type="button" :disabled="uploading" @click="uploadPackage">
          <LoaderCircle v-if="uploading" :size="14" class="spin" />
          <UploadCloud v-else :size="14" />
          {{ uploading ? '上传中…' : '上传' }}
        </button>
      </div>

      <div v-else>
        <div class="field">
          <label>server.json</label>
          <textarea
            v-model="mcpJSON"
            class="textarea"
            rows="8"
            placeholder='{"name":"io.github.example/weather","title":"天气","description":"查天气","version":"1.0.0","remotes":[{"type":"streamable-http","url":"https://mcp.example.com/mcp"}]}'
          />
        </div>
        <button class="btn btn-primary" type="button" :disabled="uploading" @click="saveMCP">
          <LoaderCircle v-if="uploading" :size="14" class="spin" />
          <UploadCloud v-else :size="14" />
          {{ uploading ? '保存中…' : '保存 MCP 定义' }}
        </button>
      </div>
    </div>

    <div class="card" style="margin-top: 16px">
      <div class="card-header">
        <div>
          <div class="card-title">{{ currentKind.label }} 列表</div>
          <div class="card-sub">共 {{ items.length }} 项；同一项可以上传多个版本，租户市场默认看到最新版</div>
        </div>
        <button class="btn btn-sm" type="button" :disabled="loading" @click="loadItems">
          <RefreshCw v-if="loading" :size="14" class="spin" />
          {{ loading ? '刷新中…' : '刷新' }}
        </button>
      </div>

      <div v-if="items.length" class="table-wrap">
        <table class="table">
          <thead>
            <tr>
              <th>名称 / 编号</th>
              <th>简介</th>
              <th>最新版本</th>
              <th>大小</th>
              <th>更新时间</th>
              <th style="text-align: right">操作</th>
            </tr>
          </thead>
          <tbody>
            <template v-for="item in items" :key="item.id">
              <tr>
                <td>
                  <div>{{ item.name }}</div>
                  <div class="small muted-2 mono">{{ item.id }}</div>
                  <div v-if="item.capabilities?.length" class="small muted-2" style="margin-top: 4px">
                    能力：{{ item.capabilities.join('、') }}
                  </div>
                </td>
                <td class="small">{{ item.description || '—' }}</td>
                <td>
                  <span class="badge badge-neutral">{{ item.version }}</span>
                </td>
                <td class="small num">{{ item.kind === 'mcp' ? '—' : formatBytes(item.size_bytes) }}</td>
                <td class="small">{{ formatTime(item.updated_at) }}</td>
                <td>
                  <div class="actions">
                    <button class="btn btn-sm" type="button" @click="toggleVersions(item)">
                      <ChevronUp v-if="expanded === keyOf(item)" :size="13" />
                      <ChevronDown v-else :size="13" />
                      版本
                    </button>
                    <button class="btn btn-sm" type="button" @click="downloadVersion(item, item.version)">
                      <Download :size="13" /> 下载
                    </button>
                    <button class="btn btn-danger btn-sm" type="button" @click="deleteTarget = item">
                      <Trash2 :size="13" /> 删除
                    </button>
                  </div>
                </td>
              </tr>
              <tr v-if="expanded === keyOf(item)">
                <td colspan="6">
                  <div v-if="detailLoading === keyOf(item)" class="small muted">读取版本…</div>
                  <div v-else class="row small" style="gap: 8px; flex-wrap: wrap">
                    <span class="muted">全部版本：</span>
                    <button
                      v-for="v in details[keyOf(item)] || []"
                      :key="v.version"
                      class="btn btn-sm"
                      type="button"
                      @click="downloadVersion(item, v.version)"
                    >
                      {{ v.version }}
                      <span class="muted-2">· {{ formatBytes(v.size_bytes) }}</span>
                      <Download :size="12" />
                    </button>
                  </div>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>
      <div v-else-if="loading">
        <LoadingState />
      </div>
      <EmptyState v-else :title="`还没有 ${currentKind.label} 资源`" hint="上传一个包或保存一份定义后，这里会出现，租户实例的市场里也能看到。" />
    </div>

    <ConfirmDialog
      :open="!!deleteTarget"
      title="删除资源"
      :message="`删除 ${deleteTarget?.name || ''}（${deleteTarget?.id || ''}）的全部版本和文件？\n\n已经装进租户实例的不会自动卸载，但之后市场里不再显示它。`"
      confirm-text="删除"
      danger
      :busy="deleting"
      busy-text="删除中…"
      @cancel="deleteTarget = null"
      @confirm="doDelete"
    />

    <ConfirmDialog
      :open="applyConfirm"
      title="重启所有租户"
      message="重写所有租户的 systemd 启动参数并重启运行中的实例，让节点重新拉取企业配置（含企业市场来源）。重启期间实例会短暂中断。"
      confirm-text="重启"
      :busy="applying"
      busy-text="下发中…"
      @cancel="applyConfirm = false"
      @confirm="applySources"
    />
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
