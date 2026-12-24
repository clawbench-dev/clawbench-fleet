package fleet

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/store"
)

// ErrAccountNeedsConfirm is returned when the Linux account a tenant is being
// moved to already exists and the caller has not confirmed reusing it. Reusing
// an account that already has Clawbench data takes that data over, so the
// operator has to say yes explicitly.
var ErrAccountNeedsConfirm = errors.New("目标用户已经存在")

// AccountSwitchPreview describes what moving a tenant to another Linux account
// would do. It changes nothing; the detail page shows it while the operator
// types a name, so the confirmation says whether the account is created,
// reused, or reused with data of its own.
type AccountSwitchPreview struct {
	Username    string `json:"username"`
	Valid       bool   `json:"valid"`
	Error       string `json:"error,omitempty"`
	UserExists  bool   `json:"user_exists"`
	HomeDir     string `json:"home_dir"`
	DataDir     string `json:"data_dir"`
	HasData     bool   `json:"has_data"`
	DataBytes   int64  `json:"data_bytes"`
	ListeningOn []int  `json:"listening_on"`
}

// ChangeAccountInput is what the "更换所属用户" dialog sends. ConfirmExisting
// has to be true once the target account exists, otherwise the change is
// refused with ErrAccountNeedsConfirm.
type ChangeAccountInput struct {
	Username        string `json:"username"`
	ConfirmExisting bool   `json:"confirm_existing"`
}

// PreviewTenantAccount reports what ChangeTenantAccount would do for username
// without touching anything.
func (s *Service) PreviewTenantAccount(ctx context.Context, id int64, username string) (*AccountSwitchPreview, error) {
	t, getErr := s.tenantByID(id)
	if getErr != nil {
		return nil, getErr
	}
	name := strings.TrimSpace(username)
	out := &AccountSwitchPreview{Username: name, ListeningOn: []int{}}
	if problem := s.accountTargetProblem(t, name); problem != "" {
		out.Error = problem
		return out, nil
	}
	out.Valid = true
	out.HomeDir = s.accountHomeDir(ctx, name)
	out.DataDir = filepath.Join(out.HomeDir, ".clawbench")
	exists, err := s.Sys.UserExists(ctx, name)
	if err != nil {
		out.Valid = false
		out.Error = err.Error()
		return out, nil //nolint:nilerr // the preview carries the backend problem as a field, not as a failed request
	}
	out.UserExists = exists
	if out.HasData = dirExists(out.DataDir); out.HasData {
		if size, sizeErr := s.Sys.DiskUsage(ctx, out.DataDir); sizeErr == nil {
			out.DataBytes = size
		}
	}
	out.ListeningOn = s.accountListeningPorts(ctx, name)
	return out, nil
}

// accountTargetProblem returns why username cannot be the Linux account of t,
// or "" when it can. It never changes anything.
func (s *Service) accountTargetProblem(t *domain.Tenant, name string) string {
	if domain.ProtectedUsername(name) {
		return "root 是系统账号，不能把租户改到它下面"
	}
	if domain.ProtectedUsername(t.Username) {
		return "root 是系统账号，不能更换所属用户"
	}
	if err := ValidateUsername(name); err != nil {
		return err.Error()
	}
	switch t.Status {
	case domain.StatusCreating, domain.StatusDeleting:
		return "实例正在创建或删除，请稍后再改所属用户"
	case domain.StatusTrashed:
		return "回收站里的租户不能改所属用户，请先恢复"
	}
	if name == t.Username {
		return fmt.Sprintf("这个租户已经挂在 %s 下面了", name)
	}
	other, err := s.Store.GetTenantByUsername(name)
	switch {
	case err == nil && other.ID != t.ID:
		return fmt.Sprintf("登录名 %s 已经被另一个租户占用，请换一个", name)
	case err != nil && !errors.Is(err, store.ErrNotFound):
		return err.Error()
	}
	return ""
}

// accountHomeDir returns the home directory of username. An existing account
// keeps whatever the system says (an adopted tenant may live outside the
// configured home root); a new one gets the platform's usual location.
func (s *Service) accountHomeDir(ctx context.Context, username string) string {
	if users, err := s.Sys.ListUsers(ctx); err == nil {
		for _, u := range users {
			if u.Username == username && u.Home != "" && u.Home != "/" {
				return u.Home
			}
		}
	}
	return s.Cfg.TenantHome(username)
}

// accountListeningPorts lists the TCP ports username is listening on right now.
// An account with something already running is worth a warning: an unmanaged
// instance would end up sharing the tenant's data directory.
func (s *Service) accountListeningPorts(ctx context.Context, username string) []int {
	ports := []int{}
	listeners, err := s.Sys.Listeners(ctx)
	if err != nil {
		return ports
	}
	for _, l := range listeners {
		if l.Username == username && l.Port > 0 {
			ports = append(ports, l.Port)
		}
	}
	sort.Ints(ports)
	return ports
}

// ChangeTenantAccount moves a tenant to another Linux account. The tenant keeps
// its port, quota, settings and password; the login name, UID/GID, home and
// data path and systemd unit follow the new account.
//
// The account is created when it does not exist. When it does exist it is
// reused: if it already has Clawbench data, that data is what the tenant now
// uses (nothing is overwritten or merged, and the tenant's own old data stays
// where it was). The previous account is never deleted.
//
// Everything is undone when a step fails: the record, the moved data, the unit
// and (when this call created it) the account.
func (s *Service) ChangeTenantAccount(ctx context.Context, id int64, in ChangeAccountInput, ac AuditContext) (*domain.Tenant, error) {
	t, getErr := s.tenantByID(id)
	if getErr != nil {
		return nil, getErr
	}
	newName := strings.TrimSpace(in.Username)
	if problem := s.accountTargetProblem(t, newName); problem != "" {
		return nil, errors.New(problem)
	}
	// Both names are locked, always in the same order, so a concurrent create
	// or another switch cannot claim the same login name in between.
	unlock := s.lockAccountSwitch(t.Username, newName)
	defer unlock()
	// The list may have changed while waiting for the locks.
	if problem := s.accountTargetProblem(t, newName); problem != "" {
		return nil, errors.New(problem)
	}
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer s.release()

	exists, err := s.Sys.UserExists(ctx, newName)
	if err != nil {
		return nil, err
	}
	if exists && !in.ConfirmExisting {
		return nil, fmt.Errorf("%w：%s 已经存在，确认会复用它之后才能改", ErrAccountNeedsConfirm, newName)
	}
	uid, gid, created, err := s.resolveAccountTarget(ctx, newName, exists)
	if err != nil {
		return nil, err
	}

	sw := &accountSwitch{svc: s, ctx: ctx, old: *t, created: created}
	sw.wasUp = sw.old.Status == domain.StatusRunning || sw.old.Status == domain.StatusError
	sw.next = sw.old
	sw.next.Username = newName
	sw.next.UID, sw.next.GID = uid, gid
	sw.next.HomeDir = s.accountHomeDir(ctx, newName)
	sw.next.DataDir = filepath.Join(sw.next.HomeDir, ".clawbench")
	sw.next.UnitName = s.Cfg.UnitName(newName)
	// Data already sitting in the target account is used as it is; the data
	// this tenant has now is not moved on top of it.
	tookOverData := dirExists(sw.next.DataDir)

	if err := sw.apply(tookOverData); err != nil {
		return sw.rollback(err)
	}
	s.Audit(ac, "tenant.account", &sw.next, map[string]any{
		"old_username":    sw.old.Username,
		fieldUsername:     newName,
		"account_created": created,
		"took_over_data":  tookOverData,
	}, nil)
	return &sw.next, nil
}

// lockAccountSwitch takes both tenant locks in a fixed order so two switches
// (or a switch and a create) cannot deadlock each other.
func (s *Service) lockAccountSwitch(oldName, newName string) func() {
	first, second := oldName, newName
	if second < first {
		first, second = second, first
	}
	unlockFirst := s.lockTenant(first)
	unlockSecond := s.lockTenant(second)
	return func() {
		unlockSecond()
		unlockFirst()
	}
}

// accountSwitch carries what a switch has done so far, so a failure can undo
// exactly those steps and report the original cause.
type accountSwitch struct {
	svc     *Service
	ctx     context.Context
	old     domain.Tenant
	next    domain.Tenant
	created bool
	moved   bool
	wasUp   bool
}

// apply runs the steps that change the machine. Every step that already
// happened is undone by rollback when a later one fails.
func (sw *accountSwitch) apply(tookOverData bool) error {
	s := sw.svc
	if err := s.detachOldAccount(sw.ctx, &sw.old); err != nil {
		return err
	}
	if err := sw.moveData(tookOverData); err != nil {
		return err
	}
	if err := s.attachNewAccount(sw.ctx, &sw.next, &sw.old, sw.wasUp); err != nil {
		return err
	}
	sw.next.LastError = ""
	return s.Store.UpdateTenant(&sw.next)
}

// moveData moves the tenant's data directory to the new account's home. It is
// skipped when the target account already has data of its own: that data is
// what the tenant now uses, and the old data stays where it was.
func (sw *accountSwitch) moveData(tookOverData bool) error {
	if tookOverData || !dirExists(sw.old.DataDir) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(sw.next.DataDir), 0o700); err != nil {
		return fmt.Errorf("准备新家目录失败：%w", err)
	}
	if err := movePath(sw.old.DataDir, sw.next.DataDir); err != nil {
		return fmt.Errorf("迁移数据目录失败：%w", err)
	}
	sw.moved = true
	return nil
}

// rollback undoes every step that already happened and returns the original
// cause. A failure while undoing is added to the message instead of hiding
// the first error.
func (sw *accountSwitch) rollback(cause error) (*domain.Tenant, error) {
	s := sw.svc
	_ = s.Store.SetTenantAccount(sw.old.ID, sw.old.Username, sw.old.UID, sw.old.GID, sw.old.HomeDir, sw.old.DataDir, sw.old.UnitName)
	_ = s.Sys.RemoveUnit(sw.ctx, sw.next.UnitName)
	if sw.moved {
		if mvErr := movePath(sw.next.DataDir, sw.old.DataDir); mvErr != nil {
			return &sw.old, fmt.Errorf("%w（数据搬回原处失败：%w）", cause, mvErr)
		}
	}
	if sw.created {
		_ = s.Sys.DeleteUser(sw.ctx, sw.next.Username)
	}
	_ = s.writeUnit(sw.ctx, &sw.old)
	_ = s.reloadUnits(sw.ctx)
	if sw.wasUp {
		_ = s.Sys.Enable(sw.ctx, sw.old.UnitName)
		_ = s.Sys.Start(sw.ctx, sw.old.UnitName)
	}
	return &sw.old, cause
}

// resolveAccountTarget returns the ids of the account the tenant is moving to,
// creating the account when it does not exist. created reports whether this
// call made it, which decides whether a rollback removes it.
func (s *Service) resolveAccountTarget(ctx context.Context, name string, exists bool) (uid, gid int, created bool, err error) {
	if exists {
		uid, gid, err = s.Sys.LookupIDs(ctx, name)
		if err != nil {
			return 0, 0, false, fmt.Errorf("读取 %s 的 UID/GID 失败：%w", name, err)
		}
		return uid, gid, false, nil
	}
	uid, err = s.allocateUID(ctx)
	if err != nil {
		return 0, 0, false, err
	}
	if err := s.Sys.CreateUser(ctx, name, uid); err != nil {
		return 0, 0, false, fmt.Errorf("创建 Linux 用户失败：%w", err)
	}
	if actualUID, actualGID, idErr := s.Sys.LookupIDs(ctx, name); idErr == nil {
		uid, gid = actualUID, actualGID
	} else {
		gid = uid
	}
	return uid, gid, true, nil
}

// detachOldAccount stops the instance and ends anything the old account still
// runs, so the data directory is no longer being written to before it moves.
func (s *Service) detachOldAccount(ctx context.Context, old *domain.Tenant) error {
	if old.Status == domain.StatusRunning {
		_ = s.Sys.Disable(ctx, old.UnitName)
		if err := s.Sys.Stop(ctx, old.UnitName); err != nil {
			return fmt.Errorf("停止实例失败：%w", err)
		}
	}
	if err := s.killTenantProcesses(ctx, old); err != nil {
		return fmt.Errorf("结束原账号进程失败：%w", err)
	}
	return nil
}

// attachNewAccount writes the record, config and unit for the new account,
// removes the old unit and brings the instance back up when it was running.
func (s *Service) attachNewAccount(ctx context.Context, next, old *domain.Tenant, wasUp bool) error {
	if err := s.Store.SetTenantAccount(old.ID, next.Username, next.UID, next.GID, next.HomeDir, next.DataDir, next.UnitName); err != nil {
		return err
	}
	// An empty password keeps the existing one: the tenant keeps its login.
	if err := s.writeTenantConfig(next, ""); err != nil {
		return fmt.Errorf("写租户配置失败：%w", err)
	}
	if err := s.writeUnit(ctx, next); err != nil {
		return fmt.Errorf("写 systemd 单元失败：%w", err)
	}
	_ = s.Sys.RemoveUnit(ctx, old.UnitName)
	if err := s.reloadUnits(ctx); err != nil {
		return fmt.Errorf("systemd 重载失败：%w", err)
	}
	if err := s.Sys.Enable(ctx, next.UnitName); err != nil {
		return fmt.Errorf("启用服务失败：%w", err)
	}
	if !wasUp {
		return nil
	}
	// A process the reused account started by hand may hold the tenant's
	// port; stop only that one, the same way adoption does.
	if portListening(next.Port) {
		if err := s.Sys.StopPortOwner(ctx, next.Port, next.Username); err != nil {
			return fmt.Errorf("停掉占用端口的进程失败：%w", err)
		}
	}
	if err := s.Sys.Start(ctx, next.UnitName); err != nil {
		return fmt.Errorf("启动服务失败：%w", err)
	}
	info, healthErr := s.waitHealthy(ctx, next.Port, "", 45*time.Second)
	if healthErr != nil {
		return fmt.Errorf("改到新用户后实例未就绪：%w", healthErr)
	}
	next.Version = info.Version
	next.Status = domain.StatusRunning
	next.LastHealthOK = true
	next.LastHealthAt = time.Now().Format(time.RFC3339)
	return nil
}
