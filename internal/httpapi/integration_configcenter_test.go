//go:build integration

package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clawbench-fleet/internal/domain"
)

func TestConfigCenterPublishAndBootstrap(t *testing.T) {
	p := start(t)
	p.login()

	// Enabling hosting at runtime migrates the old unified config into the draft.
	if err := p.core.Store.SaveTenantConfig([]domain.ConfigEntry{{Key: "chat.page_size", Value: "25"}}); err != nil {
		t.Fatal(err)
	}
	settings := p.core.Svc.Settings()
	settings.HostConfigCenter = true
	settings.ConfigCenterPublicURL = "https://fleet.example.com:30000"
	p.expect(http.MethodPatch, "/api/settings", settings, http.StatusOK, nil)
	var migrated struct {
		Config map[string]any `json:"config"`
	}
	p.expect(http.MethodGet, "/api/config-center/admin/draft", nil, http.StatusOK, &migrated)
	if chat, _ := migrated.Config["chat"].(map[string]any); chat == nil || chat["page_size"] == nil {
		t.Fatalf("legacy config not migrated on enabling hosting: %+v", migrated.Config)
	}

	// Nothing published yet.
	status, _ := p.do(http.MethodGet, "/api/config-center/bootstrap", nil)
	if status != http.StatusNotFound {
		t.Fatalf("bootstrap before publish = %d, want 404", status)
	}

	cfg := map[string]any{
		"tts": map[string]any{"engine": "openai"},
		"auth": map[string]any{"enterprise": map[string]any{
			"enabled": true, "kind": "oidc",
			"oidc": map[string]any{
				"issuer": "https://idp.example.com", "client_id": "clawbench-test", "client_secret": "secret123",
			},
		}},
	}
	p.expect(http.MethodPut, "/api/config-center/admin/draft", map[string]any{"config": cfg}, http.StatusOK, nil)
	var published domain.ConfigCenterVersion
	p.expect(http.MethodPost, "/api/config-center/admin/publish", map[string]any{"note": "first"}, http.StatusCreated, &published)
	if published.Version != 1 {
		t.Fatalf("published version = %d, want 1", published.Version)
	}

	// Public endpoint works without an admin session: use a client with no
	// cookies at all.
	plain := &http.Client{Timeout: 10 * time.Second}
	resp, err := plain.Get(p.srv.URL + "/api/config-center/bootstrap")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unauthenticated bootstrap = %d, want 200", resp.StatusCode)
	}
	var boot domain.ConfigCenterBootstrap
	if err := json.NewDecoder(resp.Body).Decode(&boot); err != nil {
		t.Fatal(err)
	}
	if boot.Version != 1 || boot.Config["tts"] == nil {
		t.Fatalf("bootstrap = %+v", boot)
	}
	// Admin endpoints must still reject an unauthenticated request.
	resp2, err := plain.Get(p.srv.URL + "/api/config-center/admin/draft")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated admin draft = %d, want 401", resp2.StatusCode)
	}
	markets, _ := boot.Config["markets"].(map[string]any)
	if len(markets) == 0 {
		t.Fatalf("hosted markets missing from bootstrap: %+v", boot.Config)
	}

	// Protected keys are rejected at publish time.
	p.expect(http.MethodPut, "/api/config-center/admin/draft", map[string]any{"config": map[string]any{"port": 20000}}, http.StatusBadRequest, nil)

	// User override round-trip.
	p.expect(http.MethodPut, "/api/config-center/admin/users/alice", map[string]any{"config": map[string]any{"tts": map[string]any{"engine": "edge"}}}, http.StatusOK, nil)
	var user struct {
		Config map[string]any `json:"config"`
	}
	p.expect(http.MethodGet, "/api/config-center/users/alice/config", nil, http.StatusOK, &user)
	if user.Config["tts"] == nil {
		t.Fatalf("user config = %+v", user)
	}

	// Default user config applies to identities with no specific override.
	p.expect(http.MethodPut, "/api/config-center/admin/users/default", map[string]any{"config": map[string]any{"tts": map[string]any{"engine": "openai"}}}, http.StatusOK, nil)
	var bob struct {
		Config map[string]any `json:"config"`
	}
	p.expect(http.MethodGet, "/api/config-center/users/bob/config", nil, http.StatusOK, &bob)
	if bob.Config["tts"] == nil {
		t.Fatalf("default user config not returned for bob: %+v", bob)
	}

	// Creating a tenant writes --config-center into its systemd unit.
	id := p.createTenant("ccnode")
	p.waitStatus(id, domain.StatusRunning)
	unitPath := filepath.Join(p.core.Cfg.System.SystemdDir, "clawbench-ccnode.service")
	unit, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("read unit: %v", err)
	}
	if !strings.Contains(string(unit), "--config-center https://fleet.example.com:30000") {
		t.Fatalf("unit missing config center arg:\n%s", unit)
	}
}

func TestConfigCenterInstanceHeartbeatAndProfiles(t *testing.T) {
	p := start(t)
	p.login()
	settings := p.core.Svc.Settings()
	settings.HostConfigCenter = true
	settings.ConfigCenterPublicURL = "https://fleet.example.com:30000"
	p.expect(http.MethodPatch, "/api/settings", settings, http.StatusOK, nil)

	plain := &http.Client{Timeout: 10 * time.Second}
	call := func(method, path string, body any, headers map[string]string) (int, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			data, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(data)
		}
		req, err := http.NewRequest(method, p.srv.URL+path, reader)
		if err != nil {
			t.Fatal(err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := plain.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, data
	}

	// Register from an unauthenticated instance.
	status, data := call(http.MethodPost, "/api/config-center/instances/register", map[string]any{
		"instance_id": "inst-e2e", "name": "node-a", "hostname": "host-a", "version": "1.2.3", "applied_config_version": 1,
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("register = %d: %s", status, data)
	}
	var reg struct {
		InstanceID string `json:"instance_id"`
		Token      string `json:"token"`
	}
	if err := json.Unmarshal(data, &reg); err != nil {
		t.Fatal(err)
	}
	if reg.Token == "" || reg.InstanceID != "inst-e2e" {
		t.Fatalf("register response = %+v", reg)
	}
	if status, _ := call(http.MethodPost, "/api/config-center/instances/register", map[string]any{"instance_id": "inst-e2e"}, nil); status != http.StatusConflict {
		t.Fatalf("duplicate register = %d, want 409", status)
	}

	// Heartbeat needs the issued token.
	hb := map[string]any{"instance_id": "inst-e2e", "version": "1.2.4", "applied_config_version": 2}
	if status, _ := call(http.MethodPost, "/api/config-center/instances/heartbeat", hb, map[string]string{"Authorization": "Bearer wrong"}); status != http.StatusUnauthorized {
		t.Fatalf("heartbeat wrong token = %d, want 401", status)
	}
	if status, body := call(http.MethodPost, "/api/config-center/instances/heartbeat", hb, map[string]string{"Authorization": "Bearer " + reg.Token}); status != http.StatusOK {
		t.Fatalf("heartbeat = %d: %s", status, body)
	}

	var list struct {
		Instances []domain.ConfigCenterInstance `json:"instances"`
	}
	p.expect(http.MethodGet, "/api/config-center/admin/instances", nil, http.StatusOK, &list)
	if len(list.Instances) != 1 || !list.Instances[0].Online || list.Instances[0].Version != "1.2.4" || list.Instances[0].AppliedConfigVersion != 2 {
		t.Fatalf("instances = %+v", list.Instances)
	}

	// Profile report is authenticated by the instance token.
	profile := map[string]any{
		"username": "alice", "display_name": "Alice Zhang", "email": "alice@example.com",
		"department": "研发部", "employee_id": "10086", "title": "工程师", "source": "oidc", "verified_at": "2026-12-30T10:00:00Z",
	}
	if status, _ := call(http.MethodPost, "/api/config-center/users/alice/profile", profile, map[string]string{"X-Instance-Id": "inst-e2e"}); status != http.StatusUnauthorized {
		t.Fatalf("profile report without token = %d, want 401", status)
	}
	if status, body := call(http.MethodPost, "/api/config-center/users/alice/profile", profile, map[string]string{
		"X-Instance-Id": "inst-e2e", "Authorization": "Bearer " + reg.Token,
	}); status != http.StatusOK {
		t.Fatalf("profile report = %d: %s", status, body)
	}
	// Public profile lookup by identity works without an admin session.
	status, data = call(http.MethodGet, "/api/config-center/users/alice/profile", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("get profile = %d: %s", status, data)
	}
	var got domain.ConfigCenterUserProfile
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.DisplayName != "Alice Zhang" || got.Department != "研发部" || got.Identity != "alice" {
		t.Fatalf("profile = %+v", got)
	}
	var profiles struct {
		Profiles []domain.ConfigCenterUserProfile `json:"profiles"`
	}
	p.expect(http.MethodGet, "/api/config-center/admin/profiles", nil, http.StatusOK, &profiles)
	if len(profiles.Profiles) != 1 {
		t.Fatalf("admin profiles = %+v", profiles.Profiles)
	}

	// Deleting the registration makes the next heartbeat fail with 404.
	p.expect(http.MethodDelete, "/api/config-center/admin/instances/inst-e2e", nil, http.StatusOK, nil)
	if status, _ := call(http.MethodPost, "/api/config-center/instances/heartbeat", hb, map[string]string{"Authorization": "Bearer " + reg.Token}); status != http.StatusNotFound {
		t.Fatalf("heartbeat after delete = %d, want 404", status)
	}
}
