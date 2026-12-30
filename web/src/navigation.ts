import {
  ArrowUpCircle,
  LayoutDashboard,
  Package,
  Plug,
  Puzzle,
  ScrollText,
  Server,
  ServerCog,
  Settings,
  SlidersHorizontal,
  Trash2,
  Upload,
  Users,
  Workflow,
} from 'lucide-vue-next'
import type { Component } from 'vue'

export type ModuleKey = 'instances' | 'config-center' | 'market-center'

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
  {
    key: 'market-center',
    label: '应用中心',
    icon: Package,
    to: '/market-center/apps',
    items: [
      { to: '/market-center/apps', label: '应用市场', icon: Package },
      { to: '/market-center/skills', label: 'Skill 市场', icon: Puzzle },
      { to: '/market-center/mcp', label: 'MCP 市场', icon: Plug },
      { to: '/market-center/workflows', label: '工作流市场', icon: Workflow },
    ],
  },
]

export function moduleOf(path: string): NavModule {
  if (path.startsWith('/config-center')) return modules[1]
  if (path.startsWith('/market-center')) return modules[2]
  return modules[0]
}

export function navItemActive(item: NavItem, path: string): boolean {
  if (item.exact) return path === item.to
  return path === item.to || path.startsWith(item.to + '/')
}
