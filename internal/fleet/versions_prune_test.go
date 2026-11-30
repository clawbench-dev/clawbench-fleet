package fleet

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"clawbench-fleet/internal/domain"
)

// seedVersion puts a fake installed binary on disk and in the store, the same
// shape an upload or npm install leaves behind.
func seedVersion(t *testing.T, svc *Service, version string) {
	t.Helper()
	dir := filepath.Join(svc.Cfg.VersionsDir(), version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "clawbench")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := svc.Store.CreateVersion(&domain.Version{
		Version: version, Path: path, Status: "installed",
	}); err != nil {
		t.Fatal(err)
	}
}

func installedVersions(t *testing.T, svc *Service) map[string]bool {
	t.Helper()
	versions, err := svc.Store.ListVersions()
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]bool, len(versions))
	for _, v := range versions {
		out[v.Version] = true
	}
	return out
}

func TestPruneVersionsKeepsNewestFive(t *testing.T) {
	svc := newService(t)
	for _, v := range []string{"0.1.0", "0.2.0", "0.3.0", "0.4.0", "0.5.0", "0.6.0", "0.7.0"} {
		seedVersion(t, svc, v)
	}
	if err := svc.SetCurrentVersion("0.7.0"); err != nil {
		t.Fatal(err)
	}

	svc.pruneVersions()

	got := installedVersions(t, svc)
	if len(got) != versionLibraryKeep {
		t.Fatalf("versions left = %v, want %d", got, versionLibraryKeep)
	}
	for _, v := range []string{"0.3.0", "0.4.0", "0.5.0", "0.6.0", "0.7.0"} {
		if !got[v] {
			t.Fatalf("version %s was pruned, want it kept: %v", v, got)
		}
	}
	for _, v := range []string{"0.1.0", "0.2.0"} {
		if got[v] {
			t.Fatalf("version %s is still in the store: %v", v, got)
		}
		if _, err := os.Stat(filepath.Join(svc.Cfg.VersionsDir(), v)); !os.IsNotExist(err) {
			t.Fatalf("version %s files still on disk: %v", v, err)
		}
	}
}

// A rollback target and the version the current symlink points at must survive
// even when they are older than the five newest builds.
func TestPruneVersionsKeepsCurrentAndPrevious(t *testing.T) {
	svc := newService(t)
	for _, v := range []string{"0.1.0", "0.2.0", "0.3.0", "0.4.0", "0.5.0", "0.6.0", "0.7.0", "0.8.0"} {
		seedVersion(t, svc, v)
	}
	// Roll back to 0.1.0: it is current, 0.8.0 is the previous version.
	if err := svc.SetCurrentVersion("0.8.0"); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetCurrentVersion("0.1.0"); err != nil {
		t.Fatal(err)
	}

	svc.pruneVersions()

	got := installedVersions(t, svc)
	for _, v := range []string{"0.1.0", "0.8.0"} {
		if !got[v] {
			t.Fatalf("protected version %s was pruned: %v", v, got)
		}
	}
	for _, v := range []string{"0.2.0", "0.3.0"} {
		if got[v] {
			t.Fatalf("old version %s is still in the store: %v", v, got)
		}
	}
	if len(got) != versionLibraryKeep+1 {
		t.Fatalf("versions left = %v, want %d (five newest plus the old current)", got, versionLibraryKeep+1)
	}
}

// The symlink is the real thing systemd starts, so it is protected on its own:
// a stale status column must not let the prune delete the running build.
func TestPruneVersionsKeepsSymlinkTarget(t *testing.T) {
	svc := newService(t)
	for _, v := range []string{"0.1.0", "0.2.0", "0.3.0", "0.4.0", "0.5.0", "0.6.0", "0.7.0"} {
		seedVersion(t, svc, v)
	}
	link := svc.Cfg.CurrentLink()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("versions", "0.1.0"), link); err != nil {
		t.Fatal(err)
	}

	svc.pruneVersions()

	got := installedVersions(t, svc)
	if !got["0.1.0"] {
		t.Fatalf("symlink target was pruned: %v", got)
	}
	if got["0.2.0"] {
		t.Fatalf("old version 0.2.0 is still in the store: %v", got)
	}
}

func TestPruneVersionsDoesNothingUnderLimit(t *testing.T) {
	svc := newService(t)
	for _, v := range []string{"0.1.0", "0.2.0"} {
		seedVersion(t, svc, v)
	}

	svc.pruneVersions()

	if got := installedVersions(t, svc); len(got) != 2 {
		t.Fatalf("versions left = %v, want both", got)
	}
}

// Installing keeps the library bounded without waiting for a restart.
func TestInstallFromNpmPrunesOldVersions(t *testing.T) {
	svc := newService(t)
	for _, v := range []string{"0.1.0", "0.2.0", "0.3.0", "0.4.0", "0.5.0", "0.6.0"} {
		if _, err := svc.InstallFromNpm(context.Background(), v, AuditContext{}); err != nil {
			t.Fatalf("install %s: %v", v, err)
		}
		// Pilot each build, like an operator who upgrades as releases arrive.
		if err := svc.SetCurrentVersion(v); err != nil {
			t.Fatal(err)
		}
	}

	got := installedVersions(t, svc)
	if len(got) != versionLibraryKeep {
		t.Fatalf("versions left = %v, want %d", got, versionLibraryKeep)
	}
	if got["0.1.0"] {
		t.Fatalf("oldest version was not pruned: %v", got)
	}
	if _, err := os.Stat(filepath.Join(svc.Cfg.VersionsDir(), "0.1.0")); !os.IsNotExist(err) {
		t.Fatalf("oldest version files still on disk: %v", err)
	}
}
