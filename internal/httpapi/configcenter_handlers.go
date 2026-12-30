package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"clawbench-fleet/internal/configcenter"
	"clawbench-fleet/internal/domain"
)

// handleConfigCenterBootstrap serves the latest published enterprise config to
// any Clawbench instance that knows this address. Deliberately unauthenticated:
// the address is only shared inside the company network.
func (s *Server) handleConfigCenterBootstrap(w http.ResponseWriter, r *http.Request) {
	if !s.svc.Settings().HostConfigCenter {
		writeErr(w, http.StatusNotFound, "not_hosting", "本机未开启企业配置中心")
		return
	}
	cur, err := s.cc.Current()
	if err != nil {
		if errors.Is(err, configcenter.ErrNoPublished) {
			writeErr(w, http.StatusNotFound, "no_published_config", err.Error())
			return
		}
		writeServiceErr(w, err)
		return
	}
	cfg := cloneConfigMap(cur.Config)
	if len(cfg) == 0 {
		cfg = map[string]any{}
	}
	// The platform's hosted market sources ride along with the enterprise
	// config instead of being written directly into each tenant's file.
	s.svc.MergeHostedMarkets(cfg)
	writeJSON(w, http.StatusOK, domain.ConfigCenterBootstrap{
		Version:   cur.Version,
		UpdatedAt: cur.PublishedAt,
		Config:    cfg,
	})
}

func (s *Server) handleConfigCenterUserConfig(w http.ResponseWriter, r *http.Request) {
	if !s.svc.Settings().HostConfigCenter {
		writeErr(w, http.StatusNotFound, "not_hosting", "本机未开启企业配置中心")
		return
	}
	identity := strings.TrimSpace(r.PathValue("identity"))
	u, ok, err := s.cc.UserConfig(identity)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{fieldIdentity: identity, fieldConfig: map[string]any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldIdentity: u.Identity, fieldConfig: u.Config})
}

func (s *Server) handleConfigCenterDraft(w http.ResponseWriter, r *http.Request) {
	cfg, updatedAt, err := s.cc.Draft()
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldConfig: cfg, "updated_at": updatedAt})
}

func (s *Server) handleConfigCenterSaveDraft(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Config map[string]any `json:"config"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.cc.SaveDraft(body.Config); err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldConfig: body.Config})
}

func (s *Server) handleConfigCenterPublish(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Note   string         `json:"note"`
		Config map[string]any `json:"config"`
	}
	if r.ContentLength != 0 {
		if !decodeJSON(w, r, &body) {
			return
		}
	}
	ac := auditCtx(r)
	v, err := s.cc.Publish(body.Config, ac.Actor, body.Note)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	s.svc.Audit(ac, "configcenter.publish", nil, map[string]any{"version": v.Version}, nil)
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) handleConfigCenterVersions(w http.ResponseWriter, r *http.Request) {
	list, err := s.cc.Versions()
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": list})
}

func (s *Server) handleConfigCenterRollback(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || n <= 0 {
		writeErr(w, http.StatusBadRequest, "bad_version", "版本号不合法")
		return
	}
	ac := auditCtx(r)
	v, err := s.cc.Rollback(n, ac.Actor)
	if err != nil {
		if errors.Is(err, configcenter.ErrVersionNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		writeServiceErr(w, err)
		return
	}
	s.svc.Audit(ac, "configcenter.rollback", nil, map[string]any{"version": v.Version, "from": n}, nil)
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) handleConfigCenterUsers(w http.ResponseWriter, r *http.Request) {
	list, err := s.cc.UserConfigs()
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": list})
}

func (s *Server) handleConfigCenterGetUser(w http.ResponseWriter, r *http.Request) {
	identity := strings.TrimSpace(r.PathValue("identity"))
	u, ok, err := s.cc.UserConfig(identity)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{fieldIdentity: identity, fieldConfig: map[string]any{}})
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleConfigCenterPutUser(w http.ResponseWriter, r *http.Request) {
	identity := strings.TrimSpace(r.PathValue("identity"))
	var body struct {
		Config map[string]any `json:"config"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.cc.SetUserConfig(identity, body.Config); err != nil {
		writeServiceErr(w, err)
		return
	}
	s.svc.Audit(auditCtx(r), "configcenter.user_config", nil, map[string]any{"identity": identity}, nil)
	writeJSON(w, http.StatusOK, map[string]any{fieldIdentity: identity, fieldConfig: body.Config})
}

func (s *Server) handleConfigCenterDeleteUser(w http.ResponseWriter, r *http.Request) {
	identity := strings.TrimSpace(r.PathValue("identity"))
	if err := s.cc.DeleteUserConfig(identity); err != nil {
		writeServiceErr(w, err)
		return
	}
	s.svc.Audit(auditCtx(r), "configcenter.user_config_delete", nil, map[string]any{"identity": identity}, nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleConfigCenterMeta(w http.ResponseWriter, r *http.Request) {
	st := s.svc.Settings()
	version := 0
	if cur, err := s.cc.Current(); err == nil {
		version = cur.Version
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host_config_center":          st.HostConfigCenter,
		"config_center_public_url":    st.ConfigCenterPublicURL,
		"tenant_config_center_url":    st.TenantConfigCenterURL,
		"effective_config_center_url": s.svc.ConfigCenterURL(),
		"current_version":             version,
	})
}

func cloneConfigMap(in map[string]any) map[string]any {
	data, err := json.Marshal(in)
	if err != nil {
		return map[string]any{}
	}
	out := map[string]any{}
	if err := json.Unmarshal(data, &out); err != nil {
		return map[string]any{}
	}
	return out
}

func bearerToken(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func (s *Server) handleConfigCenterRegister(w http.ResponseWriter, r *http.Request) {
	if !s.svc.Settings().HostConfigCenter {
		writeErr(w, http.StatusNotFound, "not_hosting", "本机未开启企业配置中心")
		return
	}
	var body struct {
		InstanceID           string         `json:"instance_id"`
		Name                 string         `json:"name"`
		Hostname             string         `json:"hostname"`
		Version              string         `json:"version"`
		AppliedConfigVersion int            `json:"applied_config_version"`
		Meta                 map[string]any `json:"meta"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	token, err := s.cc.RegisterInstance(domain.ConfigCenterInstance{
		InstanceID:           body.InstanceID,
		Name:                 body.Name,
		Hostname:             body.Hostname,
		Version:              body.Version,
		AppliedConfigVersion: body.AppliedConfigVersion,
		Meta:                 body.Meta,
	})
	if err != nil {
		if errors.Is(err, configcenter.ErrInstanceExists) {
			writeErr(w, http.StatusConflict, "instance_exists", err.Error())
			return
		}
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"instance_id": strings.TrimSpace(body.InstanceID), "token": token})
}

func (s *Server) handleConfigCenterHeartbeat(w http.ResponseWriter, r *http.Request) {
	if !s.svc.Settings().HostConfigCenter {
		writeErr(w, http.StatusNotFound, "not_hosting", "本机未开启企业配置中心")
		return
	}
	var body struct {
		InstanceID           string         `json:"instance_id"`
		Name                 string         `json:"name"`
		Hostname             string         `json:"hostname"`
		Version              string         `json:"version"`
		AppliedConfigVersion int            `json:"applied_config_version"`
		Meta                 map[string]any `json:"meta"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	err := s.cc.Heartbeat(domain.ConfigCenterInstance{
		InstanceID:           body.InstanceID,
		Name:                 body.Name,
		Hostname:             body.Hostname,
		Version:              body.Version,
		AppliedConfigVersion: body.AppliedConfigVersion,
		Meta:                 body.Meta,
	}, bearerToken(r))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleConfigCenterReportProfile(w http.ResponseWriter, r *http.Request) {
	if !s.svc.Settings().HostConfigCenter {
		writeErr(w, http.StatusNotFound, "not_hosting", "本机未开启企业配置中心")
		return
	}
	instanceID := strings.TrimSpace(r.Header.Get("X-Instance-Id"))
	if err := s.cc.AuthenticateInstance(instanceID, bearerToken(r)); err != nil {
		writeServiceErr(w, err)
		return
	}
	var body domain.ConfigCenterUserProfile
	if !decodeJSON(w, r, &body) {
		return
	}
	identity := strings.TrimSpace(r.PathValue("identity"))
	if err := s.cc.ReportUserProfile(identity, body); err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleConfigCenterGetProfile(w http.ResponseWriter, r *http.Request) {
	if !s.svc.Settings().HostConfigCenter {
		writeErr(w, http.StatusNotFound, "not_hosting", "本机未开启企业配置中心")
		return
	}
	identity := strings.TrimSpace(r.PathValue("identity"))
	p, ok, err := s.cc.UserProfile(identity)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found", "还没有这个用户的资料")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleConfigCenterProfiles(w http.ResponseWriter, r *http.Request) {
	list, err := s.cc.UserProfiles()
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"profiles": list})
}

func (s *Server) handleConfigCenterInstances(w http.ResponseWriter, r *http.Request) {
	list, err := s.cc.ListInstances()
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"instances":              list,
		"heartbeat_interval_sec": 30,
		"online_window_sec":      int(configcenter.InstanceHeartbeatWindow.Seconds()),
	})
}

func (s *Server) handleConfigCenterDeleteInstance(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("instance_id"))
	if err := s.cc.DeleteInstance(id); err != nil {
		writeServiceErr(w, err)
		return
	}
	s.svc.Audit(auditCtx(r), "configcenter.instance_delete", nil, map[string]any{"instance_id": id}, nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
