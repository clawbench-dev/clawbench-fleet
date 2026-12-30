package httpapi

import (
	"io/fs"
	"log"
	"mime"
	"net/http"
	"path"
	"strings"

	"clawbench-fleet/internal/store"
	"clawbench-fleet/internal/version"
	"clawbench-fleet/internal/web"
)

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	ov, err := s.svc.Overview()
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	f := store.AuditFilter{
		Actor:    r.URL.Query().Get("actor"),
		Action:   r.URL.Query().Get("action"),
		Tenant:   r.URL.Query().Get("tenant"),
		From:     r.URL.Query().Get("from"),
		To:       r.URL.Query().Get("to"),
		Page:     queryInt(r, "page", 1),
		PageSize: queryInt(r, "page_size", 200),
	}
	items, total, err := s.svc.ListAudit(f)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		fieldItems: items, "total": total, "page": f.Page, "page_size": f.PageSize,
	})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	current, _ := s.svc.CurrentVersion()
	currentVersion := ""
	if current != nil {
		currentVersion = current.Version
	}
	sshStatus, _ := s.svc.SSHStatus(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":        s.svc.Settings(),
		"mode":            s.svc.Sys.Mode(),
		"public_host":     s.svc.PublicHost(),
		"install_dir":     s.cfg.Clawbench.InstallDir,
		"current_version": currentVersion,
		"fleet_version":   version.Version,
		"ssh_status":      sshStatus,
		"certificate":     s.svc.CertInfo(),
		"tenant_config":   s.svc.TenantConfig(),
	})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	next := s.svc.Settings()
	if !decodeJSON(w, r, &next) {
		return
	}
	prevURL := s.svc.ConfigCenterURL()
	prevHost := s.svc.Settings().HostConfigCenter
	if err := s.svc.UpdateSettings(next); err != nil {
		writeServiceErr(w, err)
		return
	}
	if next.HostConfigCenter && !prevHost {
		// Turning the config center on at runtime must migrate the old unified
		// config now, not wait for the next process restart.
		if migErr := s.cc.MigrateLegacyTenantConfig(true); migErr != nil {
			log.Printf("warning: config center migration: %v", migErr)
		}
		if refErr := s.svc.RefreshTenantConfig(); refErr != nil {
			log.Printf("warning: reload tenant config cache: %v", refErr)
		}
	}
	if s.svc.ConfigCenterURL() != prevURL {
		if _, jobErr := s.svc.ApplyConfigCenterUnitsAsync(r.Context(), auditCtx(r)); jobErr != nil {
			writeErr(w, http.StatusInternalServerError, "config_center_apply_failed",
				"设置已保存，但更新纳管节点的启动参数失败："+jobErr.Error())
			return
		}
	}
	// Generate the certificate as soon as HTTPS is turned on, so the first
	// push has something to hand out.
	if _, certErr := s.svc.EnsureCertificate(); certErr != nil {
		writeErr(w, http.StatusInternalServerError, "cert_failed", "设置已保存，但生成证书失败："+certErr.Error())
		return
	}
	s.svc.Audit(auditCtx(r), "settings.update", nil, map[string]any{
		"port_start": next.PortStart, "port_end": next.PortEnd,
		"backup_retention_days": next.BackupRetention, "trash_retention_days": next.TrashRetention,
	}, nil)
	writeJSON(w, http.StatusOK, map[string]any{"settings": s.svc.Settings()})
}

func (s *Server) handleApplyDefaultQuota(w http.ResponseWriter, r *http.Request) {
	job, err := s.svc.ApplyDefaultQuotaAsync(r.Context(), auditCtx(r))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{fieldJob: job})
}

func (s *Server) handleApplyConfig(w http.ResponseWriter, r *http.Request) {
	job, err := s.svc.ApplyTenantConfigAsync(r.Context(), auditCtx(r))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{fieldJob: job})
}

func (s *Server) handleUpdateTenantConfig(w http.ResponseWriter, r *http.Request) {
	writeErr(w, http.StatusGone, "tenant_config_retired",
		"统一配置已迁移到企业配置中心，请在「企业配置中心 → 配置发布」维护企业配置")
}

func (s *Server) handleCertInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"certificate": s.svc.CertInfo()})
}

func (s *Server) handleRegenerateCert(w http.ResponseWriter, r *http.Request) {
	if _, err := s.svc.RegenerateCertificate(); err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"certificate": s.svc.CertInfo()})
}

func (s *Server) handleApplyTenantConfig(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	if applyErr := s.svc.ApplyTenantConfigTo(r.Context(), id, auditCtx(r)); applyErr != nil {
		writeServiceErr(w, applyErr)
		return
	}
	t, err := s.svc.GetTenant(id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldTenant: s.svc.TenantDTOFor(*t, r.Host)})
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/market/") {
		writeErr(w, http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	fsys := web.FS()
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	if data, err := fs.ReadFile(fsys, name); err == nil {
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		_, _ = w.Write(data) //nolint:gosec // data comes from the embedded frontend bundle, not user input
		return
	}
	if path.Ext(name) != "" {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><title>Clawbench Fleet</title><p>前端还没有构建。运行 ./build.sh 后再试。</p>"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

func (s *Server) handleApplyConfigCenter(w http.ResponseWriter, r *http.Request) {
	job, err := s.svc.ApplyConfigCenterUnitsAsync(r.Context(), auditCtx(r))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if job == nil {
		writeErr(w, http.StatusBadRequest, "no_targets", "没有需要更新启动参数的实例")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{fieldJob: job})
}
