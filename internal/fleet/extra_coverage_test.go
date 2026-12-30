package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/sysops"
)

// --- configcenter.go: trimSpace / systemdQuoteArg ---

func TestTrimSpaceStripsBothEnds(t *testing.T) {
	if got := trimSpace(" \t\n hello world \r\n"); got != "hello world" {
		t.Fatalf("trimSpace = %q", got)
	}
	if got := trimSpace("   "); got != "" {
		t.Fatalf("whitespace-only = %q", got)
	}
	if got := trimSpace("plain"); got != "plain" {
		t.Fatalf("plain = %q", got)
	}
}

func TestSystemdQuoteArgEscapesQuotesAndBackslash(t *testing.T) {
	got := systemdQuoteArg(`https://center.example/a"b\c`)
	want := `"https://center.example/a\"b\\c"`
	if got != want {
		t.Fatalf("quoted arg = %q, want %q", got, want)
	}
}

// --- configcenter.go: lockTenantConfig error branches ---

func TestLockTenantConfigRejectsFIFO(t *testing.T) {
	svc := newService(t)
	dir := filepath.Join(t.TempDir(), "config")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, ".config.lock"), 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	tenant := &domain.Tenant{ID: 1, Username: "alice", DataDir: filepath.Dir(dir)}
	if _, err := svc.lockTenantConfig(tenant); err == nil {
		t.Fatal("non-regular lock file should be rejected")
	}
}

func TestLockTenantConfigRejectsHardLink(t *testing.T) {
	svc := newService(t)
	dir := filepath.Join(t.TempDir(), "config")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(dir, ".config.lock")
	if err := os.WriteFile(lockPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(lockPath, filepath.Join(dir, "other.lock")); err != nil {
		t.Fatalf("link: %v", err)
	}
	tenant := &domain.Tenant{ID: 1, Username: "alice", DataDir: filepath.Dir(dir)}
	if _, err := svc.lockTenantConfig(tenant); err == nil {
		t.Fatal("hard-linked lock file should be rejected")
	}
}

// --- configcenter.go: ApplyConfigCenterUnitsAsync / runApplyConfigCenter / applyConfigCenterUnit ---

func TestApplyConfigCenterUnitsConfigTargetsError(t *testing.T) {
	svc := newService(t)
	createRunning(t, svc, "alice")
	if err := svc.Store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ApplyConfigCenterUnitsAsync(context.Background(), AuditContext{}); err == nil {
		t.Fatal("closed store should surface as an error")
	}
}

func TestApplyConfigCenterUnitsNoTargetsIsNoop(t *testing.T) {
	svc := newService(t)
	job, err := svc.ApplyConfigCenterUnitsAsync(context.Background(), AuditContext{})
	if err != nil {
		t.Fatalf("no targets should not error: %v", err)
	}
	if job != nil {
		t.Fatalf("no targets should return nil job, got %+v", job)
	}
}

// runApplyConfigCenterJob builds a job with items for the given tenants and
// runs the config-center worker directly so the failure aggregation branches
// can be exercised deterministically.
func runApplyConfigCenterJob(t *testing.T, svc *Service, targets []domain.Tenant) *domain.Job {
	t.Helper()
	job, err := svc.Store.CreateJob("configcenter", "{}", len(targets))
	if err != nil {
		t.Fatal(err)
	}
	itemIDs := make([]int64, 0, len(targets))
	for _, target := range targets {
		id, addErr := svc.Store.AddJobItem(job.ID, target.ID, target.Username)
		if addErr != nil {
			t.Fatal(addErr)
		}
		itemIDs = append(itemIDs, id)
	}
	svc.runApplyConfigCenter(context.Background(), job.ID, targets, itemIDs, AuditContext{Actor: "tester"})
	got, err := svc.Job(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestRunApplyConfigCenterAggregatesFailures(t *testing.T) {
	svc := newService(t)
	alice := createRunning(t, svc, "alice")

	// One live tenant and one vanished tenant: the job is partial.
	partial := runApplyConfigCenterJob(t, svc, []domain.Tenant{
		{ID: alice.ID, Username: alice.Username, Status: domain.StatusRunning},
		{ID: 999999, Username: "ghost", Status: domain.StatusRunning},
	})
	if partial.Status != domain.JobPartial {
		t.Fatalf("partial job status = %q", partial.Status)
	}
	if partial.Done != 2 || partial.Failed != 1 {
		t.Fatalf("partial job counts = done=%d failed=%d", partial.Done, partial.Failed)
	}

	// Every target vanished: the whole job fails.
	failed := runApplyConfigCenterJob(t, svc, []domain.Tenant{
		{ID: 999998, Username: "ghost-a", Status: domain.StatusRunning},
		{ID: 999999, Username: "ghost-b", Status: domain.StatusRunning},
	})
	if failed.Status != domain.JobFailed {
		t.Fatalf("failed job status = %q", failed.Status)
	}
	if failed.Failed != 2 {
		t.Fatalf("failed job counts = %+v", failed)
	}
}

func TestApplyConfigCenterUnitErrorBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("missing tenant", func(t *testing.T) {
		svc := newService(t)
		if err := svc.applyConfigCenterUnit(ctx, domain.Tenant{ID: 999999, Username: "ghost"}, AuditContext{}); err == nil {
			t.Fatal("missing tenant should error")
		}
	})

	t.Run("tenant status changed", func(t *testing.T) {
		svc := newService(t)
		alice := createRunning(t, svc, "alice")
		if err := svc.Store.SetTenantStatus(alice.ID, domain.StatusTrashed, ""); err != nil {
			t.Fatal(err)
		}
		if err := svc.applyConfigCenterUnit(ctx, *alice, AuditContext{}); err == nil || !strings.Contains(err.Error(), "状态已经变化") {
			t.Fatalf("trashed tenant err = %v", err)
		}
	})

	t.Run("acquire context cancelled", func(t *testing.T) {
		svc := newService(t)
		alice := createRunning(t, svc, "alice")
		cancelCtx, cancel := context.WithCancel(ctx)
		cancel()
		if err := svc.applyConfigCenterUnit(cancelCtx, *alice, AuditContext{}); err == nil {
			t.Fatal("cancelled context should error")
		}
	})

	t.Run("write unit fails", func(t *testing.T) {
		svc := newService(t)
		alice := createRunning(t, svc, "alice")
		svc.Sys = hookSystem{writeUnitErr: errSimulated}.with(svc.Sys)
		if err := svc.applyConfigCenterUnit(ctx, *alice, AuditContext{}); err == nil {
			t.Fatal("write unit error should propagate")
		}
	})

	t.Run("reload fails", func(t *testing.T) {
		svc := newService(t)
		alice := createRunning(t, svc, "alice")
		svc.Sys = hookSystem{reloadErr: errSimulated}.with(svc.Sys)
		if err := svc.applyConfigCenterUnit(ctx, *alice, AuditContext{}); err == nil {
			t.Fatal("daemon-reload error should propagate")
		}
	})

	t.Run("restart fails", func(t *testing.T) {
		svc := newService(t)
		alice := createRunning(t, svc, "alice")
		svc.Sys = hookSystem{restartErr: errSimulated}.with(svc.Sys)
		if err := svc.applyConfigCenterUnit(ctx, *alice, AuditContext{}); err == nil {
			t.Fatal("restart error should propagate")
		}
	})
}

// --- market.go ---

func TestHostedMarketSourceURLsPrefersBaseURL(t *testing.T) {
	svc := newService(t)
	svc.Cfg.Market.BaseURL = "https://market.example.com/"
	urls := svc.HostedMarketSourceURLs()
	if urls[domain.MarketKindApps] != "https://market.example.com/market/apps/index.json" {
		t.Fatalf("hosted urls = %+v", urls)
	}
}

func TestParseMarketMCPRejectsNullAndBadShape(t *testing.T) {
	svc := newService(t)
	if _, err := svc.SaveMarketMCP([]byte("null")); err == nil {
		t.Fatal("null document should be rejected")
	}
	// Valid JSON object, but remotes is the wrong type for mcpServerDoc.
	if _, err := svc.SaveMarketMCP([]byte(`{"name":"io.github.a/b","remotes":"nope"}`)); err == nil {
		t.Fatal("wrongly typed remotes should be rejected")
	}
}

func TestValidMarketKindUnknown(t *testing.T) {
	if validMarketKind("bogus") {
		t.Fatal("unknown kind must not be valid")
	}
}

func TestValidateAppPackageRejectsOversizedManifest(t *testing.T) {
	svc := newService(t)
	big := `{"id":"big","name":"Big","description":"` + strings.Repeat("x", maxMarketMetaBytes+1) + `"}`
	pkg := testZip(t, map[string]string{"manifest.json": big})
	if _, err := svc.UploadMarketPackage(domain.MarketKindApps, bytes.NewReader(pkg), "big.zip", ""); err == nil {
		t.Fatal("oversized manifest should be rejected")
	}
}

func TestValidateAppPackageDefaultsVersion(t *testing.T) {
	svc := newService(t)
	pkg := testZip(t, map[string]string{"manifest.json": `{"id":"noversion","name":"No Version"}`})
	item, err := svc.UploadMarketPackage(domain.MarketKindApps, bytes.NewReader(pkg), "n.zip", "")
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if item.Version != defaultMarketVersion {
		t.Fatalf("default version = %q", item.Version)
	}
}

func TestValidateSkillPackageRejectsNonZip(t *testing.T) {
	svc := newService(t)
	if _, err := svc.UploadMarketPackage(domain.MarketKindSkills, bytes.NewReader([]byte("not a zip")), "s.zip", ""); err == nil {
		t.Fatal("non-zip skill upload should be rejected")
	}
}

// --- market_preview.go ---

func TestAppPreviewPromptFileAndCardTitleFallback(t *testing.T) {
	svc := newService(t)
	manifest := `{"id":"promptapp","name":"Prompt App","version":"1.0.0",
		"agents":[{"id":"a1","name":"助手","promptFile":"prompt.txt"}],
		"cards":[{"title":"仅标题的卡片"}]}`
	pkg := testZip(t, map[string]string{
		"manifest.json": manifest,
		"prompt.txt":    "来自文件的提示词",
	})
	item, err := svc.UploadMarketPackage(domain.MarketKindApps, bytes.NewReader(pkg), "p.zip", "")
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	var ap AppPreview
	if err := json.Unmarshal(item.Preview, &ap); err != nil {
		t.Fatal(err)
	}
	if len(ap.Agents) != 1 || ap.Agents[0].Prompt != "来自文件的提示词" {
		t.Fatalf("agent prompt = %+v", ap.Agents)
	}
	if len(ap.Cards) != 1 || ap.Cards[0] != "仅标题的卡片" {
		t.Fatalf("cards = %+v", ap.Cards)
	}
}

func TestBuildWorkflowPreviewRejectsBadGraph(t *testing.T) {
	if _, err := buildWorkflowPreview(workflowPackage{Graph: json.RawMessage("{not json")}); err == nil {
		t.Fatal("bad graph should be rejected")
	}
}

func TestValidateWorkflowPackageRejectsNonZipAndBadJSON(t *testing.T) {
	svc := newService(t)
	if _, err := svc.UploadMarketPackage(domain.MarketKindWorkflows, bytes.NewReader([]byte("not a zip")), "w.zip", ""); err == nil {
		t.Fatal("non-zip workflow upload should be rejected")
	}
	badJSON := testZip(t, map[string]string{"workflow.json": "{"})
	if _, err := svc.UploadMarketPackage(domain.MarketKindWorkflows, bytes.NewReader(badJSON), "w.zip", ""); err == nil {
		t.Fatal("invalid workflow.json should be rejected")
	}
}

func TestValidateWorkflowGraphRejectsBadRaw(t *testing.T) {
	if err := validateWorkflowGraph(json.RawMessage("{not json")); err == nil {
		t.Fatal("bad raw graph should be rejected")
	}
}

func TestTruncateRunesAndNonNilStrings(t *testing.T) {
	if got := truncateRunes("abcdef", 3); got != "abc…" {
		t.Fatalf("truncateRunes = %q", got)
	}
	if got := truncateRunes("abc", 3); got != "abc" {
		t.Fatalf("truncateRunes short = %q", got)
	}
	if got := nonNilStrings(nil); got == nil || len(got) != 0 {
		t.Fatalf("nonNilStrings(nil) = %#v", got)
	}
}

// --- market_index.go ---

func TestWorkflowsIndexStoreError(t *testing.T) {
	svc := newService(t)
	if err := svc.Store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.WorkflowsIndex("http://127.0.0.1:30000"); err == nil {
		t.Fatal("closed store should surface as an error")
	}
}

// --- service.go ---

func TestValidateConfigCenterTenantURL(t *testing.T) {
	svc := newService(t)
	next := svc.Settings()
	next.TenantConfigCenterURL = "http://127.0.0.1:30000"
	if err := svc.UpdateSettings(next); err == nil {
		t.Fatal("loopback tenant config center url should be rejected")
	}
}

func TestValidateReachableURLRejectsEmptyAndBadScheme(t *testing.T) {
	for _, raw := range []string{"", "ftp://example.com", "http://", "://bad"} {
		if err := validateReachableURL(raw); err == nil {
			t.Fatalf("%q should be rejected", raw)
		}
	}
}

func TestLooksNumericHostEmptyLabel(t *testing.T) {
	if looksNumericHost("1..2") {
		t.Fatal("host with an empty label is not purely numeric")
	}
	if !looksNumericHost("1.2.3") {
		t.Fatal("purely numeric host should be recognized")
	}
}

func TestRefreshTenantConfigReadsAndReportsErrors(t *testing.T) {
	svc := newService(t)
	if err := svc.RefreshTenantConfig(); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if err := svc.Store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := svc.RefreshTenantConfig(); err == nil {
		t.Fatal("closed store should surface as an error")
	}
}

func TestWriteTenantConfigLockErrorAndTLSFailure(t *testing.T) {
	t.Run("symlinked config dir", func(t *testing.T) {
		svc := newService(t)
		alice := createRunning(t, svc, "alice")
		cfgDir := filepath.Dir(svc.tenantConfigPath(alice))
		if err := os.RemoveAll(cfgDir); err != nil {
			t.Fatal(err)
		}
		outside := t.TempDir()
		if err := os.Symlink(outside, cfgDir); err != nil {
			t.Fatal(err)
		}
		if err := svc.writeTenantConfig(alice, "pw"); err == nil {
			t.Fatal("symlinked config dir should be rejected")
		}
	})

	t.Run("certificate directory unusable", func(t *testing.T) {
		svc := newService(t)
		alice := createRunning(t, svc, "alice")
		blocker := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		next := svc.Settings()
		next.TLSEnabled = true
		next.TLSCertDir = filepath.Join(blocker, "certs")
		if err := svc.UpdateSettings(next); err != nil {
			t.Fatalf("update settings: %v", err)
		}
		if err := svc.writeTenantConfig(alice, "pw"); err == nil {
			t.Fatal("unusable cert dir should fail the config write")
		}
	})
}

func TestApplyTenantTLSConfigIgnoresNonMapTLS(t *testing.T) {
	svc := newService(t)
	alice := createRunning(t, svc, "alice")
	cfg := map[string]any{"tls": "not-a-map"}
	if err := svc.applyTenantTLSConfig(alice, cfg); err != nil {
		t.Fatalf("non-map tls should be ignored: %v", err)
	}
}

// --- selfupgrade.go ---

func TestSelfPreflightUploadDirUnusable(t *testing.T) {
	svc, _ := withSelfSys(t)
	if err := svc.Sys.WriteUnit(context.Background(), sysops.SelfUnit, "[Service]\n"); err != nil {
		t.Fatal(err)
	}
	uploadDir := svc.Cfg.UploadDir()
	if err := os.RemoveAll(uploadDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(uploadDir, []byte("blocker"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UploadSelf(context.Background(), strings.NewReader("binary"), 1<<20, AuditContext{}); err == nil {
		t.Fatal("unwritable upload dir should refuse the upgrade")
	}
}

func TestSelfPreflightBinaryDirNotWritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to a read-only directory")
	}
	svc, _ := withSelfSys(t)
	if err := svc.Sys.WriteUnit(context.Background(), sysops.SelfUnit, "[Service]\n"); err != nil {
		t.Fatal(err)
	}
	exe := svc.SelfBinary()
	if exe == "" {
		t.Skip("platform binary path unavailable")
	}
	dir := filepath.Dir(exe)
	orig, statErr := os.Stat(dir)
	if statErr != nil {
		t.Skipf("cannot stat binary dir: %v", statErr)
	}
	if chmodErr := os.Chmod(dir, 0o500); chmodErr != nil {
		t.Skipf("cannot make binary dir read-only: %v", chmodErr)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, orig.Mode().Perm()) })
	if _, err := svc.UploadSelf(context.Background(), strings.NewReader("binary"), 1<<20, AuditContext{}); err == nil {
		t.Fatal("read-only program dir should refuse the upgrade")
	}
}

// noBinaryNpmSys reports a successful npm install without writing a binary,
// so locateNpmBinary has nothing to find.
type noBinaryNpmSys struct {
	*selfNpmSys
}

func (s *noBinaryNpmSys) NpmInstall(ctx context.Context, prefix, pkg, version, registry string) error {
	return nil
}

func TestUpgradeSelfFromNpmLocateBinaryFailure(t *testing.T) {
	svc, base := withSelfNpmSys(t)
	if err := svc.Sys.WriteUnit(context.Background(), sysops.SelfUnit, "[Service]\n"); err != nil {
		t.Fatal(err)
	}
	svc.Sys = &noBinaryNpmSys{selfNpmSys: base}
	if _, err := svc.UpgradeSelfFromNpm(context.Background(), "0.9.0", AuditContext{}); err == nil {
		t.Fatal("missing installed binary should be reported")
	}
	if len(base.replaced) != 0 || base.restarted != 0 {
		t.Fatalf("nothing may be touched: replaced=%v restarted=%d", base.replaced, base.restarted)
	}
}

func TestUpgradeSelfFromNpmUploadDirReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	svc, base := withSelfNpmSys(t)
	if err := svc.Sys.WriteUnit(context.Background(), sysops.SelfUnit, "[Service]\n"); err != nil {
		t.Fatal(err)
	}
	uploadDir := svc.Cfg.UploadDir()
	orig, statErr := os.Stat(uploadDir)
	if statErr != nil {
		t.Fatal(statErr)
	}
	if err := os.Chmod(uploadDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(uploadDir, orig.Mode().Perm()) })
	if _, err := svc.UpgradeSelfFromNpm(context.Background(), "0.9.0", AuditContext{}); err == nil {
		t.Fatal("read-only upload dir should fail creating the install prefix")
	}
	if len(base.replaced) != 0 || base.restarted != 0 {
		t.Fatalf("nothing may be touched: replaced=%v restarted=%d", base.replaced, base.restarted)
	}
}
