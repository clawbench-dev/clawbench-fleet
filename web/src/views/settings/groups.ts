import { Archive, ArrowUpCircle, Cpu, Globe, ListChecks, Server } from 'lucide-vue-next'
import type { Component } from 'vue'
import type { Settings } from '../../types'

// GroupKey names one sub-menu entry of the settings page. The router, the
// sub-menu and the save logic all key off these strings.
export type GroupKey = 'resources' | 'backup' | 'upgrade' | 'access' | 'config' | 'config-center'

export interface GroupDef {
  key: GroupKey
  path: string
  label: string
  sub: string
  icon: Component
  // fields lists the settings fields the group's save button sends. null means
  // there is nothing to save: every control in that group takes effect on click.
  fields: (keyof Settings)[] | null
  // saved is the toast shown after a successful save; it says who is affected,
  // because "已保存" alone leaves the operator guessing about existing tenants.
  saved: string
}

export const groups: GroupDef[] = [
  {
    key: 'resources',
    path: '/settings/resources',
    label: '资源与配额',
    sub: '端口、UID 范围和新建租户的默认上限',
    icon: Cpu,
    fields: [
      'port_start',
      'port_end',
      'ports_per_tenant',
      'uid_start',
      'uid_end',
      'default_cpu_quota',
      'default_memory_max',
      'default_tasks_max',
      'default_disk_quota_gb',
      'disk_warn_gb',
    ],
    saved: '已保存，只影响新建租户；已有实例要点「应用到所有实例」',
  },
  {
    key: 'backup',
    path: '/settings/backup',
    label: '备份与保留',
    sub: '每天自动备份，以及回收站、审计和用量历史的清理周期',
    icon: Archive,
    fields: [
      'backup_enabled',
      'backup_hour',
      'backup_retention_days',
      'trash_retention_days',
      'audit_retention_days',
      'metrics_retention_days',
    ],
    saved: '已保存，下一次备份和清理按新设置执行',
  },
  {
    key: 'upgrade',
    path: '/settings/upgrade',
    label: '自动升级',
    sub: '定时从 npm 检查新版本，以及是否自动升级实例',
    icon: ArrowUpCircle,
    fields: ['npm_auto_enabled', 'npm_auto_weekly', 'npm_auto_hour', 'npm_auto_apply'],
    saved: '已保存，下一次定时检查按新设置执行',
  },
  {
    key: 'access',
    path: '/settings/access',
    label: '对外访问',
    sub: '员工拿到的地址、HTTPS 证书、SSH 登录和员工自助页',
    icon: Globe,
    fields: [
      'public_host',
      'allow_port_forward',
      'tls_enabled',
      'tls_cert_dir',
      'ssh_enabled',
      'guest_enabled',
      'guest_notice',
      'guest_help',
    ],
    saved: '已保存；地址和自助页立即生效，HTTPS 和端口转发要点「下发到所有实例」，SSH 开关只影响以后新建的租户',
  },
  {
    key: 'config',
    path: '/settings/config',
    label: '统一配置',
    sub: '写进每个实例 config.yaml 的配置项，员工改不动',
    icon: ListChecks,
    fields: null,
    saved: '已保存，还没下发到实例；点「下发到所有实例」才会写进实例',
  },
  {
    key: 'config-center',
    path: '/settings/config-center',
    label: '企业配置中心',
    sub: '企业统一配置的编辑与发布、按用户配置、节点同步地址',
    icon: Server,
    fields: ['host_config_center', 'config_center_public_url', 'tenant_config_center_url'],
    saved: '已保存；配置中心地址变化后会自动重写纳管节点的启动参数并重启',
  },
]

export function groupByKey(key: GroupKey): GroupDef {
  return groups.find((g) => g.key === key) || groups[0]
}
