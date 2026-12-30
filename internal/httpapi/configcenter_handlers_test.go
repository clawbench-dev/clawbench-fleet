package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"clawbench-fleet/internal/configcenter"
	"clawbench-fleet/internal/domain"
)

// enableConfigCenter turns this platform into a config center host and gives
// it a reachable public URL (loopback is rejected by the settings validator).
func enableConfigCenter(t *testing.T, c *client) {
	t.Helper()
	var got struct {
		Settings domain.Settings `json:"settings"`
	}
	if status := c.json(http.MethodGet, "/api/settings", nil, &got); status != http.StatusOK {
		t.Fatalf("get settings = %d", status)
	}
	next := got.Settings
	next.HostConfigCenter = true
	next.ConfigCenterPublicURL = "https://fleet.example.com:30000"
	if status, body := c.request(http.MethodPatch, "/api/settings", next); status != http.StatusOK {
		t.Fatalf("enable config center = %d %s", status, body)
	}
}

// doWithHeaders sends a JSON request with extra headers and returns the raw
// status and body. Used for the instance-token endpoints.
func postWithHeaders(t *testing.T, c *client, path string, body any, headers map[string]string) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, c.srv.URL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", c.srv.URL)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, data
}

func TestConfigCenterPublicEndpointsNotHosting(t *testing.T) {
	c, _ := newTestClient(t)
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/config-center/bootstrap", nil},
		{http.MethodGet, "/api/config-center/users/alice/config", nil},
		{http.MethodGet, "/api/config-center/users/alice/profile", nil},
		{http.MethodPost, "/api/config-center/users/alice/profile", map[string]any{}},
		{http.MethodPost, "/api/config-center/instances/register", map[string]any{"instance_id": "inst-a"}},
		{http.MethodPost, "/api/config-center/instances/heartbeat", map[string]any{"instance_id": "inst-a"}},
	} {
		if status, body := c.request(tc.method, tc.path, tc.body); status != http.StatusNotFound {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, status, body)
		}
	}
}

func TestConfigCenterAdminDraftPublishAndRollback(t *testing.T) {
	c, _ := newTestClient(t)
	enableConfigCenter(t, c)

	// Nothing published yet.
	if status, body := c.request(http.MethodGet, "/api/config-center/bootstrap", nil); status != http.StatusNotFound {
		t.Fatalf("bootstrap before publish = %d %s", status, body)
	}
	var draft struct {
		Config    map[string]any `json:"config"`
		UpdatedAt string         `json:"updated_at"`
	}
	if status := c.json(http.MethodGet, "/api/config-center/admin/draft", nil, &draft); status != http.StatusOK || len(draft.Config) != 0 {
		t.Fatalf("empty draft = %d %+v", status, draft)
	}

	// A protected key is rejected before it reaches the draft.
	if status, body := c.request(http.MethodPut, "/api/config-center/admin/draft", map[string]any{
		"config": map[string]any{"port": 20000},
	}); status != http.StatusBadRequest {
		t.Fatalf("protected draft = %d %s", status, body)
	}
	if status, body := c.request(http.MethodPut, "/api/config-center/admin/draft", map[string]any{
		"config": map[string]any{"tts": map[string]any{"engine": "openai"}},
	}); status != http.StatusOK {
		t.Fatalf("save draft = %d %s", status, body)
	}

	// Publishing with no body publishes the saved draft.
	var v1 domain.ConfigCenterVersion
	if status := c.json(http.MethodPost, "/api/config-center/admin/publish", nil, &v1); status != http.StatusCreated || v1.Version != 1 {
		t.Fatalf("publish draft = %d %+v", status, v1)
	}

	// An invalid inline config is rejected.
	if status, body := c.request(http.MethodPost, "/api/config-center/admin/publish", map[string]any{
		"config": map[string]any{"not_a_key": 1},
	}); status != http.StatusBadRequest {
		t.Fatalf("publish invalid config = %d %s", status, body)
	}

	var v2 domain.ConfigCenterVersion
	if status := c.json(http.MethodPost, "/api/config-center/admin/publish", map[string]any{
		"note":   "second",
		"config": map[string]any{"tts": map[string]any{"engine": "edge"}},
	}, &v2); status != http.StatusCreated || v2.Version != 2 {
		t.Fatalf("publish inline config = %d %+v", status, v2)
	}

	var versions struct {
		Versions []domain.ConfigCenterVersion `json:"versions"`
	}
	if status := c.json(http.MethodGet, "/api/config-center/admin/versions", nil, &versions); status != http.StatusOK || len(versions.Versions) != 2 {
		t.Fatalf("versions = %d %+v", status, versions)
	}

	for _, raw := range []string{"abc", "0", "-1"} {
		if status, body := c.request(http.MethodPost, "/api/config-center/admin/versions/"+raw+"/rollback", nil); status != http.StatusBadRequest {
			t.Fatalf("rollback %q = %d %s", raw, status, body)
		}
	}
	if status, body := c.request(http.MethodPost, "/api/config-center/admin/versions/99/rollback", nil); status != http.StatusNotFound {
		t.Fatalf("rollback missing version = %d %s", status, body)
	}
	var v3 domain.ConfigCenterVersion
	if status := c.json(http.MethodPost, "/api/config-center/admin/versions/1/rollback", nil, &v3); status != http.StatusCreated || v3.Version != 3 {
		t.Fatalf("rollback = %d %+v", status, v3)
	}

	// Bootstrap serves the latest published version with the platform's hosted
	// market sources merged in.
	var boot domain.ConfigCenterBootstrap
	if status := c.json(http.MethodGet, "/api/config-center/bootstrap", nil, &boot); status != http.StatusOK || boot.Version != 3 {
		t.Fatalf("bootstrap = %d %+v", status, boot)
	}
	if markets, ok := boot.Config["markets"].(map[string]any); !ok || len(markets) == 0 {
		t.Fatalf("hosted markets missing from bootstrap: %+v", boot.Config)
	}
	if tts, ok := boot.Config["tts"].(map[string]any); !ok || tts["engine"] != "openai" {
		t.Fatalf("rollback did not restore version 1: %+v", boot.Config)
	}

	var meta map[string]any
	if status := c.json(http.MethodGet, "/api/config-center/admin/meta", nil, &meta); status != http.StatusOK {
		t.Fatalf("meta = %d %+v", status, meta)
	}
	if meta["host_config_center"] != true || meta["current_version"] != float64(3) {
		t.Fatalf("meta = %+v", meta)
	}
}

func TestConfigCenterUserConfigEndpoints(t *testing.T) {
	c, _ := newTestClient(t)
	enableConfigCenter(t, c)

	// An identity with no override reads back as an empty config, both through
	// the admin and the public endpoint.
	var missing struct {
		Identity string         `json:"identity"`
		Config   map[string]any `json:"config"`
	}
	if status := c.json(http.MethodGet, "/api/config-center/admin/users/nobody", nil, &missing); status != http.StatusOK || missing.Identity != "nobody" || len(missing.Config) != 0 {
		t.Fatalf("admin missing user = %d %+v", status, missing)
	}
	if status := c.json(http.MethodGet, "/api/config-center/users/nobody/config", nil, &missing); status != http.StatusOK || missing.Identity != "nobody" || len(missing.Config) != 0 {
		t.Fatalf("public missing user = %d %+v", status, missing)
	}

	if status, body := c.request(http.MethodPut, "/api/config-center/admin/users/alice", map[string]any{
		"config": map[string]any{"tts": map[string]any{"engine": "edge"}},
	}); status != http.StatusOK {
		t.Fatalf("put user = %d %s", status, body)
	}
	if status, body := c.request(http.MethodPut, "/api/config-center/admin/users/alice", map[string]any{
		"config": map[string]any{"port": 1},
	}); status != http.StatusBadRequest {
		t.Fatalf("put invalid user config = %d %s", status, body)
	}

	var got struct {
		Identity string         `json:"identity"`
		Config   map[string]any `json:"config"`
	}
	if status := c.json(http.MethodGet, "/api/config-center/users/alice/config", nil, &got); status != http.StatusOK || got.Identity != "alice" || got.Config["tts"] == nil {
		t.Fatalf("public user config = %d %+v", status, got)
	}
	var adminUser domain.ConfigCenterUserConfig
	if status := c.json(http.MethodGet, "/api/config-center/admin/users/alice", nil, &adminUser); status != http.StatusOK || adminUser.Config["tts"] == nil {
		t.Fatalf("admin user config = %d %+v", status, adminUser)
	}

	var users struct {
		Users []domain.ConfigCenterUserConfig `json:"users"`
	}
	if status := c.json(http.MethodGet, "/api/config-center/admin/users", nil, &users); status != http.StatusOK || len(users.Users) != 1 {
		t.Fatalf("users = %d %+v", status, users)
	}

	if status, body := c.request(http.MethodDelete, "/api/config-center/admin/users/alice", nil); status != http.StatusOK {
		t.Fatalf("delete user = %d %s", status, body)
	}
	if status := c.json(http.MethodGet, "/api/config-center/admin/users/alice", nil, &missing); status != http.StatusOK || len(missing.Config) != 0 {
		t.Fatalf("user after delete = %d %+v", status, missing)
	}
}

func TestConfigCenterInstancesAndProfiles(t *testing.T) {
	c, _ := newTestClient(t)
	enableConfigCenter(t, c)

	// A malformed instance id is refused before anything is stored.
	if status, body := c.request(http.MethodPost, "/api/config-center/instances/register", map[string]any{"instance_id": "bad id!"}); status != http.StatusBadRequest {
		t.Fatalf("bad instance id = %d %s", status, body)
	}
	var reg struct {
		InstanceID string `json:"instance_id"`
		Token      string `json:"token"`
	}
	if status := c.json(http.MethodPost, "/api/config-center/instances/register", map[string]any{
		"instance_id": "inst-1", "name": "node-a", "hostname": "host-a", "version": "1.0.0",
	}, &reg); status != http.StatusCreated || reg.Token == "" || reg.InstanceID != "inst-1" {
		t.Fatalf("register = %d %+v", status, reg)
	}
	if status, body := c.request(http.MethodPost, "/api/config-center/instances/register", map[string]any{"instance_id": "inst-1"}); status != http.StatusConflict {
		t.Fatalf("duplicate register = %d %s", status, body)
	}

	// Heartbeat on an unknown instance, with a bad token, then with the token.
	if status, body := c.request(http.MethodPost, "/api/config-center/instances/heartbeat", map[string]any{"instance_id": "ghost"}); status != http.StatusNotFound {
		t.Fatalf("heartbeat unknown instance = %d %s", status, body)
	}
	hb := map[string]any{"instance_id": "inst-1", "version": "1.0.1", "applied_config_version": 1}
	if status, body := postWithHeaders(t, c, "/api/config-center/instances/heartbeat", hb, map[string]string{
		"Authorization": "Bearer wrong",
	}); status != http.StatusUnauthorized {
		t.Fatalf("heartbeat wrong token = %d %s", status, body)
	}
	if status, body := postWithHeaders(t, c, "/api/config-center/instances/heartbeat", hb, map[string]string{
		"Authorization": "Bearer " + reg.Token,
	}); status != http.StatusOK {
		t.Fatalf("heartbeat = %d %s", status, body)
	}

	var list struct {
		Instances            []domain.ConfigCenterInstance `json:"instances"`
		HeartbeatIntervalSec int                           `json:"heartbeat_interval_sec"`
	}
	if status := c.json(http.MethodGet, "/api/config-center/admin/instances", nil, &list); status != http.StatusOK || len(list.Instances) != 1 || !list.Instances[0].Online {
		t.Fatalf("instances = %d %+v", status, list)
	}

	// Profile report requires the instance token.
	profile := map[string]any{
		"username": "alice", "display_name": "Alice Zhang", "email": "alice@example.com",
		"department": "研发部", "source": "oidc", "verified_at": "2026-12-30T10:00:00Z",
	}
	if status, body := postWithHeaders(t, c, "/api/config-center/users/alice/profile", profile, map[string]string{
		"X-Instance-Id": "inst-1",
	}); status != http.StatusUnauthorized {
		t.Fatalf("profile report without token = %d %s", status, body)
	}
	if status, body := postWithHeaders(t, c, "/api/config-center/users/alice/profile", profile, map[string]string{
		"X-Instance-Id": "inst-1", "Authorization": "Bearer wrong",
	}); status != http.StatusUnauthorized {
		t.Fatalf("profile report wrong token = %d %s", status, body)
	}
	authHeaders := map[string]string{"X-Instance-Id": "inst-1", "Authorization": "Bearer " + reg.Token}
	if status, body := postWithHeaders(t, c, "/api/config-center/users/alice/profile", profile, authHeaders); status != http.StatusOK {
		t.Fatalf("profile report = %d %s", status, body)
	}
	// A blank identity cannot be stored.
	if status, body := postWithHeaders(t, c, "/api/config-center/users/%20/profile", profile, authHeaders); status != http.StatusBadRequest {
		t.Fatalf("profile report blank identity = %d %s", status, body)
	}

	// Public lookup: 404 before the first report, then the stored profile.
	if status, body := c.request(http.MethodGet, "/api/config-center/users/nobody/profile", nil); status != http.StatusNotFound {
		t.Fatalf("missing profile = %d %s", status, body)
	}
	var got domain.ConfigCenterUserProfile
	if status := c.json(http.MethodGet, "/api/config-center/users/alice/profile", nil, &got); status != http.StatusOK || got.DisplayName != "Alice Zhang" || got.Identity != "alice" {
		t.Fatalf("profile = %d %+v", status, got)
	}
	var profiles struct {
		Profiles []domain.ConfigCenterUserProfile `json:"profiles"`
	}
	if status := c.json(http.MethodGet, "/api/config-center/admin/profiles", nil, &profiles); status != http.StatusOK || len(profiles.Profiles) != 1 {
		t.Fatalf("profiles = %d %+v", status, profiles)
	}

	// Deleting the registration makes the next heartbeat fail.
	if status, body := c.request(http.MethodDelete, "/api/config-center/admin/instances/inst-1", nil); status != http.StatusOK {
		t.Fatalf("delete instance = %d %s", status, body)
	}
	if status, body := postWithHeaders(t, c, "/api/config-center/instances/heartbeat", hb, map[string]string{
		"Authorization": "Bearer " + reg.Token,
	}); status != http.StatusNotFound {
		t.Fatalf("heartbeat after delete = %d %s", status, body)
	}
}

func TestConfigCenterHelpers(t *testing.T) {
	in := map[string]any{"tts": map[string]any{"engine": "openai"}}
	out := cloneConfigMap(in)
	tts, ok := out["tts"].(map[string]any)
	if !ok || tts["engine"] != "openai" {
		t.Fatalf("clone = %+v", out)
	}
	tts["engine"] = "edge"
	if orig, ok := in["tts"].(map[string]any); !ok || orig["engine"] != "openai" {
		t.Fatalf("clone shares the original map: %+v", in)
	}
	if got := cloneConfigMap(map[string]any{"bad": make(chan int)}); len(got) != 0 {
		t.Fatalf("unserializable clone = %+v", got)
	}

	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	for _, tc := range []struct {
		auth string
		want string
	}{
		{"", ""},
		{"Bearer abc", "abc"},
		{"bearer abc", "abc"},
		{"Bearer   spaced  ", "spaced"},
		{"Basic abc", ""},
		{"Bearer", ""},
	} {
		req.Header.Set("Authorization", tc.auth)
		if got := bearerToken(req); got != tc.want {
			t.Fatalf("bearerToken(%q) = %q, want %q", tc.auth, got, tc.want)
		}
	}
}

// writeServiceErr's configcenter cases are only reachable through handlers
// that map them; exercise the mapping directly so the 409 branch (which the
// register handler short-circuits) is covered too.
func TestWriteServiceErrConfigCenterCases(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{configcenter.ErrInstanceExists, http.StatusConflict},
		{configcenter.ErrInstanceNotFound, http.StatusNotFound},
		{configcenter.ErrInstanceUnauthorized, http.StatusUnauthorized},
	} {
		rec := httptest.NewRecorder()
		writeServiceErr(rec, tc.err)
		if rec.Code != tc.want {
			t.Fatalf("writeServiceErr(%v) = %d, want %d", tc.err, rec.Code, tc.want)
		}
	}
}

func TestUpdateSettingsEnablesConfigCenterAndMigrates(t *testing.T) {
	c, platform := newTestClient(t)
	if err := platform.Store.SaveTenantConfig([]domain.ConfigEntry{{Key: "chat.page_size", Value: "25"}}); err != nil {
		t.Fatal(err)
	}
	// A managed tenant makes the address change spawn a config-center apply
	// job, so both the migration and the apply branches run.
	created := createTenant(t, c, "ccnode")
	waitForStatus(t, c, tenantID(t, created))

	enableConfigCenter(t, c)

	var draft struct {
		Config map[string]any `json:"config"`
	}
	if status := c.json(http.MethodGet, "/api/config-center/admin/draft", nil, &draft); status != http.StatusOK {
		t.Fatalf("draft = %d", status)
	}
	chat, ok := draft.Config["chat"].(map[string]any)
	if !ok || chat["page_size"] == nil {
		t.Fatalf("legacy config not migrated on enabling hosting: %+v", draft.Config)
	}

	// Changing the per-tenant config-center address applies it to the managed
	// tenant in the background.
	var settings struct {
		Settings domain.Settings `json:"settings"`
	}
	if status := c.json(http.MethodGet, "/api/settings", nil, &settings); status != http.StatusOK {
		t.Fatalf("settings = %d", status)
	}
	next := settings.Settings
	next.TenantConfigCenterURL = "https://fleet.example.com:30001"
	if status, body := c.request(http.MethodPatch, "/api/settings", next); status != http.StatusOK {
		t.Fatalf("update tenant config center url = %d %s", status, body)
	}
	var jobID int64
	deadline := time.Now().Add(10 * time.Second)
	for jobID == 0 && time.Now().Before(deadline) {
		jobs, err := platform.Svc.ListRecentJobs(10)
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range jobs {
			if j.Type == "configcenter" {
				jobID = j.ID
				break
			}
		}
		if jobID == 0 {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if jobID == 0 {
		t.Fatal("no config center apply job created after the address changed")
	}
	waitForJobDone(t, c, jobID)

	// The explicit apply endpoint creates another job for the managed tenant.
	var accepted struct {
		Job struct {
			ID int64 `json:"id"`
		} `json:"job"`
	}
	if status := c.json(http.MethodPost, "/api/settings/apply-config-center", nil, &accepted); status != http.StatusAccepted || accepted.Job.ID == 0 {
		t.Fatalf("apply config center = %d %+v", status, accepted)
	}
	waitForJobDone(t, c, accepted.Job.ID)

	// The old unified-config endpoint is retired.
	if status, body := c.request(http.MethodPut, "/api/settings/tenant-config", map[string]any{"entries": []any{}}); status != http.StatusGone {
		t.Fatalf("tenant-config retired = %d %s", status, body)
	}
}

func TestApplyConfigCenterWithoutTargets(t *testing.T) {
	c, _ := newTestClient(t)
	if status, body := c.request(http.MethodPost, "/api/settings/apply-config-center", nil); status != http.StatusBadRequest {
		t.Fatalf("apply config center without tenants = %d %s", status, body)
	}
}

// Every JSON-decoding handler must reject a malformed body with 400 rather
// than half-applying it. These are the branches a stale or hand-edited client
// hits; they also cover the empty-config bootstrap path.
func TestConfigCenterMalformedBodiesAndEmptyConfig(t *testing.T) {
	c, _ := newTestClient(t)
	enableConfigCenter(t, c)

	bad := []byte("{not json")
	for _, tc := range []struct {
		method string
		path   string
		body   []byte
	}{
		{http.MethodPut, "/api/config-center/admin/draft", bad},
		{http.MethodPost, "/api/config-center/admin/publish", bad},
		{http.MethodPut, "/api/config-center/admin/users/alice", bad},
		{http.MethodPost, "/api/config-center/instances/register", bad},
		{http.MethodPost, "/api/config-center/instances/heartbeat", bad},
	} {
		if status := c.raw(tc.method, tc.path, "application/json", tc.body); status != http.StatusBadRequest {
			t.Fatalf("%s %s with bad JSON = %d", tc.method, tc.path, status)
		}
	}

	// Publishing an empty config is valid; bootstrap must still return a JSON
	// object (with hosted markets merged in) rather than null.
	if status, body := c.request(http.MethodPost, "/api/config-center/admin/publish", map[string]any{"config": map[string]any{}}); status != http.StatusCreated {
		t.Fatalf("publish empty = %d %s", status, body)
	}
	var boot domain.ConfigCenterBootstrap
	if status := c.json(http.MethodGet, "/api/config-center/bootstrap", nil, &boot); status != http.StatusOK || boot.Config == nil {
		t.Fatalf("bootstrap empty = %d %+v", status, boot)
	}

	// A report-profile body that is not JSON is rejected after the instance
	// authenticates.
	var reg struct {
		Token string `json:"token"`
	}
	if status := c.json(http.MethodPost, "/api/config-center/instances/register", map[string]any{"instance_id": "inst-json"}, &reg); status != http.StatusCreated {
		t.Fatalf("register = %d %+v", status, reg)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, c.srv.URL+"/api/config-center/users/alice/profile", bytes.NewReader(bad))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", c.srv.URL)
	req.Header.Set("X-Instance-Id", "inst-json")
	req.Header.Set("Authorization", "Bearer "+reg.Token)
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad profile body = %d", resp.StatusCode)
	}
}
