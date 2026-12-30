import { computed, ref } from 'vue'
import { api, errorMessage } from '../../api'
import { toast } from '../../stores/toast'

export interface VersionRow {
  version: number
  published_at: string
  published_by: string
  note: string
}

export interface UserRow {
  identity: string
  config: Record<string, unknown>
  updated_at: string
}

export interface ProfileRow {
  identity: string
  username: string
  display_name: string
  email: string
  department: string
  employee_id: string
  title: string
  source: string
  verified_at: string
  updated_at: string
}

export interface InstanceRow {
  instance_id: string
  name: string
  hostname: string
  version: string
  applied_config_version: number
  first_seen_at: string
  last_seen_at: string
  online: boolean
  meta?: Record<string, unknown>
}

export interface ConfigCenterMeta {
  host_config_center: boolean
  config_center_public_url: string
  tenant_config_center_url: string
  effective_config_center_url: string
  current_version: number
}

// Module-level state: switching settings groups unmounts the panel, and the
// operator's unsaved draft / user-config edits must survive that (and count
// toward the leave-page warning, see anyDirty in state.ts). It is reset when
// the admin session ends so one admin's unsaved draft never leaks to the next.
export const draftText = ref('{}')
export const savedDraftText = ref('{}')
export const versions = ref<VersionRow[]>([])
export const users = ref<UserRow[]>([])
export const profiles = ref<ProfileRow[]>([])
export const instances = ref<InstanceRow[]>([])
export const note = ref('')
export const savedNote = ref('')
export const userIdentity = ref('')
export const userText = ref('{}')
export const savedUserIdentity = ref('')
export const savedUserText = ref('{}')
export const centerLoaded = ref(false)
export const centerLoading = ref(true)
export const centerLoadError = ref('')
export const centerMeta = ref<ConfigCenterMeta | null>(null)

export const instancesLoading = ref(false)
export const instancesError = ref('')

// Config-center settings live on the config center page, not in the platform
// settings groups anymore; keep their own dirty/save state.
export const centerHost = ref(false)
export const centerPublicURL = ref('')
export const centerTenantURL = ref('')
export const centerSavedHost = ref(false)
export const centerSavedPublicURL = ref('')
export const centerSavedTenantURL = ref('')
export const centerSaving = ref(false)

export const draftDirty = computed(() => draftText.value !== savedDraftText.value)
export const userDirty = computed(() => userText.value !== savedUserText.value || userIdentity.value !== savedUserIdentity.value)
export const noteDirty = computed(() => note.value !== savedNote.value)
export const centerSettingsDirty = computed(
  () =>
    centerHost.value !== centerSavedHost.value ||
    centerPublicURL.value !== centerSavedPublicURL.value ||
    centerTenantURL.value !== centerSavedTenantURL.value,
)

export function configCenterDirty(): boolean {
  return draftDirty.value || userDirty.value || noteDirty.value || centerSettingsDirty.value
}

export function setDraftText(text: string) {
  draftText.value = text
  savedDraftText.value = text
}

export function clearUserForm() {
  userIdentity.value = ''
  userText.value = '{}'
  savedUserIdentity.value = ''
  savedUserText.value = '{}'
}

export function markUserSaved(identity: string, text: string) {
  userIdentity.value = identity
  userText.value = text
  savedUserIdentity.value = identity
  savedUserText.value = text
}

function applyCenterMeta(meta: ConfigCenterMeta) {
  centerMeta.value = meta
  centerHost.value = meta.host_config_center
  centerPublicURL.value = meta.config_center_public_url || ''
  centerTenantURL.value = meta.tenant_config_center_url || ''
  centerSavedHost.value = meta.host_config_center
  centerSavedPublicURL.value = meta.config_center_public_url || ''
  centerSavedTenantURL.value = meta.tenant_config_center_url || ''
}

export async function loadInstances() {
  instancesLoading.value = true
  instancesError.value = ''
  try {
    const res = await api.get<{ instances: InstanceRow[] }>('/config-center/admin/instances')
    instances.value = res.instances || []
  } catch (e) {
    instancesError.value = errorMessage(e, '读取接入实例失败')
  } finally {
    instancesLoading.value = false
  }
}

export async function loadConfigCenter(forceDraft = false) {
  centerLoading.value = true
  centerLoadError.value = ''
  try {
    // The reads are independent: run them together so a slow one does not
    // serialize the page.
    const [draft, vs, us, ps, meta] = await Promise.all([
      api.get<{ config: Record<string, unknown> }>('/config-center/admin/draft'),
      api.get<{ versions: VersionRow[] }>('/config-center/admin/versions'),
      api.get<{ users: UserRow[] }>('/config-center/admin/users'),
      api.get<{ profiles: ProfileRow[] }>('/config-center/admin/profiles'),
      api.get<ConfigCenterMeta>('/config-center/admin/meta'),
    ])
    // Never overwrite an unsaved draft edit with the server's old copy.
    if (forceDraft || !draftDirty.value) {
      setDraftText(JSON.stringify(draft.config || {}, null, 2))
      if (forceDraft) {
        note.value = ''
        savedNote.value = ''
      }
    }
    versions.value = vs.versions || []
    users.value = us.users || []
    profiles.value = ps.profiles || []
    applyCenterMeta(meta)
    await loadInstances()
    centerLoaded.value = true
  } catch (e) {
    centerLoaded.value = false
    centerLoadError.value = errorMessage(e, '读取配置中心失败')
    toast(centerLoadError.value, 'error')
  } finally {
    centerLoading.value = false
  }
}

export async function saveCenterSettings(): Promise<string> {
  centerSaving.value = true
  try {
    const payload = {
      host_config_center: centerHost.value,
      config_center_public_url: centerPublicURL.value,
      tenant_config_center_url: centerTenantURL.value,
    }
    const res = await api.patch<{
      settings: { host_config_center: boolean; config_center_public_url: string; tenant_config_center_url: string }
    }>('/settings', payload)
    centerSavedHost.value = res.settings.host_config_center
    centerSavedPublicURL.value = res.settings.config_center_public_url || ''
    centerSavedTenantURL.value = res.settings.tenant_config_center_url || ''
    centerHost.value = centerSavedHost.value
    centerPublicURL.value = centerSavedPublicURL.value
    centerTenantURL.value = centerSavedTenantURL.value
    toast('已保存；配置中心地址变化后会自动重写纳管节点的启动参数并重启', 'success')
    return ''
  } catch (e) {
    return errorMessage(e, '保存失败')
  } finally {
    centerSaving.value = false
  }
}

export async function deleteInstance(id: string): Promise<string> {
  try {
    await api.del(`/config-center/admin/instances/${encodeURIComponent(id)}`)
    await loadInstances()
    toast('已删除登记，该实例下次心跳会重新注册', 'success')
    return ''
  } catch (e) {
    return errorMessage(e, '删除失败')
  }
}

export function resetConfigCenterState() {
  draftText.value = '{}'
  savedDraftText.value = '{}'
  versions.value = []
  users.value = []
  profiles.value = []
  instances.value = []
  note.value = ''
  savedNote.value = ''
  userIdentity.value = ''
  userText.value = '{}'
  savedUserIdentity.value = ''
  savedUserText.value = '{}'
  centerLoaded.value = false
  centerLoading.value = true
  centerLoadError.value = ''
  centerMeta.value = null
  instancesLoading.value = false
  instancesError.value = ''
  centerHost.value = false
  centerPublicURL.value = ''
  centerTenantURL.value = ''
  centerSavedHost.value = false
  centerSavedPublicURL.value = ''
  centerSavedTenantURL.value = ''
  centerSaving.value = false
}
