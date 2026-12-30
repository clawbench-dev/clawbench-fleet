package fleet

import (
	"context"
	"errors"
	"fmt"
	"log"

	"clawbench-fleet/internal/domain"
)

// autoUpgradeLastKey remembers the version the automatic rollout last handled,
// whether it succeeded or failed.
//
// It is the only thing that stops the schedule from repeating itself, and it
// has to cover both cases:
//
//   - A failed version stays in the library, so without a record the next run
//     would restart every instance for it again.
//   - A successful version is the newest installed one, so after an operator
//     moves an instance back to an older version by hand the schedule would
//     push it right back.
const autoUpgradeLastKey = "auto_upgrade_last_version"

// AutoUpgradeResult describes one automatic rollout, for the audit log and
// tests.
type AutoUpgradeResult struct {
	// Version is the version that was rolled out.
	Version string
	// PilotTenant is the instance the pilot ran on.
	PilotTenant string
	// JobID is the batch job created after the pilot passed.
	JobID int64
}

// autoApplyNewest rolls out the newest installed version when the fleet is not
// already on it: pilot one instance first, then upgrade the rest through the
// same batch job the upgrade page creates. A failed pilot or batch is reported
// and left as is; there is no rollback.
//
// It returns (nil, nil) when there is nothing to do: no version installed, no
// running instance, or this version was already handled.
func (s *Service) autoApplyNewest(ctx context.Context, ac AuditContext) (*AutoUpgradeResult, error) {
	target := s.newestInstalledVersion()
	if target == "" {
		return nil, nil
	}
	if last, err := s.Store.GetSettingValue(autoUpgradeLastKey); err == nil && last == target {
		return nil, nil
	}
	tenants, err := s.Store.ListTenantsByStatus(domain.StatusRunning)
	if err != nil {
		return nil, err
	}
	if len(tenants) == 0 {
		return nil, nil
	}
	// The fleet counts as upgraded only when every running instance already
	// reports the version.
	if s.allTenantsOn(target, tenants) {
		// The fleet is already there: record it so a later manual move back to
		// an older version is not pushed right back on the next schedule run.
		s.rememberAutoUpgrade(target)
		return nil, nil
	}
	if lockErr := s.beginUpgrade(); lockErr != nil {
		return nil, lockErr
	}
	defer s.endUpgrade()

	return s.autoRollout(ctx, ac, target, tenants)
}

// autoRollout runs pilot then batch under the upgrade lock. A failure is
// reported and the handled version remembered; nothing is rolled back.
func (s *Service) autoRollout(ctx context.Context, ac AuditContext, target string, tenants []domain.Tenant) (*AutoUpgradeResult, error) {
	pilot := tenants[0]
	detail := map[string]any{fieldVersion: target, "pilot_tenant": pilot.Username}
	res := &AutoUpgradeResult{Version: target, PilotTenant: pilot.Username}
	if _, pilotErr := s.upgradeTenantLocked(ctx, target, pilot.ID, true, ac); pilotErr != nil {
		s.rememberAutoUpgrade(target)
		s.Audit(ac, "upgrade.auto", nil, detail, pilotErr)
		return res, fmt.Errorf("自动升级试点失败：%w", pilotErr)
	}
	cause := errors.New("批量升级失败")
	jobID, done, batchErr := s.autoBatch(ctx, ac, target)
	res.JobID = jobID
	if batchErr == nil && done {
		detail["upgraded"] = len(tenants)
		s.Audit(ac, "upgrade.auto", nil, detail, nil)
		return res, nil
	}
	if batchErr != nil {
		cause = batchErr
	}
	s.rememberAutoUpgrade(target)
	s.Audit(ac, "upgrade.auto", nil, detail, cause)
	return res, fmt.Errorf("自动升级 %s 失败：%w", target, cause)
}

func (s *Service) autoBatch(ctx context.Context, ac AuditContext, target string) (int64, bool, error) {
	job, run, err := s.prepareUpgrade(target, ac)
	if err != nil {
		return 0, false, err
	}
	run(ctx)
	finished, _ := s.Store.GetJob(job.ID)
	if finished != nil && finished.Status == domain.JobSucceeded {
		s.rememberAutoUpgrade(target)
		return job.ID, true, nil
	}
	return job.ID, false, nil
}

// rememberAutoUpgrade records the version the rollout just handled, so the next
// scheduled run skips it. A failed write only costs one redundant run.
func (s *Service) rememberAutoUpgrade(version string) {
	if err := s.Store.SetSettingValue(autoUpgradeLastKey, version); err != nil {
		log.Printf("记录自动升级版本失败：%v", err)
	}
}

// runAutoUpgrade is the scheduled wrapper around autoApplyNewest. A no-op is
// silent (same rule as the download check); a failure is logged because the
// audit row alone would not show up anywhere the operator looks.
func (s *Service) runAutoUpgrade(ctx context.Context) {
	res, err := s.autoApplyNewest(ctx, AuditContext{Actor: actorSystem})
	if err != nil {
		log.Printf("自动升级失败：%v", err)
		return
	}
	if res != nil {
		log.Printf("自动升级完成：%s（试点 %s）", res.Version, res.PilotTenant)
	}
}

// allTenantsOn reports whether every tenant already runs the given version.
func (s *Service) allTenantsOn(version string, tenants []domain.Tenant) bool {
	for _, t := range tenants {
		if normalizeVersion(t.Version) != normalizeVersion(version) {
			return false
		}
	}
	return true
}

// newestInstalledVersion is the newest version in the local library.
func (s *Service) newestInstalledVersion() string {
	versions, err := s.Store.ListVersions()
	if err != nil {
		return ""
	}
	newest := ""
	for _, v := range versions {
		if newest == "" || compareVersions(v.Version, newest) > 0 {
			newest = v.Version
		}
	}
	return newest
}
