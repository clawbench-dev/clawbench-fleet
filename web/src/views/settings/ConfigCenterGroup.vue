<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import SaveBar from './SaveBar.vue'
import { form, groupDirty, saveGroup, savingGroups } from './state'
import { api, errorMessage } from '../../api'
import { toast } from '../../stores/toast'

interface VersionRow {
  version: number
  published_at: string
  published_by: string
  note: string
}
interface UserRow {
  identity: string
  config: Record<string, unknown>
  updated_at: string
}

const dirty = computed(() => groupDirty('config-center'))
const busy = computed(() => savingGroups.value.includes('config-center'))

const draftText = ref('{}')
const versions = ref<VersionRow[]>([])
const users = ref<UserRow[]>([])
const note = ref('')
const publishBusy = ref(false)
const userIdentity = ref('')
const userText = ref('{}')
const userBusy = ref(false)

async function save() {
  const err = await saveGroup('config-center')
  if (err) toast(err, 'error')
}

async function loadCenter() {
  try {
    const draft = await api.get<{ config: Record<string, unknown> }>('/config-center/admin/draft')
    draftText.value = JSON.stringify(draft.config || {}, null, 2)
    const vs = await api.get<{ versions: VersionRow[] }>('/config-center/admin/versions')
    versions.value = vs.versions || []
    const us = await api.get<{ users: UserRow[] }>('/config-center/admin/users')
    users.value = us.users || []
  } catch (e) {
    toast(errorMessage(e, '读取配置中心失败'), 'error')
  }
}

function parseJSON(text: string): Record<string, unknown> | null {
  try {
    const v = JSON.parse(text || '{}')
    if (!v || typeof v !== 'object' || Array.isArray(v)) throw new Error('必须是一个对象')
    return v as Record<string, unknown>
  } catch (e) {
    toast('配置不是合法的 JSON 对象：' + errorMessage(e), 'error')
    return null
  }
}

async function saveDraft() {
  const cfg = parseJSON(draftText.value)
  if (!cfg) return
  try {
    await api.put('/config-center/admin/draft', { config: cfg })
    toast('草稿已保存', 'success')
  } catch (e) {
    toast(errorMessage(e, '保存草稿失败'), 'error')
  }
}

async function publish() {
  const cfg = parseJSON(draftText.value)
  if (!cfg) return
  publishBusy.value = true
  try {
    await api.post('/config-center/admin/publish', { config: cfg, note: note.value })
    toast('已发布新版本', 'success')
    note.value = ''
    await loadCenter()
  } catch (e) {
    toast(errorMessage(e, '发布失败'), 'error')
  } finally {
    publishBusy.value = false
  }
}

async function rollback(v: number) {
  try {
    await api.post(`/config-center/admin/versions/${v}/rollback`)
    toast(`已回滚到版本 ${v}`, 'success')
    await loadCenter()
  } catch (e) {
    toast(errorMessage(e, '回滚失败'), 'error')
  }
}

function editUser(u: UserRow) {
  userIdentity.value = u.identity
  userText.value = JSON.stringify(u.config || {}, null, 2)
}

async function saveUser() {
  const identity = userIdentity.value.trim()
  if (!identity) {
    toast('先填用户标识', 'error')
    return
  }
  const cfg = parseJSON(userText.value)
  if (!cfg) return
  userBusy.value = true
  try {
    await api.put(`/config-center/admin/users/${encodeURIComponent(identity)}`, { config: cfg })
    toast('用户配置已保存', 'success')
    await loadCenter()
  } catch (e) {
    toast(errorMessage(e, '保存失败'), 'error')
  } finally {
    userBusy.value = false
  }
}

async function deleteUser(identity: string) {
  try {
    await api.del(`/config-center/admin/users/${encodeURIComponent(identity)}`)
    toast('已删除用户配置', 'success')
    await loadCenter()
  } catch (e) {
    toast(errorMessage(e, '删除失败'), 'error')
  }
}

onMounted(loadCenter)
</script>

<template>
  <div class="stack" style="gap: 16px">
    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">企业配置中心</div>
          <div class="card-sub">本机是否充当企业配置中心，以及给纳管节点下发的配置中心地址</div>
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

    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">企业配置内容</div>
          <div class="card-sub">一个 JSON 对象，结构同 ClawBench 的 config.yaml；端口、密码等本机字段不能写在这里</div>
        </div>
        <div class="row">
          <button class="btn btn-sm" type="button" @click="saveDraft">保存草稿</button>
          <button class="btn btn-sm btn-primary" type="button" :disabled="publishBusy" @click="publish">
            {{ publishBusy ? '发布中…' : '发布新版本' }}
          </button>
        </div>
      </div>
      <textarea v-model="draftText" class="textarea mono" rows="14" spellcheck="false" />
      <div class="row" style="margin-top: 8px">
        <input v-model="note" class="input" placeholder="版本说明（可选）" />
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
            <td><button class="btn btn-ghost btn-sm" type="button" @click="rollback(v.version)">回滚到此版本</button></td>
          </tr>
        </tbody>
      </table>
      <div v-else class="small muted-2">还没有发布过配置</div>
    </div>

    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">用户级配置</div>
          <div class="card-sub">登录后按用户身份下发，覆盖企业配置里的同名项</div>
        </div>
        <button class="btn btn-sm btn-primary" type="button" :disabled="userBusy" @click="saveUser">保存用户配置</button>
      </div>
      <div class="form-grid">
        <div class="field">
          <label>用户标识（工号 / 用户名 / 邮箱）</label>
          <input v-model="userIdentity" class="input mono" placeholder="例如 alice 或 10086" />
        </div>
      </div>
      <textarea v-model="userText" class="textarea mono" rows="6" spellcheck="false" style="margin-top: 8px" />
      <table v-if="users.length" class="table" style="margin-top: 12px">
        <thead>
          <tr><th>用户</th><th>更新时间</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="u in users" :key="u.identity">
            <td>{{ u.identity }}</td>
            <td>{{ u.updated_at }}</td>
            <td class="row">
              <button class="btn btn-ghost btn-sm" type="button" @click="editUser(u)">编辑</button>
              <button class="btn btn-ghost btn-sm" type="button" @click="deleteUser(u.identity)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>
