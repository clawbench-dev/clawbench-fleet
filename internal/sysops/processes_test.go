package sysops

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func TestFakeUserProcessesListsRunningUnit(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	if err := f.CreateUser(ctx, "alice", 5000); err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	unit := "clawbench-alice.service"
	content := "[Service]\nUser=alice\nExecStart=/opt/clawbench --port " + strconv.Itoa(port) + "\n"
	if err := f.WriteUnit(ctx, unit, content); err != nil {
		t.Fatal(err)
	}
	if err := f.Start(ctx, unit); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Stop(ctx, unit) }()

	procs, err := f.UserProcesses(ctx, "alice")
	if err != nil || len(procs) != 1 {
		t.Fatalf("processes = %+v %v", procs, err)
	}
	if want := "/opt/clawbench --port " + strconv.Itoa(port); procs[0].Command != want {
		t.Fatalf("command = %q want %q", procs[0].Command, want)
	}
	if procs[0].PID <= 0 {
		t.Fatalf("pid = %d", procs[0].PID)
	}

	// A stopped unit leaves nothing to list, and another account sees nothing.
	if err := f.Stop(ctx, unit); err != nil {
		t.Fatal(err)
	}
	if procs, err := f.UserProcesses(ctx, "alice"); err != nil || len(procs) != 0 {
		t.Fatalf("stopped = %+v %v", procs, err)
	}
	if procs, err := f.UserProcesses(ctx, "bob"); err != nil || len(procs) != 0 {
		t.Fatalf("other account = %+v %v", procs, err)
	}
}

func TestFakeExecLineFallsBackToPort(t *testing.T) {
	if got := fakeExecLine("[Service]\n", 21000); got != "clawbench --port 21000" {
		t.Fatalf("fallback = %q", got)
	}
}

func TestTruncateCommandKeepsWholeCharacters(t *testing.T) {
	long := strings.Repeat("很", maxCommandLen+5)
	got := truncateCommand(long)
	if runes := []rune(got); len(runes) != maxCommandLen+1 || runes[len(runes)-1] != '…' {
		t.Fatalf("truncated length = %d", len([]rune(got)))
	}
	if truncateCommand("short") != "short" {
		t.Fatal("a short command must not change")
	}
}

func TestProcCommandOfMissingPID(t *testing.T) {
	if cmd := procCommand(1 << 30); cmd != "" {
		t.Fatalf("missing pid = %q", cmd)
	}
}

func TestRealUserProcessesFindsTheTestProcess(t *testing.T) {
	if _, err := exec.LookPath("id"); err != nil {
		t.Skip("id command not available")
	}
	out, err := exec.Command("id", "-un").Output()
	if err != nil {
		t.Skip("cannot determine the current account")
	}
	username := strings.TrimSpace(string(out))
	r := NewReal(t.TempDir(), "/usr/sbin/nologin", t.TempDir())
	procs, err := r.UserProcesses(context.Background(), username)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range procs {
		if p.PID != os.Getpid() {
			continue
		}
		found = true
		if p.Command == "" {
			t.Fatalf("pid %d has no command", p.PID)
		}
	}
	if !found {
		t.Fatalf("current process %d not listed among %d processes", os.Getpid(), len(procs))
	}
	if procs, err := r.UserProcesses(context.Background(), "clawbench-no-such-user-xyz"); err != nil || len(procs) != 0 {
		t.Fatalf("missing account = %+v %v", procs, err)
	}
}
