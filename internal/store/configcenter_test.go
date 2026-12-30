package store

import (
	"encoding/json"
	"strings"
	"testing"

	"clawbench-fleet/internal/domain"
)

func TestConfigCenterDraftRoundTrip(t *testing.T) {
	st := openTestStore(t)

	cfg, updatedAt, err := st.LoadConfigCenterDraft()
	if err != nil || cfg == nil || len(cfg) != 0 || updatedAt != "" {
		t.Fatalf("empty draft = %+v updatedAt=%q err=%v", cfg, updatedAt, err)
	}

	if err := st.SaveConfigCenterDraft(nil); err != nil {
		t.Fatal(err)
	}
	cfg, updatedAt, err = st.LoadConfigCenterDraft()
	if err != nil || cfg == nil || len(cfg) != 0 || updatedAt == "" {
		t.Fatalf("nil draft = %+v updatedAt=%q err=%v", cfg, updatedAt, err)
	}

	if err := st.SaveConfigCenterDraft(map[string]any{"model": "gpt"}); err != nil {
		t.Fatal(err)
	}
	cfg, _, err = st.LoadConfigCenterDraft()
	if err != nil || cfg["model"] != "gpt" {
		t.Fatalf("saved draft = %+v err=%v", cfg, err)
	}

	if err := st.SaveConfigCenterDraft(map[string]any{"bad": func() {}}); err == nil {
		t.Fatal("saving an unmarshalable draft should fail")
	}

	if _, err := st.db.Exec(`UPDATE config_center_draft SET config_json='{not json' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.LoadConfigCenterDraft(); err == nil || !strings.Contains(err.Error(), "corrupted") {
		t.Fatalf("corrupted draft err = %v", err)
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.LoadConfigCenterDraft(); err == nil {
		t.Fatal("load on a closed store should fail")
	}
	if err := st.SaveConfigCenterDraft(map[string]any{}); err == nil {
		t.Fatal("save on a closed store should fail")
	}
}

func TestConfigCenterVersions(t *testing.T) {
	st := openTestStore(t)

	if _, ok, err := st.LatestConfigCenterVersion(); err != nil || ok {
		t.Fatalf("empty latest ok=%v err=%v", ok, err)
	}
	if _, ok, err := st.ConfigCenterVersionByNumber(1); err != nil || ok {
		t.Fatalf("missing by number ok=%v err=%v", ok, err)
	}

	v1, err := st.InsertConfigCenterVersion(map[string]any{"a": 1}, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	if v1.Version != 1 || v1.PublishedBy != "alice" || v1.Note != "first" || v1.PublishedAt == "" || v1.Config["a"] != 1 {
		t.Fatalf("v1 = %+v", v1)
	}
	v2, err := st.InsertConfigCenterVersion(nil, "bob", "")
	if err != nil {
		t.Fatal(err)
	}
	if v2.Version != 2 || v2.Config == nil || len(v2.Config) != 0 {
		t.Fatalf("v2 = %+v", v2)
	}

	latest, ok, err := st.LatestConfigCenterVersion()
	if err != nil || !ok || latest.Version != 2 || latest.PublishedBy != "bob" {
		t.Fatalf("latest = %+v ok=%v err=%v", latest, ok, err)
	}
	byNum, ok, err := st.ConfigCenterVersionByNumber(1)
	if err != nil || !ok || byNum.Note != "first" || byNum.Config["a"] != float64(1) {
		t.Fatalf("by number = %+v ok=%v err=%v", byNum, ok, err)
	}
	if _, ok, err := st.ConfigCenterVersionByNumber(99); err != nil || ok {
		t.Fatalf("missing version ok=%v err=%v", ok, err)
	}
	list, err := st.ListConfigCenterVersions()
	if err != nil || len(list) != 2 || list[0].Version != 2 || list[1].Version != 1 {
		t.Fatalf("list = %+v err=%v", list, err)
	}

	if _, err := st.InsertConfigCenterVersion(map[string]any{"bad": func() {}}, "", ""); err == nil {
		t.Fatal("inserting an unmarshalable config should fail")
	}

	if _, err := st.db.Exec(`UPDATE config_center_versions SET config_json='bad' WHERE version=2`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.LatestConfigCenterVersion(); err == nil || !strings.Contains(err.Error(), "corrupted") {
		t.Fatalf("corrupted latest err = %v", err)
	}
	if _, _, err := st.ConfigCenterVersionByNumber(2); err == nil || !strings.Contains(err.Error(), "corrupted") {
		t.Fatalf("corrupted by number err = %v", err)
	}
	if _, err := st.ListConfigCenterVersions(); err == nil || !strings.Contains(err.Error(), "corrupted") {
		t.Fatalf("corrupted list err = %v", err)
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertConfigCenterVersion(nil, "", ""); err == nil {
		t.Fatal("insert on a closed store should fail")
	}
	if _, _, err := st.LatestConfigCenterVersion(); err == nil {
		t.Fatal("latest on a closed store should fail")
	}
	if _, _, err := st.ConfigCenterVersionByNumber(1); err == nil {
		t.Fatal("by number on a closed store should fail")
	}
	if _, err := st.ListConfigCenterVersions(); err == nil {
		t.Fatal("list on a closed store should fail")
	}
}

func TestConfigCenterUserConfigs(t *testing.T) {
	st := openTestStore(t)

	if _, ok, err := st.LoadConfigCenterUserConfig("alice"); err != nil || ok {
		t.Fatalf("missing user config ok=%v err=%v", ok, err)
	}
	if err := st.SaveConfigCenterUserConfig("alice", nil); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.LoadConfigCenterUserConfig("alice")
	if err != nil || !ok || got.Identity != "alice" || got.Config == nil || len(got.Config) != 0 || got.UpdatedAt == "" {
		t.Fatalf("empty user config = %+v ok=%v err=%v", got, ok, err)
	}
	if err := st.SaveConfigCenterUserConfig("alice", map[string]any{"theme": "dark"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveConfigCenterUserConfig("bob", map[string]any{"theme": "light"}); err != nil {
		t.Fatal(err)
	}
	got, ok, err = st.LoadConfigCenterUserConfig("alice")
	if err != nil || !ok || got.Config["theme"] != "dark" {
		t.Fatalf("alice config = %+v ok=%v err=%v", got, ok, err)
	}
	list, err := st.ListConfigCenterUserConfigs()
	if err != nil || len(list) != 2 || list[0].Identity != "alice" || list[1].Identity != "bob" {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	if err := st.DeleteConfigCenterUserConfig("bob"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.LoadConfigCenterUserConfig("bob"); err != nil || ok {
		t.Fatalf("deleted user config ok=%v err=%v", ok, err)
	}
	if err := st.SaveConfigCenterUserConfig("carol", map[string]any{"bad": func() {}}); err == nil {
		t.Fatal("saving an unmarshalable user config should fail")
	}

	if _, err := st.db.Exec(`UPDATE config_center_user_configs SET config_json='nope' WHERE identity='alice'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.LoadConfigCenterUserConfig("alice"); err == nil || !strings.Contains(err.Error(), "corrupted") {
		t.Fatalf("corrupted load err = %v", err)
	}
	if _, err := st.ListConfigCenterUserConfigs(); err == nil || !strings.Contains(err.Error(), "corrupted") {
		t.Fatalf("corrupted list err = %v", err)
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.LoadConfigCenterUserConfig("alice"); err == nil {
		t.Fatal("load on a closed store should fail")
	}
	if err := st.SaveConfigCenterUserConfig("x", map[string]any{}); err == nil {
		t.Fatal("save on a closed store should fail")
	}
	if err := st.DeleteConfigCenterUserConfig("x"); err == nil {
		t.Fatal("delete on a closed store should fail")
	}
	if _, err := st.ListConfigCenterUserConfigs(); err == nil {
		t.Fatal("list on a closed store should fail")
	}
}

func TestConfigCenterUserProfiles(t *testing.T) {
	st := openTestStore(t)

	if _, ok, err := st.LoadConfigCenterUserProfile("u1"); err != nil || ok {
		t.Fatalf("missing profile ok=%v err=%v", ok, err)
	}

	p := domain.ConfigCenterUserProfile{
		Identity: "u1", Username: "alice", DisplayName: "Alice", Email: "a@example.com",
		Department: "eng", EmployeeID: "E1", Title: "dev", Source: "directory",
		VerifiedAt: "2026-01-01T00:00:00Z",
	}
	if err := st.UpsertConfigCenterUserProfile(p); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.LoadConfigCenterUserProfile("u1")
	if err != nil || !ok {
		t.Fatalf("load profile ok=%v err=%v", ok, err)
	}
	if got.Username != "alice" || got.DisplayName != "Alice" || got.Email != "a@example.com" ||
		got.Department != "eng" || got.EmployeeID != "E1" || got.Title != "dev" ||
		got.Source != "directory" || got.VerifiedAt != "2026-01-01T00:00:00Z" || got.UpdatedAt == "" {
		t.Fatalf("profile = %+v", got)
	}

	p.DisplayName = "Alice B"
	p.UpdatedAt = "2026-02-02T00:00:00Z"
	if err := st.UpsertConfigCenterUserProfile(p); err != nil {
		t.Fatal(err)
	}
	got, ok, err = st.LoadConfigCenterUserProfile("u1")
	if err != nil || !ok || got.DisplayName != "Alice B" || got.UpdatedAt != "2026-02-02T00:00:00Z" {
		t.Fatalf("updated profile = %+v ok=%v err=%v", got, ok, err)
	}

	if err := st.UpsertConfigCenterUserProfile(domain.ConfigCenterUserProfile{Identity: "u2", Username: "bob"}); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListConfigCenterUserProfiles()
	if err != nil || len(list) != 2 || list[0].Identity != "u1" || list[1].Identity != "u2" {
		t.Fatalf("list = %+v err=%v", list, err)
	}

	if _, err := st.db.Exec(`CREATE TRIGGER fail_profile_insert BEFORE INSERT ON config_center_user_profiles
		BEGIN SELECT RAISE(ABORT, 'no insert'); END`); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertConfigCenterUserProfile(domain.ConfigCenterUserProfile{Identity: "u3"}); err == nil {
		t.Fatal("upsert blocked by trigger should fail")
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.LoadConfigCenterUserProfile("u1"); err == nil {
		t.Fatal("load on a closed store should fail")
	}
	if err := st.UpsertConfigCenterUserProfile(domain.ConfigCenterUserProfile{Identity: "u1"}); err == nil {
		t.Fatal("upsert on a closed store should fail")
	}
	if _, err := st.ListConfigCenterUserProfiles(); err == nil {
		t.Fatal("list on a closed store should fail")
	}
}

func TestConfigCenterInstances(t *testing.T) {
	st := openTestStore(t)

	if _, _, ok, err := st.LoadConfigCenterInstance("i1"); err != nil || ok {
		t.Fatalf("missing instance ok=%v err=%v", ok, err)
	}

	inst := domain.ConfigCenterInstance{
		InstanceID: "i1", Name: "n1", Hostname: "h1", Version: "v1", AppliedConfigVersion: 3,
	}
	if err := st.CreateConfigCenterInstance(inst, "hash1"); err != nil {
		t.Fatal(err)
	}
	got, hash, ok, err := st.LoadConfigCenterInstance("i1")
	if err != nil || !ok || hash != "hash1" || got.Name != "n1" || got.Hostname != "h1" ||
		got.Version != "v1" || got.AppliedConfigVersion != 3 || got.FirstSeenAt == "" ||
		got.LastSeenAt == "" || got.Meta == nil || len(got.Meta) != 0 {
		t.Fatalf("instance = %+v hash=%q ok=%v err=%v", got, hash, ok, err)
	}

	inst2 := domain.ConfigCenterInstance{
		InstanceID: "i2", Name: "n2", Hostname: "h2", Version: "v2", AppliedConfigVersion: 4,
		FirstSeenAt: "2026-01-01T00:00:00Z", LastSeenAt: "2026-01-02T00:00:00Z",
		Meta: map[string]any{"os": "linux"},
	}
	if err := st.CreateConfigCenterInstance(inst2, "hash2"); err != nil {
		t.Fatal(err)
	}
	got, _, ok, err = st.LoadConfigCenterInstance("i2")
	if err != nil || !ok || got.FirstSeenAt != "2026-01-01T00:00:00Z" || got.LastSeenAt != "2026-01-02T00:00:00Z" {
		t.Fatalf("instance2 = %+v ok=%v err=%v", got, ok, err)
	}
	if os, isString := got.Meta["os"].(string); !isString || os != "linux" {
		t.Fatalf("instance2 meta = %+v", got.Meta)
	}

	if err := st.CreateConfigCenterInstance(inst, "dup"); err == nil {
		t.Fatal("duplicate instance id should fail")
	}
	if err := st.CreateConfigCenterInstance(domain.ConfigCenterInstance{
		InstanceID: "bad", Meta: map[string]any{"ch": make(chan int)},
	}, ""); err == nil {
		t.Fatal("unmarshalable instance meta should fail")
	}

	inst2.Name = "renamed"
	inst2.AppliedConfigVersion = 5
	inst2.Meta = map[string]any{"os": "darwin"}
	if err := st.UpdateConfigCenterInstanceHeartbeat(inst2); err != nil {
		t.Fatal(err)
	}
	got, _, _, err = st.LoadConfigCenterInstance("i2")
	if err != nil || got.Name != "renamed" || got.AppliedConfigVersion != 5 || got.Meta["os"] != "darwin" || got.LastSeenAt == "" {
		t.Fatalf("heartbeat instance = %+v err=%v", got, err)
	}
	inst2.Meta = nil
	if err := st.UpdateConfigCenterInstanceHeartbeat(inst2); err != nil {
		t.Fatal(err)
	}
	got, _, _, err = st.LoadConfigCenterInstance("i2")
	if err != nil || got.Meta == nil || len(got.Meta) != 0 {
		t.Fatalf("heartbeat without meta = %+v err=%v", got, err)
	}
	if err := st.UpdateConfigCenterInstanceHeartbeat(domain.ConfigCenterInstance{
		InstanceID: "i2", Meta: map[string]any{"ch": make(chan int)},
	}); err == nil {
		t.Fatal("unmarshalable heartbeat meta should fail")
	}

	list, err := st.ListConfigCenterInstances()
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v err=%v", list, err)
	}

	if _, err := st.db.Exec(`UPDATE config_center_instances SET meta_json='{bad' WHERE instance_id='i1'`); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.LoadConfigCenterInstance("i1"); err == nil || !strings.Contains(err.Error(), "corrupted") {
		t.Fatalf("corrupted instance load err = %v", err)
	}
	if _, err := st.ListConfigCenterInstances(); err == nil || !strings.Contains(err.Error(), "corrupted") {
		t.Fatalf("corrupted instance list err = %v", err)
	}

	if _, err := st.db.Exec(`UPDATE config_center_instances SET meta_json='' WHERE instance_id='i1'`); err != nil {
		t.Fatal(err)
	}
	got, _, ok, err = st.LoadConfigCenterInstance("i1")
	if err != nil || !ok || got.Meta == nil || len(got.Meta) != 0 {
		t.Fatalf("empty meta instance = %+v ok=%v err=%v", got, ok, err)
	}

	if err := st.DeleteConfigCenterInstance("i2"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, err := st.LoadConfigCenterInstance("i2"); err != nil || ok {
		t.Fatalf("deleted instance ok=%v err=%v", ok, err)
	}
	if err := st.DeleteConfigCenterInstance("does-not-exist"); err != nil {
		t.Fatal(err)
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateConfigCenterInstance(domain.ConfigCenterInstance{InstanceID: "x"}, ""); err == nil {
		t.Fatal("create on a closed store should fail")
	}
	if _, _, _, err := st.LoadConfigCenterInstance("x"); err == nil {
		t.Fatal("load on a closed store should fail")
	}
	if err := st.UpdateConfigCenterInstanceHeartbeat(domain.ConfigCenterInstance{InstanceID: "x"}); err == nil {
		t.Fatal("heartbeat on a closed store should fail")
	}
	if _, err := st.ListConfigCenterInstances(); err == nil {
		t.Fatal("list on a closed store should fail")
	}
	if err := st.DeleteConfigCenterInstance("x"); err == nil {
		t.Fatal("delete on a closed store should fail")
	}
}

func TestMarketPreviewAndDownloadCounter(t *testing.T) {
	st := openTestStore(t)

	item := domain.MarketItem{Kind: domain.MarketKindApps, ID: "preview", Name: "Preview"}
	ver := domain.MarketVersion{
		Version: "1.0.0", SHA256: "ccc", SizeBytes: 5, FilePath: "apps/preview/1.0.0.zip",
		Preview: json.RawMessage(`{"readme":"hi"}`),
	}
	if err := st.SaveMarketVersion(item, ver); err != nil {
		t.Fatal(err)
	}

	list, err := st.ListMarketItems(domain.MarketKindApps)
	if err != nil || len(list) != 1 || string(list[0].Preview) != `{"readme":"hi"}` {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	detail, err := st.GetMarketItem(domain.MarketKindApps, "preview")
	if err != nil || string(detail.Preview) != `{"readme":"hi"}` || len(detail.Versions) != 1 {
		t.Fatalf("detail = %+v err=%v", detail, err)
	}
	gotVer, err := st.GetMarketVersion(domain.MarketKindApps, "preview", "")
	if err != nil || string(gotVer.Preview) != `{"readme":"hi"}` {
		t.Fatalf("version = %+v err=%v", gotVer, err)
	}

	if err := st.AddMarketDownload(domain.MarketKindApps, "preview"); err != nil {
		t.Fatal(err)
	}
	detail, err = st.GetMarketItem(domain.MarketKindApps, "preview")
	if err != nil || detail.Downloads != 1 {
		t.Fatalf("downloads = %+v err=%v", detail, err)
	}

	versions, err := st.marketVersions(domain.MarketKindApps, "missing")
	if err != nil || len(versions) != 0 {
		t.Fatalf("missing versions = %+v err=%v", versions, err)
	}
	if _, err := st.DeleteMarketItem(domain.MarketKindApps, "missing"); err == nil {
		t.Fatal("delete of a missing item should fail")
	}
	if got := decodeMarketStrings("null"); len(got) != 0 {
		t.Fatalf("null decode = %+v", got)
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.AddMarketDownload(domain.MarketKindApps, "preview"); err == nil {
		t.Fatal("download on a closed store should fail")
	}
}
