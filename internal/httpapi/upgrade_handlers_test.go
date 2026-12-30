package httpapi

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"clawbench-fleet/internal/sysops"
)

// restartFailSys is an installed (systemd) platform whose automatic restart
// fails after the binary swap. The swap still happened, so the handler must
// answer 202 with the result and a warning instead of an error.
type restartFailSys struct {
	sysops.System
}

func (restartFailSys) Mode() string { return "systemd" }

func (restartFailSys) CheckupVersion(context.Context, string) (string, error) { return "0.9.0", nil }

func (restartFailSys) ReplaceSelf(string, string) error { return nil }

func (restartFailSys) RestartSelf(context.Context) error {
	return errors.New("systemctl restart failed")
}

func TestSelfNpmUpgradeRestartFailureStillReportsResult(t *testing.T) {
	c, platform := newTestClient(t)
	sys := restartFailSys{System: platform.Svc.Sys}
	platform.Svc.Sys = sys
	if err := platform.Svc.Sys.WriteUnit(t.Context(), sysops.SelfUnit, "[Service]\n"); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Restarting bool   `json:"restarting"`
		Warning    string `json:"warning"`
	}
	if status := c.json(http.MethodPost, "/api/upgrades/self/npm/0.9.0/upgrade", nil, &got); status != http.StatusAccepted {
		t.Fatalf("upgrade = %d %+v", status, got)
	}
	if !got.Restarting || got.Warning == "" {
		t.Fatalf("body = %+v", got)
	}
}
