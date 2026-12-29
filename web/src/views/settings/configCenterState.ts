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

// Module-level state: switching settings groups unmounts the panel, and the
// operator's unsaved draft / user-config edits must survive that (and count
// toward the leave-page warning, see anyDirty in state.ts).
export const draftText = ref('{}')
export const savedDraftText = ref('{}')
export const versions = ref<VersionRow[]>([])
export const users = ref<UserRow[]>([])
export const note = ref('')
export const userIdentity = ref('')
export const userText = ref('{}')
export const savedUserIdentity = ref('')
export const savedUserText = ref('{}')
export const centerLoaded = ref(false)
export const centerLoading = ref(true)
export const centerLoadError = ref('')

export const draftDirty = computed(() => draftText.value !== savedDraftText.value)
export const userDirty = computed(() => userText.value !== savedUserText.value || userIdentity.value !== savedUserIdentity.value)

export function configCenterDirty(): boolean {
  return draftDirty.value || userDirty.value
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
