package httpapi

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/fleet"
	"clawbench-fleet/internal/store"
)

func (s *Server) handleListTenants(w http.ResponseWriter, r *http.Request) {
	page := queryInt(r, "page", 1)
	size := queryInt(r, "page_size", 200)
	f := store.TenantFilter{
		Query:  r.URL.Query().Get("q"),
		Status: r.URL.Query().Get("status"),
		Page:   page, PageSize: size,
	}
	items, total, err := s.svc.ListTenantsFor(f, r.Host)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		fieldItems: items, "total": total, "page": page, "page_size": size,
	})
}

func (s *Server) handleScanTenants(w http.ResponseWriter, r *http.Request) {
	items, err := s.svc.ScanAdoptable(r.Context())
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldItems: items, "mode": s.svc.Sys.Mode()})
}

func (s *Server) handleAdoptTenants(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Usernames []string `json:"usernames"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	// Adoption restarts each instance and waits for it to answer, so the page
	// gets a job and polls it for per-account progress instead of holding one
	// request open for the whole batch.
	job, err := s.svc.AdoptTenantsAsync(r.Context(), body.Usernames, auditCtx(r))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{fieldJob: job})
}

func (s *Server) handleCreateTenant(w http.ResponseWriter, r *http.Request) {
	var in fleet.CreateTenantInput
	if !decodeJSON(w, r, &in) {
		return
	}
	t, password, err := s.svc.CreateTenantAsync(r.Context(), in, auditCtx(r))
	if t == nil {
		if err != nil {
			writeServiceErr(w, err)
		}
		return
	}
	// The tenant exists but its instance is still starting; the page gets the
	// record and the password right away and can poll the list for the final
	// status.
	resp := map[string]any{
		fieldTenant:   s.svc.TenantDTOFor(*t, r.Host),
		fieldPassword: password,
		"pending":     t.Status == domain.StatusCreating,
	}
	if err != nil {
		resp[fieldWarning] = err.Error()
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (s *Server) handleGetTenant(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	dto, err := s.svc.TenantDetailFor(id, r.Host)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	backups, _ := s.svc.ListBackups(id)
	writeJSON(w, http.StatusOK, map[string]any{fieldTenant: dto, "backups": backups})
}

func (s *Server) handleUpdateTenant(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	var in fleet.UpdateTenantInput
	if !decodeJSON(w, r, &in) {
		return
	}
	t, err := s.svc.UpdateTenant(r.Context(), id, in, auditCtx(r))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldTenant: s.svc.TenantDTOFor(*t, r.Host)})
}

// handleTenantAccountPreview says what switching this tenant to another Linux
// account would do, without changing anything. The dialog calls it while the
// operator types, so the confirmation can name the consequence.
func (s *Server) handleTenantAccountPreview(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	var in struct {
		Username string `json:"username"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	preview, err := s.svc.PreviewTenantAccount(r.Context(), id, in.Username)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preview": preview})
}

// handleTenantAccountSwitch moves the tenant to the given Linux account. It
// answers 409 account_exists until the caller confirms that an existing account
// is reused.
func (s *Server) handleTenantAccountSwitch(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	var in fleet.ChangeAccountInput
	if !decodeJSON(w, r, &in) {
		return
	}
	t, err := s.svc.ChangeTenantAccount(r.Context(), id, in, auditCtx(r))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldTenant: s.svc.TenantDTOFor(*t, r.Host)})
}

func (s *Server) handleTenantProcesses(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	items, err := s.svc.TenantProcesses(r.Context(), id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldItems: items})
}

func (s *Server) handleDeleteTenant(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	var body struct {
		Confirm string `json:"confirm"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	t, err := s.svc.DeleteTenant(r.Context(), id, body.Confirm, auditCtx(r))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldTenant: s.svc.TenantDTOFor(*t, r.Host)})
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	s.tenantAction(w, r, func(id int64) (*domain.Tenant, error) {
		return s.svc.StartTenant(r.Context(), id, auditCtx(r))
	})
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	s.tenantAction(w, r, func(id int64) (*domain.Tenant, error) {
		return s.svc.StopTenant(r.Context(), id, auditCtx(r))
	})
}

func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	s.tenantAction(w, r, func(id int64) (*domain.Tenant, error) {
		return s.svc.RestartTenant(r.Context(), id, auditCtx(r))
	})
}

func (s *Server) tenantAction(w http.ResponseWriter, r *http.Request, fn func(int64) (*domain.Tenant, error)) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	t, err := fn(id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldTenant: s.svc.TenantDTOFor(*t, r.Host)})
}

// handleTenantUpgrade moves one instance onto a version. An empty version
// means the newest installed one; the page only offers versions already in the
// library.
func (s *Server) handleTenantUpgrade(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	var body struct {
		Version string `json:"version"`
	}
	// An empty body (no Content-Length, or Content-Length 0) means "newest
	// installed version". Only a body that is present and malformed is an error.
	if r.ContentLength != 0 {
		if decErr := decodeJSONOptional(w, r, &body); !decErr {
			return
		}
	}
	t, err := s.svc.UpgradeTenant(r.Context(), id, body.Version, auditCtx(r))
	if err != nil {
		if t == nil {
			writeServiceErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			fieldTenant: s.svc.TenantDTOFor(*t, r.Host), fieldWarning: err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldTenant: s.svc.TenantDTOFor(*t, r.Host)})
}

func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	t, password, err := s.svc.ResetPassword(r.Context(), id, auditCtx(r))
	if err != nil {
		if t == nil {
			writeServiceErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			fieldTenant: s.svc.TenantDTOFor(*t, r.Host), fieldPassword: password, fieldWarning: err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldTenant: s.svc.TenantDTOFor(*t, r.Host), fieldPassword: password})
}

func (s *Server) handleSSHStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.svc.SSHStatus(r.Context())
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": st,
		"host":   s.svc.PublicHost(),
	})
}

func (s *Server) handleTenantSSH(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	t, password, err := s.svc.SetTenantSSH(r.Context(), id, body.Enabled, auditCtx(r))
	if err != nil {
		if t == nil {
			writeServiceErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			fieldTenant: s.svc.TenantDTOFor(*t, r.Host), fieldPassword: password, fieldWarning: err.Error(),
		})
		return
	}
	resp := map[string]any{fieldTenant: s.svc.TenantDTOFor(*t, r.Host)}
	if password != "" {
		resp[fieldPassword] = password
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleTenantSudo(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	t, sudoErr := s.svc.SetTenantSudo(r.Context(), id, body.Enabled, auditCtx(r))
	if sudoErr != nil {
		if t == nil {
			writeServiceErr(w, sudoErr)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			fieldTenant: s.svc.TenantDTOFor(*t, r.Host), fieldWarning: sudoErr.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldTenant: s.svc.TenantDTOFor(*t, r.Host)})
}

func (s *Server) handleRepair(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	t, password, err := s.svc.RepairTenant(r.Context(), id, auditCtx(r))
	if err != nil {
		if t == nil {
			writeServiceErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			fieldTenant: s.svc.TenantDTOFor(*t, r.Host), fieldPassword: password, fieldWarning: err.Error(),
		})
		return
	}
	resp := map[string]any{"tenant": s.svc.TenantDTOFor(*t, r.Host)}
	if password != "" {
		resp["password"] = password
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRefreshDisk(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	t, err := s.svc.RefreshTenantDisk(r.Context(), id, auditCtx(r))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldTenant: s.svc.TenantDTOFor(*t, r.Host)})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	lines := queryInt(r, "lines", 500)
	if lines < 1 {
		lines = 1
	}
	if lines > 5000 {
		lines = 5000
	}
	out, err := s.svc.Logs(r.Context(), id, lines, auditCtx(r))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": out})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	t, err := s.svc.GetTenant(id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"metrics": s.svc.GetMetrics(id),
		"tenant":  s.svc.TenantDTOFor(*t, r.Host),
	})
}

// handleMetricHistory returns the usage trend for one tenant. window is a Go
// duration such as 24h or 168h; the service clamps it to one week.
func (s *Server) handleMetricHistory(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	window := 24 * time.Hour
	if raw := r.URL.Query().Get("window"); raw != "" {
		parsed, parseErr := time.ParseDuration(raw)
		if parseErr != nil {
			writeErr(w, http.StatusBadRequest, "bad_window", "时间范围格式不对，例如 24h 或 168h")
			return
		}
		window = parsed
	}
	samples, err := s.svc.MetricHistory(id, window)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldItems: samples, "window": window.String()})
}

func (s *Server) handleBulk(w http.ResponseWriter, r *http.Request) {
	var body fleet.BulkRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	job, err := s.svc.Bulk(r.Context(), body, auditCtx(r))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{fieldJob: job})
}

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	items, err := s.svc.ListBackups(id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	b, err := s.svc.BackupTenant(r.Context(), id, auditCtx(r))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"backup": b})
}

func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	backupID, err := strconv.ParseInt(r.PathValue("backupID"), 10, 64)
	if err != nil || backupID <= 0 {
		writeErr(w, http.StatusBadRequest, "bad_backup_id", "备份编号不合法")
		return
	}
	t, err := s.svc.RestoreBackup(r.Context(), id, backupID, auditCtx(r))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldTenant: s.svc.TenantDTOFor(*t, r.Host)})
}

func (s *Server) handleDeleteBackup(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	backupID, err := strconv.ParseInt(r.PathValue("backupID"), 10, 64)
	if err != nil || backupID <= 0 {
		writeErr(w, http.StatusBadRequest, "bad_backup_id", "备份编号不合法")
		return
	}
	if err := s.svc.DeleteBackup(r.Context(), id, backupID, auditCtx(r)); err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	b, err := s.svc.GetBackup(id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	t, _ := s.svc.GetTenant(b.TenantID)
	if t != nil {
		s.svc.Audit(auditCtx(r), "backup.download", t, map[string]any{"backup_id": b.ID}, nil)
	}
	filename := fmt.Sprintf("%s-%s.tar.gz", b.Username, b.CreatedAt)
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", "attachment; filename="+strconv.Quote(filename))
	if err := s.svc.WriteBackupTar(w, id); err != nil {
		// Headers are already sent; the client sees a truncated download.
		return
	}
}

func (s *Server) handleListTrash(w http.ResponseWriter, r *http.Request) {
	items, err := s.svc.ListTrash()
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleRestoreTrash(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	t, password, err := s.svc.RestoreTenant(r.Context(), id, auditCtx(r))
	if err != nil {
		if t == nil {
			writeServiceErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			fieldTenant: s.svc.TenantDTOFor(*t, r.Host), fieldPassword: password, fieldWarning: err.Error(),
		})
		return
	}
	resp := map[string]any{"tenant": s.svc.TenantDTOFor(*t, r.Host)}
	if password != "" {
		resp["password"] = password
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePurgeTrash(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id", err.Error())
		return
	}
	if err := s.svc.PurgeTenant(r.Context(), id, auditCtx(r)); err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
