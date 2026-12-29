package configcenter

import (
	"path/filepath"
	"strings"
	"testing"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestValidateConfigRejectsProtectedAndUnknown(t *testing.T) {
	bad := []map[string]any{
		{"port": 20000},
		{"password": "x"},
		{"config_center": map[string]any{"url": "http://x"}},
		{"auth": map[string]any{"enterprise": map[string]any{"identity": map[string]any{"username": "a"}}}},
		{"not_a_real_key": 1},
	}
	for i, cfg := range bad {
		if err := ValidateConfig(cfg); err == nil {
			t.Fatalf("case %d should be rejected: %+v", i, cfg)
		}
	}
	good := map[string]any{
		"auth":    map[string]any{"enterprise": map[string]any{"enabled": true, "kind": "oidc"}},
		"markets": map[string]any{"apps": map[string]any{"sources": []any{map[string]any{"id": "x"}}}},
		"tts":     map[string]any{"engine": "openai"},
	}
	if err := ValidateConfig(good); err != nil {
		t.Fatalf("good config rejected: %v", err)
	}
}

func TestPublishVersionsRollbackAndUserConfig(t *testing.T) {
	svc := New(newStore(t))
	if _, err := svc.Current(); err != ErrNoPublished {
		t.Fatalf("empty current err = %v", err)
	}
	cfg1 := map[string]any{"tts": map[string]any{"engine": "openai"}}
	if err := svc.SaveDraft(cfg1); err != nil {
		t.Fatal(err)
	}
	v1, err := svc.Publish(nil, "admin", "first")
	if err != nil || v1.Version != 1 {
		t.Fatalf("publish v1 = %+v, %v", v1, err)
	}
	v2, err := svc.Publish(map[string]any{"tts": map[string]any{"engine": "alibaba"}}, "admin", "second")
	if err != nil || v2.Version != 2 {
		t.Fatalf("publish v2 = %+v, %v", v2, err)
	}
	v3, err := svc.Rollback(1, "admin")
	if err != nil || v3.Version != 3 {
		t.Fatalf("rollback = %+v, %v", v3, err)
	}
	cur, err := svc.Current()
	if err != nil || cur.Version != 3 {
		t.Fatalf("current = %+v, %v", cur, err)
	}
	if cur.Config["tts"].(map[string]any)["engine"] != "openai" {
		t.Fatalf("rollback content = %+v", cur.Config)
	}
	if err := svc.SetUserConfig("alice", map[string]any{"tts": map[string]any{"engine": "edge"}}); err != nil {
		t.Fatal(err)
	}
	u, ok, err := svc.UserConfig("alice")
	if err != nil || !ok || u.Config["tts"] == nil {
		t.Fatalf("user config = %+v ok=%v err=%v", u, ok, err)
	}
	if err := svc.DeleteUserConfig("alice"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := svc.UserConfig("alice"); ok {
		t.Fatal("user config should be deleted")
	}
}

func TestMigrateLegacyTenantConfig(t *testing.T) {
	st := newStore(t)
	entries := []domain.ConfigEntry{
		{Key: "chat.page_size", Value: "25"},
		{Key: "port", Value: "1"}, // protected, dropped silently
	}
	if err := st.SaveTenantConfig(entries); err != nil {
		t.Fatal(err)
	}
	svc := New(st)
	if err := svc.MigrateLegacyTenantConfig(); err != nil {
		t.Fatal(err)
	}
	draft, _, err := svc.Draft()
	if err != nil {
		t.Fatal(err)
	}
	if draft["chat"] == nil || draft["port"] != nil {
		t.Fatalf("draft = %+v", draft)
	}
	left, _ := st.LoadTenantConfig()
	if len(left) != 0 {
		t.Fatalf("legacy entries not cleared: %+v", left)
	}
	if err := svc.SaveDraft(map[string]any{"port": 1}); err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatalf("draft save should reject protected key, got %v", err)
	}
}
