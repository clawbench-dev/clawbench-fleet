package httpapi

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"clawbench-fleet/internal/fleet"
	"clawbench-fleet/internal/sysops"
)

func TestUpgradeUploadAndJobs(t *testing.T) {
	c, platform := newTestClient(t)
	var list struct {
		Versions []map[string]any `json:"versions"`
	}
	if status := c.json(http.MethodGet, "/api/upgrades", nil, &list); status != http.StatusOK || len(list.Versions) != 0 {
		t.Fatalf("initial upgrades = %d %+v", status, list)
	}

	// --dev accepts any executable and takes the version from the file name.
	upload := func(name string) (int, []byte) {
		return c.upload("/api/upgrades/upload", "file", name, []byte("#!/bin/sh\nexit 0\n"))
	}
	if status, body := upload("9.8.7"); status != http.StatusCreated {
		t.Fatalf("upload = %d %s", status, body)
	}
	if status, _ := upload("9.8.7"); status != http.StatusBadRequest {
		t.Fatalf("duplicate upload = %d", status)
	}
	if status, _ := c.upload("/api/upgrades/upload", "file", "empty", nil); status != http.StatusBadRequest {
		t.Fatalf("empty upload = %d", status)
	}
	if status, _ := c.upload("/api/upgrades/upload", "missing", "x", nil); status != http.StatusBadRequest {
		t.Fatalf("missing field = %d", status)
	}

	var npm struct {
		Package      string `json:"package"`
		Registry     string `json:"registry"`
		RegistryFrom string `json:"registry_from"`
		Versions     []struct {
			Version   string `json:"version"`
			Installed bool   `json:"installed"`
		} `json:"versions"`
	}
	if status := c.json(http.MethodGet, "/api/upgrades/npm", nil, &npm); status != http.StatusOK || len(npm.Versions) != 3 {
		t.Fatalf("npm catalog = %d %+v", status, npm)
	}
	if status := c.json(http.MethodPost, "/api/upgrades/npm/0.142.0/install", nil, nil); status != http.StatusCreated {
		t.Fatalf("npm install = %d", status)
	}
	if status := c.json(http.MethodPost, "/api/upgrades/npm/not a version/install", nil, nil); status != http.StatusBadRequest {
		t.Fatalf("bad npm version = %d", status)
	}

	created := createTenant(t, c, "alice")
	waitForStatus(t, c, tenantID(t, created))

	if status := c.json(http.MethodPost, "/api/upgrades/0.142.0/pilot", map[string]any{}, nil); status != http.StatusBadRequest {
		t.Fatalf("pilot without tenant = %d", status)
	}
	var pilot struct {
		Tenant map[string]any `json:"tenant"`
	}
	if status := c.json(http.MethodPost, "/api/upgrades/0.142.0/pilot", map[string]any{"tenant_id": tenantID(t, created)}, &pilot); status != http.StatusOK {
		t.Fatalf("pilot = %d %+v", status, pilot)
	}
	if pilot.Tenant["version"] != "0.142.0" {
		t.Fatalf("pilot version = %v", pilot.Tenant["version"])
	}

	var job struct {
		Job map[string]any `json:"job"`
	}
	if status := c.json(http.MethodPost, "/api/upgrades/9.8.7/apply", nil, &job); status != http.StatusAccepted {
		t.Fatalf("apply = %d", status)
	}
	if status := c.json(http.MethodPost, "/api/upgrades/rollback", nil, nil); status != http.StatusNotFound {
		t.Fatalf("rollback must be gone = %d", status)
	}
	if status := c.json(http.MethodPost, "/api/upgrades/9.9.9/apply", nil, nil); status != http.StatusBadRequest {
		t.Fatalf("apply unknown version = %d", status)
	}

	installed, err := platform.Svc.ListVersions()
	if err != nil || len(installed) < 2 {
		t.Fatalf("installed versions = %+v %v", installed, err)
	}
	if _, err := os.Stat(filepath.Join(platform.Cfg.Clawbench.InstallDir, "current")); err != nil {
		t.Fatalf("current symlink missing: %v", err)
	}
}

func TestBackupDownloadUnknown(t *testing.T) {
	c, _ := newTestClient(t)
	if status := c.json(http.MethodGet, "/api/backups/404/download", nil, nil); status != http.StatusNotFound {
		t.Fatalf("unknown backup download = %d", status)
	}
}

func TestJobArtifactRequiresImport(t *testing.T) {
	c, _ := newTestClient(t)
	if status := c.json(http.MethodGet, "/api/jobs/404/artifacts/success.csv", nil, nil); status != http.StatusNotFound {
		t.Fatalf("missing artifact = %d", status)
	}
}

func TestSettingsReportVersion(t *testing.T) {
	c, platform := newTestClient(t)
	if _, err := platform.Svc.InstallFromNpm(t.Context(), "0.143.0", fleet.AuditContext{Actor: "tester"}); err != nil {
		t.Fatal(err)
	}
	var got struct {
		CurrentVersion string `json:"current_version"`
		InstallDir     string `json:"install_dir"`
	}
	if status := c.json(http.MethodGet, "/api/settings", nil, &got); status != http.StatusOK {
		t.Fatalf("settings = %d", status)
	}
	if got.CurrentVersion != "0.143.0" || got.InstallDir == "" {
		t.Fatalf("settings payload = %+v", got)
	}
}

// TestSelfUpgradeEndpoints covers the platform-upgrade entry points. --dev has
// no installed binary to swap, so the page must be told it is unsupported and
// the upload must fail loudly instead of pretending the platform changed.
func TestSelfUpgradeEndpoints(t *testing.T) {
	c, _ := newTestClient(t)
	var info struct {
		Version   string `json:"version"`
		Binary    string `json:"binary"`
		Supported bool   `json:"supported"`
	}
	if status := c.json(http.MethodGet, "/api/upgrades/self", nil, &info); status != http.StatusOK {
		t.Fatalf("info = %d", status)
	}
	if info.Supported || info.Version == "" || info.Binary == "" {
		t.Fatalf("info = %+v", info)
	}
	status, body := c.upload("/api/upgrades/self", "file", "clawbench-fleet", []byte("#!/bin/sh\nexit 0\n"))
	if status != http.StatusBadRequest {
		t.Fatalf("dev upload = %d %s", status, body)
	}
	// Handing the platform to systemd means the same thing in --dev: there is
	// no unit to write, so the button has to say so rather than half-do it.
	if status, body := c.request(http.MethodPost, "/api/upgrades/self/adopt", nil); status != http.StatusBadRequest {
		t.Fatalf("dev adopt = %d %s", status, body)
	}
}

// TestSelfUpgradeRejectsIncompleteUploads covers the two ways the upload form
// can arrive malformed. Both must come back as a 400 the page can show, not a
// 500 or a hung request.
func TestSelfUpgradeRejectsIncompleteUploads(t *testing.T) {
	c, _ := newTestClient(t)

	// A multipart body with the wrong field name is what a stale frontend or a
	// hand-rolled curl sends: the form parses, but there is no "file" part.
	if status, body := c.upload("/api/upgrades/self", "upload", "clawbench-fleet", []byte("x")); status != http.StatusBadRequest {
		t.Fatalf("wrong field name = %d %s", status, body)
	}

	// A body that is not multipart at all fails while parsing the form.
	status, body := c.request(http.MethodPost, "/api/upgrades/self", map[string]string{"file": "not-a-file"})
	if status != http.StatusBadRequest {
		t.Fatalf("non-multipart upload = %d %s", status, body)
	}
}

// The tenant page can move one instance to a version of its choice, defaulting
// to the newest installed one when none is named.
func TestTenantUpgradeEndpoint(t *testing.T) {
	c, platform := newTestClient(t)
	if _, err := platform.Svc.InstallFromNpm(t.Context(), "0.142.0", fleet.AuditContext{Actor: "tester"}); err != nil {
		t.Fatal(err)
	}
	if _, err := platform.Svc.InstallFromNpm(t.Context(), "0.143.0", fleet.AuditContext{Actor: "tester"}); err != nil {
		t.Fatal(err)
	}
	created := createTenant(t, c, "alice")
	waitForStatus(t, c, tenantID(t, created))

	var got struct {
		Tenant map[string]any `json:"tenant"`
	}
	if status := c.json(http.MethodPost, "/api/tenants/"+strconv.FormatInt(tenantID(t, created), 10)+"/upgrade", map[string]any{}, &got); status != http.StatusOK {
		t.Fatalf("upgrade = %d %+v", status, got)
	}
	if got.Tenant["version"] != "0.143.0" || got.Tenant["version_target"] != "0.143.0" {
		t.Fatalf("tenant after upgrade = %+v", got.Tenant)
	}

	// An explicit older version still works: old builds stay in the library.
	got = struct {
		Tenant map[string]any `json:"tenant"`
	}{}
	if status := c.json(http.MethodPost, "/api/tenants/"+strconv.FormatInt(tenantID(t, created), 10)+"/upgrade", map[string]any{"version": "0.142.0"}, &got); status != http.StatusOK {
		t.Fatalf("upgrade to older = %d %+v", status, got)
	}
	if got.Tenant["version"] != "0.142.0" {
		t.Fatalf("tenant after older upgrade = %+v", got.Tenant)
	}

	if status := c.json(http.MethodPost, "/api/tenants/"+strconv.FormatInt(tenantID(t, created), 10)+"/upgrade", map[string]any{"version": "9.9.9"}, nil); status != http.StatusBadRequest {
		t.Fatalf("unknown version = %d", status)
	}
	if status := c.json(http.MethodPost, "/api/tenants/99999/upgrade", map[string]any{}, nil); status != http.StatusNotFound {
		t.Fatalf("missing tenant = %d", status)
	}
}

// The platform's own npm catalog and upgrade endpoints. --dev has no unit to
// restart, so the upgrade must fail loudly; the catalog still lists versions.
func TestSelfNpmUpgradeEndpoints(t *testing.T) {
	c, _ := newTestClient(t)
	var cat struct {
		Package  string   `json:"package"`
		Versions []string `json:"versions"`
		Warning  string   `json:"warning"`
	}
	if status := c.json(http.MethodGet, "/api/upgrades/self/npm", nil, &cat); status != http.StatusOK {
		t.Fatalf("catalog = %d", status)
	}
	if cat.Package == "" || len(cat.Versions) == 0 || cat.Warning != "" {
		t.Fatalf("catalog = %+v", cat)
	}
	status, body := c.request(http.MethodPost, "/api/upgrades/self/npm/0.9.0/upgrade", nil)
	if status != http.StatusBadRequest {
		t.Fatalf("dev self npm upgrade = %d %s", status, body)
	}
	if status, body := c.request(http.MethodPost, "/api/upgrades/self/npm/not a version/upgrade", nil); status != http.StatusBadRequest {
		t.Fatalf("bad version = %d %s", status, body)
	}
}

// selfUpgradeSys makes the platform look installed (systemd) so the success
// path of the npm self-upgrade can be exercised: the handler writes a 202 with
// the swap result before the restart.
type selfUpgradeSys struct {
	sysops.System
	restarted int
}

func (s *selfUpgradeSys) Mode() string { return "systemd" }

func (s *selfUpgradeSys) CheckupVersion(ctx context.Context, path string) (string, error) {
	return "0.9.0", nil
}

func (s *selfUpgradeSys) ReplaceSelf(src, dst string) error { return nil }

func (s *selfUpgradeSys) RestartSelf(ctx context.Context) error {
	s.restarted++
	return nil
}

func TestSelfNpmUpgradeSucceedsOnAnInstalledPlatform(t *testing.T) {
	c, platform := newTestClient(t)
	sys := &selfUpgradeSys{System: platform.Svc.Sys}
	platform.Svc.Sys = sys
	if err := platform.Svc.Sys.WriteUnit(t.Context(), sysops.SelfUnit, "[Service]\n"); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Result     map[string]any `json:"result"`
		Restarting bool           `json:"restarting"`
	}
	if status := c.json(http.MethodPost, "/api/upgrades/self/npm/0.9.0/upgrade", nil, &got); status != http.StatusAccepted {
		t.Fatalf("upgrade = %d %+v", status, got)
	}
	if !got.Restarting || got.Result["uploaded_version"] != "0.9.0" {
		t.Fatalf("body = %+v", got)
	}
	if sys.restarted != 1 {
		t.Fatalf("restarted = %d", sys.restarted)
	}
}
