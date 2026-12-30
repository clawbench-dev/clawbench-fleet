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
	// Applying the version that is already current restarts the instance on
	// it again and succeeds.
	job, err := svc.ApplyUpgrade(ctx, "0.2.0", AuditContext{})
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, svc, job.ID, domain.JobSucceeded)
	fresh, err := svc.GetTenant(alice.ID)
	if err != nil || fresh.Version != "0.2.0" || fresh.VersionTarget != "0.2.0" {
		t.Fatalf("tenant after apply = %+v %v", fresh, err)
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

// A tenant whose health check fails during a batch upgrade is marked as
// errored and left on the new version. Nothing is rolled back, and the other
// tenants are upgraded as usual.
func TestApplyUpgradeFailureMarksTenantAndDoesNotRollBack(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	alice := createRunning(t, svc, "alice")
	bob := createRunning(t, svc, "bob")
	for _, v := range []string{"0.1.0", "0.2.0"} {
		if _, err := svc.InstallFromNpm(ctx, v, AuditContext{}); err != nil {
			t.Fatal(err)
		}
	}
	fastHealth(svc)
	svc.Sys = failRestartSystem{System: svc.Sys, unit: alice.UnitName}

	job, err := svc.ApplyUpgrade(ctx, "0.2.0", AuditContext{})
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, svc, job.ID, domain.JobPartial)

	failed, err := svc.GetTenant(alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if failed.Status != domain.StatusError || failed.VersionTarget != "0.2.0" {
		t.Fatalf("failed tenant = %+v", failed)
	}
	other, _ := svc.GetTenant(bob.ID)
	if other.Status != domain.StatusRunning || other.Version != "0.2.0" {
		t.Fatalf("other tenant = %+v", other)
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
