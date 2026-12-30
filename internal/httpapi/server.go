package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"clawbench-fleet/internal/config"
	"clawbench-fleet/internal/configcenter"
	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/fleet"
	"clawbench-fleet/internal/store"
	"clawbench-fleet/internal/version"
)

type Server struct {
	svc     *fleet.Service
	cfg     config.Config
	cc      *configcenter.Service
	mux     *http.ServeMux
	limiter *loginLimiter
	reports *slidingLimiter
}

type ctxKey string

const adminKey ctxKey = "admin"

func New(svc *fleet.Service, cfg config.Config) *Server {
	s := &Server{
		svc:     svc,
		cfg:     cfg,
		cc:      configcenter.New(svc.Store),
		mux:     http.NewServeMux(),
		limiter: newLoginLimiter(),
		reports: newSlidingLimiter(10, time.Hour),
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.withRecover(s.withHeaders(s.mux))
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("POST /api/auth/login", s.sameOrigin(s.handleLogin))
	s.mux.HandleFunc("POST /api/auth/logout", s.sameOrigin(s.handleLogout))
	s.mux.HandleFunc("GET /api/auth/me", s.protected(s.handleMe))
	s.mux.HandleFunc("POST /api/auth/password", s.protected(s.handleChangePassword))

	s.mux.HandleFunc("GET /api/overview", s.protected(s.handleOverview))

	s.mux.HandleFunc("GET /api/public/instances", s.handleGuestPage)
	s.mux.HandleFunc("POST /api/public/reports", s.handleGuestReport)
	s.mux.HandleFunc("GET /api/reports", s.protected(s.handleListReports))
	s.mux.HandleFunc("POST /api/reports/{id}/resolve", s.protected(s.handleResolveReport))

	s.mux.HandleFunc("GET /api/tenants", s.protected(s.handleListTenants))
	s.mux.HandleFunc("GET /api/tenants/scan", s.protected(s.handleScanTenants))
	s.mux.HandleFunc("POST /api/tenants/adopt", s.protected(s.handleAdoptTenants))
	s.mux.HandleFunc("POST /api/tenants", s.protected(s.handleCreateTenant))
	s.mux.HandleFunc("POST /api/tenants/bulk", s.protected(s.handleBulk))
	s.mux.HandleFunc("POST /api/tenants/import/preview", s.protected(s.handleImportPreview))
	s.mux.HandleFunc("POST /api/tenants/import", s.protected(s.handleImport))
	s.mux.HandleFunc("GET /api/tenants/{id}", s.protected(s.handleGetTenant))
	s.mux.HandleFunc("PATCH /api/tenants/{id}", s.protected(s.handleUpdateTenant))
	s.mux.HandleFunc("GET /api/tenants/{id}/processes", s.protected(s.handleTenantProcesses))
	s.mux.HandleFunc("DELETE /api/tenants/{id}", s.protected(s.handleDeleteTenant))
	s.mux.HandleFunc("POST /api/tenants/{id}/start", s.protected(s.handleStart))
	s.mux.HandleFunc("POST /api/tenants/{id}/stop", s.protected(s.handleStop))
	s.mux.HandleFunc("POST /api/tenants/{id}/restart", s.protected(s.handleRestart))
	s.mux.HandleFunc("POST /api/tenants/{id}/upgrade", s.protected(s.handleTenantUpgrade))
	s.mux.HandleFunc("POST /api/tenants/{id}/reset-password", s.protected(s.handleResetPassword))
	s.mux.HandleFunc("POST /api/tenants/{id}/ssh", s.protected(s.handleTenantSSH))
	s.mux.HandleFunc("POST /api/tenants/{id}/sudo", s.protected(s.handleTenantSudo))
	s.mux.HandleFunc("GET /api/ssh/status", s.protected(s.handleSSHStatus))
	s.mux.HandleFunc("GET /api/tenants/{id}/metrics/history", s.protected(s.handleMetricHistory))
	s.mux.HandleFunc("POST /api/tenants/{id}/repair", s.protected(s.handleRepair))
	s.mux.HandleFunc("GET /api/tenants/{id}/logs", s.protected(s.handleLogs))
	s.mux.HandleFunc("GET /api/tenants/{id}/metrics", s.protected(s.handleMetrics))
	s.mux.HandleFunc("POST /api/tenants/{id}/disk/refresh", s.protected(s.handleRefreshDisk))
	s.mux.HandleFunc("GET /api/tenants/{id}/backups", s.protected(s.handleListBackups))
	s.mux.HandleFunc("POST /api/tenants/{id}/backups", s.protected(s.handleCreateBackup))
	s.mux.HandleFunc("POST /api/tenants/{id}/backups/{backupID}/restore", s.protected(s.handleRestoreBackup))
	s.mux.HandleFunc("DELETE /api/tenants/{id}/backups/{backupID}", s.protected(s.handleDeleteBackup))
	s.mux.HandleFunc("GET /api/backups/{id}/download", s.protected(s.handleDownloadBackup))

	s.mux.HandleFunc("GET /api/trash", s.protected(s.handleListTrash))
	s.mux.HandleFunc("POST /api/trash/{id}/restore", s.protected(s.handleRestoreTrash))
	s.mux.HandleFunc("DELETE /api/trash/{id}", s.protected(s.handlePurgeTrash))

	s.mux.HandleFunc("GET /api/upgrades", s.protected(s.handleListUpgrades))
	s.mux.HandleFunc("GET /api/upgrades/npm", s.protected(s.handleNpmVersions))
	s.mux.HandleFunc("POST /api/upgrades/npm/{version}/install", s.protected(s.handleNpmInstall))
	s.mux.HandleFunc("POST /api/upgrades/upload", s.protected(s.handleUploadVersion))
	s.mux.HandleFunc("POST /api/upgrades/{version}/pilot", s.protected(s.handlePilot))
	s.mux.HandleFunc("POST /api/upgrades/{version}/apply", s.protected(s.handleApplyUpgrade))
	s.mux.HandleFunc("GET /api/upgrades/self", s.protected(s.handleSelfInfo))
	s.mux.HandleFunc("POST /api/upgrades/self", s.protected(s.handleSelfUpgrade))
	s.mux.HandleFunc("POST /api/upgrades/self/adopt", s.protected(s.handleSelfAdopt))
	s.mux.HandleFunc("GET /api/upgrades/self/npm", s.protected(s.handleSelfNpmVersions))
	s.mux.HandleFunc("POST /api/upgrades/self/npm/{version}/upgrade", s.protected(s.handleSelfNpmUpgrade))

	s.mux.HandleFunc("GET /api/jobs/{id}", s.protected(s.handleJob))
	s.mux.HandleFunc("GET /api/jobs/{id}/artifacts/{name}", s.protected(s.handleJobArtifact))

	s.mux.HandleFunc("GET /api/audit", s.protected(s.handleAudit))
	s.mux.HandleFunc("GET /api/settings", s.protected(s.handleGetSettings))
	s.mux.HandleFunc("PATCH /api/settings", s.protected(s.handleUpdateSettings))
	s.mux.HandleFunc("POST /api/settings/apply-quota", s.protected(s.handleApplyDefaultQuota))
	s.mux.HandleFunc("POST /api/settings/apply-config", s.protected(s.handleApplyConfig))
	s.mux.HandleFunc("PUT /api/settings/tenant-config", s.protected(s.handleUpdateTenantConfig))
	s.mux.HandleFunc("GET /api/settings/cert", s.protected(s.handleCertInfo))
	s.mux.HandleFunc("POST /api/settings/cert/regenerate", s.protected(s.handleRegenerateCert))
	s.mux.HandleFunc("POST /api/tenants/{id}/apply-config", s.protected(s.handleApplyTenantConfig))
	s.mux.HandleFunc("POST /api/tenants/{id}/account/preview", s.protected(s.handleTenantAccountPreview))
	s.mux.HandleFunc("POST /api/tenants/{id}/account", s.protected(s.handleTenantAccountSwitch))
	s.mux.HandleFunc("POST /api/settings/apply-config-center", s.protected(s.handleApplyConfigCenter))

	// Enterprise config center: public pull endpoints (no admin session, same
	// trust model as the market endpoints) and admin management endpoints.
	s.mux.HandleFunc("GET /api/config-center/bootstrap", s.handleConfigCenterBootstrap)
	s.mux.HandleFunc("GET /api/config-center/users/{identity}/config", s.handleConfigCenterUserConfig)
	s.mux.HandleFunc("GET /api/config-center/users/{identity}/profile", s.handleConfigCenterGetProfile)
	s.mux.HandleFunc("POST /api/config-center/users/{identity}/profile", s.handleConfigCenterReportProfile)
	s.mux.HandleFunc("POST /api/config-center/instances/register", s.handleConfigCenterRegister)
	s.mux.HandleFunc("POST /api/config-center/instances/heartbeat", s.handleConfigCenterHeartbeat)
	s.mux.HandleFunc("GET /api/config-center/admin/profiles", s.protected(s.handleConfigCenterProfiles))
	s.mux.HandleFunc("GET /api/config-center/admin/instances", s.protected(s.handleConfigCenterInstances))
	s.mux.HandleFunc("DELETE /api/config-center/admin/instances/{instance_id}", s.protected(s.handleConfigCenterDeleteInstance))
	s.mux.HandleFunc("GET /api/config-center/admin/meta", s.protected(s.handleConfigCenterMeta))
	s.mux.HandleFunc("GET /api/config-center/admin/draft", s.protected(s.handleConfigCenterDraft))
	s.mux.HandleFunc("PUT /api/config-center/admin/draft", s.protected(s.handleConfigCenterSaveDraft))
	s.mux.HandleFunc("POST /api/config-center/admin/publish", s.protected(s.handleConfigCenterPublish))
	s.mux.HandleFunc("GET /api/config-center/admin/versions", s.protected(s.handleConfigCenterVersions))
	s.mux.HandleFunc("POST /api/config-center/admin/versions/{version}/rollback", s.protected(s.handleConfigCenterRollback))
	s.mux.HandleFunc("GET /api/config-center/admin/users", s.protected(s.handleConfigCenterUsers))
	s.mux.HandleFunc("GET /api/config-center/admin/users/{identity}", s.protected(s.handleConfigCenterGetUser))
	s.mux.HandleFunc("PUT /api/config-center/admin/users/{identity}", s.protected(s.handleConfigCenterPutUser))
	s.mux.HandleFunc("DELETE /api/config-center/admin/users/{identity}", s.protected(s.handleConfigCenterDeleteUser))

	// Resource center (admin): hosted apps, skills and MCP definitions.
	s.mux.HandleFunc("GET /api/market/items", s.protected(s.handleMarketList))
	s.mux.HandleFunc("GET /api/market/item", s.protected(s.handleMarketItem))
	s.mux.HandleFunc("POST /api/market/upload", s.protected(s.handleMarketUpload))
	s.mux.HandleFunc("POST /api/market/upload-batch", s.protected(s.handleMarketUploadBatch))
	s.mux.HandleFunc("POST /api/market/mcp", s.protected(s.handleMarketMCP))
	s.mux.HandleFunc("DELETE /api/market/item", s.protected(s.handleMarketDelete))
	s.mux.HandleFunc("GET /api/market/item/download", s.protected(s.handleMarketDownload))
	s.mux.HandleFunc("GET /api/market/info", s.protected(s.handleMarketInfo))

	// Read-only market endpoints consumed by tenant instances. They live
	// outside /api so they are reachable without an admin session.
	s.mux.HandleFunc("GET /market/apps/index.json", s.marketPublic(s.handlePublicAppsIndex))
	s.mux.HandleFunc("GET /market/apps/packages/{id}/{version}", s.marketPublic(s.handlePublicPackage(domain.MarketKindApps)))
	s.mux.HandleFunc("GET /market/skills/index.json", s.marketPublic(s.handlePublicSkillsIndex))
	s.mux.HandleFunc("GET /market/skills/packages/{id}/{version}", s.marketPublic(s.handlePublicPackage(domain.MarketKindSkills)))
	s.mux.HandleFunc("GET /market/workflows/index.json", s.marketPublic(s.handlePublicWorkflowsIndex))
	s.mux.HandleFunc("GET /market/workflows/packages/{id}/{version}", s.marketPublic(s.handlePublicPackage(domain.MarketKindWorkflows)))
	s.mux.HandleFunc("GET /market/mcp/v0.1/servers", s.marketPublic(s.handlePublicMCPServers))
	s.mux.HandleFunc("GET /market/mcp/v0.1/servers/{name}/versions/latest", s.marketPublic(s.handlePublicMCPServerDetail))

	s.mux.HandleFunc("/", s.serveStatic)
}

// sameOrigin rejects state-changing requests whose Origin header names another
// origin. Browsers always send Origin on cross-site writes, so this blocks a
// malicious page from driving a logged-in admin's browser. The scheme, host
// and effective port must all match the request's origin; reverse-proxy
// deployments set X-Forwarded-Proto so the expected scheme stays HTTPS.
func (s *Server) sameOrigin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !sameOrigin(r) {
			writeErr(w, http.StatusForbidden, "bad_origin", "请求来源不合法")
			return
		}
		next(w, r)
	}
}

func (s *Server) protected(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			writeErr(w, http.StatusForbidden, "bad_origin", "请求来源不合法")
			return
		}
		cookie, err := r.Cookie(fleet.SessionCookie)
		if err != nil || cookie.Value == "" {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "请先登录")
			return
		}
		admin, err := s.svc.Authenticate(cookie.Value)
		if err != nil {
			clearSessionCookie(w)
			writeErr(w, http.StatusUnauthorized, "unauthorized", err.Error())
			return
		}
		ctx := context.WithValue(r.Context(), adminKey, admin)
		next(w, r.WithContext(ctx))
	}
}

func adminFrom(r *http.Request) *domain.Admin {
	admin, _ := r.Context().Value(adminKey).(*domain.Admin)
	return admin
}

func auditCtx(r *http.Request) fleet.AuditContext {
	ac := fleet.AuditContext{IP: clientIP(r), UserAgent: r.UserAgent()}
	if admin := adminFrom(r); admin != nil {
		ac.Actor = admin.Username
	}
	return ac
}

func sameOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != schemeHTTP && scheme != schemeHTTPS {
		return false
	}
	wantScheme, wantHost := requestOriginParts(r)
	return sameOriginParts(scheme, effectiveHostPort(u.Host, scheme), wantScheme, wantHost)
}

const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

// requestOriginParts returns the scheme and effective host:port the browser
// used to reach this server. X-Forwarded-Proto carries the public scheme when
// the platform sits behind a TLS-terminating proxy.
func requestOriginParts(r *http.Request) (string, string) {
	scheme := schemeHTTP
	if r.TLS != nil {
		scheme = schemeHTTPS
	}
	if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); proto != "" {
		if comma := strings.IndexByte(proto, ','); comma >= 0 {
			proto = strings.TrimSpace(proto[:comma])
		}
		lower := strings.ToLower(proto)
		if lower == schemeHTTP || lower == schemeHTTPS {
			scheme = lower
		}
	}
	return scheme, effectiveHostPort(r.Host, scheme)
}

// effectiveHostPort normalizes a host[:port] pair to host:port, filling in
// the scheme's default port when the header omitted it.
func effectiveHostPort(host, scheme string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	defaultP := defaultPort(scheme)
	if h, p, err := net.SplitHostPort(host); err == nil && p != "" {
		return net.JoinHostPort(h, p)
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return net.JoinHostPort(strings.Trim(host, "[]"), defaultP)
	}
	return net.JoinHostPort(host, defaultP)
}

func defaultPort(scheme string) string {
	if scheme == schemeHTTPS {
		return "443"
	}
	return "80"
}

// equalHost compares host:port pairs for the same scheme, treating a missing
// port as that scheme's default so "example.com" and "example.com:443" match
// under https but not under http.
func equalHost(scheme, a, b string) bool {
	return effectiveHostPort(a, scheme) == effectiveHostPort(b, scheme)
}

func sameOriginParts(scheme, hostPort, wantScheme, wantHostPort string) bool {
	return scheme == wantScheme && strings.EqualFold(hostPort, wantHostPort)
}

func (s *Server) withHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/market/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		if r.URL.Path == "/guest" {
			w.Header().Set("X-Robots-Tag", "noindex")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("panic serving %s %s: %v", r.Method, r.URL.Path, rec)
				writeErr(w, http.StatusInternalServerError, "internal", "服务端内部错误")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"app":        "clawbench-fleet",
		fieldVersion: version.Version,
		"mode":       s.svc.Sys.Mode(),
		"time":       time.Now().Format(time.RFC3339),
	})
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{"code": code, "message": message},
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json", "请求内容格式不正确："+err.Error())
		return false
	}
	return true
}

// decodeJSONOptional is decodeJSON but an empty body (chunked, Content-Length
// -1, no bytes) is accepted as "nothing provided" rather than a format error.
func decodeJSONOptional(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return true
		}
		writeErr(w, http.StatusBadRequest, "invalid_json", "请求内容格式不正确："+err.Error())
		return false
	}
	return true
}

func pathID(r *http.Request) (int64, error) {
	raw := r.PathValue("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("无效的编号 %q", raw)
	}
	return id, nil
}

func queryInt(r *http.Request, name string, def int) int {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return n
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func setSessionCookie(w http.ResponseWriter, token string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     fleet.SessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   secure,
		MaxAge:   fleet.SessionMaxAgeSeconds(),
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     fleet.SessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

func writeServiceErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, store.ErrPortExhausted):
		writeErr(w, http.StatusConflict, "port_exhausted", err.Error())
	case errors.Is(err, fleet.ErrTenantNotFound):
		writeErr(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, fleet.ErrAccountNeedsConfirm):
		writeErr(w, http.StatusConflict, "account_exists", err.Error())
	case errors.Is(err, configcenter.ErrInstanceExists):
		writeErr(w, http.StatusConflict, "instance_exists", err.Error())
	case errors.Is(err, configcenter.ErrInstanceNotFound):
		writeErr(w, http.StatusNotFound, "instance_not_found", err.Error())
	case errors.Is(err, configcenter.ErrInstanceUnauthorized):
		writeErr(w, http.StatusUnauthorized, "instance_unauthorized", err.Error())
	default:
		writeErr(w, http.StatusBadRequest, "operation_failed", err.Error())
	}
}

// --- login limiter ---

type loginLimiter struct {
	mu sync.Mutex
	m  map[string]*loginAttempt
}

type loginAttempt struct {
	failures int
	blocked  time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{m: map[string]*loginAttempt{}}
}

func (l *loginLimiter) blocked(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.m[ip]
	if a == nil {
		return false, 0
	}
	if time.Now().Before(a.blocked) {
		return true, time.Until(a.blocked)
	}
	return false, 0
}

func (l *loginLimiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.m[ip]
	if a == nil {
		a = &loginAttempt{}
		l.m[ip] = a
	}
	a.failures++
	if a.failures >= 5 {
		minutes := 1 << uint(min(a.failures-5, 4))
		if minutes > 15 {
			minutes = 15
		}
		a.blocked = time.Now().Add(time.Duration(minutes) * time.Minute)
	}
}

func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, ip)
}

// slidingLimiter caps how often one IP may hit a public endpoint inside a
// time window. Used for the guest report button.
type slidingLimiter struct {
	mu     sync.Mutex
	m      map[string][]time.Time
	max    int
	window time.Duration
}

func newSlidingLimiter(limit int, window time.Duration) *slidingLimiter {
	return &slidingLimiter{m: map[string][]time.Time{}, max: limit, window: window}
}

func (l *slidingLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	nowT := time.Now()
	cutoff := nowT.Add(-l.window)
	kept := make([]time.Time, 0, len(l.m[key])+1)
	for _, t := range l.m[key] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.max {
		l.m[key] = kept
		return false
	}
	l.m[key] = append(kept, nowT)
	// Keep the map from growing forever on a long-running host.
	if len(l.m) > 4096 {
		for k, v := range l.m {
			if len(v) == 0 || !v[len(v)-1].After(cutoff) {
				delete(l.m, k)
			}
		}
	}
	return true
}
