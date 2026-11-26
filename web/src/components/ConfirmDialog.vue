<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { LoaderCircle } from 'lucide-vue-next'
import Modal from './Modal.vue'

const props = defineProps<{
  open: boolean
  title: string
  message: string
  confirmText?: string
  danger?: boolean
  requireText?: string
  // busy：点了确认之后请求还没回来的那段。按钮变成「进行中…」并且不能再点第二下。
  busy?: boolean
  busyText?: string
}>()

const emit = defineEmits<{ confirm: []; cancel: [] }>()
const typed = ref('')

watch(
  () => props.open,
  (open) => {
    if (open) typed.value = ''
  },
)

const canConfirm = computed(() => {
  if (props.busy) return false
  if (!props.requireText) return true
  return typed.value.trim() === props.requireText
})
</script>

<template>
  <Modal v-if="open" :title="title" @close="emit('cancel')">
    <p class="muted" style="white-space: pre-wrap">{{ message }}</p>
    <slot />
    <div v-if="requireText" class="field" style="margin-top: 16px">
      <label>请输入 <span class="mono">{{ requireText }}</span> 以确认</label>
      <input v-model="typed" class="input" autocomplete="off" :disabled="busy" />
    </div>
    <template #footer>
      <button class="btn" type="button" :disabled="busy" @click="emit('cancel')">取消</button>
      <button
        class="btn"
        :class="danger ? 'btn-danger' : 'btn-primary'"
        type="button"
        :disabled="!canConfirm"
        @click="emit('confirm')"
      >
        <LoaderCircle v-if="busy" :size="14" class="spin" />
        {{ busy ? busyText || '处理中…' : confirmText || '确认' }}
      </button>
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
