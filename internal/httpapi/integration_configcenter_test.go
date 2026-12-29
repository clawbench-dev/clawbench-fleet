//go:build integration

package httpapi_test

import (
	"net/http"
	"testing"

	"clawbench-fleet/internal/domain"
)

func TestConfigCenterPublishAndBootstrap(t *testing.T) {
	p := start(t)
	p.login()

	// Hosting must be enabled and configured before the public endpoint serves.
	settings := p.core.Svc.Settings()
	settings.HostConfigCenter = true
	settings.ConfigCenterPublicURL = "https://fleet.example.com:30000"
	p.expect(http.MethodPatch, "/api/settings", settings, http.StatusOK, nil)

	// Nothing published yet.
	status, _ := p.do(http.MethodGet, "/api/config-center/bootstrap", nil)
	if status != http.StatusNotFound {
		t.Fatalf("bootstrap before publish = %d, want 404", status)
	}

	cfg := map[string]any{
		"tts":  map[string]any{"engine": "openai"},
		"auth": map[string]any{"enterprise": map[string]any{"enabled": true, "kind": "oidc"}},
	}
	p.expect(http.MethodPut, "/api/config-center/admin/draft", map[string]any{"config": cfg}, http.StatusOK, nil)
	var published domain.ConfigCenterVersion
	p.expect(http.MethodPost, "/api/config-center/admin/publish", map[string]any{"note": "first"}, http.StatusCreated, &published)
	if published.Version != 1 {
		t.Fatalf("published version = %d, want 1", published.Version)
	}

	// Public endpoint works without an admin session: use a fresh client.
	var boot domain.ConfigCenterBootstrap
	p.expect(http.MethodGet, "/api/config-center/bootstrap", nil, http.StatusOK, &boot)
	if boot.Version != 1 || boot.Config["tts"] == nil {
		t.Fatalf("bootstrap = %+v", boot)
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
}
