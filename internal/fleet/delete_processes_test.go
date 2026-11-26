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

// procSystem records the kill calls a delete makes, so a test can assert that
// the leftover processes were ended before the account was removed.
type procSystem struct {
	sysops.System
	killed  []string
	killErr error
}

func (p *procSystem) KillUserProcesses(ctx context.Context, username string) error {
	p.killed = append(p.killed, username)
	if p.killErr != nil {
		return p.killErr
	}
	return p.System.KillUserProcesses(ctx, username)
}

func TestTenantProcessesListsWhatTheAccountRuns(t *testing.T) {
	svc := newService(t)
	alice := createRunning(t, svc, "alice")
	procs, err := svc.TenantProcesses(context.Background(), alice.ID)
	if err != nil || len(procs) != 1 {
		t.Fatalf("processes = %+v %v", procs, err)
	}
	if procs[0].Command == "" {
		t.Fatal("the listed process must carry its command line")
	}
	if _, err := svc.TenantProcesses(context.Background(), 999); !errors.Is(err, ErrTenantNotFound) {
		t.Fatalf("missing tenant = %v", err)
	}
}

func TestDeleteTenantForceKillsLeftoverProcesses(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	alice := createRunning(t, svc, "alice")
	sys := &procSystem{System: svc.Sys}
	svc.Sys = sys
	if _, err := svc.DeleteTenant(ctx, alice.ID, "alice", AuditContext{}); err != nil {
		t.Fatal(err)
	}
	if len(sys.killed) != 1 || sys.killed[0] != "alice" {
		t.Fatalf("killed = %v", sys.killed)
	}
}

func TestDeleteTenantStopsWhenProcessesSurvive(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	alice := createRunning(t, svc, "alice")
	sys := &procSystem{System: svc.Sys, killErr: errors.New("进程杀不掉")}
	svc.Sys = sys
	_, err := svc.DeleteTenant(ctx, alice.ID, "alice", AuditContext{})
	if err == nil || !strings.Contains(err.Error(), "强制结束账号进程失败") {
		t.Fatalf("err = %v", err)
	}
	// Nothing was moved or removed: the account and its home are still there.
	fresh, getErr := svc.GetTenant(alice.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if fresh.Status == domain.StatusDeleting || fresh.Status == domain.StatusTrashed {
		t.Fatalf("failed delete left the tenant in %q", fresh.Status)
	}
	if _, statErr := os.Stat(alice.HomeDir); statErr != nil {
		t.Fatalf("home dir gone: %v", statErr)
	}
	if exists, _ := sys.UserExists(ctx, "alice"); !exists {
		t.Fatal("the Linux account must survive a failed kill")
	}
}
