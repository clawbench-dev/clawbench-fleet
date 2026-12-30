<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowUpCircle,
  KeyRound,
  LayoutDashboard,
  LoaderCircle,
  LogOut,
  Menu,
  Package,
  ScrollText,
  Server,
  ServerCog,
  Settings,
  Trash2,
  Upload,
} from 'lucide-vue-next'
import { api, errorMessage } from '../api'
import Modal from './Modal.vue'
import { auth, clearSession, logout } from '../stores/auth'
import { toast } from '../stores/toast'

const route = useRoute()
const router = useRouter()
const open = ref(false)

// Changing the admin password lives here next to the account it belongs to,
// not in the platform settings page: it is account security, not a platform
// knob, and it has no save button of its own.
const pwdOpen = ref(false)
const pwdSaving = ref(false)
const pwd = ref({ current_password: '', new_password: '', confirm: '' })

function openPwd() {
  pwd.value = { current_password: '', new_password: '', confirm: '' }
  pwdOpen.value = true
}

async function changePassword() {
  if (pwd.value.new_password !== pwd.value.confirm) {
    toast('两次输入的新密码不一致', 'error')
    return
  }
  pwdSaving.value = true
  try {
    await api.post('/auth/password', {
      current_password: pwd.value.current_password,
      new_password: pwd.value.new_password,
    })
    toast('密码已修改，请重新登录', 'success')
    pwdOpen.value = false
    clearSession()
    router.push('/login')
  } catch (e) {
    toast(errorMessage(e, '修改失败'), 'error')
  } finally {
    pwdSaving.value = false
  }
}

const nav = [
  { to: '/', label: '总览', icon: LayoutDashboard },
  { to: '/tenants', label: '实例管理', icon: Server },
  { to: '/import', label: '批量导入', icon: Upload },
  { to: '/market', label: '资源中心', icon: Package },
  { to: '/config-center', label: '企业配置中心', icon: ServerCog },
  { to: '/upgrades', label: '升级中心', icon: ArrowUpCircle },
  { to: '/trash', label: '回收站', icon: Trash2 },
  { to: '/audit', label: '审计日志', icon: ScrollText },
  { to: '/settings', label: '设置', icon: Settings },
]

const title = computed(() => (route.meta.title as string) || '')
const sub = computed(() => (route.meta.sub as string) || '')

watch(
  () => route.fullPath,
  () => (open.value = false),
)

async function doLogout() {
  await logout()
  router.push('/login')
}
</script>

<template>
  <div class="shell">
    <aside class="sidebar" :class="{ open }">
      <div class="brand">
        <div class="brand-mark"><Server :size="19" /></div>
        <div>
          <div class="brand-title">Clawbench Fleet</div>
          <div class="brand-sub">Instance Console</div>
        </div>
      </div>

      <nav class="nav">
        <router-link
          v-for="item in nav"
          :key="item.to"
          :to="item.to"
          class="nav-link"
          :class="{ active: item.to === '/' ? route.path === '/' : route.path.startsWith(item.to) }"
        >
          <component :is="item.icon" />
          <span>{{ item.label }}</span>
        </router-link>
      </nav>

      <div class="sidebar-footer">
        <div class="admin-chip">
          <div class="avatar">{{ (auth.admin?.username || 'A').slice(0, 1).toUpperCase() }}</div>
          <div style="min-width: 0">
            <div class="admin-name">{{ auth.admin?.username || 'admin' }}</div>
            <div class="admin-role">超级管理员</div>
          </div>
          <button class="btn btn-ghost btn-icon" type="button" title="修改密码" @click="openPwd">
            <KeyRound :size="15" />
          </button>
        </div>
        <button class="btn btn-ghost" style="width: 100%; margin-top: 6px" type="button" @click="doLogout">
          <LogOut />
          退出登录
        </button>
      </div>
    </aside>

    <Modal v-if="pwdOpen" title="修改管理员密码" @close="pwdOpen = false">
      <div class="stack">
        <div class="field"><label>当前密码</label><input v-model="pwd.current_password" class="input" type="password" autocomplete="current-password" /></div>
        <div class="field"><label>新密码</label><input v-model="pwd.new_password" class="input" type="password" autocomplete="new-password" /></div>
        <div class="field"><label>再输一次新密码</label><input v-model="pwd.confirm" class="input" type="password" autocomplete="new-password" /></div>
        <div class="small muted-2">改完要用新密码重新登录；密码只存在平台数据库里，用 bcrypt 哈希保存。</div>
      </div>
      <template #footer>
        <button class="btn" type="button" @click="pwdOpen = false">取消</button>
        <button class="btn btn-primary" type="button" :disabled="pwdSaving" @click="changePassword">
          <LoaderCircle v-if="pwdSaving" :size="14" class="spin" />
          {{ pwdSaving ? '修改中…' : '修改密码' }}
        </button>
      </template>
    </Modal>

    <div v-if="open" class="sidebar-scrim" @click="open = false" />

    <div class="main">
      <header class="topbar">
        <button class="btn btn-ghost btn-icon menu-btn" type="button" @click="open = !open">
          <Menu />
        </button>
        <div>
          <div class="topbar-title">{{ title }}</div>
          <div v-if="sub" class="topbar-sub">{{ sub }}</div>
        </div>
        <div class="topbar-spacer" />
        <div class="row small muted-2">
          <Server :size="14" />
          <span>管理控制台</span>
        </div>
      </header>

      <main class="content">
        <slot />
      </main>
    </div>
  </div>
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
