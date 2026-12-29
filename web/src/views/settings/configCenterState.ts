import { computed, ref } from 'vue'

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

export const draftDirty = computed(() => draftText.value !== savedDraftText.value)
export const userDirty = computed(() => userText.value !== savedUserText.value || userIdentity.value !== savedUserIdentity.value)
export const noteDirty = computed(() => note.value !== savedNote.value)

export function configCenterDirty(): boolean {
  return draftDirty.value || userDirty.value || noteDirty.value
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

export function resetConfigCenterState() {
  draftText.value = '{}'
  savedDraftText.value = '{}'
  versions.value = []
  users.value = []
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
}
