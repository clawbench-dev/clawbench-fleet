<script setup lang="ts">
import { computed, ref } from 'vue'
import { LoaderCircle } from 'lucide-vue-next'
import JobDialog from './JobDialog.vue'
import SaveBar from './SaveBar.vue'
import { form, groupDirty, jobs, jobRunning, saveGroup, savingGroups } from './state'
import { toast } from '../../stores/toast'

const dirty = computed(() => groupDirty('resources'))
const busy = computed(() => savingGroups.value.includes('resources'))
const applyRunning = computed(() => jobRunning(jobs.quota))
const dialogOpen = ref(false)

async function save() {
  const err = await saveGroup('resources')
  if (err) toast(err, 'error')
}

function openApply() {
  dialogOpen.value = true
}
</script>

<template>
  <div class="stack" style="gap: 16px">
    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">端口与账号</div>
          <div class="card-sub">改了只影响新租户，已有租户保持原端口</div>
        </div>
      </div>
      <div class="form-grid">
        <div class="field"><label>端口范围开始</label><input v-model.number="form.port_start" class="input mono" type="number" /></div>
        <div class="field"><label>端口范围结束</label><input v-model.number="form.port_end" class="input mono" type="number" /></div>
        <div class="field"><label>每个租户预留端口数</label><input v-model.number="form.ports_per_tenant" class="input mono" type="number" min="1" max="10" /></div>
        <div class="field"><label>UID 范围开始</label><input v-model.number="form.uid_start" class="input mono" type="number" /></div>
        <div class="field"><label>UID 范围结束</label><input v-model.number="form.uid_end" class="input mono" type="number" /></div>
      </div>
    </div>

    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">默认资源上限</div>
          <div class="card-sub">新建租户时如果没单独填，就用这里的值</div>
        </div>
        <button class="btn btn-sm" type="button" :disabled="busy" @click="openApply">
          <LoaderCircle v-if="applyRunning" :size="14" class="spin" />
          {{ applyRunning ? `应用中 ${jobs.quota?.done}/${jobs.quota?.total}` : '应用到所有实例' }}
        </button>
      </div>
      <div class="form-grid">
        <div class="field"><label>CPU 上限</label><input v-model="form.default_cpu_quota" class="input mono" placeholder="200%" /></div>
        <div class="field"><label>内存上限</label><input v-model="form.default_memory_max" class="input mono" placeholder="4G" /></div>
        <div class="field"><label>进程数上限</label><input v-model.number="form.default_tasks_max" class="input mono" type="number" min="1" /></div>
        <div class="field">
          <label>新租户默认磁盘上限（GB，0=不限制）</label>
          <input v-model.number="form.default_disk_quota_gb" class="input mono" type="number" min="0" />
        </div>
        <div class="field">
          <label>磁盘提醒阈值（GB，0=关闭）</label>
          <input v-model.number="form.disk_warn_gb" class="input mono" type="number" min="0" />
        </div>
      </div>
      <div class="small muted-2" style="margin-top: 10px">
        保存后只影响新租户；要让已有实例也用上，点右上角「应用到所有实例」。
      </div>
    </div>

    <SaveBar :dirty="dirty" :saving="busy" @save="save" />

    <JobDialog :open="dialogOpen" kind="quota" group="resources" @close="dialogOpen = false">
      <template #preview>
        <div class="detail-grid" style="margin-bottom: 12px">
          <div class="detail-item"><span class="detail-label">CPU 上限</span><span class="detail-value mono">{{ form.default_cpu_quota }}</span></div>
          <div class="detail-item"><span class="detail-label">内存上限</span><span class="detail-value mono">{{ form.default_memory_max }}</span></div>
          <div class="detail-item"><span class="detail-label">进程数上限</span><span class="detail-value mono">{{ form.default_tasks_max }}</span></div>
        </div>
      </template>
      <template #bullets>
        <ul class="small muted" style="margin: 0; padding-left: 18px; line-height: 1.9">
          <li>已经单独设置过配额的实例也会被覆盖。</li>
          <li>运行中的实例会重启一次，短暂中断几秒。</li>
          <li>已停止或启动失败的实例只改配置，下次启动生效。</li>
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
