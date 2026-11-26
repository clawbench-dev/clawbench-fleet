package fleet

import (
	"context"
	"sync"
	"testing"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/sysops"
)

func TestApplyUpgradeWithPilotedVersion(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	alice := createRunning(t, svc, "alice")
	for _, v := range []string{"0.1.0", "0.2.0"} {
		if _, err := svc.InstallFromNpm(ctx, v, AuditContext{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Pilot(ctx, "0.2.0", alice.ID, AuditContext{}); err != nil {
		t.Fatal(err)
	}
	// Applying the version that is already current keeps 0.1.0 as rollback.
	job, err := svc.ApplyUpgrade(ctx, "0.2.0", AuditContext{})
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, svc, job.ID, domain.JobSucceeded)
	prev, err := svc.Store.PreviousVersion()
	if err != nil || prev.Version != "0.1.0" {
		t.Fatalf("previous = %+v %v", prev, err)
	}
}

// slowStartSystem leaves a unit down on its first restart after the version
// switch. That is what a slow instance looks like from the platform's side:
// the restart was accepted, but the health check does not answer in time and
// the instance comes up on the new binary a little later.
type slowStartSystem struct {
	sysops.System
	mu       sync.Mutex
	restarts map[string]int
}

func (s *slowStartSystem) Restart(ctx context.Context, unit string) error {
	s.mu.Lock()
	s.restarts[unit]++
	n := s.restarts[unit]
	s.mu.Unlock()
	if n == 1 {
		return s.Stop(ctx, unit)
	}
	return s.System.Restart(ctx, unit)
}

func (s *slowStartSystem) calls(unit string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restarts[unit]
}

// TestApplyUpgradeRollbackRestartsTimedOutTenants guards the fleet against a
// half-done rollback. A tenant whose health check timed out may already run the
// new binary, so the rollback has to restart it too; otherwise the instances
// stay on the new version while "current" goes back to the old one and the
// upgrade page keeps showing the old version forever.
func TestApplyUpgradeRollbackRestartsTimedOutTenants(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	alice := createRunning(t, svc, "alice")
	for _, v := range []string{"0.1.0", "0.2.0"} {
		if _, err := svc.InstallFromNpm(ctx, v, AuditContext{}); err != nil {
			t.Fatal(err)
		}
	}
	fastHealth(svc)
	sys := &slowStartSystem{System: svc.Sys, restarts: map[string]int{}}
	svc.Sys = sys

	job, err := svc.ApplyUpgrade(ctx, "0.2.0", AuditContext{})
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, svc, job.ID, domain.JobFailed)

	if got := sys.calls(alice.UnitName); got != 2 {
		t.Fatalf("restart calls = %d, want 2 (upgrade + rollback)", got)
	}
	if cur, _ := svc.CurrentVersion(); cur == nil || cur.Version != "0.1.0" {
		t.Fatalf("current after rollback = %+v", cur)
	}
	fresh, err := svc.GetTenant(alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Status != domain.StatusRunning || fresh.Version != "0.1.0" {
		t.Fatalf("tenant after rollback = %+v", fresh)
	}
}

func TestCreateTenantReportsProvisioningError(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	// useradd fails: the record stays, and the caller is told why.
	svc.Sys = failingCreateUser{System: svc.Sys}
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "alice"}, AuditContext{})
	if err == nil {
		t.Fatal("a failed provisioning must be reported")
	}
	if tenant == nil {
		t.Fatal("the record should still be returned for inspection")
	}
	fresh, getErr := svc.GetTenant(tenant.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if fresh.Status != domain.StatusError || fresh.LastError == "" {
		t.Fatalf("failed provisioning = %+v", fresh)
	}
}

func TestPasswordGenerationNeverFails(t *testing.T) {
	for range 20 {
		p, err := GeneratePassword(12)
		if err != nil || len(p) != 12 {
			t.Fatalf("password = %q %v", p, err)
		}
	}
}
