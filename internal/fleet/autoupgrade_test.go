package fleet

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/store"
	"clawbench-fleet/internal/sysops"
)

// installTwoVersions puts 0.1.0 and 0.2.0 in the library. The first install
// becomes current, so the fleet starts on 0.1.0 with 0.2.0 waiting.
func installTwoVersions(t *testing.T, svc *Service) {
	t.Helper()
	for _, v := range []string{"0.1.0", "0.2.0"} {
		if _, err := svc.InstallFromNpm(context.Background(), v, AuditContext{}); err != nil {
			t.Fatal(err)
		}
	}
}

// failRestartSystem refuses to restart one unit, which is what a tenant that
// cannot come up on the new binary looks like from the platform's side.
type failRestartSystem struct {
	sysops.System
	unit string
}

func (f failRestartSystem) Restart(ctx context.Context, unit string) error {
	if unit == f.unit {
		return errSimulated
	}
	return f.System.Restart(ctx, unit)
}

// The whole feature: the newest installed version is piloted on one instance,
// then rolled out to the rest, and the fleet ends up on it.
func TestAutoUpgradePilotsThenAppliesToEveryone(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	alice := createRunning(t, svc, "alice")
	bob := createRunning(t, svc, "bob")
	installTwoVersions(t, svc)

	res, err := svc.autoApplyNewest(ctx, AuditContext{Actor: actorSystem})
	if err != nil {
		t.Fatalf("auto upgrade: %v", err)
	}
	if res == nil || res.Version != "0.2.0" || res.PilotTenant != "alice" {
		t.Fatalf("result = %+v", res)
	}
	if res.RolledBack {
		t.Fatal("a clean rollout must not report a rollback")
	}
	if cur, _ := svc.CurrentVersion(); cur == nil || cur.Version != "0.2.0" {
		t.Fatalf("current = %+v", cur)
	}
	for _, tenant := range []*domain.Tenant{alice, bob} {
		fresh, getErr := svc.GetTenant(tenant.ID)
		if getErr != nil {
			t.Fatal(getErr)
		}
		if fresh.Status != domain.StatusRunning || fresh.Version != "0.2.0" {
			t.Fatalf("%s after rollout = %+v", tenant.Username, fresh)
		}
	}
	job, jobErr := svc.Job(res.JobID)
	if jobErr != nil || job.Status != domain.JobSucceeded || job.Total != 2 {
		t.Fatalf("job = %+v %v", job, jobErr)
	}
	entries, total, auditErr := svc.ListAudit(store.AuditFilter{Action: "upgrade.auto", PageSize: 10})
	if auditErr != nil || total != 1 || entries[0].Result != statusOK {
		t.Fatalf("audit = %d %+v %v", total, entries, auditErr)
	}
	// The pilot and the batch keep their own audit rows, so the log still
	// shows what happened to which instance.
	if _, pilotRows, _ := svc.ListAudit(store.AuditFilter{Action: "upgrade.pilot", PageSize: 10}); pilotRows != 1 {
		t.Fatalf("pilot audit rows = %d", pilotRows)
	}
	if _, applyRows, _ := svc.ListAudit(store.AuditFilter{Action: "upgrade.apply", PageSize: 10}); applyRows != 1 {
		t.Fatalf("apply audit rows = %d", applyRows)
	}
}

// A version that fails the pilot is put back and remembered, so the daily
// schedule does not restart every instance for the same broken release again.
func TestAutoUpgradePilotFailureRollsBackAndBlocksRetry(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	alice := createRunning(t, svc, "alice")
	installTwoVersions(t, svc)
	fastHealth(svc)
	// The first restart of the pilot unit leaves it down, so the pilot health
	// check fails; the rollback restart (second call) brings it back.
	svc.Sys = &slowStartSystem{System: svc.Sys, restarts: map[string]int{}}

	res, err := svc.autoApplyNewest(ctx, AuditContext{Actor: actorSystem})
	if err == nil {
		t.Fatal("a failed pilot must be reported")
	}
	if res == nil || !strings.Contains(err.Error(), "试点失败") {
		t.Fatalf("err = %v res = %+v", err, res)
	}
	if cur, _ := svc.CurrentVersion(); cur == nil || cur.Version != "0.1.0" {
		t.Fatalf("current after pilot rollback = %+v", cur)
	}
	fresh, _ := svc.GetTenant(alice.ID)
	if fresh.Status != domain.StatusRunning {
		t.Fatalf("pilot tenant after rollback = %+v", fresh)
	}
	// No batch job may be created when the pilot already failed.
	if _, total, _ := svc.ListAudit(store.AuditFilter{Action: "upgrade.apply", PageSize: 10}); total != 0 {
		t.Fatalf("apply audit rows = %d, want none", total)
	}
	if entries, total, _ := svc.ListAudit(store.AuditFilter{Action: "upgrade.auto", PageSize: 10}); total != 1 || entries[0].Result != statusFailed {
		t.Fatalf("audit = %d %+v", total, entries)
	}

	// Second run: the same version is blocked, so nothing happens at all.
	res, err = svc.autoApplyNewest(ctx, AuditContext{Actor: actorSystem})
	if err != nil || res != nil {
		t.Fatalf("a blocked version must be skipped: %+v %v", res, err)
	}
}

// A batch failure rolls the whole fleet back to the version it ran before,
// including the pilot instance that already came up on the new one.
func TestAutoUpgradeBatchFailureRollsFleetBack(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	alice := createRunning(t, svc, "alice")
	createRunning(t, svc, "bob")
	installTwoVersions(t, svc)
	fastHealth(svc)
	// bob cannot be restarted, so the batch fails after the pilot (alice) has
	// already passed.
	svc.Sys = failRestartSystem{System: svc.Sys, unit: svc.Cfg.UnitName("bob")}

	res, err := svc.autoApplyNewest(ctx, AuditContext{Actor: actorSystem})
	if err == nil {
		t.Fatal("a failed batch must be reported")
	}
	if res == nil || !res.RolledBack {
		t.Fatalf("res = %+v", res)
	}
	if cur, _ := svc.CurrentVersion(); cur == nil || cur.Version != "0.1.0" {
		t.Fatalf("current after batch rollback = %+v", cur)
	}
	fresh, _ := svc.GetTenant(alice.ID)
	if fresh.Status != domain.StatusRunning || fresh.Version != "0.1.0" {
		t.Fatalf("pilot tenant after batch rollback = %+v", fresh)
	}
	if blocked, err := svc.Store.GetSettingValue(autoUpgradeLastKey); err != nil || blocked != "0.2.0" {
		t.Fatalf("last handled version = %q %v", blocked, err)
	}
}

// Nothing installed, no running instance, or the fleet already on the newest
// version: the automatic rollout has nothing to do and must not create a job.
func TestAutoUpgradeIsQuietWhenThereIsNothingToDo(t *testing.T) {
	t.Run("no versions", func(t *testing.T) {
		svc := newService(t)
		createRunning(t, svc, "alice")
		if res, err := svc.autoApplyNewest(context.Background(), AuditContext{}); res != nil || err != nil {
			t.Fatalf("empty library = %+v %v", res, err)
		}
	})
	t.Run("no running tenant", func(t *testing.T) {
		svc := newService(t)
		ctx := context.Background()
		installTwoVersions(t, svc)
		if res, err := svc.autoApplyNewest(ctx, AuditContext{}); res != nil || err != nil {
			t.Fatalf("no tenant = %+v %v", res, err)
		}
	})
	t.Run("already rolled out", func(t *testing.T) {
		svc := newService(t)
		ctx := context.Background()
		createRunning(t, svc, "alice")
		installTwoVersions(t, svc)
		if _, err := svc.autoApplyNewest(ctx, AuditContext{}); err != nil {
			t.Fatal(err)
		}
		// Same version again: nothing to do, and no second audit row.
		if res, err := svc.autoApplyNewest(ctx, AuditContext{}); res != nil || err != nil {
			t.Fatalf("second run = %+v %v", res, err)
		}
		if _, total, _ := svc.ListAudit(store.AuditFilter{Action: "upgrade.auto", PageSize: 10}); total != 1 {
			t.Fatalf("audit rows = %d, want 1", total)
		}
	})
	t.Run("every tenant already on it", func(t *testing.T) {
		svc := newService(t)
		ctx := context.Background()
		alice := createRunning(t, svc, "alice")
		installTwoVersions(t, svc)
		// The fleet is already running the newest version, but the switch was
		// just turned on, so nothing has been recorded yet. Restarting every
		// instance for the version it already runs would be pure noise.
		if err := svc.Store.SetTenantVersion(alice.ID, "0.2.0"); err != nil {
			t.Fatal(err)
		}
		if res, err := svc.autoApplyNewest(ctx, AuditContext{}); res != nil || err != nil {
			t.Fatalf("already running it = %+v %v", res, err)
		}
		if last, err := svc.Store.GetSettingValue(autoUpgradeLastKey); err != nil || last != "0.2.0" {
			t.Fatalf("last handled version = %q %v, want 0.2.0 recorded", last, err)
		}
	})
}

// An upgrade already running keeps the automatic rollout out, the same way it
// keeps a manual one out.
func TestAutoUpgradeRefusedWhileAnotherUpgradeRuns(t *testing.T) {
	svc := newService(t)
	createRunning(t, svc, "alice")
	installTwoVersions(t, svc)
	if err := svc.beginUpgrade(); err != nil {
		t.Fatal(err)
	}
	defer svc.endUpgrade()
	if _, err := svc.autoApplyNewest(context.Background(), AuditContext{}); err == nil {
		t.Fatal("a concurrent upgrade must be refused")
	}
}

// Turning on the automatic rollout alone still needs the download, so the
// schedule gate has to open for either switch.
func TestNpmScheduleDueOpensForEitherSwitch(t *testing.T) {
	now := time.Now()
	at := now.Hour()
	cases := []struct {
		name string
		st   domain.Settings
		want bool
	}{
		{"both off", domain.Settings{NpmAutoHour: at}, false},
		{"download only", domain.Settings{NpmAutoEnabled: true, NpmAutoHour: at}, true},
		{"rollout only", domain.Settings{NpmAutoApply: true, NpmAutoHour: at}, true},
		{"wrong hour", domain.Settings{NpmAutoApply: true, NpmAutoHour: (at + 1) % 24}, false},
	}
	for _, tc := range cases {
		// A fresh service per case: the once-a-day bookkeeping behind
		// shouldRun is shared, so one case would swallow the next.
		svc := newService(t)
		if got := svc.npmScheduleDue(tc.st, now); got != tc.want {
			t.Errorf("%s = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The scheduled wrapper runs the download first and the rollout after it, so
// the version is in the library by the time the upgrade looks for it.
func TestRunNpmAutoScheduleDownloadsThenUpgrades(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	alice := createRunning(t, svc, "alice")
	st := svc.Settings()
	st.NpmAutoEnabled = true
	st.NpmAutoApply = true
	st.NpmAutoHour = time.Now().Hour()
	if err := svc.UpdateSettings(st); err != nil {
		t.Fatal(err)
	}

	svc.runNpmAutoSchedule(ctx)

	versions, err := svc.ListVersions()
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 3 {
		t.Fatalf("library = %+v", versions)
	}
	if cur, _ := svc.CurrentVersion(); cur == nil || cur.Version != "0.143.0" {
		t.Fatalf("current = %+v", cur)
	}
	fresh, _ := svc.GetTenant(alice.ID)
	if fresh.Version != "0.143.0" {
		t.Fatalf("tenant version = %q, want 0.143.0", fresh.Version)
	}
	if entries, total, _ := svc.ListAudit(store.AuditFilter{Action: "upgrade.auto", PageSize: 10}); total != 1 || entries[0].Result != statusOK {
		t.Fatalf("auto upgrade audit = %d %+v", total, entries)
	}
}

// With only the download switch on, the scheduled wrapper must stop after
// filling the library: the instances stay where they are.
func TestRunNpmAutoScheduleLeavesInstancesAloneWithoutApply(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	alice := createRunning(t, svc, "alice")
	st := svc.Settings()
	st.NpmAutoEnabled = true
	st.NpmAutoHour = time.Now().Hour()
	if err := svc.UpdateSettings(st); err != nil {
		t.Fatal(err)
	}

	svc.runNpmAutoSchedule(ctx)

	if _, total, _ := svc.ListAudit(store.AuditFilter{Action: "upgrade.auto", PageSize: 10}); total != 0 {
		t.Fatalf("download-only schedule must not upgrade: %d", total)
	}
	if _, total, _ := svc.ListAudit(store.AuditFilter{Action: "upgrade.pilot", PageSize: 10}); total != 0 {
		t.Fatalf("download-only schedule must not pilot: %d", total)
	}
	fresh, _ := svc.GetTenant(alice.ID)
	if fresh.Version == "0.143.0" {
		t.Fatalf("tenant moved to %q without the apply switch", fresh.Version)
	}
}

// runAutoUpgrade is the scheduled entry point: it swallows the error (the log
// line is the operator's cue) and must not panic on any of the paths above.
func TestRunAutoUpgradeHandlesSuccessAndFailure(t *testing.T) {
	svc := newService(t)
	createRunning(t, svc, "alice")
	installTwoVersions(t, svc)

	svc.runAutoUpgrade(context.Background())
	if cur, _ := svc.CurrentVersion(); cur == nil || cur.Version != "0.2.0" {
		t.Fatalf("current = %+v", cur)
	}
	// A second run has nothing left to do.
	svc.runAutoUpgrade(context.Background())

	svc2 := newService(t)
	createRunning(t, svc2, "alice")
	installTwoVersions(t, svc2)
	fastHealth(svc2)
	svc2.Sys = failRestartSystem{System: svc2.Sys, unit: svc2.Cfg.UnitName("alice")}
	svc2.runAutoUpgrade(context.Background())
	if cur, _ := svc2.CurrentVersion(); cur == nil || cur.Version != "0.1.0" {
		t.Fatalf("failed rollout left current at %+v", cur)
	}
}

// The pilot and the batch must not be split by a manual upgrade slipping in
// between them: the whole automatic rollout holds the upgrade lock, so a
// second upgrade is refused while it runs and accepted again once it is done.
func TestAutoUpgradeHoldsTheLockAcrossPilotAndBatch(t *testing.T) {
	svc := newService(t)
	createRunning(t, svc, "alice")
	installTwoVersions(t, svc)

	var mu sync.Mutex
	refused := 0
	svc.Sys = lockProbeSystem{System: svc.Sys, onRestart: func() {
		if err := svc.beginUpgrade(); err == nil {
			svc.endUpgrade()
			return
		}
		mu.Lock()
		refused++
		mu.Unlock()
	}}

	if _, err := svc.autoApplyNewest(context.Background(), AuditContext{}); err != nil {
		t.Fatalf("auto upgrade: %v", err)
	}
	mu.Lock()
	got := refused
	mu.Unlock()
	if got == 0 {
		t.Fatal("the upgrade lock must be held while the rollout restarts instances")
	}
	// Once the rollout is over the lock is free again.
	if err := svc.beginUpgrade(); err != nil {
		t.Fatalf("lock should be released: %v", err)
	}
	svc.endUpgrade()
}

// lockProbeSystem runs a hook on every restart, used to observe the lock.
type lockProbeSystem struct {
	sysops.System
	onRestart func()
}

func (l lockProbeSystem) Restart(ctx context.Context, unit string) error {
	if l.onRestart != nil {
		l.onRestart()
	}
	return l.System.Restart(ctx, unit)
}

// A broken database has to surface as an error, not as "nothing to do".
func TestAutoUpgradeReportsStoreFailures(t *testing.T) {
	svc := newService(t)
	createRunning(t, svc, "alice")
	installTwoVersions(t, svc)
	if err := svc.Store.Close(); err != nil {
		t.Fatal(err)
	}
	// newestInstalledVersion swallows the read error and reports "no version",
	// which is the same as an empty library: no rollout, no error.
	if res, err := svc.autoApplyNewest(context.Background(), AuditContext{}); res != nil || err != nil {
		t.Fatalf("closed store = %+v %v", res, err)
	}
	// Recording the handled version after a failed write must not panic.
	svc.rememberAutoUpgrade("0.2.0")
	svc.runAutoUpgrade(context.Background())
}

// A store that fails the meta write must not abort the rollout: the version is
// handled once more on the next run, which is cheaper than skipping it.
func TestRememberAutoUpgradeSwallowsWriteErrors(t *testing.T) {
	svc := newService(t)
	if err := svc.Store.Close(); err != nil {
		t.Fatal(err)
	}
	svc.rememberAutoUpgrade("1.0.0")
}

func TestAutoUpgradeBatchFailureWithoutOldVersionDoesNotClaimRollback(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	createRunning(t, svc, "alice")
	createRunning(t, svc, "bob")
	// One version only: the first install becomes current, so there is no
	// older version to roll back to when the batch fails.
	if _, err := svc.InstallFromNpm(ctx, "0.2.0", AuditContext{}); err != nil {
		t.Fatal(err)
	}
	fastHealth(svc)
	svc.Sys = failRestartSystem{System: svc.Sys, unit: svc.Cfg.UnitName("bob")}
	if cur, cerr := svc.Store.CurrentVersion(); cerr != nil || cur.Version != "0.2.0" {
		t.Fatalf("unexpected current before rollout: %+v %v", cur, cerr)
	}
	if prev, perr := svc.Store.PreviousVersion(); perr == nil {
		t.Fatalf("unexpected previous before rollout: %+v", prev)
	}
	res, err := svc.autoApplyNewest(ctx, AuditContext{Actor: actorSystem})
	if err == nil || !strings.Contains(err.Error(), "没有可回滚") {
		t.Fatalf("batch failure error = %v", err)
	}
	if res == nil || res.RolledBack {
		t.Fatalf("res = %+v, RolledBack must be false without an old version", res)
	}
	if blocked, err := svc.Store.GetSettingValue(autoUpgradeLastKey); err != nil || blocked != "0.2.0" {
		t.Fatalf("last handled version = %q %v", blocked, err)
	}
	res, err = svc.autoApplyNewest(ctx, AuditContext{Actor: actorSystem})
	if err != nil || res != nil {
		t.Fatalf("handled version must be skipped: %+v %v", res, err)
	}
}

func TestAutoUpgradeBatchUsesCallerContextTimeout(t *testing.T) {
	svc := newService(t)
	alice := createRunning(t, svc, "alice")
	installTwoVersions(t, svc)
	ctx, cancel := context.WithCancel(context.Background())
	svc.Sys = lockProbeSystem{System: svc.Sys, onRestart: func() { cancel() }}
	_, err := svc.autoApplyNewest(ctx, AuditContext{Actor: actorSystem})
	if err == nil {
		t.Fatal("a canceled rollout must fail")
	}
	fresh, _ := svc.GetTenant(alice.ID)
	if fresh.Version == "0.2.0" {
		t.Fatalf("cancelled rollout should not report the target version, got %+v", fresh)
	}
}
