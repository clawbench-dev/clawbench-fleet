package configcenter

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

// dig walks a nested config map and fails the test instead of panicking when a
// segment is missing or has the wrong type.
func dig(t *testing.T, cfg map[string]any, path ...string) any {
	t.Helper()
	var cur any = cfg
	for _, seg := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			t.Fatalf("config path %v: %q is not an object in %+v", path, seg, cfg)
		}
		cur = m[seg]
	}
	return cur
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
		"auth": map[string]any{"enterprise": map[string]any{
			"enabled": true, "kind": "oidc",
			"oidc": map[string]any{
				"issuer": "https://idp.example.com", "client_id": "id", "client_secret": "secret",
			},
		}},
		"markets": map[string]any{"apps": map[string]any{"sources": []any{map[string]any{"id": "x"}}}},
		"tts":     map[string]any{"engine": "openai"},
	}
	if err := ValidateConfig(good); err != nil {
		t.Fatalf("good config rejected: %v", err)
	}
}

func TestValidateConfigRejectsWrongTypesAndBadEnterpriseAuth(t *testing.T) {
	bad := []map[string]any{
		{"chat": map[string]any{"page_size": "abc"}},
		{"chat": []any{}},
		{"markets": map[string]any{"apps": map[string]any{"sources": map[string]any{"id": "x"}}}},
		{"webhook": map[string]any{"headers": map[string]any{"X-A": "b"}}},
		{"chat": map[string]any{"page_size": 1.5}},
		{"auth": map[string]any{"enterprise": map[string]any{"enabled": true, "kind": "oidc"}}},
		{"auth": map[string]any{"enterprise": map[string]any{"enabled": true, "kind": "ldap", "ldap": map[string]any{"url": "https://x", "base_dn": "dc=x"}}}},
		{"tls": map[string]any{"cert_dir": "/x"}},
	}
	for i, cfg := range bad {
		if err := ValidateConfig(cfg); err == nil {
			t.Fatalf("case %d should be rejected: %+v", i, cfg)
		}
	}
	good := map[string]any{
		"welcome_dismissed": true,
		"forge":             map[string]any{"credentials": map[string]any{"github.com": "tok"}},
		"mcp": map[string]any{"servers": []any{map[string]any{
			"name": "srv", "command": "npx", "env": map[string]any{"FOO": "bar"},
		}}},
	}
	if err := ValidateConfig(good); err != nil {
		t.Fatalf("good config rejected: %v", err)
	}
	if err := ValidateConfig(map[string]any{"tls": map[string]any{"cert_dir": "/x"}}); err == nil || !strings.Contains(err.Error(), "tls.cert_dir") {
		t.Fatalf("protected nested error should name tls.cert_dir, got %v", err)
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

func TestDefaultUserConfigFallback(t *testing.T) {
	svc := New(newStore(t))
	if err := svc.SetUserConfig("default", map[string]any{"chat": map[string]any{"page_size": 30}}); err != nil {
		t.Fatal(err)
	}
	u, ok, err := svc.UserConfig("bob")
	if err != nil || !ok {
		t.Fatalf("bob should get default config: ok=%v err=%v", ok, err)
	}
	if got, ok := dig(t, u.Config, "chat", "page_size").(float64); !ok || got != 30 {
		t.Fatalf("default config = %+v", u.Config)
	}
	if err := svc.SetUserConfig("alice", map[string]any{"chat": map[string]any{"page_size": 99}}); err != nil {
		t.Fatal(err)
	}
	ua, _, _ := svc.UserConfig("alice")
	if got, ok := dig(t, ua.Config, "chat", "page_size").(float64); !ok || got != 99 {
		t.Fatalf("specific config should win: %+v", ua.Config)
	}
	if err := svc.DeleteUserConfig("alice"); err != nil {
		t.Fatal(err)
	}
	ua, _, _ = svc.UserConfig("alice")
	if got, ok := dig(t, ua.Config, "chat", "page_size").(float64); !ok || got != 30 {
		t.Fatalf("deleted user should fall back to default: %+v", ua.Config)
	}
}

func TestMigrateLegacySkipsBadEntries(t *testing.T) {
	st := newStore(t)
	entries := []domain.ConfigEntry{
		{Key: "chat.page_size", Value: "25"},
		{Key: "chat.page_sizee", Value: "1"}, // typo: skip, do not block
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
	chat, _ := draft["chat"].(map[string]any)
	if chat == nil || chat["page_size"] == nil {
		t.Fatalf("valid entry not migrated: %+v", draft)
	}
	if _, bad := chat["page_sizee"]; bad {
		t.Fatalf("bad entry migrated: %+v", chat)
	}
	if left, _ := st.LoadTenantConfig(); len(left) != 0 {
		t.Fatalf("legacy rows not cleared: %+v", left)
	}
}

func TestPublishVersionsRollbackAndUserConfig(t *testing.T) {
	svc := New(newStore(t))
	if _, err := svc.Current(); !errors.Is(err, ErrNoPublished) {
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
	if dig(t, cur.Config, "tts", "engine") != "openai" {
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
	if _, err := svc.Rollback(99, "admin"); !errors.Is(err, ErrVersionNotFound) {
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
	for range n {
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

func TestInstanceRegisterHeartbeatAndOnline(t *testing.T) {
	st := newStore(t)
	svc := New(st)
	token, err := svc.RegisterInstance(domain.ConfigCenterInstance{
		InstanceID: "inst-1", Name: "node-a", Hostname: "host-a", Version: "1.0.0", AppliedConfigVersion: 3,
	})
	if err != nil || token == "" {
		t.Fatalf("register: token=%q err=%v", token, err)
	}
	if _, err := svc.RegisterInstance(domain.ConfigCenterInstance{InstanceID: "inst-1"}); !errors.Is(err, ErrInstanceExists) {
		t.Fatalf("duplicate register err = %v", err)
	}
	if err := svc.Heartbeat(domain.ConfigCenterInstance{InstanceID: "inst-1"}, "wrong"); !errors.Is(err, ErrInstanceUnauthorized) {
		t.Fatalf("wrong token err = %v", err)
	}
	if err := svc.Heartbeat(domain.ConfigCenterInstance{InstanceID: "missing"}, token); !errors.Is(err, ErrInstanceNotFound) {
		t.Fatalf("missing instance err = %v", err)
	}
	if err := svc.Heartbeat(domain.ConfigCenterInstance{
		InstanceID: "inst-1", Version: "1.1.0", AppliedConfigVersion: 4, Meta: map[string]any{"plugins": 2},
	}, token); err != nil {
		t.Fatal(err)
	}
	list, err := svc.ListInstances()
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	got := list[0]
	if !got.Online || got.Version != "1.1.0" || got.AppliedConfigVersion != 4 || got.Name != "node-a" {
		t.Fatalf("instance = %+v", got)
	}
	if n, ok := got.Meta["plugins"].(float64); !ok || n != 2 {
		t.Fatalf("meta = %+v", got.Meta)
	}
	// An instance whose last heartbeat is older than the window shows offline.
	old := time.Now().Add(-2 * InstanceHeartbeatWindow).Format(time.RFC3339)
	if err := st.CreateConfigCenterInstance(domain.ConfigCenterInstance{InstanceID: "inst-old", LastSeenAt: old}, hashToken("x")); err != nil {
		t.Fatal(err)
	}
	list, err = svc.ListInstances()
	if err != nil || len(list) != 2 {
		t.Fatalf("list after old = %+v, %v", list, err)
	}
	for _, inst := range list {
		if inst.InstanceID == "inst-old" && inst.Online {
			t.Fatalf("old instance should be offline: %+v", inst)
		}
	}
	if err := svc.DeleteInstance("inst-1"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Heartbeat(domain.ConfigCenterInstance{InstanceID: "inst-1"}, token); !errors.Is(err, ErrInstanceNotFound) {
		t.Fatalf("heartbeat after delete err = %v", err)
	}
}

func TestUserProfileReportAndRead(t *testing.T) {
	st := newStore(t)
	svc := New(st)
	if err := svc.ReportUserProfile("alice", domain.ConfigCenterUserProfile{
		Username: "alice", DisplayName: "Alice Zhang", Email: "alice@example.com",
		Department: "研发部", EmployeeID: "10086", Title: "工程师", Source: "oidc", VerifiedAt: "2026-12-30T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	p, ok, err := svc.UserProfile("alice")
	if err != nil || !ok {
		t.Fatalf("profile = %+v ok=%v err=%v", p, ok, err)
	}
	if p.Identity != "alice" || p.DisplayName != "Alice Zhang" || p.Department != "研发部" || p.UpdatedAt == "" {
		t.Fatalf("profile = %+v", p)
	}
	// A later login updates the same row.
	if err := svc.ReportUserProfile("alice", domain.ConfigCenterUserProfile{Username: "alice", DisplayName: "Alice Zhang", Department: "产品部"}); err != nil {
		t.Fatal(err)
	}
	p, _, _ = svc.UserProfile("alice")
	if p.Department != "产品部" {
		t.Fatalf("profile not updated: %+v", p)
	}
	list, err := svc.UserProfiles()
	if err != nil || len(list) != 1 {
		t.Fatalf("profiles = %+v, %v", list, err)
	}
	if _, ok, _ := svc.UserProfile("nobody"); ok {
		t.Fatal("unknown identity should not exist")
	}
}
