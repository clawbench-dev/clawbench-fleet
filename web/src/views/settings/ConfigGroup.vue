<script setup lang="ts">
import { computed, ref } from 'vue'
import { LoaderCircle } from 'lucide-vue-next'
import EmptyState from '../../components/EmptyState.vue'
import JobDialog from './JobDialog.vue'
import SaveBar from './SaveBar.vue'
import { groupDirty, jobs, jobRunning, saveGroup, savingGroups, tenantConfig } from './state'
import { toast } from '../../stores/toast'

const dirty = computed(() => groupDirty('config'))
const busy = computed(() => savingGroups.value.includes('config'))
const applyRunning = computed(() => jobRunning(jobs.config))
const dialogOpen = ref(false)

function addEntry() {
  tenantConfig.value.push({ key: '', value: '' })
}

function removeEntry(index: number) {
  tenantConfig.value.splice(index, 1)
}

async function save() {
  const err = await saveGroup('config')
  if (err) toast(err, 'error')
}
</script>

<template>
  <div class="stack" style="gap: 16px">
    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">统一配置下发</div>
          <div class="card-sub">这里填的配置项会覆盖实例里同名的设置，员工改不动</div>
        </div>
        <div class="row">
          <button class="btn btn-sm" type="button" @click="addEntry">添加一项</button>
          <button class="btn btn-sm btn-primary" type="button" :disabled="busy" @click="dialogOpen = true">
            <LoaderCircle v-if="applyRunning" :size="14" class="spin" />
            {{ applyRunning ? `下发中 ${jobs.config?.done}/${jobs.config?.total}` : '下发到所有实例' }}
          </button>
        </div>
      </div>
      <table v-if="tenantConfig.length" class="table">
        <thead>
          <tr>
            <th style="width: 45%">配置项</th>
            <th>值</th>
            <th style="width: 60px"></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(entry, i) in tenantConfig" :key="i">
            <td><input v-model="entry.key" class="input mono" placeholder="例如 chat.page_size" /></td>
            <td><input v-model="entry.value" class="input mono" placeholder="值" /></td>
            <td><button class="btn btn-ghost btn-sm" type="button" @click="removeEntry(i)">删除</button></td>
          </tr>
        </tbody>
      </table>
      <EmptyState v-else title="还没有配置项" hint="点「添加一项」试试，比如 chat.page_size = 50。">
        <div class="small muted-2">
          端口、监听地址、密码、证书目录由平台自己维护，不能在这里覆盖。保存只存平台这边，点「下发到所有实例」才会写进实例并重启它们。
        </div>
      </EmptyState>
    </div>

    <SaveBar :dirty="dirty" :saving="busy" @save="save" />

    <JobDialog :open="dialogOpen" kind="config" group="config" @close="dialogOpen = false">
      <template #preview>
        <div v-if="!tenantConfig.length" class="small muted-2" style="margin-bottom: 12px">
          现在还没有配置项，下发只会重写端口、证书目录这些平台自己的项。
        </div>
        <div v-else class="table-wrap" style="max-height: 30vh; overflow: auto; margin-bottom: 12px">
          <table class="table">
            <thead>
              <tr><th>配置项</th><th>值</th></tr>
            </thead>
            <tbody>
              <tr v-for="(entry, i) in tenantConfig" :key="i">
                <td class="mono small">{{ entry.key }}</td>
                <td class="mono small">{{ entry.value }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
      <template #bullets>
        <ul class="small muted" style="margin: 0; padding-left: 18px; line-height: 1.9">
          <li>运行中的实例会重启一次，短暂中断几秒。</li>
          <li>已停止或启动失败的实例只改配置文件，下次启动生效。</li>
          <li>正在创建或删除的实例会被跳过。</li>
        </ul>
      </template>
    </JobDialog>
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
