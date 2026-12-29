package fleet

import (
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
