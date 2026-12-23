<script setup lang="ts">
import { computed } from 'vue'
import SaveBar from './SaveBar.vue'
import { form, groupDirty, saveGroup, savingGroups } from './state'
import { toast } from '../../stores/toast'

const dirty = computed(() => groupDirty('backup'))
const busy = computed(() => savingGroups.value.includes('backup'))

async function save() {
  const err = await saveGroup('backup')
  if (err) toast(err, 'error')
}
</script>

<template>
  <div class="stack" style="gap: 16px">
    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">备份</div>
          <div class="card-sub">只备份数据库和配置，不备份项目代码</div>
        </div>
      </div>
      <div class="stack">
        <label class="row small">
          <input v-model="form.backup_enabled" class="checkbox" type="checkbox" />
          每天自动备份
        </label>
        <div class="form-grid">
          <div class="field"><label>备份时间（0-23 点）</label><input v-model.number="form.backup_hour" class="input mono" type="number" min="0" max="23" /></div>
          <div class="field"><label>保留天数</label><input v-model.number="form.backup_retention_days" class="input mono" type="number" min="1" /></div>
        </div>
      </div>
    </div>

    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">保留策略</div>
          <div class="card-sub">回收站、审计日志和用量历史的清理周期</div>
        </div>
      </div>
      <div class="form-grid">
        <div class="field"><label>回收站保留天数</label><input v-model.number="form.trash_retention_days" class="input mono" type="number" min="1" /></div>
        <div class="field"><label>审计保留天数</label><input v-model.number="form.audit_retention_days" class="input mono" type="number" min="1" /></div>
        <div class="field"><label>用量历史保留天数</label><input v-model.number="form.metrics_retention_days" class="input mono" type="number" min="1" max="90" /></div>
      </div>
    </div>

    <SaveBar :dirty="dirty" :saving="busy" @save="save" />
  </div>
</template>
