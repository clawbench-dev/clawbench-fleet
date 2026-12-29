//go:build integration

package httpapi_test

import (
	"encoding/json"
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
