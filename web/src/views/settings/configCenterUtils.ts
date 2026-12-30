export interface ParseResult {
  ok: boolean
  value: Record<string, unknown>
  error: string
}

export interface OIDCForm {
  enabled: boolean
  default: boolean
  issuer: string
  clientId: string
  clientSecret: string
  scopes: string
  redirectUrl: string
  claimDisplayName: string
  claimEmail: string
  claimDepartment: string
  claimEmployeeId: string
  claimTitle: string
}

function asObject(v: unknown): Record<string, unknown> {
  return v && typeof v === 'object' && !Array.isArray(v) ? { ...(v as Record<string, unknown>) } : {}
}

// mergeOIDCIntoDraft writes the OIDC form fields into auth.enterprise.* of the
// draft object without touching any other config section.
export function mergeOIDCIntoDraft(draft: Record<string, unknown>, form: OIDCForm): Record<string, unknown> {
  const out = JSON.parse(JSON.stringify(draft || {})) as Record<string, unknown>
  const auth = asObject(out.auth)
  const ent = asObject(auth.enterprise)
  const oidc = asObject(ent.oidc)
  ent.enabled = form.enabled
  ent.default = form.default
  ent.kind = 'oidc'
  oidc.issuer = form.issuer.trim()
  oidc.client_id = form.clientId.trim()
  oidc.client_secret = form.clientSecret.trim()
  oidc.scopes = form.scopes.trim()
  oidc.redirect_url = form.redirectUrl.trim()
  oidc.claim_display_name = form.claimDisplayName.trim()
  oidc.claim_email = form.claimEmail.trim()
  oidc.claim_department = form.claimDepartment.trim()
  oidc.claim_employee_id = form.claimEmployeeId.trim()
  oidc.claim_title = form.claimTitle.trim()
  ent.oidc = oidc
  auth.enterprise = ent
  out.auth = auth
  return out
}

export function oidcFormFromDraft(draft: Record<string, unknown>): OIDCForm {
  const auth = asObject(draft.auth)
  const ent = asObject(auth.enterprise)
  const oidc = asObject(ent.oidc)
  const str = (v: unknown) => (typeof v === 'string' ? v : '')
  return {
    enabled: ent.enabled === true,
    default: ent.default === true,
    issuer: str(oidc.issuer),
    clientId: str(oidc.client_id),
    clientSecret: str(oidc.client_secret),
    scopes: str(oidc.scopes),
    redirectUrl: str(oidc.redirect_url),
    claimDisplayName: str(oidc.claim_display_name),
    claimEmail: str(oidc.claim_email),
    claimDepartment: str(oidc.claim_department),
    claimEmployeeId: str(oidc.claim_employee_id),
    claimTitle: str(oidc.claim_title),
  }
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

// formatTime turns the RFC3339 timestamps the server returns into something
// readable in a narrow table cell; empty values show a dash.
export function formatTime(value: string | undefined | null): string {
  const s = String(value || '').trim()
  if (!s) return '—'
  return s.replace('T', ' ').replace(/Z$/, '')
}
