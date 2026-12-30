package fleet

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/store"
)

func TestPreviewTenantAccount(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	tenant := createRunning(t, svc, "alice")

	t.Run("new account", func(t *testing.T) {
		preview, err := svc.PreviewTenantAccount(ctx, tenant.ID, "carol")
		if err != nil {
			t.Fatalf("preview: %v", err)
		}
		if !preview.Valid || preview.UserExists || preview.HasData {
			t.Fatalf("preview = %+v", preview)
		}
		if preview.HomeDir != svc.Cfg.TenantHome("carol") || preview.DataDir != svc.Cfg.TenantDataDir("carol") {
			t.Fatalf("paths = %q %q", preview.HomeDir, preview.DataDir)
		}
	})

	t.Run("existing account with data", func(t *testing.T) {
		if err := svc.Sys.CreateUser(ctx, "dave", 0); err != nil {
			t.Fatal(err)
		}
		dataDir := filepath.Join(svc.Cfg.TenantHome("dave"), ".clawbench")
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "ClawBench.db"), []byte("db"), 0o600); err != nil {
			t.Fatal(err)
		}
		preview, err := svc.PreviewTenantAccount(ctx, tenant.ID, "dave")
		if err != nil {
			t.Fatalf("preview: %v", err)
		}
		if !preview.Valid || !preview.UserExists || !preview.HasData {
			t.Fatalf("preview = %+v", preview)
		}
		if preview.DataBytes <= 0 {
			t.Fatalf("data bytes = %d", preview.DataBytes)
		}
	})

	t.Run("rejects unusable names", func(t *testing.T) {
		for name, want := range map[string]string{
			"alice":    "已经挂在 alice",
			"root":     "root 是系统账号",
			"Bad Name": "登录名必须",
		} {
			preview, err := svc.PreviewTenantAccount(ctx, tenant.ID, name)
			if err != nil {
				t.Fatalf("preview %q: %v", name, err)
			}
			if preview.Valid || !strings.Contains(preview.Error, want) {
				t.Fatalf("preview %q = %+v", name, preview)
			}
		}
	})

	t.Run("rejects a name another tenant holds", func(t *testing.T) {
		createRunning(t, svc, "bob")
		preview, err := svc.PreviewTenantAccount(ctx, tenant.ID, "bob")
		if err != nil {
			t.Fatalf("preview: %v", err)
		}
		if preview.Valid || !strings.Contains(preview.Error, "已经被另一个租户占用") {
			t.Fatalf("preview = %+v", preview)
		}
	})

	t.Run("unknown tenant", func(t *testing.T) {
		if _, err := svc.PreviewTenantAccount(ctx, 999999, "carol"); !errors.Is(err, ErrTenantNotFound) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("lists what the target account is listening on", func(t *testing.T) {
		ports := svc.accountListeningPorts(ctx, "alice")
		if len(ports) != 1 || ports[0] != tenant.Port {
			t.Fatalf("ports = %v, want [%d]", ports, tenant.Port)
		}
		if got := svc.accountListeningPorts(ctx, "nobody-here"); len(got) != 0 {
			t.Fatalf("nobody ports = %v", got)
		}
	})

	// Last, because it swaps the system backend for the rest of the function.
	t.Run("falls back to the configured home root", func(t *testing.T) {
		svc.Sys = hookSystem{listUsersErr: errSimulated}.with(svc.Sys)
		preview, err := svc.PreviewTenantAccount(ctx, tenant.ID, "erik")
		if err != nil {
			t.Fatalf("preview: %v", err)
		}
		if preview.HomeDir != svc.Cfg.TenantHome("erik") {
			t.Fatalf("home = %q", preview.HomeDir)
		}
		if len(preview.ListeningOn) != 0 {
			t.Fatalf("listeners = %v", preview.ListeningOn)
		}
	})
}

// accountProblems covers the guards that never need an existing tenant row.
func TestAccountTargetProblem(t *testing.T) {
	svc := newService(t)
	running := &domain.Tenant{Username: "alice", Status: domain.StatusRunning}
	if got := svc.accountTargetProblem(running, "carol"); got != "" {
		t.Fatalf("valid target reported %q", got)
	}
	// A tenant adopted from the root account can be moved off it: root itself
	// is only protected from being the target.
	if got := svc.accountTargetProblem(&domain.Tenant{Username: "root", Status: domain.StatusRunning}, "carol"); got != "" {
		t.Fatalf("root source = %q", got)
	}
	for _, status := range []string{domain.StatusCreating, domain.StatusDeleting, domain.StatusTrashed} {
		got := svc.accountTargetProblem(&domain.Tenant{Username: "alice", Status: status}, "carol")
		if got == "" {
			t.Fatalf("status %q should be refused", status)
		}
	}
}

func TestChangeTenantAccountCreatesNewAccount(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	tenant := createRunning(t, svc, "alice")
	oldHome, oldData, oldUnit := tenant.HomeDir, tenant.DataDir, tenant.UnitName

	updated, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "carol"}, AuditContext{Actor: "tester"})
	if err != nil {
		t.Fatalf("change account: %v", err)
	}
	if updated.ID != tenant.ID || updated.Username != "carol" {
		t.Fatalf("tenant = %+v", updated)
	}
	if updated.HomeDir != svc.Cfg.TenantHome("carol") || updated.DataDir != svc.Cfg.TenantDataDir("carol") {
		t.Fatalf("paths = %q %q", updated.HomeDir, updated.DataDir)
	}
	if updated.UnitName != svc.Cfg.UnitName("carol") || updated.Status != domain.StatusRunning {
		t.Fatalf("unit = %q status = %q", updated.UnitName, updated.Status)
	}
	if updated.Port != tenant.Port {
		t.Fatalf("port = %d, want %d", updated.Port, tenant.Port)
	}
	if uid, _, idErr := svc.Sys.LookupIDs(ctx, "carol"); idErr != nil || uid != updated.UID {
		t.Fatalf("carol uid = %d err = %v, want %d", uid, idErr, updated.UID)
	}
	if !dirExists(updated.DataDir) || !dirExists(filepath.Join(updated.DataDir, "config")) {
		t.Fatalf("data was not moved to %s", updated.DataDir)
	}
	if dirExists(oldData) {
		t.Fatalf("old data dir %s should have been moved away", oldData)
	}
	if !dirExists(oldHome) {
		t.Fatalf("old home %s should be kept", oldHome)
	}
	if exists, _ := svc.Sys.UserExists(ctx, "alice"); !exists {
		t.Fatal("the previous account must be kept")
	}
	if unit, _ := svc.Sys.ReadUnit(ctx, oldUnit); unit != "" {
		t.Fatalf("old unit %s still exists", oldUnit)
	}
	if active, _ := svc.Sys.IsActive(ctx, updated.UnitName); !active {
		t.Fatal("new unit should be running")
	}
	if _, err := svc.Store.GetTenantByUsername("carol"); err != nil {
		t.Fatalf("lookup by new name: %v", err)
	}
	if _, err := svc.Store.GetTenantByUsername("alice"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("lookup by old name = %v", err)
	}
	entries, _, auditErr := svc.ListAudit(store.AuditFilter{Action: "tenant.account"})
	if auditErr != nil || len(entries) == 0 || !strings.Contains(entries[0].Detail, "carol") {
		t.Fatalf("audit = %+v err = %v", entries, auditErr)
	}
}

func TestChangeTenantAccountReusesExistingAccount(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	tenant := createRunning(t, svc, "alice")
	if err := svc.Sys.CreateUser(ctx, "dave", 0); err != nil {
		t.Fatal(err)
	}
	daveUID, daveGID, err := svc.Sys.LookupIDs(ctx, "dave")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "dave"}, AuditContext{Actor: "tester"}); !errors.Is(err, ErrAccountNeedsConfirm) {
		t.Fatalf("unconfirmed reuse = %v", err)
	}
	updated, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "dave", ConfirmExisting: true}, AuditContext{Actor: "tester"})
	if err != nil {
		t.Fatalf("change account: %v", err)
	}
	if updated.UID != daveUID || updated.GID != daveGID {
		t.Fatalf("ids = %d/%d, want %d/%d", updated.UID, updated.GID, daveUID, daveGID)
	}
	if updated.DataDir != svc.Cfg.TenantDataDir("dave") || !dirExists(updated.DataDir) {
		t.Fatalf("data dir = %q", updated.DataDir)
	}
	if updated.Status != domain.StatusRunning {
		t.Fatalf("status = %q", updated.Status)
	}
}

func TestChangeTenantAccountTakesOverExistingData(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	tenant := createRunning(t, svc, "alice")
	oldData := tenant.DataDir

	if err := svc.Sys.CreateUser(ctx, "dave", 0); err != nil {
		t.Fatal(err)
	}
	daveData := svc.Cfg.TenantDataDir("dave")
	if err := os.MkdirAll(filepath.Join(daveData, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(daveData, "ClawBench.db"), []byte("dave-db"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(daveData, "config", "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("password: keepme\nother: kept\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	updated, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "dave", ConfirmExisting: true}, AuditContext{Actor: "tester"})
	if err != nil {
		t.Fatalf("change account: %v", err)
	}
	if updated.DataDir != daveData {
		t.Fatalf("data dir = %q, want %q", updated.DataDir, daveData)
	}
	if data, err := os.ReadFile(filepath.Join(daveData, "ClawBench.db")); err != nil || string(data) != "dave-db" {
		t.Fatalf("existing data was touched: %q %v", data, err)
	}
	cfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), "keepme") || !strings.Contains(string(cfg), "kept") {
		t.Fatalf("existing config lost content:\n%s", cfg)
	}
	if !dirExists(oldData) {
		t.Fatal("the tenant's own old data must be left where it was")
	}
	if updated.Status != domain.StatusRunning {
		t.Fatalf("status = %q", updated.Status)
	}
}

func TestChangeTenantAccountRollsBack(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	tenant := createRunning(t, svc, "alice")
	fastHealth(svc)
	svc.Sys = hookSystem{startErr: errSimulated}.with(svc.Sys)

	if _, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "carol"}, AuditContext{Actor: "tester"}); err == nil {
		t.Fatal("a failed start must be reported")
	}
	fresh, err := svc.GetTenant(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Username != "alice" || fresh.HomeDir != tenant.HomeDir || fresh.DataDir != tenant.DataDir || fresh.UnitName != tenant.UnitName {
		t.Fatalf("record was not restored: %+v", fresh)
	}
	if !dirExists(tenant.DataDir) || dirExists(svc.Cfg.TenantDataDir("carol")) {
		t.Fatal("data was not moved back")
	}
	// The fake keeps the home directory after a user is removed, which is what
	// the real userdel without -r does too, so the account itself is checked
	// through its ids.
	if _, _, idErr := svc.Sys.LookupIDs(ctx, "carol"); idErr == nil {
		t.Fatal("the account created by the failed switch must be removed")
	}
	if unit, _ := svc.Sys.ReadUnit(ctx, svc.Cfg.UnitName("carol")); unit != "" {
		t.Fatal("the new unit must be removed")
	}
	if unit, _ := svc.Sys.ReadUnit(ctx, tenant.UnitName); unit == "" {
		t.Fatal("the old unit must be restored")
	}
}

func TestChangeTenantAccountKeepsStoppedTenantStopped(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	tenant := createRunning(t, svc, "alice")
	if _, err := svc.StopTenant(ctx, tenant.ID, AuditContext{Actor: "tester"}); err != nil {
		t.Fatal(err)
	}
	updated, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "carol"}, AuditContext{Actor: "tester"})
	if err != nil {
		t.Fatalf("change account: %v", err)
	}
	if updated.Status != domain.StatusStopped {
		t.Fatalf("status = %q, want stopped", updated.Status)
	}
	if active, _ := svc.Sys.IsActive(ctx, updated.UnitName); active {
		t.Fatal("a stopped tenant must not be started by the switch")
	}
}

// TestChangeTenantAccountRefusals covers the guards that run before anything is
// changed, and the errors the system backend can report while the new account
// is being looked up or created.
func TestChangeTenantAccountRefusals(t *testing.T) {
	ctx := context.Background()

	t.Run("unknown tenant", func(t *testing.T) {
		svc := newService(t)
		if _, err := svc.ChangeTenantAccount(ctx, 999999, ChangeAccountInput{Username: "carol"}, AuditContext{}); !errors.Is(err, ErrTenantNotFound) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("invalid target", func(t *testing.T) {
		svc := newService(t)
		tenant := createRunning(t, svc, "alice")
		if _, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "Bad Name"}, AuditContext{}); err == nil {
			t.Fatal("an invalid login name must be refused")
		}
	})

	t.Run("user lookup fails", func(t *testing.T) {
		svc := newService(t)
		tenant := createRunning(t, svc, "alice")
		svc.Sys = hookSystem{userExistsErr: errSimulated}.with(svc.Sys)
		if _, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "carol"}, AuditContext{}); !errors.Is(err, errSimulated) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("uid allocation fails", func(t *testing.T) {
		svc := newService(t)
		tenant := createRunning(t, svc, "alice")
		svc.Sys = hookSystem{usedUIDsErr: errSimulated}.with(svc.Sys)
		if _, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "carol"}, AuditContext{}); !errors.Is(err, errSimulated) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("user creation fails", func(t *testing.T) {
		svc := newService(t)
		tenant := createRunning(t, svc, "alice")
		svc.Sys = hookSystem{createUserErr: errSimulated}.with(svc.Sys)
		if _, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "carol"}, AuditContext{}); !errors.Is(err, errSimulated) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("ids of an existing account cannot be read", func(t *testing.T) {
		svc := newService(t)
		tenant := createRunning(t, svc, "alice")
		if err := svc.Sys.CreateUser(ctx, "dave", 0); err != nil {
			t.Fatal(err)
		}
		svc.Sys = hookSystem{lookupErr: errSimulated}.with(svc.Sys)
		if _, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "dave", ConfirmExisting: true}, AuditContext{}); !errors.Is(err, errSimulated) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("preview reports a backend failure", func(t *testing.T) {
		svc := newService(t)
		tenant := createRunning(t, svc, "alice")
		svc.Sys = hookSystem{userExistsErr: errSimulated}.with(svc.Sys)
		preview, err := svc.PreviewTenantAccount(ctx, tenant.ID, "carol")
		if err != nil {
			t.Fatalf("preview: %v", err)
		}
		if preview.Valid || !strings.Contains(preview.Error, errSimulated.Error()) {
			t.Fatalf("preview = %+v", preview)
		}
	})

	t.Run("a tenant already held by another row is refused", func(t *testing.T) {
		svc := newService(t)
		tenant := createRunning(t, svc, "alice")
		other := *tenant
		other.ID = 0
		other.Username = "bob"
		other.Port = freePort(t)
		if err := svc.Store.CreateTenant(&other); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "bob"}, AuditContext{}); err == nil || !strings.Contains(err.Error(), "另一个租户") {
			t.Fatalf("err = %v", err)
		}
	})
}

// TestChangeTenantAccountStopFails keeps the instance down when the old unit
// cannot be stopped: the switch must not move data out from under it.
func TestChangeTenantAccountStopFails(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	tenant := createRunning(t, svc, "alice")
	svc.Sys = hookSystem{stopErr: errSimulated}.with(svc.Sys)
	if _, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "carol"}, AuditContext{}); !errors.Is(err, errSimulated) {
		t.Fatalf("err = %v", err)
	}
	fresh, _ := svc.GetTenant(tenant.ID)
	if fresh.Username != "alice" || fresh.DataDir != tenant.DataDir {
		t.Fatalf("record changed: %+v", fresh)
	}
	if _, _, idErr := svc.Sys.LookupIDs(ctx, "carol"); idErr == nil {
		t.Fatal("no account should have been created when stopping failed")
	}
}

// TestChangeTenantAccountKillFails refuses to move a data directory that the
// old account may still be writing into.
func TestChangeTenantAccountKillFails(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	tenant := createRunning(t, svc, "alice")
	svc.Sys = hookSystem{killErr: errSimulated}.with(svc.Sys)
	if _, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "carol"}, AuditContext{}); !errors.Is(err, errSimulated) {
		t.Fatalf("err = %v", err)
	}
	fresh, _ := svc.GetTenant(tenant.ID)
	if fresh.Username != "alice" || fresh.DataDir != tenant.DataDir || !dirExists(tenant.DataDir) {
		t.Fatalf("record or data changed: %+v", fresh)
	}
	if _, _, idErr := svc.Sys.LookupIDs(ctx, "carol"); idErr == nil {
		t.Fatal("the account created by the failed switch must be removed")
	}
}

// TestChangeTenantAccountRollbackSteps drives each later step into failure and
// checks that the record, data, unit and account all end up as they were.
func TestChangeTenantAccountRollbackSteps(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(*Service, *domain.Tenant){
		"write config": func(svc *Service, _ *domain.Tenant) {
			// A plain file where the config directory should be makes the
			// config write fail without touching any other step.
			dir := svc.Cfg.TenantDataDir("carol")
			if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "config"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"write unit": func(svc *Service, _ *domain.Tenant) {
			svc.Sys = hookSystem{writeUnitErr: errSimulated}.with(svc.Sys)
		},
		"reload": func(svc *Service, _ *domain.Tenant) {
			svc.Sys = hookSystem{reloadErr: errSimulated}.with(svc.Sys)
		},
		"enable": func(svc *Service, _ *domain.Tenant) {
			svc.Sys = hookSystem{enableErr: errSimulated}.with(svc.Sys)
		},
		"start": func(svc *Service, _ *domain.Tenant) {
			svc.Sys = hookSystem{startErr: errSimulated}.with(svc.Sys)
		},
		"health": func(svc *Service, _ *domain.Tenant) {
			fastHealth(svc)
			svc.Sys = hookSystem{silentStart: true}.with(svc.Sys)
		},
	}
	for name, breakStep := range cases {
		t.Run(name, func(t *testing.T) {
			svc := newService(t)
			tenant := createRunning(t, svc, "alice")
			breakStep(svc, tenant)
			if _, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "carol"}, AuditContext{}); err == nil {
				t.Fatal("the broken step must be reported")
			}
			fresh, getErr := svc.GetTenant(tenant.ID)
			if getErr != nil {
				t.Fatal(getErr)
			}
			if fresh.Username != "alice" || fresh.HomeDir != tenant.HomeDir || fresh.DataDir != tenant.DataDir || fresh.UnitName != tenant.UnitName {
				t.Fatalf("record was not restored: %+v", fresh)
			}
			if !dirExists(tenant.DataDir) {
				t.Fatal("data was not moved back")
			}
			if _, _, idErr := svc.Sys.LookupIDs(ctx, "carol"); idErr == nil {
				t.Fatal("the account created by the failed switch must be removed")
			}
			if unit, _ := svc.Sys.ReadUnit(ctx, svc.Cfg.UnitName("carol")); unit != "" {
				t.Fatal("the new unit must be removed")
			}
			if unit, _ := svc.Sys.ReadUnit(ctx, tenant.UnitName); unit == "" {
				t.Fatal("the old unit must be restored")
			}
		})
	}
}

// TestChangeTenantAccountStopsForeignPortOwner checks that a process the reused
// account already listens on the tenant's port with is stopped before the unit
// starts, and that a failure there rolls everything back.
func TestChangeTenantAccountStopsForeignPortOwner(t *testing.T) {
	ctx := context.Background()

	// holdPort binds the tenant's port so portListening reports it as taken,
	// the way a hand-started process of the reused account would.
	holdPort := func(t *testing.T, port int) func() {
		t.Helper()
		var lc net.ListenConfig
		ln, err := lc.Listen(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			t.Skipf("port %d is already busy: %v", port, err)
		}
		return func() { _ = ln.Close() }
	}

	t.Run("stops the port owner", func(t *testing.T) {
		svc := newService(t)
		tenant := createRunning(t, svc, "alice")
		if err := svc.Sys.CreateUser(ctx, "dave", 0); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.StopTenant(ctx, tenant.ID, AuditContext{}); err != nil {
			t.Fatal(err)
		}
		release := holdPort(t, tenant.Port)
		updated, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "dave", ConfirmExisting: true}, AuditContext{})
		release()
		if err != nil {
			t.Fatalf("change account: %v", err)
		}
		if updated.Status != domain.StatusStopped {
			t.Fatalf("status = %q, want stopped", updated.Status)
		}
	})

	t.Run("rolls back when the port owner cannot be stopped", func(t *testing.T) {
		svc := newService(t)
		tenant := createRunning(t, svc, "alice")
		if err := svc.Sys.CreateUser(ctx, "dave", 0); err != nil {
			t.Fatal(err)
		}
		release := holdPort(t, tenant.Port)
		defer release()
		svc.Sys = hookSystem{stopPortErr: errSimulated}.with(svc.Sys)
		if _, err := svc.ChangeTenantAccount(ctx, tenant.ID, ChangeAccountInput{Username: "dave", ConfirmExisting: true}, AuditContext{}); !errors.Is(err, errSimulated) {
			t.Fatalf("err = %v", err)
		}
		fresh, _ := svc.GetTenant(tenant.ID)
		if fresh.Username != "alice" {
			t.Fatalf("record was not restored: %+v", fresh)
		}
	})
}
