<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import Modal from '../../components/Modal.vue'
import SaveBar from './SaveBar.vue'
import { form, groupDirty, saveGroup, savingGroups } from './state'
import {
  centerLoadError,
  centerLoaded,
  centerLoading,
  centerMeta,
  clearUserForm,
  draftDirty,
  draftText,
  markUserSaved,
  note,
  noteDirty,
  savedDraftText,
  savedNote,
  setDraftText,
  userDirty,
  userIdentity,
  userText,
  users,
  versions,
  type UserRow,
  type VersionRow,
} from './configCenterState'
import { mergeOIDCIntoDraft, oidcFormFromDraft, parseJSONObject, type OIDCForm } from './configCenterUtils'
import { api, errorMessage } from '../../api'
import { toast } from '../../stores/toast'

const dirty = computed(() => groupDirty('config-center'))
const busy = computed(() => savingGroups.value.includes('config-center'))

const draftBusy = ref(false)
const publishBusy = ref(false)
const rollbackBusy = ref<number | null>(null)
const userBusy = ref(false)
const deleteBusy = ref('')

const confirmState = ref<{ title: string; message: string; action: () => Promise<void> } | null>(null)
const confirmBusy = ref(false)

const oidcForm = ref<OIDCForm>({
  enabled: false,
  default: false,
  issuer: '',
  clientId: '',
  clientSecret: '',
  scopes: '',
  redirectUrl: '',
  claimDisplayName: '',
  claimEmail: '',
  claimDepartment: '',
  claimEmployeeId: '',
  claimTitle: '',
})

function syncOIDCFromDraft() {
  try {
    const v = JSON.parse(draftText.value || '{}')
    if (v && typeof v === 'object' && !Array.isArray(v)) {
      oidcForm.value = oidcFormFromDraft(v as Record<string, unknown>)
    }
  } catch {
    // Keep the form as-is while the JSON is mid-edit/invalid.
  }
}

function applyOIDCToDraft() {
  const parsed = parseJSONObject(draftText.value, '企业配置')
  if (!parsed.ok) {
    toast(parsed.error, 'error')
    return
  }
  const next = mergeOIDCIntoDraft(parsed.value, oidcForm.value)
  draftText.value = JSON.stringify(next, null, 2)
  toast('企业登录参数已写入草稿，保存或发布后生效', 'success')
}

async function save() {
  const err = await saveGroup('config-center')
  if (err) toast(err, 'error')
}

async function loadCenter(forceDraft = false) {
  centerLoading.value = true
  centerLoadError.value = ''
  try {
    // The reads are independent: run them together so a slow one does not
    // serialize the page.
    const [draft, vs, us, meta] = await Promise.all([
      api.get<{ config: Record<string, unknown> }>('/config-center/admin/draft'),
      api.get<{ versions: VersionRow[] }>('/config-center/admin/versions'),
      api.get<{ users: UserRow[] }>('/config-center/admin/users'),
      api.get<{ host_config_center: boolean; config_center_public_url: string; tenant_config_center_url: string; effective_config_center_url: string; current_version: number }>('/config-center/admin/meta'),
    ])
    // Never overwrite an unsaved draft edit with the server's old copy.
    if (forceDraft || !draftDirty.value) {
      setDraftText(JSON.stringify(draft.config || {}, null, 2))
      if (forceDraft) {
        note.value = ''
        savedNote.value = ''
      }
    }
    versions.value = vs.versions || []
    users.value = us.users || []
    centerMeta.value = meta
    syncOIDCFromDraft()
    centerLoaded.value = true
  } catch (e) {
    centerLoaded.value = false
    centerLoadError.value = errorMessage(e, '读取配置中心失败')
    toast(centerLoadError.value, 'error')
  } finally {
    centerLoading.value = false
  }
}

function askConfirm(title: string, message: string, action: () => Promise<void>) {
  confirmState.value = { title, message, action }
}

function closeConfirm() {
  if (!confirmBusy.value) confirmState.value = null
}

async function runConfirm() {
  if (!confirmState.value) return
  const action = confirmState.value.action
  confirmBusy.value = true
  try {
    await action()
    confirmState.value = null
  } finally {
    confirmBusy.value = false
  }
}

async function saveDraft() {
  const parsed = parseJSONObject(draftText.value, '企业配置')
  if (!parsed.ok) {
    toast(parsed.error, 'error')
    return
  }
  draftBusy.value = true
  try {
    await api.put('/config-center/admin/draft', { config: parsed.value })
    savedDraftText.value = draftText.value
    toast('草稿已保存', 'success')
  } catch (e) {
    toast(errorMessage(e, '保存草稿失败'), 'error')
  } finally {
    draftBusy.value = false
  }
}

function publish() {
  const parsed = parseJSONObject(draftText.value, '企业配置')
  if (!parsed.ok) {
    toast(parsed.error, 'error')
    return
  }
  const cfg = parsed.value
  askConfirm('发布新版本', '确认把当前配置发布为新版本？已运行的节点需要手动同步后才会更新。', async () => {
    publishBusy.value = true
    try {
      // Save the draft first: publishing an ad-hoc config without persisting
      // it left the server draft stale and the next reload overwrote the
      // editor with the old content.
      await api.put('/config-center/admin/draft', { config: cfg })
      savedDraftText.value = draftText.value
      await api.post('/config-center/admin/publish', { config: cfg, note: note.value })
      toast('已发布新版本', 'success')
      note.value = ''
      savedNote.value = ''
      await loadCenter(true)
    } catch (e) {
      toast(errorMessage(e, '发布失败'), 'error')
    } finally {
      publishBusy.value = false
    }
  })
}

function rollback(v: number) {
  askConfirm(`回滚到版本 #${v}`, `确认回滚到版本 #${v}？系统会以这个版本的内容发布成一个新版本，历史记录不会删除。`, async () => {
    rollbackBusy.value = v
    try {
      await api.post(`/config-center/admin/versions/${v}/rollback`)
      toast(`已回滚到版本 ${v}`, 'success')
      await loadCenter(false)
    } catch (e) {
      toast(errorMessage(e, '回滚失败'), 'error')
    } finally {
      rollbackBusy.value = null
    }
  })
}

function editUser(u: UserRow) {
  const apply = () => markUserSaved(u.identity, JSON.stringify(u.config || {}, null, 2))
  if (userDirty.value) {
    askConfirm('覆盖未保存的用户配置', '当前用户配置有未保存的修改，切换编辑会丢弃这些修改。', async () => {
      apply()
    })
    return
  }
  apply()
}

function editDefaultUser() {
  const existing = users.value.find((u) => u.identity === 'default')
  editUser(existing || { identity: 'default', config: {}, updated_at: '' })
}

function userLabel(identity: string): string {
  return identity === 'default' ? '默认（无专属配置的用户）' : identity
}

async function saveUser() {
  const identity = userIdentity.value.trim()
  if (!identity) {
    toast('先填用户标识', 'error')
    return
  }
  const parsed = parseJSONObject(userText.value, '用户配置')
  if (!parsed.ok) {
    toast(parsed.error, 'error')
    return
  }
  userBusy.value = true
  try {
    await api.put(`/config-center/admin/users/${encodeURIComponent(identity)}`, { config: parsed.value })
    markUserSaved(identity, userText.value)
    toast('用户配置已保存', 'success')
    await loadCenter(false)
  } catch (e) {
    toast(errorMessage(e, '保存失败'), 'error')
  } finally {
    userBusy.value = false
  }
}

function deleteUser(identity: string) {
  askConfirm(`删除用户配置：${userLabel(identity)}`, `确认删除 ${userLabel(identity)} 的专属配置？`, async () => {
    deleteBusy.value = identity
    try {
      await api.del(`/config-center/admin/users/${encodeURIComponent(identity)}`)
      toast('已删除用户配置', 'success')
      // Deleting the user currently open in the editor must not leave their
      // JSON in the form to be accidentally saved back.
      if (userIdentity.value.trim() === identity) clearUserForm()
      await loadCenter(false)
    } catch (e) {
      toast(errorMessage(e, '删除失败'), 'error')
    } finally {
      deleteBusy.value = ''
    }
  })
}

onMounted(() => loadCenter(false))
</script>

<template>
  <div class="stack" style="gap: 16px">
    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">企业配置中心</div>
          <div class="card-sub">本机是否充当企业配置中心，以及给纳管节点下发的配置中心地址</div>
        </div>
        <div v-if="centerMeta" class="small muted-2">
          {{ centerMeta.host_config_center ? '本机已开启配置中心' : '本机未开启配置中心' }}
          · 当前发布版本：{{ centerMeta.current_version ? '#' + centerMeta.current_version : '未发布' }}
        </div>
      </div>
      <div class="form-grid">
        <div class="field">
          <label class="row small" style="height: 38px">
            <input v-model="form.host_config_center" class="checkbox" type="checkbox" />
            本机充当企业配置中心（全局只应有一台开启）
          </label>
        </div>
        <div class="field">
          <label>配置中心对外地址</label>
          <input v-model="form.config_center_public_url" class="input mono" placeholder="例如 https://fleet.example.com:30000" />
        </div>
        <div class="field">
          <label>给纳管节点下发的配置中心地址</label>
          <input v-model="form.tenant_config_center_url" class="input mono" placeholder="留空则用上面的对外地址（仅本机开启配置中心时）" />
        </div>
      </div>
      <div class="small muted-2" style="margin-top: 10px">
        对外地址不能填 127.0.0.1：员工浏览器登录和节点拉配置都要能访问到。改地址后，已纳管节点会自动重写启动参数并重启。
      </div>
    </div>

    <SaveBar :dirty="dirty" :saving="busy" @save="save" />

    <div v-if="centerLoading && !centerLoaded" class="card">
      <div class="small muted-2">正在读取配置中心内容…</div>
    </div>

    <div v-else-if="!centerLoaded" class="card" style="border-color: rgba(255, 107, 107, 0.4)">
      <div class="row-between">
        <div class="row">
          <span>{{ centerLoadError || '配置中心内容没能加载出来' }}</span>
        </div>
        <button class="btn btn-sm" type="button" @click="loadCenter(false)">重试</button>
      </div>
    </div>

    <template v-else>
      <div class="card">
        <div class="card-header">
          <div>
            <div class="card-title">企业配置内容</div>
            <div class="card-sub">一个 JSON 对象，结构同 ClawBench 的 config.yaml；端口、密码等本机字段不能写在这里</div>
          </div>
          <div class="row">
            <span v-if="draftDirty" class="small" style="color: var(--amber)">草稿有未保存修改</span>
            <button class="btn btn-sm" type="button" :disabled="draftBusy || publishBusy || confirmBusy" @click="saveDraft">保存草稿</button>
            <button class="btn btn-sm btn-primary" type="button" :disabled="publishBusy || draftBusy || confirmBusy" @click="publish">
              {{ publishBusy ? '发布中…' : '发布新版本' }}
            </button>
          </div>
        </div>
        <textarea v-model="draftText" class="textarea mono" rows="14" spellcheck="false" />
        <div class="row" style="margin-top: 8px">
          <input v-model="note" class="input" placeholder="版本说明（可选）" />
          <span v-if="noteDirty" class="small" style="color: var(--amber)">说明有未保存修改</span>
        </div>
      </div>

      <div class="card">
        <div class="card-header">
          <div>
            <div class="card-title">企业登录（OIDC）</div>
            <div class="card-sub">只保存并下发参数，登录由公司外部 OIDC 服务完成；填写后点「写入草稿」再保存/发布</div>
          </div>
          <button class="btn btn-sm" type="button" @click="applyOIDCToDraft">写入草稿</button>
        </div>
        <div class="form-grid">
          <div class="field">
            <label class="row small" style="height: 38px">
              <input v-model="oidcForm.enabled" class="checkbox" type="checkbox" />
              启用企业登录
            </label>
          </div>
          <div class="field">
            <label class="row small" style="height: 38px">
              <input v-model="oidcForm.default" class="checkbox" type="checkbox" />
              登录页默认显示企业登录
            </label>
          </div>
          <div class="field">
            <label>OIDC 服务地址（issuer）</label>
            <input v-model="oidcForm.issuer" class="input mono" placeholder="https://login.corp.example" />
          </div>
          <div class="field">
            <label>应用 ID（client_id）</label>
            <input v-model="oidcForm.clientId" class="input mono" />
          </div>
          <div class="field">
            <label>应用密钥（client_secret）</label>
            <input v-model="oidcForm.clientSecret" class="input mono" type="password" autocomplete="new-password" />
          </div>
          <div class="field">
            <label>授权范围（scopes）</label>
            <input v-model="oidcForm.scopes" class="input mono" placeholder="openid profile email" />
          </div>
          <div class="field">
            <label>回调地址（redirect_url，可留空）</label>
            <input v-model="oidcForm.redirectUrl" class="input mono" placeholder="留空则由各节点按当前访问地址自动推导" />
          </div>
          <div class="field">
            <label>显示名 claim</label>
            <input v-model="oidcForm.claimDisplayName" class="input mono" placeholder="name" />
          </div>
          <div class="field">
            <label>邮箱 claim</label>
            <input v-model="oidcForm.claimEmail" class="input mono" placeholder="email" />
          </div>
          <div class="field">
            <label>部门 claim</label>
            <input v-model="oidcForm.claimDepartment" class="input mono" placeholder="department" />
          </div>
          <div class="field">
            <label>工号 claim</label>
            <input v-model="oidcForm.claimEmployeeId" class="input mono" placeholder="employee_id" />
          </div>
          <div class="field">
            <label>职位 claim</label>
            <input v-model="oidcForm.claimTitle" class="input mono" placeholder="title" />
          </div>
        </div>
        <div class="small muted-2" style="margin-top: 10px">
          多节点访问地址不同时建议把回调地址留空，由节点按员工当前访问的地址自动推导；只有单地址反向代理场景才填固定地址。
        </div>
      </div>

      <div class="card">
        <div class="card-header">
          <div>
            <div class="card-title">已发布版本</div>
            <div class="card-sub">回滚会以旧内容发布成一个新版本</div>
          </div>
        </div>
        <table v-if="versions.length" class="table">
          <thead>
            <tr><th>版本</th><th>时间</th><th>发布人</th><th>说明</th><th></th></tr>
          </thead>
          <tbody>
            <tr v-for="v in versions" :key="v.version">
              <td>#{{ v.version }}</td>
              <td>{{ v.published_at }}</td>
              <td>{{ v.published_by }}</td>
              <td>{{ v.note }}</td>
              <td>
                <button
                  class="btn btn-ghost btn-sm"
                  type="button"
                  :disabled="rollbackBusy !== null || confirmBusy"
                  @click="rollback(v.version)"
                >
                  {{ rollbackBusy === v.version ? '回滚中…' : '回滚到此版本' }}
                </button>
              </td>
            </tr>
          </tbody>
        </table>
        <div v-else class="small muted-2">还没有发布过配置</div>
      </div>

      <div class="card">
        <div class="card-header">
          <div>
            <div class="card-title">用户级配置</div>
            <div class="card-sub">登录后按用户身份下发，覆盖企业配置里的同名项；未单独配置的用户使用「默认」配置</div>
          </div>
          <div class="row">
            <span v-if="userDirty" class="small" style="color: var(--amber)">用户配置有未保存修改</span>
            <button class="btn btn-sm" type="button" @click="editDefaultUser">编辑默认配置</button>
            <button class="btn btn-sm btn-primary" type="button" :disabled="userBusy || confirmBusy" @click="saveUser">保存用户配置</button>
          </div>
        </div>
        <div class="form-grid">
          <div class="field">
            <label>用户标识（按 工号 → 用户名 → 邮箱 顺序匹配；默认配置填 default）</label>
            <input v-model="userIdentity" class="input mono" placeholder="例如 alice、10086 或 default" />
          </div>
        </div>
        <textarea v-model="userText" class="textarea mono" rows="6" spellcheck="false" style="margin-top: 8px" />
        <table v-if="users.length" class="table" style="margin-top: 12px">
          <thead>
            <tr><th>用户</th><th>更新时间</th><th></th></tr>
          </thead>
          <tbody>
            <tr v-for="u in users" :key="u.identity">
              <td>{{ userLabel(u.identity) }}</td>
              <td>{{ u.updated_at }}</td>
              <td class="row">
                <button class="btn btn-ghost btn-sm" type="button" @click="editUser(u)">编辑</button>
                <button
                  class="btn btn-ghost btn-sm"
                  type="button"
                  :disabled="deleteBusy === u.identity || confirmBusy"
                  @click="deleteUser(u.identity)"
                >
                  {{ deleteBusy === u.identity ? '删除中…' : '删除' }}
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>

    <Modal
      v-if="confirmState"
      :title="confirmState.title"
      :closable="!confirmBusy"
      @close="closeConfirm"
    >
      <p class="small" style="margin: 0">{{ confirmState.message }}</p>
      <template #footer>
        <button class="btn" type="button" :disabled="confirmBusy" @click="closeConfirm">取消</button>
        <button class="btn btn-primary" type="button" :disabled="confirmBusy" @click="runConfirm">
          {{ confirmBusy ? '处理中…' : '确认' }}
        </button>
      </template>
    </Modal>
  </div>
</template>
