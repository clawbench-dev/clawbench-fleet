<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { LoaderCircle } from 'lucide-vue-next'
import Modal from '../../components/Modal.vue'
import type { GroupKey } from './groups'
import {
  clearJob,
  groupDirty,
  jobDone,
  jobItemBadge,
  jobItemLabel,
  jobProgress,
  jobRunning,
  jobSummary,
  jobs,
  saveGroup,
  startJob,
} from './state'

// JobDialog is the one progress dialog behind both push actions ("应用到所有
// 实例" for the default quota and "下发到所有实例" for the unified config).
// Both save first and then start the job, so the two buttons behave the same
// way instead of one of them relying on a reminder in the small print.
const props = defineProps<{ open: boolean; kind: 'quota' | 'config'; group: GroupKey }>()
const emit = defineEmits<{ close: [] }>()

const starting = ref(false)
const error = ref('')

const job = computed(() => jobs[props.kind])
const done = computed(() => jobDone(job.value))
const running = computed(() => jobRunning(job.value))
const progress = computed(() => jobProgress(job.value))
const summary = computed(() => jobSummary(job.value))
const verb = computed(() => (props.kind === 'quota' ? '应用' : '下发'))

// A finished job must not hijack the next open: the dialog would show the old
// progress screen and the operator could never start a second push.
watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) clearJob(props.kind)
  },
  { immediate: true },
)

async function confirm() {
  error.value = ''
  starting.value = true
  try {
    // A config push writes the unified config into every instance, so an edit
    // pending in that group has to be saved too — even when this dialog was
    // opened from another group. Saving is skipped when nothing changed, so
    // pressing the button twice does not write the same settings again.
    const toSave: GroupKey[] = [props.group]
    if (props.kind === 'config' && props.group !== 'config') toSave.push('config')
    for (const key of toSave) {
      if (!groupDirty(key)) continue
      const saveErr = await saveGroup(key, { quiet: true })
      if (saveErr) {
        error.value = saveErr
        return
      }
    }
    await startJob(props.kind)
  } catch (e) {
    error.value = e instanceof Error ? e.message : `${verb.value}失败`
  } finally {
    starting.value = false
  }
}
</script>

<template>
  <Modal v-if="props.open" :title="job ? `${verb}到所有实例` : `把这一组设置${verb}到所有实例`" wide @close="emit('close')">
    <template v-if="!job">
      <p class="muted small" style="margin-top: 0">
        平台会先保存这一组还没存的改动，再把它们推送给所有实例（回收站里的除外）。
      </p>
      <slot name="preview" />
      <slot name="bullets" />
      <div v-if="error" class="small" style="color: var(--red); margin-top: 10px">{{ error }}</div>
    </template>
    <template v-else>
      <div class="row-between" style="margin-bottom: 10px; flex-wrap: wrap; gap: 8px">
        <span class="small muted-2">
          {{ job.done }} / {{ job.total }}
          <span v-if="job.failed" style="color: var(--red)"> · 失败 {{ job.failed }}</span>
        </span>
        <span
          class="badge"
          :class="done ? (job.status === 'succeeded' ? 'badge-ok' : job.status === 'partial' ? 'badge-neutral' : 'badge-failed') : 'badge-neutral'"
        >
          {{ summary }}
        </span>
      </div>
      <div class="progress" style="margin-bottom: 14px"><span :style="{ width: progress + '%' }" /></div>
      <div v-if="!(job.items || []).length" class="muted small" style="padding: 12px 0">正在准备任务…</div>
      <div v-else class="table-wrap" style="max-height: 46vh; overflow: auto">
        <table class="table">
          <thead>
            <tr><th>实例</th><th>状态</th><th>说明</th></tr>
          </thead>
          <tbody>
            <tr v-for="item in job.items || []" :key="item.id">
              <td class="mono small">{{ item.name }}</td>
              <td><span class="badge" :class="jobItemBadge(item.status)">{{ jobItemLabel(item.status) }}</span></td>
              <td class="small" :style="item.error ? 'color: var(--red)' : ''">{{ item.error || '—' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-if="running" class="small muted-2" style="margin-top: 10px">
        可以关掉这个窗口，任务会在后台继续，完成后会提示。
      </div>
    </template>
    <template #footer>
      <template v-if="!job">
        <button class="btn" type="button" @click="emit('close')">取消</button>
        <button class="btn btn-primary" type="button" :disabled="starting" @click="confirm">
          <LoaderCircle v-if="starting" :size="14" class="spin" />
          {{ starting ? '保存并提交中…' : '确认' + verb }}
        </button>
      </template>
      <template v-else>
        <button v-if="running" class="btn" type="button" @click="emit('close')">后台继续，关闭</button>
        <button v-else class="btn btn-primary" type="button" @click="emit('close')">关闭</button>
      </template>
    </template>
  </Modal>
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
