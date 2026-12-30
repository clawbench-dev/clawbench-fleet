import {
  ArrowUpCircle,
  LayoutDashboard,
  Package,
  ScrollText,
  Server,
  ServerCog,
  Settings,
  SlidersHorizontal,
  Trash2,
  Upload,
  Users,
} from 'lucide-vue-next'
import type { Component } from 'vue'

export type ModuleKey = 'instances' | 'config-center'

export interface NavItem {
  to: string
  label: string
  icon: Component
  exact?: boolean
}

export interface NavModule {
  key: ModuleKey
  label: string
  icon: Component
  to: string
  items: NavItem[]
}

// Top navigation switches the big module; the left sidebar shows that
// module's pages. Settings groups and config-center sections are the third
// level inside their page.
export const modules: NavModule[] = [
  {
    key: 'instances',
    label: '实例管理',
    icon: Server,
    to: '/',
    items: [
      { to: '/', label: '总览', icon: LayoutDashboard, exact: true },
      { to: '/tenants', label: '实例列表', icon: Users },
      { to: '/import', label: '批量导入', icon: Upload },
      { to: '/market', label: '资源中心', icon: Package },
      { to: '/upgrades', label: '升级中心', icon: ArrowUpCircle },
      { to: '/trash', label: '回收站', icon: Trash2 },
      { to: '/audit', label: '审计日志', icon: ScrollText },
      { to: '/settings', label: '设置', icon: Settings },
    ],
  },
  {
    key: 'config-center',
    label: '企业配置中心',
    icon: ServerCog,
    to: '/config-center/publish',
    items: [
      { to: '/config-center/publish', label: '配置发布', icon: SlidersHorizontal },
      { to: '/config-center/users', label: '用户', icon: Users },
      { to: '/config-center/instances', label: '接入实例', icon: Server },
      { to: '/config-center/settings', label: '设置', icon: Settings },
    ],
  },
]

export function moduleOf(path: string): NavModule {
  return path.startsWith('/config-center') ? modules[1] : modules[0]
}

export function navItemActive(item: NavItem, path: string): boolean {
  if (item.exact) return path === item.to
  return path === item.to || path.startsWith(item.to + '/')
}
