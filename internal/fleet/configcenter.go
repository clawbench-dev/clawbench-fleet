package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"clawbench-fleet/internal/domain"

	"golang.org/x/sys/unix"
)

// ConfigCenterURL is the address written into managed instances' startup
// arguments. The per-platform override wins; otherwise a platform that hosts
// the config center points instances at itself.
func (s *Service) ConfigCenterURL() string {
	st := s.Settings()
	if u := trimSpace(st.TenantConfigCenterURL); u != "" {
		return u
	}
	if st.HostConfigCenter {
		return trimSpace(st.ConfigCenterPublicURL)
	}
	return ""
}

func trimSpace(v string) string {
	start, end := 0, len(v)
	for start < end && (v[start] == ' ' || v[start] == '\t' || v[start] == '\n' || v[start] == '\r') {
		start++
	}
	for end > start && (v[end-1] == ' ' || v[end-1] == '\t' || v[end-1] == '\n' || v[end-1] == '\r') {
		end--
	}
	return v[start:end]
}

func (s *Service) configCenterArg() string {
	u := s.ConfigCenterURL()
	if u == "" {
		return ""
	}
	return " --config-center " + systemdQuoteArg(u)
}

// systemdQuoteArg escapes a value for an ExecStart argument. systemd expands
// %-specifiers and $VARIABLES even inside double quotes, so both are doubled;
// whitespace and shell-ish characters get the argument quoted.
func systemdQuoteArg(v string) string {
	var b strings.Builder
	needsQuote := false
	for _, r := range v {
		switch r {
		case '%':
			b.WriteString("%%")
		case '$':
			b.WriteString("$$")
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
			needsQuote = true
		case ' ', '\t', '\'', ';', '&', '|':
			b.WriteRune(r)
			needsQuote = true
		default:
			b.WriteRune(r)
		}
	}
	if !needsQuote {
		return b.String()
	}
	return `"` + b.String() + `"`
}

// lockTenantConfig takes the cross-process config.yaml lock shared with
// Clawbench. The lock file must be writable by the tenant account because the
// instance also takes this lock.
func (s *Service) lockTenantConfig(t *domain.Tenant) (func(), error) {
	dir := filepath.Dir(s.tenantConfigPath(t))
	// The directory chain is tenant-writable, so the lock file path is
	// attacker controlled. Resolve the whole directory with RESOLVE_NO_SYMLINKS
	// (rejecting symlinks in any component, not just the final one), then open
	// the lock file relative to that directory fd with O_NOFOLLOW. Ownership and
	// mode changes go through the fd, never the path.
	dirFD, err := unix.Openat2(unix.AT_FDCWD, dir, &unix.OpenHow{
		Flags:   uint64(unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC),
		Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, fmt.Errorf("open config directory: %w", err)
	}
	defer func() { _ = unix.Close(dirFD) }()
	fd, err := unix.Openat(dirFD, ".config.lock", unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), filepath.Join(dir, ".config.lock"))
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.New("config lock is not a regular file")
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink != 1 {
		_ = f.Close()
		return nil, errors.New("config lock has unexpected hard links")
	}
	if s.Sys.Mode() == "systemd" && t.UID > 0 {
		if err := f.Chown(t.UID, t.GID); err != nil && os.Geteuid() == 0 {
			_ = f.Close()
			return nil, err
		}
		if err := f.Chmod(0o600); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// MergeHostedMarkets merges the platform's own hosted market sources into an
// enterprise config object. It replaces the old direct injection into every
// tenant's config.yaml: now the config center serves the same sources to all
// pulling instances.
func (s *Service) MergeHostedMarkets(cfg map[string]any) {
	s.applyMarketSourcesWithURLs(cfg, s.HostedMarketSourceURLs())
}

// ApplyConfigCenterUnitsAsync rewrites the systemd unit (and restarts running
// instances) for every managed tenant so a changed config-center address takes
// effect.
func (s *Service) ApplyConfigCenterUnitsAsync(ctx context.Context, ac AuditContext) (*domain.Job, error) {
	targets, err := s.configTargets()
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, nil
	}
	job, err := s.Store.CreateJob("configcenter", "{}", len(targets))
	if err != nil {
		return nil, err
	}
	itemIDs := make([]int64, 0, len(targets))
	for _, t := range targets {
		itemID, addErr := s.Store.AddJobItem(job.ID, t.ID, t.Username)
		if addErr != nil {
			// Do not leave a job with missing items stuck as running forever.
			_ = s.Store.FinishJob(job.ID, domain.JobFailed, `{"error":"add job item failed"}`)
			return nil, addErr
		}
		itemIDs = append(itemIDs, itemID)
	}
	go s.runApplyConfigCenter(context.WithoutCancel(ctx), job.ID, targets, itemIDs, ac)
	return job, nil
}

func (s *Service) runApplyConfigCenter(ctx context.Context, jobID int64, targets []domain.Tenant, itemIDs []int64, ac AuditContext) {
	_ = s.Store.MarkJobRunning(jobID)
	var mu sync.Mutex
	done, failed := 0, 0
	sem := make(chan struct{}, configWorkers)
	var wg sync.WaitGroup
	for i := range targets {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			_ = s.Store.UpdateJobItem(itemIDs[i], domain.JobRunning, "")
			err := s.applyConfigCenterUnit(ctx, targets[i], ac)
			status, errText := domain.JobSucceeded, ""
			if err != nil {
				status, errText = domain.JobFailed, err.Error()
			}
			_ = s.Store.UpdateJobItem(itemIDs[i], status, errText)
			mu.Lock()
			done++
			if err != nil {
				failed++
			}
			_ = s.Store.UpdateJobProgress(jobID, done, failed)
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	result, _ := json.Marshal(map[string]any{fieldDone: done, statusFailed: failed})
	final := domain.JobSucceeded
	if failed == done {
		final = domain.JobFailed
	} else if failed > 0 {
		final = domain.JobPartial
	}
	_ = s.Store.FinishJob(jobID, final, string(result))
}

func (s *Service) applyConfigCenterUnit(ctx context.Context, t domain.Tenant, ac AuditContext) error {
	// The job started from a snapshot of the tenant list; by the time this
	// worker runs, the tenant may have been moved, reset or deleted.
	fresh, err := s.Store.GetTenant(t.ID)
	if err != nil {
		return err
	}
	t = *fresh
	if t.Status == domain.StatusCreating || t.Status == domain.StatusDeleting || t.Status == domain.StatusTrashed {
		return errors.New("实例状态已经变化（正在创建、删除或已进回收站），已跳过")
	}
	unlock := s.lockTenant(t.Username)
	defer unlock()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()
	if err := s.writeUnit(ctx, &t); err != nil {
		return err
	}
	if err := s.reloadUnits(ctx); err != nil {
		return err
	}
	if t.Status == domain.StatusRunning {
		if err := s.restartAfterUpdate(ctx, &t, ac); err != nil {
			return err
		}
	}
	s.Audit(ac, "configcenter.unit", &t, map[string]any{"url": s.ConfigCenterURL()}, nil)
	return nil
}
