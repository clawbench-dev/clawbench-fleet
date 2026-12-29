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

func TestSystemdQuoteArgEscapesSpecifiersAndVariables(t *testing.T) {
	got := systemdQuoteArg("https://center.example/a%20b?x=$HOME")
	if got != "https://center.example/a%%20b?x=$$HOME" {
		t.Fatalf("escaped arg = %q", got)
	}
	quoted := systemdQuoteArg("https://center.example/a b")
	if quoted != `"https://center.example/a b"` {
		t.Fatalf("quoted arg = %q", quoted)
	}
}

func TestValidateReachableURLRejectsLoopbackForms(t *testing.T) {
	bad := []string{
		"http://127.0.0.1:30000",
		"http://localhost:30000",
		"http://localhost.:30000",
		"http://0.0.0.0:30000",
		"http://[::]:30000",
		"http://[::1]:30000",
		"http://2130706433:30000",
		"http://0x7f000001:30000",
		"http://127.1:30000",
	}
	for _, u := range bad {
		if err := validateReachableURL(u); err == nil {
			t.Fatalf("%q should be rejected", u)
		}
	}
	for _, u := range []string{"http://fleet.example.com:30000", "https://10.0.0.5:30000"} {
		if err := validateReachableURL(u); err != nil {
			t.Fatalf("%q should be accepted: %v", u, err)
		}
	}
}

func TestLockTenantConfigRejectsSymlink(t *testing.T) {
	svc := newService(t)
	dir := filepath.Join(t.TempDir(), "config")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, ".config.lock")); err != nil {
		t.Fatal(err)
	}
	tenant := &domain.Tenant{ID: 1, Username: "alice", DataDir: filepath.Dir(dir)}
	if _, err := svc.lockTenantConfig(tenant); err == nil {
		t.Fatal("symlink lock file should be rejected")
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
