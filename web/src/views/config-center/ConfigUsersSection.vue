<script setup lang="ts">
import { ref } from 'vue'
import Modal from '../../components/Modal.vue'
import {
  clearUserForm,
  loadConfigCenter,
  markUserSaved,
  profiles,
  userDirty,
  userIdentity,
  userText,
  users,
  type UserRow,
} from '../settings/configCenterState'
import { formatTime, parseJSONObject } from '../settings/configCenterUtils'
import { api, errorMessage } from '../../api'
import { toast } from '../../stores/toast'

const userBusy = ref(false)
const deleteBusy = ref('')
const confirmState = ref<{ title: string; message: string; action: () => Promise<void> } | null>(null)
const confirmBusy = ref(false)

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
    await loadConfigCenter(false)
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
      await loadConfigCenter(false)
    } catch (e) {
      toast(errorMessage(e, '删除失败'), 'error')
    } finally {
      deleteBusy.value = ''
    }
  })
}
</script>

<template>
  <div class="stack" style="gap: 16px">
    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">用户资料</div>
          <div class="card-sub">企业登录成功后由实例自动上报，内容来自企业目录，这里只读展示</div>
        </div>
      </div>
      <table v-if="profiles.length" class="table">
        <thead>
          <tr>
            <th>用户标识</th><th>姓名</th><th>邮箱</th><th>部门</th><th>工号</th><th>职位</th><th>来源</th><th>最近登录</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="p in profiles" :key="p.identity">
            <td class="mono">{{ p.identity }}</td>
            <td>{{ p.display_name || '—' }}</td>
            <td>{{ p.email || '—' }}</td>
            <td>{{ p.department || '—' }}</td>
            <td>{{ p.employee_id || '—' }}</td>
            <td>{{ p.title || '—' }}</td>
            <td>{{ p.source || '—' }}</td>
            <td>{{ formatTime(p.verified_at || p.updated_at) }}</td>
          </tr>
        </tbody>
      </table>
      <div v-else class="small muted-2">还没有员工通过企业登录，暂时没有用户资料</div>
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
