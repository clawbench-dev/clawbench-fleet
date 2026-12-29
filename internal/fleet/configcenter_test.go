package fleet

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clawbench-fleet/internal/domain"
)

func TestConfigCenterUnitInjectionAndValidation(t *testing.T) {
	svc := newService(t)
	next := svc.Settings()
	next.HostConfigCenter = true
	next.ConfigCenterPublicURL = "https://fleet.example.com:30000"
	if err := svc.UpdateSettings(next); err != nil {
		t.Fatalf("valid settings rejected: %v", err)
	}
	unit := svc.unitContent(&domain.Tenant{Username: "alice", HomeDir: "/home/alice", DataDir: "/home/alice/.clawbench", Port: 21000})
	if !strings.Contains(unit, "--config-center https://fleet.example.com:30000") {
		t.Fatalf("unit missing config center arg:\n%s", unit)
	}

	// Loopback is rejected: nodes and employee browsers must reach it.
	bad := svc.Settings()
	bad.ConfigCenterPublicURL = "http://127.0.0.1:30000"
	if err := svc.UpdateSettings(bad); err == nil {
		t.Fatal("loopback config center url should be rejected")
	}

	// Per-platform override wins over the self address.
	next.TenantConfigCenterURL = "https://center.example.com"
	if err := svc.UpdateSettings(next); err != nil {
		t.Fatal(err)
	}
	unit = svc.unitContent(&domain.Tenant{Username: "alice", HomeDir: "/home/alice", DataDir: "/home/alice/.clawbench", Port: 21000})
	if !strings.Contains(unit, "--config-center https://center.example.com") {
		t.Fatalf("override url not used:\n%s", unit)
	}
}

func TestApplyConfigCenterUnitsDetachesRequestContext(t *testing.T) {
	svc := newService(t)
	createRunning(t, svc, "alice")
	next := svc.Settings()
	next.HostConfigCenter = true
	next.ConfigCenterPublicURL = "https://fleet.example.com:30000"
	if err := svc.UpdateSettings(next); err != nil {
		t.Fatal(err)
	}

	// The HTTP handler cancels its request context as soon as it returns; the
	// background unit rewrite must not inherit that cancellation.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	job, err := svc.ApplyConfigCenterUnitsAsync(ctx, AuditContext{Actor: "tester"})
	if err != nil {
		t.Fatalf("apply config center units: %v", err)
	}
	waitJob(t, svc, job.ID, domain.JobSucceeded)

	unitPath := filepath.Join(svc.Cfg.System.SystemdDir, "clawbench-alice.service")
	data, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("read unit: %v", err)
	}
	if !strings.Contains(string(data), "--config-center https://fleet.example.com:30000") {
		t.Fatalf("unit was not rewritten:\n%s", data)
	}
}
