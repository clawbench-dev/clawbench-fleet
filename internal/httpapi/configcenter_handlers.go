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
		writeJSON(w, http.StatusOK, map[string]any{"identity": identity, "config": map[string]any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"identity": u.Identity, "config": u.Config})
}

func (s *Server) handleConfigCenterDraft(w http.ResponseWriter, r *http.Request) {
	cfg, updatedAt, err := s.cc.Draft()
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "updated_at": updatedAt})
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
	writeJSON(w, http.StatusOK, map[string]any{"config": body.Config})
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
		writeJSON(w, http.StatusOK, map[string]any{"identity": identity, "config": map[string]any{}})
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
	writeJSON(w, http.StatusOK, map[string]any{"identity": identity, "config": body.Config})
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
