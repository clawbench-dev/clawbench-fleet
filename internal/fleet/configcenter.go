package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"clawbench-fleet/internal/domain"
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

func systemdQuoteArg(v string) string {
	needs := false
	for _, r := range v {
		if r == ' ' || r == '\t' || r == '"' || r == '\\' || r == '\'' || r == ';' || r == '&' || r == '|' {
			needs = true
			break
		}
	}
	if !needs {
		return v
	}
	out := `"`
	for _, r := range v {
		if r == '"' || r == '\\' {
			out += `\`
		}
		out += string(r)
	}
	return out + `"`
}

// lockTenantConfig takes the cross-process config.yaml lock shared with
// Clawbench. The lock file must be writable by the tenant account because the
// instance also takes this lock.
func (s *Service) lockTenantConfig(t *domain.Tenant) (func(), error) {
	dir := filepath.Dir(s.tenantConfigPath(t))
	lockPath := filepath.Join(dir, ".config.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if s.Sys.Mode() == "systemd" && t.UID > 0 {
		_ = os.Chown(lockPath, t.UID, t.GID)
		_ = f.Chmod(0o600)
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
	s.applyMarketSources(cfg)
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
		return nil, errors.New("没有需要更新启动参数的实例")
	}
	job, err := s.Store.CreateJob("configcenter", "{}", len(targets))
	if err != nil {
		return nil, err
	}
	itemIDs := make([]int64, 0, len(targets))
	for _, t := range targets {
		itemID, addErr := s.Store.AddJobItem(job.ID, t.ID, t.Username)
		if addErr != nil {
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
