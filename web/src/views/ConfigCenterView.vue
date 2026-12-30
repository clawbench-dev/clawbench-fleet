<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, watch, type Component } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { AlertTriangle, Server, Settings2, SlidersHorizontal, Users } from 'lucide-vue-next'
import LoadingState from '../components/LoadingState.vue'
import ConfigPublishSection from './config-center/ConfigPublishSection.vue'
import ConfigUsersSection from './config-center/ConfigUsersSection.vue'
import ConfigInstancesSection from './config-center/ConfigInstancesSection.vue'
import ConfigSettingsSection from './config-center/ConfigSettingsSection.vue'
import {
  centerLoadError,
  centerLoaded,
  centerLoading,
  centerSettingsDirty,
  configCenterDirty,
  draftDirty,
  loadConfigCenter,
  noteDirty,
  userDirty,
} from './settings/configCenterState'

type SectionKey = 'publish' | 'users' | 'instances' | 'settings'

const sections: { key: SectionKey; label: string; sub: string; icon: Component }[] = [
  { key: 'publish', label: '配置发布', sub: '编辑企业配置草稿、发布新版本、查看历史版本并回滚', icon: SlidersHorizontal },
  { key: 'users', label: '用户', sub: '只读展示企业目录同步来的用户资料，并维护按用户的专属配置', icon: Users },
  { key: 'instances', label: '接入实例', sub: '向配置中心报到并发送心跳的实例，以及它们的在线状态和已同步配置版本', icon: Server },
  { key: 'settings', label: '设置', sub: '本机是否充当配置中心、对外地址和给纳管节点下发的地址', icon: Settings2 },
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

function sectionDirty(key: SectionKey): boolean {
  if (key === 'publish') return draftDirty.value || noteDirty.value
  if (key === 'users') return userDirty.value
  if (key === 'settings') return centerSettingsDirty.value
  return false
}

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
  <div class="settings-layout">
    <nav class="settings-nav">
      <router-link
        v-for="s in sections"
        :key="s.key"
        :to="`/config-center/${s.key}`"
        class="settings-nav-item"
        :class="{ active: s.key === active }"
      >
        <component :is="s.icon" :size="16" />
        <span class="settings-nav-label">{{ s.label }}</span>
        <span v-if="sectionDirty(s.key)" class="settings-nav-dot" title="这一页有未保存的改动" />
      </router-link>
    </nav>

    <div class="settings-pane">
      <div class="settings-pane-head">
        <div class="settings-pane-title">{{ activeSection.label }}</div>
        <div class="settings-pane-sub">{{ activeSection.sub }}</div>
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
  </div>
</template>

<style scoped>
.settings-layout {
  display: grid;
  grid-template-columns: 208px minmax(0, 1fr);
  gap: 20px;
  align-items: start;
  max-width: 1180px;
}

.settings-nav {
  position: sticky;
  top: 88px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 8px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: rgba(17, 26, 44, 0.6);
}

.settings-nav-item {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 9px 10px;
  border-radius: var(--radius-sm);
  color: var(--muted);
  font-size: 13px;
  font-weight: 500;
  transition: background 0.15s, color 0.15s;
}

.settings-nav-item:hover {
  background: rgba(255, 255, 255, 0.04);
  color: var(--text);
  text-decoration: none;
}

.settings-nav-item.active {
  background: var(--accent-soft);
  color: #cfe0ff;
}

.settings-nav-label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.settings-nav-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--amber);
  flex: 0 0 auto;
}

.settings-pane-head {
  margin-bottom: 14px;
}

.settings-pane-title {
  font-size: 16px;
  font-weight: 650;
}

.settings-pane-sub {
  font-size: 12px;
  color: var(--muted-2);
  margin-top: 3px;
}

@media (max-width: 900px) {
  .settings-layout {
    grid-template-columns: 1fr;
    gap: 14px;
  }

  .settings-nav {
    position: static;
    flex-direction: row;
    overflow-x: auto;
    padding: 6px;
  }

  .settings-nav-item {
    flex: 0 0 auto;
    white-space: nowrap;
  }
}
</style>
