<script setup lang="ts">
import { onBeforeUnmount, onMounted } from 'vue'
import { X } from 'lucide-vue-next'

// closable：请求正在跑的时候把它关掉，用户就看不到结果了，所以允许暂时锁住关闭。
const props = withDefaults(defineProps<{ title: string; wide?: boolean; closable?: boolean }>(), {
  closable: true,
})
const emit = defineEmits<{ close: [] }>()

function onKey(e: KeyboardEvent) {
  if (e.key === 'Escape' && props.closable) emit('close')
}

onMounted(() => document.addEventListener('keydown', onKey))
onBeforeUnmount(() => document.removeEventListener('keydown', onKey))
</script>

<template>
  <Teleport to="body">
    <div class="modal-backdrop" @click.self="closable && emit('close')">
      <div class="modal" :class="{ wide }">
        <div class="modal-header">
          <div class="modal-title">{{ title }}</div>
          <button v-if="closable" class="modal-close" type="button" @click="emit('close')">
            <X :size="17" />
          </button>
        </div>
        <div class="modal-body">
          <slot />
        </div>
        <div v-if="$slots.footer" class="modal-footer">
          <slot name="footer" />
        </div>
      </div>
    </div>
  </Teleport>
</template>
