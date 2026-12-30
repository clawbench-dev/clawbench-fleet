package fleet

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"clawbench-fleet/internal/domain"
)

func (s *Service) ListVersions() ([]domain.Version, error) {
	return s.Store.ListVersions()
}

func (s *Service) CurrentVersion() (*domain.Version, error) {
	return s.Store.CurrentVersion()
}

func (s *Service) UploadVersion(ctx context.Context, filename string, r io.Reader, maxBytes int64, ac AuditContext) (*domain.Version, error) {
	if err := os.MkdirAll(s.Cfg.UploadDir(), 0o700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(s.Cfg.UploadDir(), "upload-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	written, err := io.Copy(tmp, io.LimitReader(r, maxBytes+1))
	if err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if closeErr := tmp.Close(); closeErr != nil {
		return nil, closeErr
	}
	if written > maxBytes {
		return nil, fmt.Errorf("升级包超过 %d MB 上限", maxBytes/1024/1024)
	}
	if written == 0 {
		return nil, errors.New("升级包是空文件")
	}
	if chmodErr := os.Chmod(tmpName, 0o755); chmodErr != nil { //nolint:gosec // the uploaded binary must be executable
		return nil, chmodErr
	}
	version, err := s.validateBinary(ctx, tmpName, filename)
	if err != nil {
		return nil, err
	}
	if _, getErr := s.Store.GetVersion(version); getErr == nil {
		return nil, fmt.Errorf("版本 %s 已经存在", version)
	}
	return s.installUploaded(tmpName, version, ac)
}

// installUploaded moves the validated upload into the versions directory and
// records it; the newest installed version becomes "current".
func (s *Service) installUploaded(tmpName, version string, ac AuditContext) (*domain.Version, error) {
	installUploadMu.Lock()
	defer installUploadMu.Unlock()
	if _, getErr := s.Store.GetVersion(version); getErr == nil {
		return nil, fmt.Errorf("版本 %s 已经存在", version)
	}
	destDir := filepath.Join(s.Cfg.VersionsDir(), version)
	if mkdirErr := os.MkdirAll(destDir, 0o755); mkdirErr != nil {
		return nil, mkdirErr
	}
	dest := filepath.Join(destDir, "clawbench")
	if _, statErr := os.Stat(dest); statErr == nil {
		return nil, fmt.Errorf("版本 %s 已经存在", version)
	}
	if renameErr := os.Rename(tmpName, dest); renameErr != nil {
		// Rename across filesystems falls back to a copy.
		if copyErr := copyFile(tmpName, dest, 0o755); copyErr != nil {
			return nil, copyErr
		}
	}
	sum, err := hashFile(dest)
	if err != nil {
		return nil, err
	}
	info, _ := os.Stat(dest)
	v := &domain.Version{
		Version: version, Path: dest, SHA256: sum, SizeBytes: info.Size(),
		UploadedAt: time.Now().Format(time.RFC3339), Status: "installed",
	}
	if err := s.Store.CreateVersion(v); err != nil {
		return nil, err
	}
	if err := s.syncNewestCurrent(); err != nil {
		return nil, err
	}
	if cur, err := s.Store.CurrentVersion(); err == nil && cur.Version == version {
		v.Status = "current"
	}
	s.pruneVersions()
	s.Audit(ac, "upgrade.upload", nil, map[string]any{fieldVersion: version, "sha256": sum}, nil)
	return v, nil
}

func (s *Service) validateBinary(ctx context.Context, path, filename string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, path, "--version")
	out, err := cmd.Output()
	if err == nil {
		line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
		if versionRe.MatchString(line) {
			return line, nil
		}
		if line != "" {
			return "", fmt.Errorf("程序输出了无法识别的版本号：%q", line)
		}
	}
	// In dev mode we accept any executable and use the file name as the
	// version, so the whole upgrade flow can be exercised without a real
	// Clawbench binary.
	if s.Sys.Mode() == modeDev {
		base := filepath.Base(filename)
		if versionRe.MatchString(base) {
			return base, nil
		}
		base = strings.TrimSuffix(base, filepath.Ext(base))
		if base == "" || !versionRe.MatchString(base) {
			base = "dev-" + time.Now().Format("20060102-150405")
		}
		return base, nil
	}
	if err != nil {
		return "", fmt.Errorf("这个文件不能作为 Clawbench 运行：%w", err)
	}
	return "", errors.New("无法从程序里读出 --version")
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// installUploadMu serializes installUploaded so two concurrent uploads of the
// same version cannot overwrite each other's binary before the UNIQUE insert
// fails.
var installUploadMu sync.Mutex

// syncNewestCurrent points the "current" marker (and the shared symlink) at
// the newest installed version. That is what new instances default to; no
// tenant already running is touched.
func (s *Service) syncNewestCurrent() error {
	newest := s.newestInstalledVersion()
	if newest == "" {
		return nil
	}
	if cur, err := s.Store.CurrentVersion(); err == nil && cur.Version == newest {
		return nil
	}
	return s.SetCurrentVersion(newest)
}

// resolveVersionTarget maps a version an instance reported ("v0.143.0") to
// the name of the installed version directory ("0.143.0"). Empty when that
// version is not in the library.
func (s *Service) resolveVersionTarget(reported string) string {
	want := normalizeVersion(reported)
	if want == "" {
		return ""
	}
	if _, err := s.Store.GetVersion(want); err == nil {
		return want
	}
	versions, err := s.Store.ListVersions()
	if err != nil {
		return ""
	}
	for _, v := range versions {
		if normalizeVersion(v.Version) == want {
			return v.Version
		}
	}
	return ""
}

func (s *Service) SetCurrentVersion(version string) error {
	versionSwitchMu.RLock()
	defer versionSwitchMu.RUnlock()
	if _, err := s.Store.GetVersion(version); err != nil {
		return fmt.Errorf("版本 %s 不存在", version)
	}
	if err := s.Store.SetCurrentVersion(version); err != nil {
		return err
	}
	return s.setCurrentSymlink(version)
}

func (s *Service) setCurrentSymlink(version string) error {
	link := s.Cfg.CurrentLink()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}
	tmp := link + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink(filepath.Join("versions", version), tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, link); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// upgradeTenantLocked points one tenant's unit at a version, restarts it and
// waits for the health check to report that version. A failure marks the
// tenant as errored and leaves it on the new version: there is no rollback.
// pilot selects the audit action and the wording (pilot vs single tenant).
func (s *Service) upgradeTenantLocked(ctx context.Context, version string, tenantID int64, pilot bool, ac AuditContext) (*domain.Tenant, error) {
	action, restartFail, healthFail := "upgrade.tenant", "升级重启失败", "升级后版本没有就绪"
	if pilot {
		action, restartFail, healthFail = "upgrade.pilot", "试点重启失败", "试点版本没有就绪"
	}
	if _, err := s.Store.GetVersion(version); err != nil {
		return nil, fmt.Errorf("版本 %s 不存在", version)
	}
	t, getErr := s.tenantByID(tenantID)
	if getErr != nil {
		return nil, getErr
	}
	if msg := upgradeStatusProblem(t.Status, pilot); msg != "" {
		return nil, errors.New(msg)
	}
	unlock := s.lockTenant(t.Username)
	defer unlock()
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer s.release()
	// Re-read the row now that we hold the tenant lock: the upgrade waits for
	// a health check, and edits made while we queued (sudo, SSH, quota) or a
	// delete must not be overwritten by the snapshot taken before the lock.
	if fresh, err := s.Store.GetTenant(t.ID); err == nil {
		t = fresh
	}
	if msg := upgradeStatusProblem(t.Status, pilot); msg != "" {
		return nil, errors.New(msg)
	}

	// Hold the prune read lock from the version check until the unit and the
	// row both point at it, so a concurrent prune cannot delete the build.
	versionSwitchMu.RLock()
	if _, err := s.Store.GetVersion(version); err != nil {
		versionSwitchMu.RUnlock()
		return nil, fmt.Errorf("版本 %s 不存在", version)
	}
	oldTarget := t.VersionTarget
	t.VersionTarget = version
	if err := s.writeUnit(ctx, t); err != nil {
		t.VersionTarget = oldTarget
		versionSwitchMu.RUnlock()
		return nil, fmt.Errorf("重写 systemd 单元失败：%w", err)
	}
	if err := s.reloadUnits(ctx); err != nil {
		t.VersionTarget = oldTarget
		_ = s.writeUnit(ctx, t)
		_ = s.reloadUnits(ctx)
		versionSwitchMu.RUnlock()
		return nil, fmt.Errorf("systemd 重载失败：%w", err)
	}
	if err := s.Store.UpdateTenant(t); err != nil {
		// Put the unit back so the disk and the row keep agreeing.
		t.VersionTarget = oldTarget
		_ = s.writeUnit(ctx, t)
		_ = s.reloadUnits(ctx)
		versionSwitchMu.RUnlock()
		return nil, err
	}
	versionSwitchMu.RUnlock()
	if err := s.Sys.Restart(ctx, t.UnitName); err != nil {
		return t, s.failTenant(t, action, restartFail, err, ac)
	}
	info, err := s.waitHealthy(ctx, t.Port, version, 60*time.Second)
	if err != nil {
		return t, s.failTenant(t, action, healthFail, err, ac)
	}
	t.Status = domain.StatusRunning
	t.Version = info.Version
	t.LastHealthOK = true
	t.LastHealthAt = time.Now().Format(time.RFC3339)
	t.LastError = ""
	_ = s.Store.UpdateTenant(t)
	s.Audit(ac, action, t, map[string]any{fieldVersion: version, "previous": oldTarget}, nil)
	return t, nil
}

// upgradeStatusProblem reports why a tenant cannot be moved to another
// version, or "" when it can. A pilot only runs on a running instance; the
// tenant page also accepts stopped and errored ones, so an instance left
// errored by a failed upgrade can be moved back to an older version by hand.
func upgradeStatusProblem(status string, pilot bool) string {
	if pilot {
		if status != domain.StatusRunning {
			return "试点租户必须处于运行中状态"
		}
		return ""
	}
	switch status {
	case domain.StatusCreating, domain.StatusDeleting, domain.StatusTrashed:
		return "这个实例正在创建、删除或在回收站里，不能升级"
	}
	return ""
}

// Pilot restarts one tenant on a new version. On failure the tenant stays on
// the new version, marked as errored.
func (s *Service) Pilot(ctx context.Context, version string, tenantID int64, ac AuditContext) (*domain.Tenant, error) {
	if err := s.beginUpgrade(); err != nil {
		return nil, err
	}
	defer s.endUpgrade()
	return s.upgradeTenantLocked(ctx, version, tenantID, true, ac)
}

// UpgradeTenant moves a single tenant onto a version from the tenant page.
// An empty version means the newest installed one.
func (s *Service) UpgradeTenant(ctx context.Context, id int64, version string, ac AuditContext) (*domain.Tenant, error) {
	if version == "" {
		version = s.newestInstalledVersion()
		if version == "" {
			return nil, errors.New("还没有安装任何版本")
		}
	}
	if err := s.beginUpgrade(); err != nil {
		return nil, err
	}
	defer s.endUpgrade()
	return s.upgradeTenantLocked(ctx, version, id, false, ac)
}

func (s *Service) ApplyUpgrade(ctx context.Context, version string, ac AuditContext) (*domain.Job, error) {
	if err := s.beginUpgrade(); err != nil {
		return nil, err
	}
	release := true
	defer func() {
		if release {
			s.endUpgrade()
		}
	}()
	job, run, err := s.prepareUpgrade(version, ac)
	if err != nil {
		return nil, err
	}
	go func() { //nolint:gosec // batch upgrade must outlive the request that started it
		defer s.endUpgrade()
		run(context.Background())
	}()
	release = false
	return job, nil
}

// prepareUpgrade creates the batch job for a version and returns the job
// together with the function that runs it. It neither takes nor releases the
// upgrade lock: the manual apply runs the job in the background, while the
// automatic rollout runs it inline, keeping the lock across pilot and batch.
// On failure the job is marked failed so no orphaned pending job is left.
func (s *Service) prepareUpgrade(version string, ac AuditContext) (*domain.Job, func(context.Context), error) {
	if _, err := s.Store.GetVersion(version); err != nil {
		return nil, nil, fmt.Errorf("版本 %s 不存在", version)
	}
	tenants, err := s.Store.ListTenantsByStatus(domain.StatusRunning)
	if err != nil {
		return nil, nil, err
	}
	if len(tenants) == 0 {
		return nil, nil, errors.New("没有正在运行的租户可以升级")
	}
	payload, _ := json.Marshal(map[string]any{fieldVersion: version})
	job, err := s.Store.CreateJob("upgrade", string(payload), len(tenants))
	if err != nil {
		return nil, nil, err
	}
	itemIDs := make([]int64, len(tenants))
	for i, t := range tenants {
		itemIDs[i], _ = s.Store.AddJobItem(job.ID, t.ID, t.Username)
	}
	return job, func(ctx context.Context) {
		s.runUpgrade(ctx, job.ID, version, tenants, itemIDs, ac, "upgrade.apply")
	}, nil
}

func (s *Service) runUpgrade(ctx context.Context, jobID int64, version string, tenants []domain.Tenant, itemIDs []int64, ac AuditContext, auditAction string) {
	_ = s.Store.MarkJobRunning(jobID)
	var mu sync.Mutex
	done, failed := 0, 0

	work := make(chan int)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				t := tenants[i]
				_ = s.Store.UpdateJobItem(itemIDs[i], domain.JobRunning, "")
				err := s.restartForVersion(ctx, t, version)
				mu.Lock()
				done++
				if err != nil {
					failed++
					_ = s.Store.UpdateJobItem(itemIDs[i], domain.JobFailed, err.Error())
				} else {
					_ = s.Store.UpdateJobItem(itemIDs[i], domain.JobSucceeded, "")
				}
				_ = s.Store.UpdateJobProgress(jobID, done, failed)
				mu.Unlock()
			}
		}()
	}
	for i := range tenants {
		work <- i
	}
	close(work)
	wg.Wait()

	if failed > 0 {
		final := domain.JobPartial
		if failed == len(tenants) {
			final = domain.JobFailed
		}
		result, _ := json.Marshal(map[string]any{"upgraded": len(tenants) - failed, "failed": failed, fieldVersion: version})
		_ = s.Store.FinishJob(jobID, final, string(result))
		s.Audit(ac, auditAction, nil, map[string]any{fieldVersion: version, "failed": failed}, errors.New("批量升级有失败项"))
		return
	}
	result, _ := json.Marshal(map[string]any{"upgraded": len(tenants), fieldVersion: version})
	_ = s.Store.FinishJob(jobID, domain.JobSucceeded, string(result))
	s.Audit(ac, auditAction, nil, map[string]any{"version": version, "upgraded": len(tenants)}, nil)
}

// restartForVersion points one tenant's unit at a version, restarts it and
// checks that the instance reports that version. A failure marks the tenant as
// errored and leaves it on the new version; nothing is rolled back.
func (s *Service) restartForVersion(ctx context.Context, t domain.Tenant, version string) error {
	unlock := s.lockTenant(t.Username)
	defer unlock()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()
	// Reload the row so changes made while the batch was running (sudo, SSH,
	// disk quota) are not overwritten by the snapshot taken before it began.
	if fresh, err := s.Store.GetTenant(t.ID); err == nil {
		t = *fresh
	}
	// The tenant may have been deleted or moved to the trash while the batch
	// was queued for it. Skip it instead of rewriting its unit and restarting.
	switch t.Status {
	case domain.StatusCreating, domain.StatusDeleting, domain.StatusTrashed:
		return errors.New("实例状态已变化（正在创建、删除或已进回收站），已跳过")
	}

	versionSwitchMu.RLock()
	if _, err := s.Store.GetVersion(version); err != nil {
		versionSwitchMu.RUnlock()
		return fmt.Errorf("版本 %s 不存在", version)
	}
	oldTarget := t.VersionTarget
	t.VersionTarget = version
	if err := s.writeUnit(ctx, &t); err != nil {
		t.VersionTarget = oldTarget
		versionSwitchMu.RUnlock()
		return s.failTenant(&t, "upgrade.restart", "升级写单元失败", err, AuditContext{Actor: actorSystem})
	}
	if err := s.reloadUnits(ctx); err != nil {
		// Put the old unit back so the disk and the row keep agreeing.
		t.VersionTarget = oldTarget
		_ = s.writeUnit(ctx, &t)
		_ = s.reloadUnits(ctx)
		versionSwitchMu.RUnlock()
		return s.failTenant(&t, "upgrade.restart", "升级重载单元失败", err, AuditContext{Actor: actorSystem})
	}
	if err := s.Store.UpdateTenant(&t); err != nil {
		versionSwitchMu.RUnlock()
		return err
	}
	versionSwitchMu.RUnlock()
	if err := s.Sys.Restart(ctx, t.UnitName); err != nil {
		return s.failTenant(&t, "upgrade.restart", "升级重启失败", err, AuditContext{Actor: actorSystem})
	}
	info, err := s.waitHealthy(ctx, t.Port, version, 60*time.Second)
	if err != nil {
		return s.failTenant(&t, "upgrade.restart", "升级后健康检查失败", err, AuditContext{Actor: actorSystem})
	}
	t.Status = domain.StatusRunning
	t.Version = info.Version
	t.LastHealthOK = true
	t.LastHealthAt = time.Now().Format(time.RFC3339)
	t.LastError = ""
	_ = s.Store.UpdateTenant(&t)
	return nil
}

func (s *Service) Job(id int64) (*domain.Job, error) {
	return s.Store.GetJob(id)
}
