package fleet

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/sysops"
)

// sshRecorder wraps the simulated system and remembers the account changes
// that SSH provisioning makes, which the in-memory fake does not expose.
type sshRecorder struct {
	sysops.System

	shells    map[string]string
	passwords map[string]string
	locked    map[string]bool

	shellErr    error
	passwordErr error
	lockErr     error
	restartErr  error
	status      sysops.SSHStatus
	statusErr   error
}

func newSSHRecorder() *sshRecorder {
	return &sshRecorder{
		shells:    map[string]string{},
		passwords: map[string]string{},
		locked:    map[string]bool{},
		status:    sysops.SSHStatus{Installed: true, Running: true, PasswordAuth: true, Port: 22},
	}
}

func (r *sshRecorder) SetShell(ctx context.Context, username, shell string) error {
	if r.shellErr != nil {
		return r.shellErr
	}
	r.shells[username] = shell
	return nil
}

func (r *sshRecorder) SetPassword(ctx context.Context, username, password string) error {
	if r.passwordErr != nil {
		return r.passwordErr
	}
	r.passwords[username] = password
	r.locked[username] = false
	return nil
}

func (r *sshRecorder) LockPassword(ctx context.Context, username string) error {
	if r.lockErr != nil {
		return r.lockErr
	}
	delete(r.passwords, username)
	r.locked[username] = true
	return nil
}

func (r *sshRecorder) SSHStatus(ctx context.Context) (sysops.SSHStatus, error) {
	return r.status, r.statusErr
}

func (r *sshRecorder) Restart(ctx context.Context, unit string) error {
	if r.restartErr != nil {
		return r.restartErr
	}
	return r.System.Restart(ctx, unit)
}

func newSSHTestService(t *testing.T) (*Service, *sshRecorder) {
	t.Helper()
	rec := newSSHRecorder()
	svc, _ := newTestServiceWith(t, func(inner sysops.System) sysops.System {
		rec.System = inner
		return rec
	})
	return svc, rec
}

func TestCreateTenantWithSSH(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()

	tenant, password, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "alice"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !tenant.SSHEnabled {
		t.Fatal("new tenant should have SSH enabled by default")
	}
	if got := rec.shells["alice"]; got != svc.Cfg.SSH.Shell {
		t.Fatalf("shell = %q want %q", got, svc.Cfg.SSH.Shell)
	}
	if got := rec.passwords["alice"]; got != password {
		t.Fatalf("linux password = %q want %q", got, password)
	}
	config, err := os.ReadFile(svc.Cfg.TenantConfigPath("alice"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), "sha256:") {
		t.Fatalf("config has no password hash:\n%s", config)
	}
}

func TestCreateTenantWithoutSSH(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()

	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{
		Username: "bob", SSHEnabled: boolPtr(false),
	}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if tenant.SSHEnabled {
		t.Fatal("tenant should not have SSH")
	}
	if _, ok := rec.shells["bob"]; ok {
		t.Fatal("shell should not be changed when SSH is off")
	}
	if _, ok := rec.passwords["bob"]; ok {
		t.Fatal("password should not be set when SSH is off")
	}
}

func TestSetTenantSSHTogglesAccess(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	ac := AuditContext{Actor: "tester"}

	tenant, initial, err := svc.CreateTenant(ctx, CreateTenantInput{
		Username: "carol", SSHEnabled: boolPtr(false),
	}, ac)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	enabled, password, err := svc.SetTenantSSH(ctx, tenant.ID, true, ac)
	if err != nil {
		t.Fatalf("enable: %v", err)
	}
	if !enabled.SSHEnabled || password == "" || password == initial {
		t.Fatalf("enable = %+v password %q", enabled, password)
	}
	if got := rec.shells["carol"]; got != svc.Cfg.SSH.Shell {
		t.Fatalf("shell after enable = %q", got)
	}
	if got := rec.passwords["carol"]; got != password {
		t.Fatalf("linux password after enable = %q want %q", got, password)
	}

	disabled, password, err := svc.SetTenantSSH(ctx, tenant.ID, false, ac)
	if err != nil {
		t.Fatalf("disable: %v", err)
	}
	if disabled.SSHEnabled || password != "" {
		t.Fatalf("disable = %+v password %q", disabled, password)
	}
	if got := rec.shells["carol"]; got != svc.Cfg.System.UserShell {
		t.Fatalf("shell after disable = %q want %q", got, svc.Cfg.System.UserShell)
	}
	if !rec.locked["carol"] {
		t.Fatal("password should be locked after disable")
	}

	_, again, err := svc.SetTenantSSH(ctx, tenant.ID, true, ac)
	if err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	if again == password || again == initial {
		t.Fatal("re-enabling should generate a fresh password")
	}
}

func TestSetTenantSSHRejectedWhenPlatformDisablesIt(t *testing.T) {
	svc, _ := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{
		Username: "dave", SSHEnabled: boolPtr(false),
	}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	svc.Cfg.SSH.Enabled = false
	if _, _, err := svc.SetTenantSSH(ctx, tenant.ID, true, AuditContext{}); err == nil {
		t.Fatal("enabling SSH must fail when the platform disables it")
	}
}

func TestSetTenantSSHOnTrashedTenantFails(t *testing.T) {
	svc, _ := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "erin"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.DeleteTenant(ctx, tenant.ID, "erin", AuditContext{}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, _, err := svc.SetTenantSSH(ctx, tenant.ID, false, AuditContext{}); err == nil {
		t.Fatal("changing SSH on a trashed tenant should fail")
	}
}

func TestSetTenantSSHPutsShellBackWhenPasswordFails(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{
		Username: "frank", SSHEnabled: boolPtr(false),
	}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	rec.passwordErr = errors.New("chpasswd: boom")
	if _, _, err := svc.SetTenantSSH(ctx, tenant.ID, true, AuditContext{}); err == nil {
		t.Fatal("enable should fail when the password cannot be set")
	}
	if got := rec.shells["frank"]; got != svc.Cfg.System.UserShell {
		t.Fatalf("shell after failure = %q want %q", got, svc.Cfg.System.UserShell)
	}
}

func TestResetPasswordUpdatesLinuxPassword(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "grace"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_, password, err := svc.ResetPassword(ctx, tenant.ID, AuditContext{})
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if got := rec.passwords["grace"]; got != password {
		t.Fatalf("linux password after reset = %q want %q", got, password)
	}
}

func TestRestoreTenantWithSSHRegeneratesPassword(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "heidi"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.DeleteTenant(ctx, tenant.ID, "heidi", AuditContext{}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	restored, password, err := svc.RestoreTenant(ctx, tenant.ID, AuditContext{})
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !restored.SSHEnabled || password == "" {
		t.Fatalf("restore = %+v password %q", restored, password)
	}
	if got := rec.passwords["heidi"]; got != password {
		t.Fatalf("linux password after restore = %q want %q", got, password)
	}
}

func TestSSHStatusUsesConfiguredPort(t *testing.T) {
	svc, rec := newSSHTestService(t)
	rec.status.Port = 2222
	svc.Cfg.SSH.Port = 2200
	st, err := svc.SSHStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Port != 2200 {
		t.Fatalf("port = %d want 2200", st.Port)
	}
}

func TestSSHStatusPropagatesProbeError(t *testing.T) {
	svc, rec := newSSHTestService(t)
	rec.statusErr = errors.New("probe failed")
	if _, err := svc.SSHStatus(context.Background()); err == nil {
		t.Fatal("probe error should be returned")
	}
}

func TestTenantSSHEnabledDefaultsFromSettings(t *testing.T) {
	svc, _ := newSSHTestService(t)
	ctx := context.Background()
	svc.Cfg.SSH.Enabled = false
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "ivan"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if tenant.SSHEnabled {
		t.Fatal("global switch off should force SSH off")
	}
	if tenant.Status != domain.StatusRunning {
		t.Fatalf("status = %s", tenant.Status)
	}
}

func TestCreateTenantFailsWhenSSHPasswordCannotBeSet(t *testing.T) {
	svc, rec := newSSHTestService(t)
	rec.passwordErr = errors.New("chpasswd: boom")
	_, _, err := svc.CreateTenant(context.Background(), CreateTenantInput{Username: "judy"}, AuditContext{})
	if err == nil || !strings.Contains(err.Error(), "设置 SSH 密码失败") {
		t.Fatalf("create error = %v", err)
	}
}

func TestDisableSSHFailureKeepsTenantEnabled(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "kate"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	rec.shellErr = errors.New("usermod: boom")
	if _, _, err := svc.SetTenantSSH(ctx, tenant.ID, false, AuditContext{}); err == nil {
		t.Fatal("disable should fail when the shell cannot be changed")
	}
	rec.shellErr = nil
	rec.lockErr = errors.New("passwd: boom")
	if _, _, err := svc.SetTenantSSH(ctx, tenant.ID, false, AuditContext{}); err == nil {
		t.Fatal("disable should fail when the password cannot be locked")
	}
	fresh, err := svc.GetTenant(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !fresh.SSHEnabled {
		t.Fatal("tenant should still report SSH enabled after a failed disable")
	}
}

func TestEnableSSHRestartFailureMarksTenantError(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{
		Username: "laura", SSHEnabled: boolPtr(false),
	}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	rec.restartErr = errors.New("systemctl: boom")
	updated, password, err := svc.SetTenantSSH(ctx, tenant.ID, true, AuditContext{})
	if err == nil {
		t.Fatal("enable should report the restart failure")
	}
	if password == "" || updated.Status != domain.StatusError {
		t.Fatalf("enable = %+v password %q", updated, password)
	}
}

func TestResetPasswordFailsWhenSSHPasswordCannotBeSet(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "mallory"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	rec.passwordErr = errors.New("chpasswd: boom")
	if _, _, err := svc.ResetPassword(ctx, tenant.ID, AuditContext{}); err == nil {
		t.Fatal("reset should fail when the Linux password cannot be set")
	}
}

func TestRepairTenantRestoresSSHShellAndPassword(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "nina"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := os.Remove(svc.tenantConfigPath(tenant)); err != nil {
		t.Fatal(err)
	}
	repaired, password, err := svc.RepairTenant(ctx, tenant.ID, AuditContext{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if !repaired.SSHEnabled || password == "" {
		t.Fatalf("repair = %+v password %q", repaired, password)
	}
	if got := rec.shells["nina"]; got != svc.Cfg.SSH.Shell {
		t.Fatalf("shell after repair = %q", got)
	}
	if got := rec.passwords["nina"]; got != password {
		t.Fatalf("linux password after repair = %q want %q", got, password)
	}
}

func TestRepairTenantKeepsExistingSSHPassword(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "peter"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	repaired, password, err := svc.RepairTenant(ctx, tenant.ID, AuditContext{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if !repaired.SSHEnabled || password != "" {
		t.Fatalf("repair = %+v password %q", repaired, password)
	}
	if got := rec.shells["peter"]; got != svc.Cfg.SSH.Shell {
		t.Fatalf("shell after repair = %q", got)
	}
}

func TestRepairTenantWithoutSSHLeavesShellAlone(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{
		Username: "quinn", SSHEnabled: boolPtr(false),
	}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := os.Remove(svc.tenantConfigPath(tenant)); err != nil {
		t.Fatal(err)
	}
	repaired, password, err := svc.RepairTenant(ctx, tenant.ID, AuditContext{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if repaired.SSHEnabled || password == "" {
		t.Fatalf("repair = %+v password %q", repaired, password)
	}
	if _, ok := rec.shells["quinn"]; ok {
		t.Fatal("repair must not touch the shell when SSH is off")
	}
}

func TestRestoreTenantFailsWhenSSHSetupFails(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "olivia"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.DeleteTenant(ctx, tenant.ID, "olivia", AuditContext{}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	rec.shellErr = errors.New("usermod: boom")
	if _, _, err := svc.RestoreTenant(ctx, tenant.ID, AuditContext{}); err == nil {
		t.Fatal("restore should fail when SSH setup fails")
	}
}

// TestSetTenantSSHRefusesRoot: root owns the machine, so the platform must not
// touch its shell. Enabling would hand out a root SSH login; disabling would
// rewrite root's shell and lock its password. Both directions are refused, and
// nothing is changed on the account.
func TestSetTenantSSHRefusesRoot(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	if err := rec.CreateUser(ctx, "root", 0); err != nil {
		t.Fatal(err)
	}
	tenant := &domain.Tenant{
		Username: "root", DisplayName: "root", UID: 1, GID: 1, Port: svc.Cfg.Clawbench.PortStart,
		Status: domain.StatusRunning, UnitName: svc.Cfg.UnitName("root"),
	}
	if err := svc.Store.CreateTenant(tenant); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{true, false} {
		if _, _, sshErr := svc.SetTenantSSH(ctx, tenant.ID, enabled, AuditContext{Actor: "tester"}); sshErr == nil {
			t.Fatalf("changing root SSH to %v must be refused", enabled)
		}
	}
	if got, ok := rec.shells["root"]; ok {
		t.Fatalf("root shell was changed to %q", got)
	}
	if _, ok := rec.passwords["root"]; ok {
		t.Fatal("root password was changed")
	}
	if rec.locked["root"] {
		t.Fatal("root password was locked")
	}
}

// TestSetTenantSSHRejectsHalfBuiltTenant covers the window where a tenant row
// exists but the account is still being created (or torn down). Changing SSH
// then would race useradd/usermod, so the call has to be refused.
func TestSetTenantSSHRejectsHalfBuiltTenant(t *testing.T) {
	svc, _ := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "frank"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	for _, status := range []string{domain.StatusCreating, domain.StatusDeleting} {
		tenant.Status = status
		if err := svc.Store.UpdateTenant(tenant); err != nil {
			t.Fatal(err)
		}
		if _, _, sshErr := svc.SetTenantSSH(ctx, tenant.ID, false, AuditContext{}); sshErr == nil {
			t.Fatalf("changing SSH while %s must be refused", status)
		}
	}
}

// TestSetTenantSudoDropsUnitGuard: the switch does one thing — it drops
// NoNewPrivileges=true from the instance's unit so an account that already has
// sudo rights can use them. Nothing is granted on the machine itself.
func TestSetTenantSudoDropsUnitGuard(t *testing.T) {
	svc, _ := newSSHTestService(t)
	ctx := context.Background()
	ac := AuditContext{Actor: "tester"}
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "sudook"}, ac)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	unitPath := svc.Cfg.UnitPath("sudook")
	before, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(before), "NoNewPrivileges=true") {
		t.Fatalf("unit must keep NoNewPrivileges by default:\n%s", before)
	}

	allowed, err := svc.SetTenantSudo(ctx, tenant.ID, true, ac)
	if err != nil {
		t.Fatalf("allow: %v", err)
	}
	if !allowed.SudoEnabled {
		t.Fatalf("tenant = %+v", allowed)
	}
	after, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after), "NoNewPrivileges") {
		t.Fatalf("unit must drop NoNewPrivileges while escalation is allowed:\n%s", after)
	}
	stored, err := svc.GetTenant(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.SudoEnabled {
		t.Fatal("sudo_enabled was not persisted")
	}

	blocked, err := svc.SetTenantSudo(ctx, tenant.ID, false, ac)
	if err != nil {
		t.Fatalf("block: %v", err)
	}
	if blocked.SudoEnabled {
		t.Fatalf("tenant = %+v", blocked)
	}
	restored, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(restored), "NoNewPrivileges=true") {
		t.Fatalf("unit must restore NoNewPrivileges:\n%s", restored)
	}
	// Setting the same value again is a no-op, not an error.
	if again, err := svc.SetTenantSudo(ctx, tenant.ID, false, ac); err != nil || again.SudoEnabled {
		t.Fatalf("second block = %+v %v", again, err)
	}
}

// TestSetTenantSudoWorksWithoutSSH: escalation is about the sudo group, not
// about SSH, so the switch must not depend on the shell being open.
func TestSetTenantSudoWorksWithoutSSH(t *testing.T) {
	svc, _ := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{
		Username: "sudonossh", SSHEnabled: boolPtr(false),
	}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	allowed, err := svc.SetTenantSudo(ctx, tenant.ID, true, AuditContext{Actor: "tester"})
	if err != nil {
		t.Fatalf("allow without SSH: %v", err)
	}
	if !allowed.SudoEnabled {
		t.Fatalf("tenant = %+v", allowed)
	}
}

// TestSetTenantSudoRefusesRoot: root already is root and its unit is not the
// platform's to loosen.
func TestSetTenantSudoRefusesRoot(t *testing.T) {
	svc, _ := newSSHTestService(t)
	tenant := &domain.Tenant{
		Username: "root", DisplayName: "root", Port: svc.Cfg.Clawbench.PortStart,
		Status: domain.StatusRunning, UnitName: svc.Cfg.UnitName("root"),
	}
	if err := svc.Store.CreateTenant(tenant); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetTenantSudo(context.Background(), tenant.ID, true, AuditContext{Actor: "tester"}); err == nil {
		t.Fatal("changing sudo for root must be refused")
	}
}

func TestSetTenantSudoRejectsTrashedTenant(t *testing.T) {
	svc, _ := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "sudotrash"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.DeleteTenant(ctx, tenant.ID, "sudotrash", AuditContext{}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := svc.SetTenantSudo(ctx, tenant.ID, true, AuditContext{}); err == nil {
		t.Fatal("changing sudo on a trashed tenant should fail")
	}
}

func TestSetTenantSudoMissingTenant(t *testing.T) {
	svc, _ := newSSHTestService(t)
	if _, err := svc.SetTenantSudo(context.Background(), 999999, true, AuditContext{}); err == nil {
		t.Fatal("a missing tenant must be reported")
	}
}

// TestSetTenantSudoReportsFailures: when the unit cannot be rewritten the flag
// must not stick, otherwise the page would claim something that is not true.
func TestSetTenantSudoReportsFailures(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "sudofail"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	rec.restartErr = errors.New("systemctl: boom")
	updated, err := svc.SetTenantSudo(ctx, tenant.ID, true, AuditContext{})
	if err == nil {
		t.Fatal("a failed restart must be reported")
	}
	if updated == nil || updated.Status != domain.StatusError {
		t.Fatalf("tenant after failed restart = %+v", updated)
	}
	rec.restartErr = nil

	hooked := hookSystem{writeUnitErr: errors.New("write unit: boom")}
	svc.Sys = hooked.with(svc.Sys)
	if _, err := svc.SetTenantSudo(ctx, tenant.ID, false, AuditContext{}); err == nil {
		t.Fatal("a failed unit rewrite must be reported")
	}
	stored, err := svc.GetTenant(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.SudoEnabled {
		t.Fatal("the flag must stay as it was after a failed rewrite")
	}
}

// TestSetTenantSudoReportsReloadFailure: the unit file is written but systemd
// was not reloaded, so the flag must not stick and the caller has to know.
func TestSetTenantSudoReportsReloadFailure(t *testing.T) {
	svc, _ := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "sudoreload"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	hooked := hookSystem{reloadErr: errors.New("daemon-reload: boom")}
	svc.Sys = hooked.with(svc.Sys)
	if _, err := svc.SetTenantSudo(ctx, tenant.ID, true, AuditContext{}); err == nil || !strings.Contains(err.Error(), "systemd 重载失败") {
		t.Fatalf("reload failure = %v", err)
	}
	stored, err := svc.GetTenant(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.SudoEnabled {
		t.Fatal("the flag must stay off when the reload failed")
	}
}

// TestSetTenantSudoReportsStoreFailure: the unit is already rewritten, so the
// record failure has to surface instead of being swallowed.
func TestSetTenantSudoReportsStoreFailure(t *testing.T) {
	svc, _ := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "sudostore"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := svc.Store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetTenantSudo(ctx, tenant.ID, true, AuditContext{}); err == nil {
		t.Fatal("a closed store must fail the save")
	}
}

// TestSetTenantSudoHealthCheckFailure: the instance did not answer after the
// restart, so the tenant is marked as errored rather than left looking healthy.
func TestSetTenantSudoHealthCheckFailure(t *testing.T) {
	svc, _ := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "sudohealth"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	hooked := hookSystem{silentRestart: true}
	svc.Sys = hooked.with(svc.Sys)
	updated, err := svc.SetTenantSudo(ctx, tenant.ID, true, AuditContext{})
	if err == nil || !strings.Contains(err.Error(), "健康检查失败") {
		t.Fatalf("health failure = %v", err)
	}
	if updated == nil || updated.Status != domain.StatusError {
		t.Fatalf("tenant after failed health check = %+v", updated)
	}
	stored, err := svc.GetTenant(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.SudoEnabled {
		t.Fatal("the flag must be persisted once the unit no longer blocks escalation")
	}
}

func TestSetTenantSudoRejectsHalfBuiltTenant(t *testing.T) {
	svc, _ := newSSHTestService(t)
	ctx := context.Background()
	tenant := &domain.Tenant{
		Username: "sudobuilding", Port: svc.Cfg.Clawbench.PortStart,
		Status: domain.StatusCreating, UnitName: svc.Cfg.UnitName("sudobuilding"),
	}
	if err := svc.Store.CreateTenant(tenant); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{domain.StatusCreating, domain.StatusDeleting} {
		tenant.Status = status
		if _, sudoErr := svc.SetTenantSudo(ctx, tenant.ID, true, AuditContext{}); sudoErr == nil {
			t.Fatalf("changing sudo while %s must be refused", status)
		}
	}
}

func TestSetTenantSudoReloadFailureRestoresUnitFile(t *testing.T) {
	svc, _ := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{Username: "sudoreloadfile"}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	unitPath := svc.Cfg.UnitPath("sudoreloadfile")
	hooked := hookSystem{reloadErr: errors.New("daemon-reload: boom")}
	svc.Sys = hooked.with(svc.Sys)
	if _, err := svc.SetTenantSudo(ctx, tenant.ID, true, AuditContext{}); err == nil {
		t.Fatal("reload failure must be reported")
	}
	unit, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unit), "NoNewPrivileges=true") {
		t.Fatalf("unit file must be restored after reload failure:\n%s", unit)
	}
	stored, err := svc.GetTenant(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.SudoEnabled {
		t.Fatal("sudo_enabled must stay off after reload failure")
	}
}

func TestSetTenantSSHPersistsFlagBeforeRestartFailure(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	tenant, _, err := svc.CreateTenant(ctx, CreateTenantInput{
		Username: "sshpersist", SSHEnabled: boolPtr(false),
	}, AuditContext{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	rec.restartErr = errors.New("systemctl: boom")
	if _, _, sshErr := svc.SetTenantSSH(ctx, tenant.ID, true, AuditContext{}); sshErr == nil {
		t.Fatal("restart failure must be reported")
	}
	stored, err := svc.GetTenant(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.SSHEnabled {
		t.Fatal("ssh_enabled must be persisted even when the restart fails")
	}
}

func TestResetPasswordAndRepairNeverTouchRootSSH(t *testing.T) {
	svc, rec := newSSHTestService(t)
	ctx := context.Background()
	if err := rec.CreateUser(ctx, "root", 0); err != nil {
		t.Fatal(err)
	}
	tenant := &domain.Tenant{
		Username: "root", DisplayName: "root", Port: svc.Cfg.Clawbench.PortStart,
		Status: domain.StatusRunning, UnitName: svc.Cfg.UnitName("root"),
		SSHEnabled: true,
		HomeDir:    svc.Cfg.TenantHome("root"), DataDir: svc.Cfg.TenantDataDir("root"),
	}
	if err := svc.Store.CreateTenant(tenant); err != nil {
		t.Fatal(err)
	}
	if err := rec.WriteUnit(ctx, tenant.UnitName, svc.unitContent(tenant)); err != nil {
		t.Fatal(err)
	}
	if _, _, resetErr := svc.ResetPassword(ctx, tenant.ID, AuditContext{Actor: "tester"}); resetErr != nil {
		t.Fatalf("reset password: %v", resetErr)
	}
	if _, ok := rec.passwords["root"]; ok {
		t.Fatal("reset password must not touch root's password")
	}
	if got, ok := rec.shells["root"]; ok {
		t.Fatalf("reset password must not touch root's shell: %q", got)
	}
	stored, err := svc.GetTenant(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.SSHEnabled {
		t.Fatal("reset password must clear ssh_enabled on a protected tenant")
	}
	// Put a stale flag back and check repair too.
	stored.SSHEnabled = true
	if err := svc.Store.UpdateTenant(stored); err != nil {
		t.Fatal(err)
	}
	if _, _, repairErr := svc.RepairTenant(ctx, tenant.ID, AuditContext{Actor: "tester"}); repairErr != nil {
		t.Fatalf("repair: %v", repairErr)
	}
	if _, ok := rec.passwords["root"]; ok {
		t.Fatal("repair must not touch root's password")
	}
	if got, ok := rec.shells["root"]; ok {
		t.Fatalf("repair must not touch root's shell: %q", got)
	}
	stored, err = svc.GetTenant(tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.SSHEnabled {
		t.Fatal("repair must clear ssh_enabled on a protected tenant")
	}
}
