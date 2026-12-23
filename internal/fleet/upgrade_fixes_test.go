package fleet

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clawbench-fleet/internal/domain"
)

// A failed SetCurrentVersion inside prepareUpgrade must not leave an orphaned
// pending job behind.
func TestPrepareUpgradeMarksJobFailedWhenSymlinkSwitchFails(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	createRunning(t, svc, "alice")
	if _, err := svc.InstallFromNpm(ctx, "0.1.0", AuditContext{}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InstallFromNpm(ctx, "0.2.0", AuditContext{}); err != nil {
		t.Fatal(err)
	}
	link := svc.Cfg.CurrentLink()
	// Make the symlink's parent a regular file so MkdirAll fails.
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Dir(link)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Dir(link), []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	job, _, err := svc.prepareUpgrade("0.2.0", AuditContext{})
	if err == nil {
		t.Fatal("prepareUpgrade must fail when the symlink cannot be written")
	}
	if job != nil {
		t.Fatalf("unexpected job: %+v", job)
	}
	recent, err := svc.ListRecentJobs(5)
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 1 || recent[0].Status != domain.JobFailed {
		t.Fatalf("recent jobs = %+v", recent)
	}
}

func TestRestartForVersionPreservesConcurrentTenantFields(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	tenant := createRunning(t, svc, "alice")
	if _, err := svc.InstallFromNpm(ctx, "0.1.0", AuditContext{}); err != nil {
		t.Fatal(err)
	}
	stale := *tenant
	fresh, err := svc.GetTenant(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	fresh.SudoEnabled = true
	if err := svc.Store.UpdateTenant(fresh); err != nil {
		t.Fatal(err)
	}
	if err := svc.restartForVersion(ctx, stale, "0.1.0"); err != nil {
		t.Fatalf("restart: %v", err)
	}
	got, err := svc.GetTenant(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.SudoEnabled {
		t.Fatal("restartForVersion overwrote concurrent sudo flag")
	}
}

func TestConcurrentUploadVersionSameVersionKeepsFirstBinary(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	// The simulated backend is in dev mode, so validateBinary uses the file
	// name (0.9.0) as the version without running it.
	type result struct {
		ver string
		err error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			v, e := svc.UploadVersion(ctx, "0.9.0", strings.NewReader("#!/bin/sh\necho 0.9.0\n"), 1<<20, AuditContext{})
			ver := ""
			if v != nil {
				ver = v.Version
			}
			results <- result{ver, e}
		}()
	}
	ok, failed := 0, 0
	for range 2 {
		r := <-results
		if r.err == nil {
			ok++
		} else {
			failed++
		}
	}
	if ok != 1 || failed != 1 {
		t.Fatalf("want one success and one failure, got ok=%d failed=%d", ok, failed)
	}
	dest := filepath.Join(svc.Cfg.VersionsDir(), "0.9.0", "clawbench")
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	v, err := svc.Store.GetVersion("0.9.0")
	if err != nil {
		t.Fatal(err)
	}
	if v.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("disk sha %s != store sha %s", hex.EncodeToString(sum[:]), v.SHA256)
	}
}
