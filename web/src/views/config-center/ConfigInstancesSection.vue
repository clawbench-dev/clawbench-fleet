<script setup lang="ts">
import { ref } from 'vue'
import Modal from '../../components/Modal.vue'
import { deleteInstance, instances, instancesError, instancesLoading, loadInstances } from '../settings/configCenterState'
import { formatTime } from '../settings/configCenterUtils'
import { toast } from '../../stores/toast'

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

function remove(id: string) {
  askConfirm('删除实例登记', `确认删除实例 ${id} 的登记？该实例下次心跳会自动重新注册，不影响它继续运行。`, async () => {
    deleteBusy.value = id
    try {
      const err = await deleteInstance(id)
      if (err) toast(err, 'error')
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
          <div class="card-title">实例列表</div>
          <div class="card-sub">每台实例每 30 秒向配置中心报到一次；超过 90 秒没有心跳显示为离线。这里不依赖机队纳管，任何指向本配置中心的实例都会出现</div>
        </div>
        <button class="btn btn-sm" type="button" :disabled="instancesLoading" @click="loadInstances">
          {{ instancesLoading ? '刷新中…' : '刷新' }}
        </button>
      </div>

      <div v-if="instancesError" class="row-between" style="margin-bottom: 10px">
        <span class="small" style="color: var(--red)">{{ instancesError }}</span>
        <button class="btn btn-sm" type="button" @click="loadInstances">重试</button>
      </div>

      <table v-if="instances.length" class="table">
        <thead>
          <tr>
            <th>状态</th><th>实例</th><th>程序版本</th><th>已同步配置</th><th>最后心跳</th><th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="inst in instances" :key="inst.instance_id">
            <td>
              <span class="badge" :class="inst.online ? 'badge-ok' : 'badge-failed'">
                {{ inst.online ? '在线' : '离线' }}
              </span>
            </td>
            <td>
              <div>{{ inst.name || inst.hostname || '—' }}</div>
              <div class="small muted-2 mono">{{ inst.hostname }} · {{ inst.instance_id }}</div>
            </td>
            <td>{{ inst.version || '—' }}</td>
            <td>{{ inst.applied_config_version ? '#' + inst.applied_config_version : '—' }}</td>
            <td :title="inst.first_seen_at ? '首次接入：' + formatTime(inst.first_seen_at) : ''">{{ formatTime(inst.last_seen_at) }}</td>
            <td>
              <button
                class="btn btn-ghost btn-sm"
                type="button"
                :disabled="deleteBusy === inst.instance_id || confirmBusy"
                @click="remove(inst.instance_id)"
              >
                {{ deleteBusy === inst.instance_id ? '删除中…' : '删除登记' }}
              </button>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-else class="small muted-2">还没有实例来报到。实例启动时带上配置中心地址后会自动出现在这里</div>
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
