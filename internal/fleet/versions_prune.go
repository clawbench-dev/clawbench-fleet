package fleet

import (
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// versionLibraryKeep is how many of the newest installed versions stay on
// disk. Each version is a full binary, so keeping every download would just
// fill the disk. A version any tenant still points at is never deleted.
const versionLibraryKeep = 5

// versionPruneMu serializes pruning: an upload and a scheduled npm install can
// finish at the same time, and both would otherwise delete the same directory.
var versionPruneMu sync.Mutex

// versionSwitchMu keeps pruneVersions and SetCurrentVersion from running at
// the same time: pruning must never delete a version the symlink is being
// switched to.
var versionSwitchMu sync.RWMutex

// pruneVersions deletes installed versions older than versionLibraryKeep. The
// newest version, whatever the current symlink points at, and every version a
// tenant's unit points at are never deleted, even when they fall outside that
// window.
func (s *Service) pruneVersions() {
	versionSwitchMu.Lock()
	defer versionSwitchMu.Unlock()
	versionPruneMu.Lock()
	defer versionPruneMu.Unlock()

	versions, err := s.Store.ListVersions()
	if err != nil {
		log.Printf("清理旧版本：读取版本列表失败：%v", err)
		return
	}
	if len(versions) <= versionLibraryKeep {
		return
	}
	protected := s.protectedVersions()
	sort.SliceStable(versions, func(i, j int) bool {
		if c := compareVersions(versions[i].Version, versions[j].Version); c != 0 {
			return c > 0
		}
		return versions[i].ID > versions[j].ID
	})
	for i, v := range versions {
		if i < versionLibraryKeep || protected[v.Version] {
			continue
		}
		// Remove the files first: a failed removal keeps the row, so the next
		// prune retries instead of leaving an orphan directory nobody tracks.
		if err := os.RemoveAll(filepath.Join(s.Cfg.VersionsDir(), v.Version)); err != nil {
			log.Printf("清理旧版本 %s：删除文件失败：%v", v.Version, err)
			continue
		}
		if err := s.Store.DeleteVersion(v.Version); err != nil {
			log.Printf("清理旧版本 %s：删除记录失败：%v", v.Version, err)
			continue
		}
		log.Printf("清理旧版本 %s，版本库只保留最近 %d 个", v.Version, versionLibraryKeep)
	}
}

// protectedVersions lists the versions something still depends on: the newest
// installed version, whatever the current symlink points at, and every version
// some tenant's unit points at.
func (s *Service) protectedVersions() map[string]bool {
	out := map[string]bool{}
	if cur, err := s.Store.CurrentVersion(); err == nil {
		out[cur.Version] = true
	}
	if target, err := os.Readlink(s.Cfg.CurrentLink()); err == nil {
		out[filepath.Base(target)] = true
	}
	if targets, err := s.Store.TenantVersionTargets(); err == nil {
		for v := range targets {
			out[v] = true
		}
	}
	return out
}
