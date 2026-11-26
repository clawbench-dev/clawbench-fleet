<script setup lang="ts">
import { LoaderCircle } from 'lucide-vue-next'

// BusyState 给「点一下要等好几秒」的区块用：图标会转，文字说明在等什么。
// LoadingState 占的是整页/整块的位置，这里不占位，直接显示在原有内容该出现的地方。
withDefaults(defineProps<{ text?: string }>(), { text: '正在处理…' })
</script>

<template>
  <div class="busy-state">
    <LoaderCircle :size="16" class="spin" />
    <span>{{ text }}</span>
  </div>
</template>

<style scoped>
.busy-state {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 12px;
  border-radius: 9px;
  background: rgba(91, 140, 255, 0.08);
  border: 1px solid rgba(91, 140, 255, 0.22);
  color: var(--accent);
  font-size: 12.5px;
}

.spin {
  animation: spin 0.9s linear infinite;
  flex: 0 0 auto;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
</style>
