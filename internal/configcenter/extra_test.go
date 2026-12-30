package configcenter

import (
	"errors"
	"strings"
	"testing"
	"time"

	"clawbench-fleet/internal/domain"
)

func TestExtraPublishVersionsAndValidationBranches(t *testing.T) {
	svc := New(newStore(t))
	if _, err := svc.Publish(map[string]any{"port": 1}, "admin", "bad"); err == nil {
		t.Fatal("publish should reject protected key")
	}
	// Publish(nil) on an empty draft publishes the empty draft.
	v, err := svc.Publish(nil, "admin", "  empty  ")
	if err != nil {
		t.Fatalf("publish empty draft: %v", err)
	}
	if v.Version != 1 || v.Note != "empty" {
		t.Fatalf("published = %+v", v)
	}
	versions, err := svc.Versions()
	if err != nil || len(versions) != 1 {
		t.Fatalf("versions = %+v, %v", versions, err)
	}
}

func TestExtraUserConfigBranches(t *testing.T) {
	svc := New(newStore(t))
	if _, ok, err := svc.UserConfig("  "); err != nil || ok {
		t.Fatalf("empty identity: ok=%v err=%v", ok, err)
	}
	if _, ok, err := svc.UserConfig("bob"); err != nil || ok {
		t.Fatalf("no default fallback: ok=%v err=%v", ok, err)
	}
	if err := svc.SetUserConfig("  ", map[string]any{}); err == nil {
		t.Fatal("empty identity should be rejected")
	}
	if err := svc.SetUserConfig("alice", map[string]any{"port": 1}); err == nil {
		t.Fatal("invalid user config should be rejected")
	}
	if err := svc.SetUserConfig("alice", nil); err != nil {
		t.Fatalf("nil config should become empty map: %v", err)
	}
	list, err := svc.UserConfigs()
	if err != nil || len(list) != 1 || list[0].Identity != "alice" {
		t.Fatalf("user configs = %+v, %v", list, err)
	}
}

func TestExtraMigrateNoLegacyAndBadSection(t *testing.T) {
	// No legacy rows: nothing to migrate, no error.
	svcEmpty := New(newStore(t))
	if err := svcEmpty.MigrateLegacyTenantConfig(true); err != nil {
		t.Fatalf("empty migration: %v", err)
	}

	// A bad section is dropped, the good section survives, and parseValue
	// handles bool/int/float/string values.
	st := newStore(t)
	entries := []domain.ConfigEntry{
		{Key: "chat.page_size", Value: "25"},
		{Key: "welcome_dismissed", Value: "TRUE"},
		{Key: "tts.speed", Value: "1.5"},
		{Key: "tts.engine", Value: "openai"},
		{Key: "auth.enterprise.enabled", Value: "true"},
	}
	if err := st.SaveTenantConfig(entries); err != nil {
		t.Fatal(err)
	}
	svc := New(st)
	if err := svc.MigrateLegacyTenantConfig(true); err != nil {
		t.Fatalf("migration: %v", err)
	}
	draft, _, err := svc.Draft()
	if err != nil {
		t.Fatal(err)
	}
	if draft["auth"] != nil {
		t.Fatalf("bad auth section should be dropped: %+v", draft)
	}
	if got, ok := dig(t, draft, "welcome_dismissed").(bool); !ok || !got {
		t.Fatalf("welcome_dismissed = %+v", draft["welcome_dismissed"])
	}
	if got, ok := dig(t, draft, "tts", "speed").(float64); !ok || got != 1.5 {
		t.Fatalf("tts.speed = %+v", draft["tts"])
	}
	if dig(t, draft, "tts", "engine") != "openai" {
		t.Fatalf("tts.engine = %+v", draft["tts"])
	}
}

func TestExtraItoa(t *testing.T) {
	cases := map[int]string{0: "0", 7: "7", -7: "-7", 1234: "1234", -1234: "-1234"}
	for n, want := range cases {
		if got := itoa(n); got != want {
			t.Fatalf("itoa(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestExtraInstanceIDValidation(t *testing.T) {
	svc := New(newStore(t))
	if _, err := svc.RegisterInstance(domain.ConfigCenterInstance{InstanceID: "  "}); err == nil {
		t.Fatal("empty instance id should be rejected")
	}
	if _, err := svc.RegisterInstance(domain.ConfigCenterInstance{InstanceID: strings.Repeat("a", 129)}); err == nil {
		t.Fatal("overlong instance id should be rejected")
	}
	if _, err := svc.RegisterInstance(domain.ConfigCenterInstance{InstanceID: "bad id"}); err == nil {
		t.Fatal("instance id with space should be rejected")
	}
	if err := validateInstanceID(""); err == nil {
		t.Fatal("validateInstanceID empty")
	}
	if err := validateInstanceID("ok-id_1.2"); err != nil {
		t.Fatalf("valid instance id rejected: %v", err)
	}
}

func TestExtraAuthenticateAndHeartbeatBranches(t *testing.T) {
	svc := New(newStore(t))
	token, err := svc.RegisterInstance(domain.ConfigCenterInstance{
		InstanceID: "inst-a", Name: "node-a", Hostname: "host-a", Version: "1.0.0",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.AuthenticateInstance("inst-a", token); err != nil {
		t.Fatalf("authenticate ok: %v", err)
	}
	if err := svc.AuthenticateInstance("inst-a", "wrong"); !errors.Is(err, ErrInstanceUnauthorized) {
		t.Fatalf("authenticate wrong token: %v", err)
	}
	if err := svc.AuthenticateInstance("missing", token); !errors.Is(err, ErrInstanceNotFound) {
		t.Fatalf("authenticate missing: %v", err)
	}
	// Empty token never matches.
	if err := svc.Heartbeat(domain.ConfigCenterInstance{InstanceID: "inst-a"}, "  "); !errors.Is(err, ErrInstanceUnauthorized) {
		t.Fatalf("empty token heartbeat: %v", err)
	}
	if tokenMatches("", "tok") || tokenMatches("hash", " ") {
		t.Fatal("tokenMatches should reject empty hash or token")
	}
	// An empty heartbeat keeps the previously reported fields.
	if err := svc.Heartbeat(domain.ConfigCenterInstance{InstanceID: "inst-a"}, token); err != nil {
		t.Fatal(err)
	}
	list, err := svc.ListInstances()
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if got := list[0]; got.Name != "node-a" || got.Hostname != "host-a" || got.Version != "1.0.0" {
		t.Fatalf("empty heartbeat lost fields: %+v", got)
	}
}

func TestExtraListInstancesBadLastSeen(t *testing.T) {
	st := newStore(t)
	svc := New(st)
	if err := st.CreateConfigCenterInstance(domain.ConfigCenterInstance{
		InstanceID: "inst-bad", LastSeenAt: "not-a-time",
	}, hashToken("x")); err != nil {
		t.Fatal(err)
	}
	list, err := svc.ListInstances()
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list[0].Online {
		t.Fatalf("unparseable last_seen_at should be offline: %+v", list[0])
	}
	// A recent heartbeat is online.
	if err := st.CreateConfigCenterInstance(domain.ConfigCenterInstance{
		InstanceID: "inst-new", LastSeenAt: time.Now().Format(time.RFC3339),
	}, hashToken("y")); err != nil {
		t.Fatal(err)
	}
	list, err = svc.ListInstances()
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	for _, inst := range list {
		if inst.InstanceID == "inst-new" && !inst.Online {
			t.Fatalf("recent instance should be online: %+v", inst)
		}
	}
}

func TestExtraClosedStoreErrors(t *testing.T) {
	st := newStore(t)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	svc := New(st)
	if _, _, err := svc.Draft(); err == nil {
		t.Fatal("draft on closed store should fail")
	}
	if _, err := svc.Publish(nil, "admin", ""); err == nil {
		t.Fatal("publish on closed store should fail")
	}
	if _, err := svc.Current(); err == nil {
		t.Fatal("current on closed store should fail")
	}
	if _, err := svc.Versions(); err == nil {
		t.Fatal("versions on closed store should fail")
	}
	if _, err := svc.Rollback(1, "admin"); err == nil {
		t.Fatal("rollback on closed store should fail")
	}
	if _, _, err := svc.UserConfig("bob"); err == nil {
		t.Fatal("user config on closed store should fail")
	}
	if _, err := svc.UserConfigs(); err == nil {
		t.Fatal("user configs on closed store should fail")
	}
	if err := svc.MigrateLegacyTenantConfig(true); err == nil {
		t.Fatal("migration on closed store should fail")
	}
	if _, err := svc.RegisterInstance(domain.ConfigCenterInstance{InstanceID: "inst-x"}); err == nil {
		t.Fatal("register on closed store should fail")
	}
	if err := svc.Heartbeat(domain.ConfigCenterInstance{InstanceID: "inst-x"}, "tok"); err == nil {
		t.Fatal("heartbeat on closed store should fail")
	}
	if err := svc.AuthenticateInstance("inst-x", "tok"); err == nil {
		t.Fatal("authenticate on closed store should fail")
	}
	if _, err := svc.ListInstances(); err == nil {
		t.Fatal("list instances on closed store should fail")
	}
}

func TestExtraValidateScalarAndNumberBranches(t *testing.T) {
	if err := ValidateConfig(nil); err == nil {
		t.Fatal("nil config should be rejected")
	}
	bad := []map[string]any{
		{"welcome_dismissed": "yes"},
		{"tts": map[string]any{"speed": "fast"}},
		{"forge": map[string]any{"credentials": map[string]any{"github.com": 1}}},
	}
	for i, cfg := range bad {
		if err := ValidateConfig(cfg); err == nil {
			t.Fatalf("case %d should be rejected: %+v", i, cfg)
		}
	}
	good := []map[string]any{
		{"tts": map[string]any{"speed": 1.5}},
		{"tts": map[string]any{"speed": float32(1.5)}},
		{"chat": map[string]any{"page_size": int(1)}},
		{"chat": map[string]any{"page_size": int64(1)}},
		{"chat": map[string]any{"page_size": int32(1)}},
		{"auth": map[string]any{}},
		{"auth": map[string]any{"enterprise": map[string]any{}}},
	}
	for i, cfg := range good {
		if err := ValidateConfig(cfg); err != nil {
			t.Fatalf("good case %d rejected: %v", i, err)
		}
	}
}

func TestExtraEnterpriseAuthBranches(t *testing.T) {
	ent := func(body map[string]any) map[string]any {
		return map[string]any{"auth": map[string]any{"enterprise": body}}
	}
	bad := []map[string]any{
		ent(map[string]any{"enabled": true}),                 // default kind ldap, missing url
		ent(map[string]any{"enabled": true, "kind": "saml"}), // unknown kind
		ent(map[string]any{"enabled": true, "kind": "ldap"}), // missing ldap
		ent(map[string]any{"enabled": true, "kind": "ldap", "ldap": map[string]any{"url": "https://h", "base_dn": "dc=x"}}),
		ent(map[string]any{"enabled": true, "kind": "ldap", "ldap": map[string]any{"url": "ldap://h:389"}}),
		ent(map[string]any{"enabled": true, "kind": "ldap", "ldap": map[string]any{"url": "ldap://h:389", "base_dn": "dc=x", "user_filter": "uid=foo"}}),
		ent(map[string]any{"enabled": true, "kind": "ldap", "ldap": map[string]any{"url": "ldaps://h:636", "base_dn": "dc=x", "start_tls": true}}),
		ent(map[string]any{"enabled": true, "kind": "oidc"}),
		ent(map[string]any{"enabled": true, "kind": "oidc", "oidc": map[string]any{"issuer": "http://idp.example.com", "client_id": "id", "client_secret": "s"}}),
		ent(map[string]any{"enabled": true, "kind": "oidc", "oidc": map[string]any{"issuer": "https://idp.example.com", "client_secret": "s"}}),
		ent(map[string]any{"enabled": true, "kind": "oidc", "oidc": map[string]any{"issuer": "https://idp.example.com", "client_id": "id"}}),
		ent(map[string]any{"enabled": true, "kind": "oidc", "oidc": map[string]any{
			"issuer": "https://idp.example.com", "client_id": "id", "client_secret": "s", "redirect_url": "not-a-url",
		}}),
		ent(map[string]any{"enabled": true, "offline_grace_days": 91}),
	}
	for i, cfg := range bad {
		if err := ValidateConfig(cfg); err == nil {
			t.Fatalf("case %d should be rejected: %+v", i, cfg)
		}
	}
	good := []map[string]any{
		ent(map[string]any{"enabled": false}),
		ent(map[string]any{"enabled": true, "kind": "ldap", "ldap": map[string]any{"url": "ldap://h:389", "base_dn": "dc=x"}}),
		ent(map[string]any{"enabled": true, "kind": "ldap", "ldap": map[string]any{"url": "ldaps://h:636", "base_dn": "dc=x", "user_filter": "(uid={{username}})"}}),
		ent(map[string]any{"enabled": true, "kind": "oidc", "oidc": map[string]any{
			"issuer": "https://idp.example.com", "client_id": "id", "client_secret": "s", "redirect_url": "https://app.example.com/cb",
		}}),
		ent(map[string]any{"enabled": true, "kind": "oidc", "oidc": map[string]any{
			"issuer": "http://localhost:8080", "client_id": "id", "client_secret": "s",
		}}),
		ent(map[string]any{"enabled": true, "kind": "oidc", "oidc": map[string]any{
			"issuer": "http://127.0.0.1:8080", "client_id": "id", "client_secret": "s",
		}}),
		ent(map[string]any{"enabled": true, "kind": "oidc", "oidc": map[string]any{
			"issuer": "http://[::1]:8080", "client_id": "id", "client_secret": "s",
		}}),
	}
	for i, cfg := range good {
		if err := ValidateConfig(cfg); err != nil {
			t.Fatalf("good case %d rejected: %v", i, err)
		}
	}
	if isLoopbackHost("example.com") {
		t.Fatal("example.com is not loopback")
	}
}

func TestExtraLegacyEntriesAndParseValue(t *testing.T) {
	cfg := LegacyEntriesToConfig([]domain.ConfigEntry{
		{Key: "  ", Value: "x"},
		{Key: "welcome_dismissed", Value: "true"},
		{Key: "chat.auto_rename_enabled", Value: "false"},
		{Key: "chat.page_size", Value: "30"},
		{Key: "tts.speed", Value: "1.5"},
		{Key: "tts.engine", Value: "openai"},
	})
	if got, ok := dig(t, cfg, "welcome_dismissed").(bool); !ok || !got {
		t.Fatalf("welcome_dismissed = %+v", cfg["welcome_dismissed"])
	}
	if got, ok := dig(t, cfg, "chat", "auto_rename_enabled").(bool); !ok || got {
		t.Fatalf("auto_rename_enabled = %+v", cfg["chat"])
	}
	if got, ok := dig(t, cfg, "chat", "page_size").(int); !ok || got != 30 {
		t.Fatalf("page_size = %+v", cfg["chat"])
	}
	if got, ok := dig(t, cfg, "tts", "speed").(float64); !ok || got != 1.5 {
		t.Fatalf("speed = %+v", cfg["tts"])
	}
	if dig(t, cfg, "tts", "engine") != "openai" {
		t.Fatalf("engine = %+v", cfg["tts"])
	}
	if _, err := parseInt("x"); err == nil {
		t.Fatal("parseInt should fail on x")
	}
	if _, err := parseFloat("x"); err == nil {
		t.Fatal("parseFloat should fail on x")
	}
	if f, err := parseFloat("2.5"); err != nil || f != 2.5 {
		t.Fatalf("parseFloat(2.5) = %v, %v", f, err)
	}
}
