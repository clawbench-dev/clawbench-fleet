import { describe, expect, it } from 'vitest'
import { mergeOIDCIntoDraft, oidcFormFromDraft, parseJSONObject } from '../configCenterUtils'

describe('parseJSONObject', () => {
  it('accepts a JSON object', () => {
    const res = parseJSONObject('{"chat":{"page_size":40}}', '企业配置')
    expect(res.ok).toBe(true)
    expect(res.value).toEqual({ chat: { page_size: 40 } })
  })

  it('treats empty text as an empty object', () => {
    const res = parseJSONObject('', '企业配置')
    expect(res.ok).toBe(true)
    expect(res.value).toEqual({})
  })

  it('names the failing form when the value is not an object', () => {
    const res = parseJSONObject('[1,2]', '用户配置')
    expect(res.ok).toBe(false)
    expect(res.error).toContain('用户配置')
    expect(res.error).toContain('JSON 对象')
  })

  it('names the failing form on invalid JSON', () => {
    const res = parseJSONObject('{bad', '企业配置')
    expect(res.ok).toBe(false)
    expect(res.error).toContain('企业配置')
    expect(res.error).toContain('JSON')
  })
})

describe('OIDC form merge', () => {
  const form = {
    enabled: true,
    default: true,
    issuer: ' https://idp.example.com ',
    clientId: 'client',
    clientSecret: 'secret',
    scopes: 'openid profile',
    redirectUrl: '',
    claimDisplayName: 'name',
    claimEmail: 'email',
    claimDepartment: 'department',
    claimEmployeeId: 'employee_id',
    claimTitle: 'title',
  }

  it('writes auth.enterprise fields and keeps other config sections', () => {
    const merged = mergeOIDCIntoDraft({ chat: { page_size: 40 }, auth: { enterprise: { ldap: { url: 'ldaps://ad' } } } }, form)
    expect(merged.chat).toEqual({ page_size: 40 })
    const ent = (merged.auth as Record<string, unknown>).enterprise as Record<string, unknown>
    expect(ent.enabled).toBe(true)
    expect(ent.default).toBe(true)
    expect(ent.kind).toBe('oidc')
    expect(ent.ldap).toEqual({ url: 'ldaps://ad' })
    const oidc = ent.oidc as Record<string, unknown>
    expect(oidc.issuer).toBe('https://idp.example.com')
    expect(oidc.client_id).toBe('client')
    expect(oidc.client_secret).toBe('secret')
    expect(oidc.redirect_url).toBe('')
  })

  it('reads the form back from a draft', () => {
    const merged = mergeOIDCIntoDraft({}, form)
    const back = oidcFormFromDraft(merged)
    expect(back).toEqual({ ...form, issuer: 'https://idp.example.com' })
  })
})
