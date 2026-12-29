<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, watch, type Component } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { AlertTriangle } from 'lucide-vue-next'
import LoadingState from '../components/LoadingState.vue'
import { groups, type GroupKey } from './settings/groups'
import AccessGroup from './settings/AccessGroup.vue'
import BackupGroup from './settings/BackupGroup.vue'
import ConfigCenterGroup from './settings/ConfigCenterGroup.vue'
import ResourcesGroup from './settings/ResourcesGroup.vue'
import UpgradeGroup from './settings/UpgradeGroup.vue'
import {
  anyDirty,
  groupDirty,
  loadError,
  loadSettings,
  loading,
  loaded,
  resumeJobs,
  stopTimers,
} from './settings/state'

const route = useRoute()
const router = useRouter()

const active = computed<GroupKey>(() => {
  const raw = String(route.params.group || '')
  // The old "unified config" page is gone; its bookmarks land on the config
  // center instead of silently bouncing to the first group.
  if (raw === 'config') return 'config-center'
  const found = groups.find((g) => g.key === raw)
  return found ? found.key : groups[0].key
})

// A stale or unknown :group (an old bookmark) falls back to the first group;
// rewrite the address so the URL and the highlighted entry agree and a refresh
// keeps the same place.
watch(
  [active, () => route.params.group],
  () => {
    const raw = String(route.params.group || '')
    const g = groups.find((x) => x.key === active.value)
    if (g && raw !== g.key) router.replace(g.path)
  },
  { immediate: true },
)

const panels: Record<GroupKey, Component> = {
  resources: ResourcesGroup,
  backup: BackupGroup,
  upgrade: UpgradeGroup,
  access: AccessGroup,
  'config-center': ConfigCenterGroup,
}

const panel = computed(() => panels[active.value])
const activeGroup = computed(() => groups.find((g) => g.key === active.value))

// The browser's own "leave site?" prompt is the only thing that catches a
// refresh or a closed tab; in-page navigation keeps the edits because all
// groups share one copy of the form.
function onBeforeUnload(e: BeforeUnloadEvent) {
  if (!anyDirty()) return
  e.preventDefault()
  e.returnValue = ''
}

onMounted(() => {
  loadSettings()
  resumeJobs()
  window.addEventListener('beforeunload', onBeforeUnload)
})
onBeforeUnmount(() => {
  window.removeEventListener('beforeunload', onBeforeUnload)
  stopTimers()
})

// Switching groups is a route change, so scroll back to the top of the pane
// instead of keeping the previous group's scroll offset.
watch(active, () => window.scrollTo({ top: 0 }))
</script>

<template>
  <div class="settings-layout">
    <nav class="settings-nav">
      <router-link
        v-for="g in groups"
        :key="g.key"
        :to="g.path"
        class="settings-nav-item"
        :class="{ active: g.key === active }"
      >
        <component :is="g.icon" :size="16" />
        <span class="settings-nav-label">{{ g.label }}</span>
        <span v-if="groupDirty(g.key)" class="settings-nav-dot" title="这一组有未保存的改动" />
      </router-link>
    </nav>

    <div class="settings-pane">
      <div class="settings-pane-head">
        <div class="settings-pane-title">{{ activeGroup?.label }}</div>
        <div class="settings-pane-sub">{{ activeGroup?.sub }}</div>
      </div>

      <div v-if="loading && !loaded">
        <LoadingState text="正在读取平台设置（含服务器 SSH 状态和证书）…" />
      </div>

      <div v-else-if="!loaded" class="card" style="border-color: rgba(255,107,107,.4)">
        <div class="row-between">
          <div class="row"><AlertTriangle :size="18" color="var(--red)" /> {{ loadError || '设置没能加载出来' }}</div>
          <button class="btn btn-sm" type="button" @click="loadSettings">重试</button>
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
