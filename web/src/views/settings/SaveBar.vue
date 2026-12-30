<script setup lang="ts">
import { LoaderCircle, Save } from 'lucide-vue-next'

// SaveBar is the only thing that signals "this group has a save step". Groups
// that take effect on click render no SaveBar at all.
const props = defineProps<{ dirty: boolean; saving: boolean; label?: string }>()
const emit = defineEmits<{ save: [] }>()
</script>

<template>
  <div class="save-bar">
    <div class="save-bar-note">
      <span v-if="props.dirty" class="unsaved-dot" />
      <span class="small" :class="props.dirty ? 'unsaved-text' : 'muted-2'">
        {{ props.dirty ? (props.label || '这一组') + '有改过但还没保存' : '没有未保存的改动' }}
      </span>
    </div>
    <button class="btn" type="button" :disabled="props.saving || !props.dirty" @click="emit('save')">
      <LoaderCircle v-if="props.saving" :size="15" class="spin" />
      <Save v-else :size="15" />
      {{ props.saving ? '保存中…' : '保存' }}
    </button>
  </div>
</template>

<style scoped>
.save-bar {
  position: sticky;
  bottom: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-top: 16px;
  padding: 12px 16px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: rgba(17, 26, 44, 0.94);
  backdrop-filter: blur(8px);
}

.save-bar-note {
  display: flex;
  align-items: center;
  gap: 8px;
}

.unsaved-text {
  color: var(--amber);
}

.unsaved-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--amber);
  flex: 0 0 auto;
}

.spin {
  animation: spin 0.9s linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
</style>
