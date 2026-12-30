package fleet

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/store"
)

func itoa(n int) string { return strconv.Itoa(n) }

func installTwo(t *testing.T, svc *Service) {
	t.Helper()
	for _, v := range []string{"0.1.0", "0.2.0"} {
		if _, err := svc.InstallFromNpm(context.Background(), v, AuditContext{}); err != nil {
			t.Fatal(err)
		}
	}
}

// A tenant upgrade whose unit write or reload fails leaves the tenant where it
// was and reports the error.
func TestUpgradeTenantUnitWriteFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		hook hookSystem
	}{
		{"write unit", hookSystem{writeUnitErr: errSimulated}},
		{"reload", hookSystem{reloadErr: errSimulated}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newService(t)
			alice := createRunning(t, svc, "alice")
			installTwo(t, svc)
			svc.Sys = tc.hook.with(svc.Sys)
			if _, err := svc.UpgradeTenant(context.Background(), alice.ID, "0.2.0", AuditContext{}); err == nil {
				t.Fatal("the upgrade must fail")
			}
			fresh, _ := svc.GetTenant(alice.ID)
			if fresh.VersionTarget == "0.2.0" {
				t.Fatalf("tenant must stay on its old version: %+v", fresh)
			}
		})
	}
}

// The single-tenant upgrade with no version named needs something installed.
func TestUpgradeTenantWithoutAnyVersion(t *testing.T) {
	svc := newService(t)
	alice := createRunning(t, svc, "alice")
	if _, err := svc.UpgradeTenant(context.Background(), alice.ID, "", AuditContext{}); err == nil {
		t.Fatal("no installed version must fail")
	}
}

// A batch restart whose unit write or reload fails marks the tenant errored
// and is reported in the job item.
func TestRestartForVersionUnitFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		hook hookSystem
	}{
		{"write unit", hookSystem{writeUnitErr: errSimulated}},
		{"reload", hookSystem{reloadErr: errSimulated}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newService(t)
			alice := createRunning(t, svc, "alice")
			installTwo(t, svc)
			svc.Sys = tc.hook.with(svc.Sys)
			if err := svc.restartForVersion(context.Background(), *alice, "0.2.0"); err == nil {
				t.Fatal("restart must fail")
			}
			fresh, _ := svc.GetTenant(alice.ID)
			if fresh.Status != domain.StatusError {
				t.Fatalf("tenant = %+v", fresh)
			}
		})
	}
}

// The version prune must keep a version an instance still points at, even when
// it is older than the five newest builds.
func TestPruneVersionsKeepsTenantTargets(t *testing.T) {
	svc := newService(t)
	for _, v := range []string{"0.1.0", "0.2.0", "0.3.0", "0.4.0", "0.5.0", "0.6.0", "0.7.0"} {
		seedVersion(t, svc, v)
	}
	tenant := &domain.Tenant{Username: "alice", Port: 21001, Status: domain.StatusRunning, VersionTarget: "0.1.0"}
	if err := svc.Store.CreateTenant(tenant); err != nil {
		t.Fatal(err)
	}

	svc.pruneVersions()

	got := installedVersions(t, svc)
	if !got["0.1.0"] {
		t.Fatalf("a version a tenant points at was pruned: %v", got)
	}
	if got["0.2.0"] {
		t.Fatalf("old version 0.2.0 is still in the store: %v", got)
	}
}

// An instance left errored by a failed upgrade can be moved back to an older
// version from its own page. A pilot still requires a running instance.
func TestUpgradeTenantAcceptsErroredInstance(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	alice := createRunning(t, svc, "alice")
	installTwo(t, svc)
	fastHealth(svc)
	healthy := svc.Sys
	svc.Sys = failRestartSystem{System: healthy, unit: alice.UnitName}
	if _, err := svc.UpgradeTenant(ctx, alice.ID, "0.2.0", AuditContext{}); err == nil {
		t.Fatal("upgrade should fail")
	}
	if fresh, _ := svc.GetTenant(alice.ID); fresh.Status != domain.StatusError {
		t.Fatalf("tenant = %+v", fresh)
	}
	svc.Sys = healthy
	if _, err := svc.Pilot(ctx, "0.2.0", alice.ID, AuditContext{}); err == nil {
		t.Fatal("pilot of an errored tenant must still fail")
	}
	restored, err := svc.UpgradeTenant(ctx, alice.ID, "0.1.0", AuditContext{})
	if err != nil {
		t.Fatalf("recover errored tenant: %v", err)
	}
	if restored.Status != domain.StatusRunning || restored.Version != "0.1.0" {
		t.Fatalf("tenant = %+v", restored)
	}
}

func TestUpgradeTenantRejectsTrashedInstance(t *testing.T) {
	svc := newService(t)
	alice := createRunning(t, svc, "alice")
	installTwo(t, svc)
	if err := svc.Store.SetTenantStatus(alice.ID, domain.StatusTrashed, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpgradeTenant(context.Background(), alice.ID, "0.2.0", AuditContext{}); err == nil {
		t.Fatal("a trashed tenant must not be upgraded")
	}
}

// A version reported with the git-tag prefix ("v0.143.0") resolves to the
// installed directory name ("0.143.0"); an unknown one resolves to "".
func TestResolveVersionTarget(t *testing.T) {
	svc := newService(t)
	installTwo(t, svc)
	if got := svc.resolveVersionTarget("v0.2.0"); got != "0.2.0" {
		t.Fatalf("resolve v0.2.0 = %q", got)
	}
	if got := svc.resolveVersionTarget("0.2.0"); got != "0.2.0" {
		t.Fatalf("resolve 0.2.0 = %q", got)
	}
	if got := svc.resolveVersionTarget("v9.9.9"); got != "" {
		t.Fatalf("resolve unknown = %q", got)
	}
	if got := svc.resolveVersionTarget(""); got != "" {
		t.Fatalf("resolve empty = %q", got)
	}
}

// A single-tenant upgrade is audited as upgrade.tenant, not as a pilot.
func TestUpgradeTenantAuditAction(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	alice := createRunning(t, svc, "alice")
	installTwo(t, svc)
	if _, err := svc.UpgradeTenant(ctx, alice.ID, "0.2.0", AuditContext{Actor: "tester"}); err != nil {
		t.Fatal(err)
	}
	if _, total, _ := svc.ListAudit(store.AuditFilter{Action: "upgrade.tenant", PageSize: 10}); total != 1 {
		t.Fatalf("upgrade.tenant rows = %d", total)
	}
	if _, total, _ := svc.ListAudit(store.AuditFilter{Action: "upgrade.pilot", PageSize: 10}); total != 0 {
		t.Fatalf("upgrade.pilot rows = %d, want none", total)
	}
}

// A batch where every instance fails is JobFailed; a mix is JobPartial.
func TestBatchUpgradeJobStatus(t *testing.T) {
	t.Run("all fail", func(t *testing.T) {
		svc := newService(t)
		alice := createRunning(t, svc, "alice")
		installTwo(t, svc)
		fastHealth(svc)
		svc.Sys = failRestartSystem{System: svc.Sys, unit: alice.UnitName}
		job, err := svc.ApplyUpgrade(context.Background(), "0.2.0", AuditContext{})
		if err != nil {
			t.Fatal(err)
		}
		waitJob(t, svc, job.ID, domain.JobFailed)
	})
	t.Run("one of two fails", func(t *testing.T) {
		svc := newService(t)
		alice := createRunning(t, svc, "alice")
		createRunning(t, svc, "bob")
		installTwo(t, svc)
		fastHealth(svc)
		svc.Sys = failRestartSystem{System: svc.Sys, unit: alice.UnitName}
		job, err := svc.ApplyUpgrade(context.Background(), "0.2.0", AuditContext{})
		if err != nil {
			t.Fatal(err)
		}
		waitJob(t, svc, job.ID, domain.JobPartial)
	})
}

// A tenant trashed while the batch was queued is skipped, not restarted.
func TestRestartForVersionSkipsTrashedTenant(t *testing.T) {
	svc := newService(t)
	alice := createRunning(t, svc, "alice")
	installTwo(t, svc)
	if err := svc.Store.SetTenantStatus(alice.ID, domain.StatusTrashed, ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.restartForVersion(context.Background(), *alice, "0.2.0"); err == nil {
		t.Fatal("a trashed tenant must be skipped")
	}
	fresh, _ := svc.GetTenant(alice.ID)
	if fresh.VersionTarget == "0.2.0" {
		t.Fatalf("trashed tenant must not be moved: %+v", fresh)
	}
}

// A unit still pointing at the shared "current" symlink is rewritten to the
// version the row records, so a later restart cannot swap it to the newest.
func TestReconcilePinsLegacyUnits(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	alice := createRunning(t, svc, "alice")
	installTwo(t, svc)
	// Simulate a migrated row: version_target filled in, unit still on the
	// shared "current" symlink.
	alice.VersionTarget = "0.1.0"
	if err := svc.Store.UpdateTenant(alice); err != nil {
		t.Fatal(err)
	}
	legacy := "[Service]\nUser=alice\nExecStart=" + svc.Cfg.Clawbench.InstallDir + "/current/clawbench --port " +
		itoa(alice.Port) + " --data-dir " + alice.DataDir + "\n"
	if err := svc.Sys.WriteUnit(ctx, alice.UnitName, legacy); err != nil {
		t.Fatal(err)
	}
	svc.Reconcile(ctx)
	content, _ := svc.Sys.ReadUnit(ctx, alice.UnitName)
	if !strings.Contains(content, "/versions/0.1.0/clawbench") {
		t.Fatalf("legacy unit was not rewritten: %s", content)
	}

	// A row without a version target (created before any version was
	// installed) is pinned to the newest installed version.
	bob := createRunning(t, svc, "bob")
	bob.VersionTarget = ""
	if err := svc.Store.UpdateTenant(bob); err != nil {
		t.Fatal(err)
	}
	if err := svc.Sys.WriteUnit(ctx, bob.UnitName, legacy); err != nil {
		t.Fatal(err)
	}
	svc.Reconcile(ctx)
	content, _ = svc.Sys.ReadUnit(ctx, bob.UnitName)
	if !strings.Contains(content, "/versions/0.2.0/clawbench") {
		t.Fatalf("empty-target unit was not rewritten: %s", content)
	}
	fresh, _ := svc.GetTenant(bob.ID)
	if fresh.VersionTarget != "0.2.0" {
		t.Fatalf("bob target = %q", fresh.VersionTarget)
	}
}
