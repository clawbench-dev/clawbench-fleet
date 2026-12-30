<script setup lang="ts">
import { computed } from 'vue'
import SaveBar from './SaveBar.vue'
import { form, groupDirty, saveGroup, savingGroups } from './state'
import { toast } from '../../stores/toast'

const dirty = computed(() => groupDirty('upgrade'))
const busy = computed(() => savingGroups.value.includes('upgrade'))

// npmAutoFrequency folds the two backend fields ("weekly yes/no" plus an hour)
// into one dropdown, so the operator does not meet a second checkbox that only
// matters when the first one is on.
const npmAutoFrequency = computed({
  get: () => (form.value.npm_auto_weekly ? 'weekly' : 'daily'),
  set: (v: string) => {
    form.value.npm_auto_weekly = v === 'weekly'
  },
})

// npmAutoOn drives the frequency/time inputs: either switch makes the schedule
// run, because an automatic upgrade has to download the release first.
const npmAutoOn = computed(() => !!form.value.npm_auto_enabled || !!form.value.npm_auto_apply)

async function save() {
  const err = await saveGroup('upgrade')
  if (err) toast(err, 'error')
}
</script>

<template>
  <div class="stack" style="gap: 16px">
    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">自动升级</div>
          <div class="card-sub">定时从 npm 拉新版本；开自动升级才会动实例</div>
        </div>
      </div>
      <div class="stack">
        <label class="row small">
          <input v-model="form.npm_auto_enabled" class="checkbox" type="checkbox" />
          定时从 npm 检查并下载新版本
        </label>
        <label class="row small">
          <input v-model="form.npm_auto_apply" class="checkbox" type="checkbox" />
          下载完自动升级：先试点一个实例，通过后升级全部，失败只标错不回退
        </label>
        <div class="form-grid">
          <div class="field">
            <label>检查频率</label>
            <select v-model="npmAutoFrequency" class="select" :disabled="!npmAutoOn">
              <option value="daily">每天</option>
              <option value="weekly">每周一次（周日）</option>
            </select>
          </div>
          <div class="field">
            <label>检查时间（0-23 点）</label>
            <input v-model.number="form.npm_auto_hour" class="input mono" type="number" min="0" max="23" :disabled="!npmAutoOn" />
          </div>
        </div>
        <div class="small muted-2">
          <template v-if="form.npm_auto_apply">
            升级前会先升级一个运行中的实例做试点，健康检查通过后再升级其余实例；试点或批量任一步失败都只标错、不回退，并记住这个版本不再自动重试。
          </template>
          <template v-else>
            下载好的版本会出现在「升级中心」，试点和批量升级仍然要你自己点。
          </template>
        </div>
      </div>
    </div>

    <SaveBar :dirty="dirty" :saving="busy" @save="save" />
  </div>
</template>
