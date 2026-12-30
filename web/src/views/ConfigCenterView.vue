<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, watch, type Component } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { AlertTriangle } from 'lucide-vue-next'
import LoadingState from '../components/LoadingState.vue'
import ConfigPublishSection from './config-center/ConfigPublishSection.vue'
import ConfigUsersSection from './config-center/ConfigUsersSection.vue'
import ConfigInstancesSection from './config-center/ConfigInstancesSection.vue'
import ConfigSettingsSection from './config-center/ConfigSettingsSection.vue'
import {
  centerLoadError,
  centerLoaded,
  centerLoading,
  configCenterDirty,
  loadConfigCenter,
} from './settings/configCenterState'

type SectionKey = 'publish' | 'users' | 'instances' | 'settings'

const sections: { key: SectionKey; label: string; sub: string }[] = [
  { key: 'publish', label: '配置发布', sub: '编辑企业配置草稿、发布新版本、查看历史版本并回滚' },
  { key: 'users', label: '用户', sub: '只读展示企业目录同步来的用户资料，并维护按用户的专属配置' },
  { key: 'instances', label: '接入实例', sub: '向配置中心报到并发送心跳的实例，以及它们的在线状态和已同步配置版本' },
  { key: 'settings', label: '设置', sub: '本机是否充当配置中心、对外地址和给纳管节点下发的地址' },
]

const route = useRoute()
const router = useRouter()

const active = computed<SectionKey>(() => {
  const raw = String(route.params.section || '')
  const found = sections.find((s) => s.key === raw)
  return found ? found.key : sections[0].key
})

watch(
  [active, () => route.params.section],
  () => {
    const raw = String(route.params.section || '')
    if (raw !== active.value) router.replace(`/config-center/${active.value}`)
  },
  { immediate: true },
)

const panels: Record<SectionKey, Component> = {
  publish: ConfigPublishSection,
  users: ConfigUsersSection,
  instances: ConfigInstancesSection,
  settings: ConfigSettingsSection,
}

const panel = computed(() => panels[active.value])
const activeSection = computed(() => sections.find((s) => s.key === active.value) || sections[0])

function onBeforeUnload(e: BeforeUnloadEvent) {
  if (!configCenterDirty()) return
  e.preventDefault()
  e.returnValue = ''
}

onMounted(() => {
  loadConfigCenter(false)
  window.addEventListener('beforeunload', onBeforeUnload)
})
onBeforeUnmount(() => {
  window.removeEventListener('beforeunload', onBeforeUnload)
})
watch(active, () => window.scrollTo({ top: 0 }))
</script>

<template>
  <div class="config-center-view">
    <div class="pane-head">
      <div class="pane-title">{{ activeSection.label }}</div>
      <div class="pane-sub">{{ activeSection.sub }}</div>
    </div>

    <div v-if="centerLoading && !centerLoaded">
      <LoadingState text="正在读取配置中心内容…" />
    </div>

    <div v-else-if="!centerLoaded" class="card" style="border-color: rgba(255,107,107,.4)">
      <div class="row-between">
        <div class="row"><AlertTriangle :size="18" color="var(--red)" /> {{ centerLoadError || '配置中心内容没能加载出来' }}</div>
        <button class="btn btn-sm" type="button" @click="loadConfigCenter(false)">重试</button>
      </div>
    </div>

    <component :is="panel" v-else />
  </div>
</template>

<style scoped>
.config-center-view {
  max-width: 1180px;
}

.pane-head {
  margin-bottom: 14px;
}

.pane-title {
  font-size: 16px;
  font-weight: 650;
}

.pane-sub {
  font-size: 12px;
  color: var(--muted-2);
  margin-top: 3px;
}
</style>
