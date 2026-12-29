export interface ParseResult {
  ok: boolean
  value: Record<string, unknown>
  error: string
}

// parseJSONObject parses the textarea content as a JSON object and reports a
// message that names which form failed (draft vs per-user config).
export function parseJSONObject(text: string, label: string): ParseResult {
  try {
    const v = JSON.parse(text || '{}')
    if (!v || typeof v !== 'object' || Array.isArray(v)) {
      return { ok: false, value: {}, error: `${label}必须是一个 JSON 对象` }
    }
    return { ok: true, value: v as Record<string, unknown>, error: '' }
  } catch (e) {
    const detail = e instanceof Error ? e.message : String(e)
    return { ok: false, value: {}, error: `${label}不是合法的 JSON：${detail}` }
  }
}
