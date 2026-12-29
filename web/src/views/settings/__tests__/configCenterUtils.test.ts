import { describe, expect, it } from 'vitest'
import { parseJSONObject } from '../configCenterUtils'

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
