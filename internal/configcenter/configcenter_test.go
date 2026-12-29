package configcenter

import (
	"path/filepath"
	"strings"
	"sync"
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

func TestValidateConfigRejectsNullNestedAndBadArrays(t *testing.T) {
	bad := []map[string]any{
		{"tts": nil},
		{"auth": map[string]any{"enterprise": nil}},
		{"chat": map[string]any{"bogus_key": 1}},
		{"chat": "not-an-object"},
		{"mcp": map[string]any{"servers": []any{map[string]any{"name": "x", "bogus": 1}}}},
		{"skills": map[string]any{"dirs": []any{map[string]any{"x": 1}}}},
	}
	for i, cfg := range bad {
		if err := ValidateConfig(cfg); err == nil {
			t.Fatalf("case %d should be rejected: %+v", i, cfg)
		}
	}
	good := map[string]any{
		"mcp": map[string]any{"servers": []any{map[string]any{
			"name": "srv", "command": "npx", "args": []any{"-y", "x"}, "env": map[string]any{"FOO": "bar"},
		}}},
		"helper_model": map[string]any{"tasks": map[string]any{
			"tts_summary": map[string]any{"model": "m", "provider_id": 1},
		}},
		"forge": map[string]any{"schemes": map[string]any{"git.example": "https"}},
	}
	if err := ValidateConfig(good); err != nil {
		t.Fatalf("good nested config rejected: %v", err)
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

func TestRollbackMissingAndInvalidVersions(t *testing.T) {
	st := newStore(t)
	svc := New(st)
	if _, err := svc.Rollback(99, "admin"); err != ErrVersionNotFound {
		t.Fatalf("missing version err = %v", err)
	}
	// A version stored before validation tightened must not be republished.
	if _, err := st.InsertConfigCenterVersion(map[string]any{"port": 1}, "admin", "old"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Rollback(1, "admin"); err == nil {
		t.Fatal("rollback should re-validate the old version")
	}
}

func TestConcurrentPublishAssignsUniqueVersions(t *testing.T) {
	svc := New(newStore(t))
	const n = 16
	var wg sync.WaitGroup
	errs := make(chan error, n)
	versions := make(chan int, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := svc.Publish(map[string]any{"tts": map[string]any{"engine": "openai"}}, "admin", "")
			if err != nil {
				errs <- err
				return
			}
			versions <- v.Version
		}()
	}
	wg.Wait()
	close(errs)
	close(versions)
	for err := range errs {
		t.Fatalf("concurrent publish failed: %v", err)
	}
	seen := map[int]bool{}
	for v := range versions {
		if seen[v] {
			t.Fatalf("duplicate version %d", v)
		}
		seen[v] = true
	}
	if len(seen) != n {
		t.Fatalf("got %d versions, want %d", len(seen), n)
	}
}

func TestMigrateLegacyTenantConfig(t *testing.T) {
	st := newStore(t)
	entries := []domain.ConfigEntry{
		{Key: "chat.page_size", Value: "25"},
		{Key: "port", Value: "1"},                         // protected, dropped silently
		{Key: "tls.cert_dir", Value: "/etc/tenant-certs"}, // nested protected, dropped
		{Key: "auth.enterprise.identity.username", Value: "alice"},
	}
	if err := st.SaveTenantConfig(entries); err != nil {
		t.Fatal(err)
	}
	svc := New(st)
	if err := svc.MigrateLegacyTenantConfig(true); err != nil {
		t.Fatal(err)
	}
	draft, _, err := svc.Draft()
	if err != nil {
		t.Fatal(err)
	}
	if draft["chat"] == nil || draft["port"] != nil || draft["tls"] != nil || draft["auth"] != nil {
		t.Fatalf("draft = %+v", draft)
	}
	left, _ := st.LoadTenantConfig()
	if len(left) != 0 {
		t.Fatalf("legacy entries not cleared: %+v", left)
	}

	// Not hosting the config center leaves the legacy rows alone.
	st2 := newStore(t)
	entries2 := []domain.ConfigEntry{{Key: "chat.page_size", Value: "30"}}
	if err := st2.SaveTenantConfig(entries2); err != nil {
		t.Fatal(err)
	}
	svc2 := New(st2)
	if err := svc2.MigrateLegacyTenantConfig(false); err != nil {
		t.Fatal(err)
	}
	if left2, _ := st2.LoadTenantConfig(); len(left2) != 1 {
		t.Fatalf("host=false must not migrate: %+v", left2)
	}

	// A non-empty draft wins: the legacy rows are kept instead of dropped.
	st3 := newStore(t)
	if err := st3.SaveTenantConfig([]domain.ConfigEntry{{Key: "chat.page_size", Value: "31"}}); err != nil {
		t.Fatal(err)
	}
	svc3 := New(st3)
	if err := svc3.SaveDraft(map[string]any{"tts": map[string]any{"engine": "edge"}}); err != nil {
		t.Fatal(err)
	}
	if err := svc3.MigrateLegacyTenantConfig(true); err != nil {
		t.Fatal(err)
	}
	if left3, _ := st3.LoadTenantConfig(); len(left3) != 1 {
		t.Fatalf("draft non-empty must not clear legacy rows: %+v", left3)
	}
	if err := svc.SaveDraft(map[string]any{"port": 1}); err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatalf("draft save should reject protected key, got %v", err)
	}
}
