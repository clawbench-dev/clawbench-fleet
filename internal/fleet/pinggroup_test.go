package fleet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsurePingGroupRangeWritesProcAndSysctlFile(t *testing.T) {
	dir := t.TempDir()
	procPath := filepath.Join(dir, "ping_group_range")
	if err := os.WriteFile(procPath, []byte("1\t0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sysctlDir := filepath.Join(dir, "sysctl.d")
	if err := os.MkdirAll(sysctlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensurePingGroupRange(procPath, sysctlDir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(procPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != pingGroupRangeVal {
		t.Fatalf("proc value = %q", got)
	}
	conf, err := os.ReadFile(filepath.Join(sysctlDir, pingGroupRangeFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(conf), "net.ipv4.ping_group_range = "+pingGroupRangeVal) {
		t.Fatalf("sysctl file = %q", conf)
	}
}

func TestEnsurePingGroupRangeFailsWhenProcIsNotWritable(t *testing.T) {
	dir := t.TempDir()
	// A missing proc path stands in for a kernel that refuses the write.
	procPath := filepath.Join(dir, "missing", "ping_group_range")
	err := ensurePingGroupRange(procPath, dir)
	if err == nil {
		t.Fatal("expected an error when the proc file cannot be written")
	}
	if !strings.Contains(err.Error(), "ping_group_range") {
		t.Fatalf("error should name the file: %v", err)
	}
	// Nothing may be written to sysctl.d when the live value could not be set.
	if _, statErr := os.Stat(filepath.Join(dir, pingGroupRangeFile)); statErr == nil {
		t.Fatal("sysctl file must not be written after the proc write failed")
	}
}

func TestEnsurePingGroupRangeSkipsDevMode(t *testing.T) {
	svc, _ := newTestService(t)
	if err := svc.EnsurePingGroupRange(); err != nil {
		t.Fatalf("dev mode should skip the host setting: %v", err)
	}
}
