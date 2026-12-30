<script setup lang="ts">
/**
 * One hosted market kind (apps / skills / mcp / workflows). The 应用中心 page
 * (MarketCenterView) picks the kind from the route and renders this body.
 */
import { computed, onMounted, ref } from 'vue'
import {
  ChevronDown,
  ChevronUp,
  Download,
  Eye,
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
import Modal from '../components/Modal.vue'
import { toast } from '../stores/toast'
import type { MarketInfo, MarketItem, MarketPreview, MarketVersion } from '../types'
import { formatBytes, formatTime } from '../utils'

export type MarketKind = 'apps' | 'skills' | 'mcp' | 'workflows'

const props = defineProps<{ kind: MarketKind }>()

interface KindMeta {
  label: string
  hint: string
  sourceLabel: string
}

const KIND_META: Record<MarketKind, KindMeta> = {
  apps: {
    label: '应用',
    hint: '上传应用压缩包（里面要有 manifest.json），租户实例的应用中心会显示为“企业市场”里的条目。',
    sourceLabel: '应用',
  },
  skills: {
    label: 'Skill',
    hint: '上传技能压缩包（里面要有 SKILL.md），版本号留空时读取 SKILL.md 里的 version，没有则用 1.0.0。',
    sourceLabel: 'Skill',
  },
  mcp: {
    label: 'MCP',
    hint: '粘贴一份 server.json 定义，租户实例的 MCP 设置页会显示为“企业市场”里的条目。',
    sourceLabel: 'MCP',
  },
  workflows: {
    label: '工作流',
    hint: '上传工作流压缩包（里面要有 workflow.json，含名称、说明和图），租户实例的工作流市场会显示为“企业市场”里的条目。',
    sourceLabel: '工作流',
  },
}

const meta = computed(() => KIND_META[props.kind])

const items = ref<MarketItem[]>([])
const loading = ref(false)
const info = ref<MarketInfo | null>(null)
const uploading = ref(false)
const files = ref<File[]>([])
const fileInput = ref<HTMLInputElement | null>(null)
const versionOverride = ref('')
const mcpJSON = ref('')
const expanded = ref('')
const details = ref<Record<string, MarketVersion[]>>({})
const detailLoading = ref('')
const deleteTarget = ref<MarketItem | null>(null)
const deleting = ref(false)
const applyConfirm = ref(false)
const applying = ref(false)
const batchErrors = ref<{ filename: string; error: string }[]>([])
const previewTarget = ref<MarketItem | null>(null)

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
  loading.value = true
  try {
    const res = await api.get<{ items: MarketItem[] }>(`/market/items?kind=${props.kind}`)
    // A slower response from a previous kind must not overwrite the list of
    // the kind the user is looking at now.
    if (seq !== itemsSeq) return
    items.value = res.items || []
    expanded.value = ''
    details.value = {}
  } catch (e) {
    if (seq === itemsSeq) toast(errorMessage(e, '加载失败'), 'error')
  } finally {
    if (seq === itemsSeq) loading.value = false
  }
}

function clearFiles() {
  files.value = []
  if (fileInput.value) fileInput.value.value = ''
}

function chooseFiles(event: Event) {
  const list = (event.target as HTMLInputElement).files
  files.value = list ? Array.from(list) : []
}

async function uploadPackages() {
  if (!files.value.length) {
    toast('请先选择压缩包', 'error')
    return
  }
  uploading.value = true
  batchErrors.value = []
  try {
    const fields: Record<string, string> = {}
    if (versionOverride.value.trim()) fields.version = versionOverride.value.trim()
    if (files.value.length === 1) {
      const res = await api.upload<{ item: MarketItem }>(`/market/upload?kind=${props.kind}`, files.value[0], fields)
      toast(`已上传 ${res.item.name} ${res.item.version}`, 'success')
    } else {
      const res = await api.uploadMany<{ items: MarketItem[]; errors?: { filename: string; error: string }[] }>(
        `/market/upload-batch?kind=${props.kind}`,
        files.value,
        fields,
      )
      batchErrors.value = res.errors || []
      toast(`已上传 ${res.items.length} 个${meta.value.label}${res.errors?.length ? `，${res.errors.length} 个失败` : ''}`, res.errors?.length ? 'error' : 'success')
    }
    clearFiles()
    versionOverride.value = ''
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
    if (seq === detailSeq) detailLoading.value = ''
  }
}

function downloadVersion(item: MarketItem, version: string) {
  const ext = item.kind === 'mcp' ? 'json' : 'zip'
  const safeId = item.id.replaceAll('/', '_')
  const path = `/market/item/download?kind=${encodeURIComponent(item.kind)}&id=${encodeURIComponent(item.id)}&version=${encodeURIComponent(version)}`
  downloadFile(path, `${safeId}-${version}.${ext}`)
    .then(() => loadItems())
    .catch((e) => toast(errorMessage(e, '下载失败'), 'error'))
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

function openPreview(item: MarketItem) {
  previewTarget.value = item
}

const preview = computed<MarketPreview | null>(() => previewTarget.value?.preview ?? null)

function nodeName(id: string): string {
  const n = preview.value?.nodes?.find((x) => x.id === id)
  return n?.name || id
}

function prettyServer(p: MarketPreview | null): string {
  if (!p?.server) return ''
  try {
    return JSON.stringify(p.server, null, 2)
  } catch {
    return String(p.server)
  }
}

onMounted(() => {
  loadInfo()
  loadItems()
})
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
        <div class="small muted">{{ meta.sourceLabel }}来源（{{ info.source_types[kind] }}）</div>
        <CopyField :value="info.sources[kind] || ''" />
      </div>
    </div>

    <div class="card" style="margin-top: 16px">
      <div class="card-title">{{ meta.label }} 上传</div>
      <div class="card-sub" style="margin-bottom: 14px">{{ meta.hint }}</div>

      <div v-if="kind !== 'mcp'" class="row" style="gap: 10px; align-items: flex-end; flex-wrap: wrap">
        <div class="field" style="margin: 0; min-width: 240px">
          <label>压缩包（.zip，可一次选多个）</label>
          <input ref="fileInput" class="input" type="file" accept=".zip,application/zip" multiple @change="chooseFiles" />
        </div>
        <div v-if="kind === 'skills' || kind === 'workflows'" class="field" style="margin: 0; width: 160px">
          <label>版本号（可留空）</label>
          <input v-model="versionOverride" class="input" placeholder="1.0.0" />
        </div>
        <button class="btn btn-primary" type="button" :disabled="uploading" @click="uploadPackages">
          <LoaderCircle v-if="uploading" :size="14" class="spin" />
          <UploadCloud v-else :size="14" />
          {{ uploading ? '上传中…' : files.length > 1 ? `批量上传（${files.length} 个）` : '上传' }}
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

      <div v-if="batchErrors.length" class="batch-errors" data-batch-errors>
        <div class="small" style="color: var(--red); margin-bottom: 6px">这些包没有上传成功：</div>
        <div v-for="err in batchErrors" :key="err.filename" class="small">
          <span class="mono">{{ err.filename }}</span>：{{ err.error }}
        </div>
      </div>
    </div>

    <div class="card" style="margin-top: 16px">
      <div class="card-header">
        <div>
          <div class="card-title">{{ meta.label }} 列表</div>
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
              <th>下载次数</th>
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
                <td class="small num" :data-downloads="item.id">{{ item.downloads ?? 0 }}</td>
                <td class="small">{{ formatTime(item.updated_at) }}</td>
                <td>
                  <div class="actions">
                    <button class="btn btn-sm" type="button" :data-preview="item.id" @click="openPreview(item)">
                      <Eye :size="13" /> 预览
                    </button>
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
                <td colspan="7">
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
      <EmptyState v-else :title="`还没有 ${meta.label} 资源`" hint="上传一个包或保存一份定义后，这里会出现，租户实例的市场里也能看到。" />
    </div>

    <Modal v-if="previewTarget" :title="`预览 · ${previewTarget.name}`" wide @close="previewTarget = null">
      <div class="preview">
        <div v-if="!preview" class="small muted">这个版本没有可预览的内容。</div>

        <template v-else-if="kind === 'apps'">
          <div class="preview-row">
            <span class="preview-label">形态</span>
            <span>{{ preview.app_kind || '—' }}</span>
            <span class="muted-2">· {{ preview.files ?? 0 }} 个文件</span>
          </div>
          <div class="preview-row">
            <span class="preview-label">入口</span>
            <span class="mono">{{ preview.entry || '—' }}</span>
          </div>
          <div class="preview-row">
            <span class="preview-label">能力</span>
            <span>
              <span v-for="c in preview.capabilities || []" :key="c" class="preview-tag">{{ c }}</span>
              <span v-if="!preview.capabilities?.length" class="muted-2">无</span>
            </span>
          </div>
          <div class="preview-section">
            <div class="preview-label">自带专家（{{ preview.agents?.length ?? 0 }}）</div>
            <div v-for="a in preview.agents || []" :key="a.id" class="preview-item">
              <div class="preview-item-name">{{ a.name }} <span class="muted-2 mono">{{ a.id }}</span></div>
              <div v-if="a.description" class="small muted">{{ a.description }}</div>
              <pre v-if="a.prompt" class="preview-code">{{ a.prompt }}</pre>
            </div>
            <div v-if="!preview.agents?.length" class="small muted">没有</div>
          </div>
          <div class="preview-section">
            <div class="preview-label">自带 MCP（{{ preview.mcp?.length ?? 0 }}）</div>
            <div class="row" style="gap: 6px; flex-wrap: wrap">
              <span v-for="m in preview.mcp || []" :key="m.name" class="preview-tag">{{ m.name }} · {{ m.transport }}</span>
              <span v-if="!preview.mcp?.length" class="small muted">没有</span>
            </div>
          </div>
          <div class="preview-section">
            <div class="preview-label">自带技能（{{ preview.skills?.length ?? 0 }}）</div>
            <div class="row" style="gap: 6px; flex-wrap: wrap">
              <span v-for="s in preview.skills || []" :key="s" class="preview-tag">{{ s }}</span>
              <span v-if="!preview.skills?.length" class="small muted">没有</span>
            </div>
          </div>
          <div class="preview-section">
            <div class="preview-label">自带工作流（{{ preview.workflows?.length ?? 0 }}）</div>
            <div class="row" style="gap: 6px; flex-wrap: wrap">
              <span v-for="w in preview.workflows || []" :key="w.id" class="preview-tag">{{ w.name }}</span>
              <span v-if="!preview.workflows?.length" class="small muted">没有</span>
            </div>
          </div>
          <div class="preview-section">
            <div class="preview-label">聊天卡片（{{ preview.cards?.length ?? 0 }}）</div>
            <div class="row" style="gap: 6px; flex-wrap: wrap">
              <span v-for="c in preview.cards || []" :key="c" class="preview-tag">{{ c }}</span>
              <span v-if="!preview.cards?.length" class="small muted">没有</span>
            </div>
          </div>
        </template>

        <template v-else-if="kind === 'skills'">
          <div class="small muted" style="margin-bottom: 8px">SKILL.md · {{ preview.files ?? 0 }} 个文件</div>
          <pre class="preview-code">{{ preview.body || '（空）' }}</pre>
        </template>

        <template v-else-if="kind === 'workflows'">
          <div v-if="preview.description" class="small muted" style="margin-bottom: 10px">{{ preview.description }}</div>
          <div class="preview-section">
            <div class="preview-label">流程（{{ preview.nodes?.length ?? 0 }} 个节点 · {{ preview.edges?.length ?? 0 }} 条连线）</div>
            <div v-for="(n, i) in preview.nodes || []" :key="n.id" class="preview-item">
              <div class="preview-item-name">
                <span class="preview-step">{{ i + 1 }}</span>
                {{ n.name || n.id }}
                <span v-if="n.agent" class="muted-2 mono">· {{ n.agent }}</span>
                <span v-if="n.model" class="muted-2 mono">· {{ n.model }}</span>
              </div>
              <pre v-if="n.prompt" class="preview-code">{{ n.prompt }}</pre>
            </div>
          </div>
          <div class="preview-section">
            <div class="preview-label">连线</div>
            <div v-for="e in preview.edges || []" :key="e.from + '->' + e.to" class="small">
              <span class="mono">{{ nodeName(e.from) }}</span>
              <span class="muted-2"> → </span>
              <span class="mono">{{ nodeName(e.to) }}</span>
              <span v-if="e.label" class="muted-2"> · {{ e.label }}</span>
              <span v-if="e.when" class="muted-2"> · {{ e.when }}</span>
            </div>
            <div v-if="!preview.edges?.length" class="small muted">没有连线</div>
          </div>
        </template>

        <template v-else-if="kind === 'mcp'">
          <pre class="preview-code">{{ prettyServer(preview) }}</pre>
        </template>
      </div>
    </Modal>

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

.batch-errors {
  margin-top: 12px;
  padding: 10px 12px;
  border: 1px solid var(--red);
  border-radius: var(--radius-sm);
  background: var(--red-soft);
}

.preview-row {
  display: flex;
  gap: 10px;
  align-items: baseline;
  padding: 6px 0;
  font-size: 13px;
}

.preview-label {
  flex: 0 0 110px;
  font-size: 12px;
  color: var(--muted-2);
}

.preview-section {
  margin-top: 14px;
}

.preview-section > .preview-label {
  margin-bottom: 6px;
}

.preview-item {
  padding: 8px 10px;
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-sm);
  margin-bottom: 8px;
}

.preview-item-name {
  display: flex;
  gap: 6px;
  align-items: baseline;
  font-size: 13px;
  font-weight: 600;
}

.preview-step {
  display: inline-grid;
  place-items: center;
  width: 18px;
  height: 18px;
  border-radius: 50%;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: 11px;
}

.preview-tag {
  display: inline-block;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--panel-3);
  color: var(--text);
  font-size: 12px;
  margin-right: 4px;
}

.preview-code {
  margin: 8px 0 0;
  padding: 10px 12px;
  border-radius: var(--radius-sm);
  background: var(--bg-soft);
  border: 1px solid var(--border-soft);
  font-family: var(--mono);
  font-size: 12px;
  line-height: 1.55;
  white-space: pre-wrap;
  word-break: break-word;
  max-height: 320px;
  overflow: auto;
}
</style>
