package fleet

import (
	"fmt"
	"os"
	"path/filepath"
)

// pingGroupRange* name the kernel setting that lets an ordinary account open an
// ICMP socket. Ubuntu ships it as an empty range ("1 0"), so ping inside an
// instance only works through the binary's file capability — which the unit's
// NoNewPrivileges=true switches off. Widening the range fixes ping without
// giving up that line.
const (
	pingGroupRangeProc = "/proc/sys/net/ipv4/ping_group_range"
	pingGroupRangeDir  = "/etc/sysctl.d"
	pingGroupRangeFile = "60-clawbench-fleet-ping.conf"
	pingGroupRangeVal  = "0 2147483647"
)

// EnsurePingGroupRange widens the ping group range for the running kernel and
// drops a sysctl.d file so the value survives a reboot. A dev server runs
// without root and must not touch the host, so it is skipped there.
func (s *Service) EnsurePingGroupRange() error {
	if s.Sys.Mode() == selfModeDev {
		return nil
	}
	return ensurePingGroupRange(pingGroupRangeProc, pingGroupRangeDir)
}

// ensurePingGroupRange takes the paths as arguments so tests can point it at a
// temporary directory instead of the host's /proc and /etc.
func ensurePingGroupRange(procPath, sysctlDir string) error {
	if err := os.WriteFile(procPath, []byte(pingGroupRangeVal+"\n"), 0o644); err != nil {
		return fmt.Errorf("写 %s 失败：%w", procPath, err)
	}
	conf := "net.ipv4.ping_group_range = " + pingGroupRangeVal + "\n"
	path := filepath.Join(sysctlDir, pingGroupRangeFile)
	if err := os.WriteFile(path, []byte(conf), 0o644); err != nil {
		return fmt.Errorf("写 %s 失败：%w", path, err)
	}
	return nil
}
