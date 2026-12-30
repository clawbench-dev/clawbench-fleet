import { describe, expect, it, beforeEach } from 'vitest'
import {
  centerHost,
  centerLoaded,
  centerSavedHost,
  centerSettingsDirty,
  configCenterDirty,
  draftText,
  markUserSaved,
  note,
  resetConfigCenterState,
  savedNote,
  setDraftText,
  userIdentity,
} from '../configCenterState'

describe('configCenterState', () => {
  beforeEach(() => {
    resetConfigCenterState()
  })

  it('tracks unsaved draft, user and note edits', () => {
    expect(configCenterDirty()).toBe(false)
    setDraftText('{"a":1}')
    expect(configCenterDirty()).toBe(false)

    draftText.value = '{"a":2}'
    expect(configCenterDirty()).toBe(true)
    setDraftText('{"a":2}')
    expect(configCenterDirty()).toBe(false)

    markUserSaved('alice', '{"b":1}')
    userIdentity.value = 'bob'
    expect(configCenterDirty()).toBe(true)
    resetConfigCenterState()
    expect(configCenterDirty()).toBe(false)

    note.value = 'release'
    expect(configCenterDirty()).toBe(true)
    savedNote.value = 'release'
    expect(configCenterDirty()).toBe(false)
  })

  it('tracks config-center settings edits separately', () => {
    expect(centerSettingsDirty.value).toBe(false)
    centerHost.value = true
    expect(centerSettingsDirty.value).toBe(true)
    expect(configCenterDirty()).toBe(true)
    centerSavedHost.value = true
    expect(centerSettingsDirty.value).toBe(false)
    resetConfigCenterState()
    expect(centerHost.value).toBe(false)
    expect(centerSettingsDirty.value).toBe(false)
  })

  it('reset clears session state for the next admin', () => {
    setDraftText('{"secret":"old admin draft"}')
    centerLoaded.value = true
    note.value = 'old note'
    resetConfigCenterState()
    expect(draftText.value).toBe('{}')
    expect(centerLoaded.value).toBe(false)
    expect(note.value).toBe('')
    expect(configCenterDirty()).toBe(false)
  })
})
